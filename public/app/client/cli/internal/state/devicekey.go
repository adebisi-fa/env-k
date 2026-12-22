package state

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
	"github.com/zalando/go-keyring"
	"golang.org/x/crypto/pbkdf2"
)

// DeviceKey is key_store.ts's DeviceKey: an auth token plus the unlocked key,
// the passphrase-encrypted key, or both (while passphrase-locked).
type DeviceKey struct {
	Auth         string                          `json:"auth"`
	Key          string                          `json:"key,omitempty"`
	EncryptedKey *crypto.PassphraseEncryptedData `json:"encryptedKey,omitempty"`

	// Source records where LoadDeviceKey found the key ("keyring" or "file")
	// so SaveDeviceKey writes back to the same store, mirroring key_store.ts's
	// needsKeytar split. Not serialized.
	Source string `json:"-"`
}

// Keyring is the OS credential-store seam. go-keyring supplies the production
// implementation; tests inject a fake.
type Keyring interface {
	Get(service, account string) (string, error)
}

// SystemKeyring wraps go-keyring's platform backends (Keychain / wincred /
// secret-service). Production code should use DefaultKeyring: on Windows,
// go-keyring's credential target uses ":" while keytar (and TS-created state)
// uses "/", so DefaultKeyring selects the wincred reader instead.
type SystemKeyring struct{}

// Get implements Keyring.
func (SystemKeyring) Get(service, account string) (string, error) {
	return keyring.Get(service, account)
}

// Set implements KeyringSetter (fork-owned entries such as the pairing
// secret; the TS device key is never written from Go).
func (SystemKeyring) Set(service, account, value string) error {
	return keyring.Set(service, account, value)
}

// Delete implements KeyringDeleter for synthetic runtime checks.
func (SystemKeyring) Delete(service, account string) error {
	return keyring.Delete(service, account)
}

// DefaultKeyring mirrors key_store.ts's `needsKeytar = ["darwin",
// "win32"].includes(os.platform())`: the OS credential store is the device-key
// source on macOS/Windows only. On Linux the TS CLI never writes there (it uses
// the conf fallback), so production resolves nil and reads the file directly.
// macOS reads keytar's service/account attributes via go-keyring; Windows uses
// keytar's `service/account` credential target through wincred (go-keyring's
// Windows backend joins with ":" and cannot see TS-created entries).
func DefaultKeyring() Keyring {
	return platformKeyring()
}

// conf 7 writes encrypted stores as iv(16) || ':' || AES-256-CBC ciphertext;
// the PBKDF2 password is this fixed integrity key from key_store.ts.
const confFallbackEncryptionKey = "7d359d90209b490b9771c3658543a06d"
const confKDFIterations = 10000

// LoadDeviceKey resolves the TS device key: OS keyring first (keytar on
// darwin/win32), then the conf fallback file (key_store.ts on Linux). A nil
// keyring skips the OS store, which fixture tests use to force the TS file
// path.
func LoadDeviceKey(dir string, keyringStore Keyring) (*DeviceKey, error) {
	if keyringStore != nil {
		raw, err := keyringStore.Get(KeyringService, KeyringAccount)
		if err == nil && raw != "" {
			dk, err := ParseDeviceKey(raw)
			if err != nil {
				return nil, err
			}
			dk.Source = "keyring"
			return dk, nil
		}
	}

	path := FallbackPath(dir)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("no EnvKey device key found (checked OS keyring and %s)", path)
	}
	if err != nil {
		return nil, fmt.Errorf("reading device key: %w", err)
	}
	store, err := decryptConfStore(raw)
	if err != nil {
		return nil, fmt.Errorf("reading device key from %s: %w", path, err)
	}
	entry, ok := store[KeyringAccount]
	if !ok {
		return nil, fmt.Errorf("no %q entry in %s", KeyringAccount, path)
	}
	dk, err := ParseDeviceKey(string(entry))
	if err != nil {
		return nil, err
	}
	dk.Source = "file"
	return dk, nil
}

