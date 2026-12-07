package crypto

// This file ports the TS recovery-key crypto (task 2.3). It is additive: no
// existing envkey-source function changes behavior.
//
// TS oracle:
//
//	public/app/core/src/lib/crypto/phrase.ts
//	  PHRASE_LENGTH, secureRandomPhrase()
//	public/app/core/src/lib/crypto/inline.ts
//	  encryptPrivateKey / decryptPrivateKey (secretbox under sha256(phrase))
//	public/app/client/core_process/src/handlers/recovery_keys.ts
//	  createRecoveryKey(), getIdentityHash()
//	public/app/api/shared/src/api_handlers/recovery_keys.ts
//	  CREATE_RECOVERY_KEY payload shape
//
// TS recovery flow in one paragraph: the client generates a 12-word phrase
// (unique words from a 1952-word list), generates an NaCl signing keypair and
// box keypair, then stores the *private* key JSON secretbox-sealed under
// sha256(phrase-as-UTF-8-bytes). There is no salt or PBKDF2 iteration in this
// path -- encryptionKey *is* the phrase (the 300000-iteration PBKDF2 in
// inline.ts applies only to passphrase-locked keys). The phrase itself has no
// checksum: a single mistyped word derives a different key, so secretbox
// authentication fails and decryption is rejected. The account lookup is
// keyed by identityHash = hex sha256(JSON.stringify({hostUrl, encryptionKey})).
//
// Mapping:
//
//	TS secureRandomPhrase()                         -> GenerateRecoveryPhrase
//	TS PHRASE_LENGTH / wordlist                     -> RecoveryPhraseLength / RecoveryPhraseWordlist
//	TS generateKeys({encryptionKey})                -> GenerateKeypair + EncryptRecoveryPrivkey
//	TS encryptPrivateKey({privkey, encryptionKey})  -> EncryptRecoveryPrivkey
//	TS decryptPrivateKey(...)                       -> DecryptRecoveryPrivkey
//	TS getIdentityHash({hostUrl, encryptionKey})    -> RecoveryKeyIdentityHash
//	TS createRecoveryKey(...)                       -> NewRecoveryKey
//	TS signPublicKey({privkey, pubkey})             -> SignPubkey

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"golang.org/x/crypto/nacl/box"
	"golang.org/x/crypto/nacl/sign"
)

const (
	// RecoveryPhraseLength is PHRASE_LENGTH from phrase.ts: 12 unique words.
	RecoveryPhraseLength = 12
)

// RecoveryKey is the wire shape of the recoveryKey object in
// CREATE_RECOVERY_KEY: Api.Net.ApiParamTypes["CreateRecoveryKey"]["recoveryKey"].
// The pubkey carries the detached signature made by the approving device.
type RecoveryKey struct {
	IdentityHash     string        `json:"identityHash"`
	Pubkey           Pubkey        `json:"pubkey"`
	EncryptedPrivkey EncryptedData `json:"encryptedPrivkey"`
}

// CreateRecoveryKeyArtifacts is the crypto-owned part of the
// CREATE_RECOVERY_KEY request payload. The remaining payload members (keys,
// blobs) are config-envelope output owned by ConfigEnvelope; they are not
// rebuilt here.
//
// TS: createRecoveryKey() returns
//
//	{...envParams, recoveryKey: {...}, signedTrustedRoot: {data}}
type CreateRecoveryKeyArtifacts struct {
	RecoveryKey       RecoveryKey `json:"recoveryKey"`
	SignedTrustedRoot SignedData  `json:"signedTrustedRoot"`
}

// GenerateRecoveryPhrase returns 12 unique words from the TS wordlist joined
// by single spaces, the exact format secureRandomPhrase().join(" ") produces.
func GenerateRecoveryPhrase() (string, error) {
	seen := make(map[string]struct{}, RecoveryPhraseLength)
	words := make([]string, 0, RecoveryPhraseLength)
	limit := big.NewInt(int64(len(recoveryPhraseWords)))

	for len(words) < RecoveryPhraseLength {
		index, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", err
		}
		word := recoveryPhraseWords[index.Int64()]
		if _, duplicate := seen[word]; duplicate {
			continue
		}
		seen[word] = struct{}{}
		words = append(words, word)
	}
	return strings.Join(words, " "), nil
}

