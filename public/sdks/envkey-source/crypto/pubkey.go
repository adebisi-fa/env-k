package crypto

import (
	"encoding/base64"
	"encoding/json"
	"errors"

	"golang.org/x/crypto/ed25519"
)

// SignPubkey mirrors TS inline.ts signPublicKey(): detached ed25519 signature
// over JSON.stringify(pubkey.keys), stored on the returned pubkey's signature
// field. VerifyPubkeySignature (existing) checks the same bytes.
func SignPubkey(pubkey *Pubkey, privkey *Privkey) (*Pubkey, error) {
	if pubkey == nil {
		return nil, errors.New("crypto: pubkey is required")
	}
	if privkey == nil {
		return nil, errors.New("crypto: signing privkey is required")
	}

	keysJSON, err := json.Marshal(pubkey.Keys)
	if err != nil {
		return nil, err
	}

	signingKey, err := base64.StdEncoding.DecodeString(privkey.Keys.SigningKey)
	if err != nil {
		return nil, err
	}
	if len(signingKey) != ed25519.PrivateKeySize {
		return nil, errors.New("crypto: signing key must be 64 bytes")
	}

	signature := ed25519.Sign(signingKey, keysJSON)

	signed := *pubkey
	signed.Signature = base64.StdEncoding.EncodeToString(signature)
	return &signed, nil
}