// SaveDeviceKey writes the device key back to the store it came from
// (keytar on darwin/win32, the conf fallback file on Linux — key_store.ts's
// setKey). The conf file keeps its other entries; the write is atomic.
func SaveDeviceKey(dir string, keyringStore Keyring, dk *DeviceKey) error {
	raw, err := json.Marshal(dk)
	if err != nil {
		return fmt.Errorf("encoding device key: %w", err)
	}

	switch dk.Source {
	case "keyring":
		setter, ok := keyringStore.(KeyringSetter)
		if !ok {
			return errors.New("device key came from a keyring that cannot write")
		}
		if err := setter.Set(KeyringService, KeyringAccount, string(raw)); err != nil {
			return fmt.Errorf("writing device key to keyring: %w", err)
		}
		return nil
	case "":
		// A freshly created key follows key_store.ts's needsKeytar split:
		// keyring when the platform has one, otherwise the conf file.
		if _, ok := keyringStore.(KeyringSetter); ok {
			dk.Source = "keyring"
			return SaveDeviceKey(dir, keyringStore, dk)
		}
		dk.Source = "file"
	}

	path := FallbackPath(dir)
	store := map[string]json.RawMessage{}
	if existing, err := os.ReadFile(path); err == nil {
		if decrypted, err := decryptConfStore(existing); err == nil {
			store = decrypted // keep any other entries; a corrupt file is replaced
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	store[KeyringAccount] = raw

	out, err := encryptConfStore(store)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, "envkey-keystore-fallback.tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replacing %s: %w", path, err)
	}
	return nil
}

// ParseDeviceKey decodes the DeviceKey JSON stored by the TS CLI.
func ParseDeviceKey(raw string) (*DeviceKey, error) {
	var dk DeviceKey
	if err := json.Unmarshal([]byte(raw), &dk); err != nil {
		return nil, fmt.Errorf("device key is not valid JSON: %w", err)
	}
	if dk.Auth == "" {
		return nil, errors.New("device key has no auth field")
	}
	return &dk, nil
}

// decryptConfStore decrypts a conf 7 encrypted store file.
func decryptConfStore(raw []byte) (map[string]json.RawMessage, error) {
	if len(raw) < 18 || raw[16] != ':' {
		return nil, errors.New("unexpected conf encryption format (no 16-byte IV marker)")
	}
	iv, ciphertext := raw[:16], raw[17:]

	password := pbkdf2.Key(
		[]byte(confFallbackEncryptionKey),
		utf8Lossy(iv),
		confKDFIterations,
		32,
		sha512.New,
	)
	block, err := aes.NewCipher(password)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) == 0 || len(ciphertext)%aes.BlockSize != 0 {
		return nil, errors.New("conf ciphertext is not a multiple of the AES block size")
	}
	plain := make([]byte, len(ciphertext))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, ciphertext)

	plain, err = pkcs7Unpad(plain)
	if err != nil {
		return nil, err
	}

	var store map[string]json.RawMessage
	if err := json.Unmarshal(plain, &store); err != nil {
		return nil, fmt.Errorf("conf plaintext is not valid JSON: %w", err)
	}
	return store, nil
}

func pkcs7Unpad(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("empty conf plaintext")
	}
	padding := int(data[len(data)-1])
	if padding == 0 || padding > aes.BlockSize || padding > len(data) {
		return nil, errors.New("invalid conf padding")
	}
	for _, b := range data[len(data)-padding:] {
		if int(b) != padding {
			return nil, errors.New("invalid conf padding")
		}
	}
	return data[:len(data)-padding], nil
}

// encryptConfStore is the inverse of decryptConfStore: conf 7 writes
// iv(16) || ':' || AES-256-CBC(PKCS7(JSON)) with the PBKDF2 password derived
// from the fresh IV.
func encryptConfStore(store map[string]json.RawMessage) ([]byte, error) {
	plain, err := json.Marshal(store)
	if err != nil {
		return nil, fmt.Errorf("encoding conf store: %w", err)
	}
	iv := make([]byte, 16)
	if _, err := rand.Read(iv); err != nil {
		return nil, err
	}
	password := pbkdf2.Key(
		[]byte(confFallbackEncryptionKey),
		utf8Lossy(iv),
		confKDFIterations,
		32,
		sha512.New,
	)
	block, err := aes.NewCipher(password)
	if err != nil {
		return nil, err
	}
	padded := make([]byte, len(plain)+(aes.BlockSize-len(plain)%aes.BlockSize))
	copy(padded, plain)
	pad := byte(len(padded) - len(plain))
	for i := len(plain); i < len(padded); i++ {
		padded[i] = pad
	}
	ciphertext := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ciphertext, padded)

	out := make([]byte, 0, len(iv)+1+len(ciphertext))
	out = append(out, iv...)
	out = append(out, ':')
	return append(out, ciphertext...), nil
}
