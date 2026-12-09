package crypto

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"

	"golang.org/x/crypto/nacl/box"
	"golang.org/x/crypto/nacl/secretbox"
	"golang.org/x/crypto/pbkdf2"
)

// This file is the Go write path for the config-encryption protocol used by
// the TS client. It is additive: none of the existing envkey-source crypto
// functions change behavior.
//
// TS oracle (public/app/client/core_process/src/lib/envs/params.ts and
// encrypted_keys.ts) -> Go mapping:
//
//	TS envParamsForEnvironments(...)                      -> ConfigEnvelope (below)
//	TS encryptedKeyParamsForEnvironments(...)             -> ConfigEnvelope.WrapKeys
//	TS symmetricEncryptionKey()                           -> GenerateSymmetricKey
//	TS encryptSymmetricWithKey({data,encryptionKey})      -> EncryptSymmetric(data, []byte(key))
//	TS decryptSymmetricWithKey({encrypted,encryptionKey}) -> DecryptSymmetric(encrypted, []byte(key))
//	TS encrypt({data:key, pubkey, privkey}) (key wrap)    -> (*ConfigEnvelope).WrapKeys / crypto.Encrypt
//	TS decrypt({encrypted,pubkey,privkey}) (key unwrap)   -> (*ConfigEnvelope).UnwrapKey / crypto.Decrypt
//	TS inline.ts deriveKey(passphrase, salt)              -> DeriveKey
//	TS encryptSymmetricWithPassphrase(...)                -> EncryptSymmetricWithPassphrase
//	TS decryptSymmetricWithPassphrase(...)                -> DecryptSymmetricWithPassphrase
//	TS signJson(...) (encryptedByTrustChain)              -> SignJson (existing, unchanged)
//
// The protocol in one paragraph: every config part (env, meta, inherits,
// changesets, inheritance overrides) is sealed with secretbox under its own
// high-entropy symmetric key ("per-config key"). That key is box-sealed to the
// encryption pubkey of every keyable that may read the part ("key wrapping").
// Rotating keys means: fresh symmetric key, re-seal the plaintext, re-wrap for
// the keyables. Old wrappers then open only the old key, which no longer opens
// the new ciphertext.

const (
	// NonceLength is the NaCl secretbox/box nonce size used by the TS client.
	NonceLength = 24
	// KDFSaltLength is the PBKDF2 salt size used by the TS client.
	KDFSaltLength = 24
	// KDFIterations is the PBKDF2 iteration count used by the TS client
	// (public/app/core/src/lib/crypto/inline.ts).
	KDFIterations = 300000
	// SymmetricKeyLength is the length of a config symmetric key string
	// (TS symmetricEncryptionKey: 22 base58 characters, ~129 bits).
	SymmetricKeyLength = 22
)

const base58Alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

// GenerateSymmetricKey mirrors TS symmetricEncryptionKey(): 22 characters of
// the Bitcoin base58 alphabet. The key is a string, not base64; callers pass
// its UTF-8 bytes to EncryptSymmetric/DecryptSymmetric.
func GenerateSymmetricKey() (string, error) {
	// TS uses randomBytes(ceil(22 * 0.75)) = 17 bytes then bs58.encode(...).slice(0, 22).
	buf := make([]byte, 17)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	encoded := base58Encode(buf)
	if len(encoded) < SymmetricKeyLength {
		return "", errors.New("crypto: generated symmetric key too short")
	}
	return encoded[:SymmetricKeyLength], nil
}

func base58Encode(buf []byte) string {
	n := new(big.Int).SetBytes(buf)
	base := big.NewInt(58)
	mod := new(big.Int)
	encoded := make([]byte, 0, len(buf)*138/100+1)
	for n.Sign() > 0 {
		n.DivMod(n, base, mod)
		encoded = append(encoded, base58Alphabet[mod.Int64()])
	}
	// Preserve leading zero bytes as '1', matching bs58.
	for _, b := range buf {
		if b != 0 {
			break
		}
		encoded = append(encoded, base58Alphabet[0])
	}
	for i, j := 0, len(encoded)-1; i < j; i, j = i+1, j-1 {
		encoded[i], encoded[j] = encoded[j], encoded[i]
	}
	if len(encoded) == 0 {
		return "1"
	}
	return string(encoded)
}

// PassphraseEncryptedData is the wire shape of
// Crypto.PassphraseEncryptedData: EncryptedData plus the base64 KDF salt.
type PassphraseEncryptedData struct {
	Data  string `json:"data"`
	Nonce string `json:"nonce"`
	Salt  string `json:"salt"`
}

// DeriveKey mirrors TS inline.ts deriveKey(): PBKDF2-HMAC-SHA256,
// KDFIterations rounds, 256-bit output. saltBase64 is the standard-alphabet
// base64 salt from PassphraseEncryptedData.Salt. It returns the raw 32-byte
// key; the TS function returns base64 of the same bytes.
func DeriveKey(passphrase, saltBase64 string) ([]byte, error) {
	salt, err := base64.StdEncoding.DecodeString(saltBase64)
	if err != nil {
		return nil, fmt.Errorf("crypto: invalid KDF salt: %w", err)
	}
	return pbkdf2.Key([]byte(passphrase), salt, KDFIterations, 32, sha256.New), nil
}