// ValidateRecoveryPhrase checks the structure the TS client guarantees when it
// generates a phrase: exactly 12 whitespace-separated, unique words from the
// committed TS wordlist. The TS UI itself only counts words; uniqueness and
// wordlist membership are strengthened here so a corrupted phrase is
// rejected before an API call. Neither side can checksum the phrase: its
// integrity is enforced cryptographically by secretbox authentication when
// the encrypted private key is opened (DecryptRecoveryPrivkey).
func ValidateRecoveryPhrase(phrase string) error {
	words := strings.Fields(phrase)
	if len(words) != RecoveryPhraseLength {
		return fmt.Errorf("crypto: recovery phrase must have %d words, got %d", RecoveryPhraseLength, len(words))
	}
	if canonical := strings.Join(words, " "); canonical != phrase {
		return errors.New("crypto: recovery phrase must be words separated by single spaces")
	}

	known := make(map[string]struct{}, len(recoveryPhraseWords))
	for _, word := range recoveryPhraseWords {
		known[word] = struct{}{}
	}
	seen := make(map[string]struct{}, RecoveryPhraseLength)
	for _, word := range words {
		if _, ok := known[word]; !ok {
			return fmt.Errorf("crypto: recovery phrase word %q is not in the wordlist", word)
		}
		if _, duplicate := seen[word]; duplicate {
			return fmt.Errorf("crypto: recovery phrase word %q is repeated", word)
		}
		seen[word] = struct{}{}
	}
	return nil
}

// RecoveryPhraseKey is the secretbox key TS derives from a recovery phrase:
// sha256 of the phrase's UTF-8 bytes, used directly (no salt, no iterations).
// It mirrors the hash.sha256(encryptionKey) step in inline.ts
// encryptPrivateKey/decryptPrivateKey.
func RecoveryPhraseKey(phrase string) [32]byte {
	return sha256.Sum256([]byte(phrase))
}

// RecoveryKeyIdentityHash mirrors TS getIdentityHash:
// hex sha256(JSON.stringify({hostUrl, encryptionKey})). Property insertion
// order is hostUrl then encryptionKey, which is the order of the struct below;
// JSON.stringify does not HTML-escape, so the Go serializer disables it too.
func RecoveryKeyIdentityHash(hostURL, encryptionKey string) (string, error) {
	payload := struct {
		HostURL       string `json:"hostUrl"`
		EncryptionKey string `json:"encryptionKey"`
	}{HostURL: hostURL, EncryptionKey: encryptionKey}

	encoded, err := marshalJSONNoHTMLEscape(payload)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

// GenerateKeypair mirrors TS generateKeys(): one NaCl signing keypair and one
// NaCl box keypair, returned unsigned. The key order inside keys matches TS
// (signingKey, then encryptionKey).
func GenerateKeypair() (*Pubkey, *Privkey, error) {
	signingPubkey, signingPrivkey, err := sign.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	encryptionPubkey, encryptionPrivkey, err := box.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}

	pubkey := &Pubkey{Keys: EncryptionAndSigningKeys{
		SigningKey:    base64.StdEncoding.EncodeToString(signingPubkey[:]),
		EncryptionKey: base64.StdEncoding.EncodeToString(encryptionPubkey[:]),
	}}
	privkey := &Privkey{Keys: EncryptionAndSigningKeys{
		SigningKey:    base64.StdEncoding.EncodeToString(signingPrivkey[:]),
		EncryptionKey: base64.StdEncoding.EncodeToString(encryptionPrivkey[:]),
	}}
	return pubkey, privkey, nil
}

