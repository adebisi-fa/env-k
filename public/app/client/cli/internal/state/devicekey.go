package state

import (
	"crypto/aes"
	"crypto/cipher"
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
			return ParseDeviceKey(raw)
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
	return ParseDeviceKey(string(entry))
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