// EncryptSymmetricWithPassphrase mirrors TS
// encryptSymmetricWithPassphrase(): random 24-byte salt, PBKDF2-derived key,
// secretbox with that key directly (no extra sha256, unlike config keys).
func EncryptSymmetricWithPassphrase(msg []byte, passphrase string) (*PassphraseEncryptedData, error) {
	saltBytes := make([]byte, KDFSaltLength)
	if _, err := rand.Read(saltBytes); err != nil {
		return nil, err
	}
	salt := base64.StdEncoding.EncodeToString(saltBytes)

	key, err := DeriveKey(passphrase, salt)
	if err != nil {
		return nil, err
	}

	encrypted, err := encryptSymmetricRaw(msg, key)
	if err != nil {
		return nil, err
	}

	return &PassphraseEncryptedData{
		Data:  encrypted.Data,
		Nonce: encrypted.Nonce,
		Salt:  salt,
	}, nil
}

// DecryptSymmetricWithPassphrase mirrors TS
// decryptSymmetricWithPassphrase().
func DecryptSymmetricWithPassphrase(encrypted *PassphraseEncryptedData, passphrase string) ([]byte, error) {
	key, err := DeriveKey(passphrase, encrypted.Salt)
	if err != nil {
		return nil, err
	}
	return decryptSymmetricRaw(&EncryptedData{Data: encrypted.Data, Nonce: encrypted.Nonce}, key)
}

// sealBox mirrors Encrypt for the write path but propagates nonce-generation
// and malformed-key errors instead of ignoring them. Encrypt is left untouched
// (additive-only rule).
func sealBox(msg []byte, pubkey *Pubkey, privkey *Privkey) (*EncryptedData, error) {
	if pubkey == nil || privkey == nil {
		return nil, errors.New("crypto: pubkey and privkey required")
	}

	privkeyBytes, err := base64.StdEncoding.DecodeString(privkey.Keys.EncryptionKey)
	if err != nil {
		return nil, err
	}
	pubkeyBytes, err := base64.StdEncoding.DecodeString(pubkey.Keys.EncryptionKey)
	if err != nil {
		return nil, err
	}
	if len(privkeyBytes) != 32 || len(pubkeyBytes) != 32 {
		return nil, errors.New("crypto: invalid NaCl box key length")
	}

	nonceBytes := make([]byte, NonceLength)
	if _, err := rand.Read(nonceBytes); err != nil {
		return nil, err
	}
	var nonce [24]byte
	copy(nonce[:], nonceBytes)

	var priv, pub [32]byte
	copy(priv[:], privkeyBytes)
	copy(pub[:], pubkeyBytes)

	sealed := box.Seal([]byte{}, msg, &nonce, &pub, &priv)
	return &EncryptedData{
		Data:  base64.StdEncoding.EncodeToString(sealed),
		Nonce: base64.StdEncoding.EncodeToString(nonce[:]),
	}, nil
}

// sealSymmetric mirrors EncryptSymmetric (secretbox under sha256(key)) for the
// write path, propagating errors instead of ignoring them.
func sealSymmetric(msg, key []byte) (*EncryptedData, error) {
	symmetricKey := sha256.Sum256(key)
	return sealRaw(msg, symmetricKey[:])
}

// sealRaw is secretbox.Seal with an already-derived 32-byte key.
func sealRaw(msg, key []byte) (*EncryptedData, error) {
	if len(key) != 32 {
		return nil, errors.New("crypto: invalid secretbox key length")
	}
	nonceBytes := make([]byte, NonceLength)
	if _, err := rand.Read(nonceBytes); err != nil {
		return nil, err
	}
	var nonce [24]byte
	copy(nonce[:], nonceBytes)
	var secretKey [32]byte
	copy(secretKey[:], key)

	sealed := secretbox.Seal([]byte{}, msg, &nonce, &secretKey)
	return &EncryptedData{
		Data:  base64.StdEncoding.EncodeToString(sealed),
		Nonce: base64.StdEncoding.EncodeToString(nonce[:]),
	}, nil
}

// encryptSymmetricRaw is secretbox.Seal with a key used as-is. Kept separate
// from EncryptSymmetric, which sha256s the key first to match
// encryptSymmetricWithKey.
func encryptSymmetricRaw(msg, key []byte) (*EncryptedData, error) {
	return sealRaw(msg, key)
}

func decryptSymmetricRaw(encrypted *EncryptedData, key []byte) ([]byte, error) {
	nonceBytes, err := base64.StdEncoding.DecodeString(encrypted.Nonce)
	if err != nil {
		return nil, err
	}
	if len(nonceBytes) != NonceLength {
		return nil, errors.New("crypto: invalid nonce length")
	}
	var nonce [24]byte
	copy(nonce[:], nonceBytes)

	ciphertext, err := base64.StdEncoding.DecodeString(encrypted.Data)
	if err != nil {
		return nil, err
	}
	var secretKey [32]byte
	copy(secretKey[:], key)

	opened, ok := secretbox.Open([]byte{}, ciphertext, &nonce, &secretKey)
	if !ok {
		return nil, errors.New("Decryption failed.")
	}
	return opened, nil
}

// DecodeBase58 decodes a bs58 string (the email-token host segment uses the
// same alphabet as base58Encode).
func DecodeBase58(s string) ([]byte, error) {
	n := new(big.Int)
	base := big.NewInt(58)
	for _, r := range s {
		idx := -1
		for i := 0; i < len(base58Alphabet); i++ {
			if rune(base58Alphabet[i]) == r {
				idx = i
				break
			}
		}
		if idx < 0 {
			return nil, errors.New("crypto: invalid base58 character")
		}
		n.Mul(n, base)
		n.Add(n, big.NewInt(int64(idx)))
	}
	decoded := n.Bytes()
	// Preserve leading '1's as zero bytes.
	leading := 0
	for leading < len(s) && s[leading] == base58Alphabet[0] {
		leading++
	}
	return append(make([]byte, leading), decoded...), nil
}