// EncryptRecoveryPrivkey mirrors TS encryptPrivateKey: JSON.stringify(privkey)
// secretbox-sealed under sha256(encryptionKey). Nonce is random per call, so
// ciphertext is not byte-comparable; decryption is the interop contract.
func EncryptRecoveryPrivkey(privkey *Privkey, encryptionKey string) (*EncryptedData, error) {
	if privkey == nil {
		return nil, errors.New("crypto: recovery privkey is required")
	}
	if encryptionKey == "" {
		return nil, errors.New("crypto: recovery encryption key is required")
	}
	plaintext, err := marshalJSONNoHTMLEscape(privkey)
	if err != nil {
		return nil, err
	}
	key := RecoveryPhraseKey(encryptionKey)
	return sealRaw(plaintext, key[:])
}

// DecryptRecoveryPrivkey mirrors TS decryptPrivateKey: open the secretbox with
// sha256(encryptionKey), then parse the private-key JSON. A wrong phrase
// derives a different key, so secretbox authentication fails here.
func DecryptRecoveryPrivkey(encrypted *EncryptedData, encryptionKey string) (*Privkey, error) {
	if encrypted == nil {
		return nil, errors.New("crypto: encrypted recovery privkey is required")
	}
	if encryptionKey == "" {
		return nil, errors.New("crypto: recovery encryption key is required")
	}
	key := RecoveryPhraseKey(encryptionKey)
	plaintext, err := decryptSymmetricRaw(encrypted, key[:])
	if err != nil {
		return nil, err
	}

	var privkey Privkey
	if err := json.Unmarshal(plaintext, &privkey); err != nil {
		return nil, fmt.Errorf("crypto: decrypted recovery privkey is not valid JSON: %w", err)
	}
	if err := validatePrivkey(&privkey); err != nil {
		return nil, err
	}
	return &privkey, nil
}

func validatePrivkey(privkey *Privkey) error {
	signingKey, err := base64.StdEncoding.DecodeString(privkey.Keys.SigningKey)
	if err != nil {
		return fmt.Errorf("crypto: invalid recovery signing key: %w", err)
	}
	if len(signingKey) != 64 {
		return errors.New("crypto: recovery signing key must be 64 bytes")
	}
	encryptionKey, err := base64.StdEncoding.DecodeString(privkey.Keys.EncryptionKey)
	if err != nil {
		return fmt.Errorf("crypto: invalid recovery encryption key: %w", err)
	}
	if len(encryptionKey) != 32 {
		return errors.New("crypto: recovery encryption key must be 32 bytes")
	}
	return nil
}

// NewRecoveryKey performs the crypto steps of TS createRecoveryKey(): generate
// the recovery keypair, seal its private key under the phrase, sign the
// recovery pubkey with the approving device's privkey, and sign the current
// trusted root with the new recovery privkey.
//
// Returns the request artifacts plus the generated recovery privkey, which the
// caller needs to decrypt env keys and to redeem the key later.
func NewRecoveryKey(hostURL, encryptionKey string, signer *Privkey, trustedRoot *TrustChain) (*CreateRecoveryKeyArtifacts, *Privkey, error) {
	if signer == nil {
		return nil, nil, errors.New("crypto: recovery key signer privkey is required")
	}
	if trustedRoot == nil {
		return nil, nil, errNilTrustChain
	}
	if err := ValidateRecoveryPhrase(encryptionKey); err != nil {
		return nil, nil, err
	}

	pubkey, privkey, err := GenerateKeypair()
	if err != nil {
		return nil, nil, err
	}
	identityHash, err := RecoveryKeyIdentityHash(hostURL, encryptionKey)
	if err != nil {
		return nil, nil, err
	}
	encryptedPrivkey, err := EncryptRecoveryPrivkey(privkey, encryptionKey)
	if err != nil {
		return nil, nil, err
	}
	signedPubkey, err := SignPubkey(pubkey, signer)
	if err != nil {
		return nil, nil, err
	}
	signedTrustedRoot, err := SignJsonTS(trustedRoot, privkey)
	if err != nil {
		return nil, nil, err
	}

	return &CreateRecoveryKeyArtifacts{
		RecoveryKey: RecoveryKey{
			IdentityHash:     identityHash,
			Pubkey:           *signedPubkey,
			EncryptedPrivkey: *encryptedPrivkey,
		},
		SignedTrustedRoot: *signedTrustedRoot,
	}, privkey, nil
}
