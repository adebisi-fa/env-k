package crypto

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"

	"golang.org/x/crypto/nacl/sign"
)

var errNilTrustChain = errors.New("crypto: nil trust chain")

// This file ports the TS core process's signed-payload construction for the
// two wire payload classes:
//
//   - config updates / key sets: UPDATE_ENVS.payload.encryptedByTrustChain
//     (handlers/envs.ts, lib/envs/key_set.ts) -- a UserTrustChain signed by
//     the current device/user key.
//   - access grants: GENERATE_KEY.payload.signedTrustedRoot
//     (handlers/keyable_parents.ts) -- the org RootTrustChain signed by the
//     newly generated keyable's private key.
//
// Both are signJson({data, privkey}) in TS: NaCl ed25519 (deterministic) over
// JSON.stringify(data). Byte equality therefore requires the pre-signing JSON
// bytes to match exactly: object insertion order, no HTML escaping, and the
// same optional fields.
//
// SignJson is deliberately left untouched: it uses encoding/json's default
// HTML escaping, which TS JSON.stringify does not do. SignJsonTS is the new
// TS-compatible path.

// TrustedPubkey is one value of a trust-chain object, serialized as a JSON
// array in the same element order as the TS Trust types:
//
//	["root", pubkey]
//	["cliUser"|"recoveryKey", pubkey, signedById]
//	["orgUserDevice", pubkey, invitePubkey, signedById]
type TrustedPubkey struct {
	Type         string  // "root", "orgUserDevice", "cliUser", ...
	Pubkey       *Pubkey // second array element
	InvitePubkey *Pubkey // third element; orgUserDevice entries only
	SignedByID   string  // last element when present
}

// TrustEntry is one keyed entry of a trust chain. Entries are serialized in
// slice order, matching JS object insertion order (JSON.stringify preserves
// it; Go maps would sort the keys).
type TrustEntry struct {
	PubkeyID string
	Trusted  TrustedPubkey
}

// TrustChain is a signed trust-chain object (RootTrustChain or UserTrustChain).
type TrustChain struct {
	Entries []TrustEntry
}

// wirePubkey mirrors the TS Crypto.Pubkey wire shape. The signature is
// optional: unsigned pubkeys (e.g. the root pubkey) are serialized without the
// field, while Go's existing Pubkey type always emits "signature":"".
type wirePubkey struct {
	Keys      EncryptionAndSigningKeys `json:"keys"`
	Signature string                   `json:"signature,omitempty"`
}

func wirePubkeyFrom(pubkey *Pubkey) wirePubkey {
	return wirePubkey{Keys: pubkey.Keys, Signature: pubkey.Signature}
}

// MarshalJSON serializes the trust chain as a JSON object in entry order with
// TS JSON.stringify semantics (no HTML escaping).
func (chain TrustChain) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, entry := range chain.Entries {
		if i > 0 {
			buf.WriteByte(',')
		}
		key, err := marshalJSONNoHTMLEscape(entry.PubkeyID)
		if err != nil {
			return nil, err
		}
		value, err := marshalJSONNoHTMLEscape(entry.Trusted)
		if err != nil {
			return nil, err
		}
		buf.Write(key)
		buf.WriteByte(':')
		buf.Write(value)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// MarshalJSON serializes one trust-chain value as a JSON array in the same
// element order TS uses.
func (trusted TrustedPubkey) MarshalJSON() ([]byte, error) {
	if trusted.Pubkey == nil {
		return nil, errors.New("crypto: trust chain entry has nil pubkey")
	}
	parts := make([]interface{}, 0, 4)
	parts = append(parts, trusted.Type, wirePubkeyFrom(trusted.Pubkey))
	if trusted.InvitePubkey != nil {
		parts = append(parts, wirePubkeyFrom(trusted.InvitePubkey))
	}
	if trusted.SignedByID != "" || trusted.InvitePubkey != nil {
		parts = append(parts, trusted.SignedByID)
	}
	return marshalJSONNoHTMLEscape(parts)
}

// marshalJSONNoHTMLEscape is JSON.stringify equivalent for the payload subset:
// it disables Go's default escaping of <, > and & (TS emits them raw). Go
// still escapes U+2028/U+2029 where JS does not; those cannot occur in the
// key-material/ID alphabet these payloads carry, and the captured fixtures
// prove byte equality for real payloads.
func marshalJSONNoHTMLEscape(obj interface{}) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(obj); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// SignJsonTS signs obj the way the TS signJson helper does: NaCl ed25519 over
// JSON.stringify(obj), with HTML escaping disabled. Use it for TS wire
// payloads instead of SignJson (whose bytes are HTML-escaped by encoding/json).
func SignJsonTS(obj interface{}, privkey *Privkey) (*SignedData, error) {
	jsonBytes, err := marshalJSONNoHTMLEscape(obj)
	if err != nil {
		return nil, err
	}

	privkeyBytes, err := base64.StdEncoding.DecodeString(privkey.Keys.SigningKey)
	if err != nil {
		return nil, err
	}

	var priv [64]byte
	copy(priv[:], privkeyBytes)

	signedBytes := sign.Sign([]byte{}, jsonBytes, &priv)

	return &SignedData{
		Data: base64.StdEncoding.EncodeToString(signedBytes),
	}, nil
}

// SignUpdateEnvsTrustChain builds UPDATE_ENVS.payload.encryptedByTrustChain
// for a config-update request (UserTrustChain signed by the current
// device/user privkey).
func SignUpdateEnvsTrustChain(chain *TrustChain, privkey *Privkey) (*SignedData, error) {
	if chain == nil {
		return nil, errNilTrustChain
	}
	return SignJsonTS(chain, privkey)
}

// SignGenerateKeyTrustedRoot builds GENERATE_KEY.payload.signedTrustedRoot for
// an access grant (RootTrustChain signed by the generated keyable's privkey).
func SignGenerateKeyTrustedRoot(chain *TrustChain, privkey *Privkey) (*SignedData, error) {
	if chain == nil {
		return nil, errNilTrustChain
	}
	return SignJsonTS(chain, privkey)
}

// SignJsonDetachedTS is SignJsonDetached with TS-compatible pre-signing bytes:
// TS issues API auth signatures with nacl.sign.detached over JSON.stringify of
// an array (e.g. [token, userId, orgId, deviceId]); Go's default json.Marshal
// HTML-escapes <, > and &, which would change those bytes.
func SignJsonDetachedTS(obj interface{}, privkey *Privkey) (string, error) {
	jsonBytes, err := marshalJSONNoHTMLEscape(obj)
	if err != nil {
		return "", err
	}

	privkeyBytes, err := base64.StdEncoding.DecodeString(privkey.Keys.SigningKey)
	if err != nil {
		return "", err
	}

	sigBytes := ed25519.Sign(privkeyBytes, jsonBytes)
	return base64.StdEncoding.EncodeToString(sigBytes), nil
}
