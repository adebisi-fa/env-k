// Package crypto is the server's zero-knowledge crypto surface: Ed25519
// verify/open over tweetnacl's exact formats, sha256 pointer hashes, base58
// tokens, and the pubkey hash. Per design Decision #1 the server only *verifies*
// client signatures — it never runs the client's box/secretbox — so this is
// stdlib (crypto/ed25519, crypto/sha256) plus base58 (the Bitcoin alphabet,
// matching bs58 / envkey-source).
package crypto

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math/big"
)

const base58Alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

// Sha256 is the hex of sha256 over the UTF-8 bytes — matches core's
// sha256 (sjcl codec.hex.fromBits(hash.sha256.hash(s))). Used for pointer
// hashes, token comparison, communityAuth hash, envkeyIdPartHash.
func Sha256(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// Base58Encode encodes bytes with the Bitcoin base58 alphabet, matching bs58
// (leading zero bytes become leading '1'). Mirrors envkey-source's base58Encode.
func Base58Encode(buf []byte) string {
	n := new(big.Int).SetBytes(buf)
	base := big.NewInt(58)
	mod := new(big.Int)
	encoded := make([]byte, 0, len(buf)*138/100+1)
	for n.Sign() > 0 {
		n.DivMod(n, base, mod)
		encoded = append(encoded, base58Alphabet[mod.Int64()])
	}
	for _, b := range buf {
		if b != 0 {
			break
		}
		encoded = append(encoded, base58Alphabet[0])
	}
	for i, j := 0, len(encoded)-1; i < j; i, j = i+1, j-1 {
		encoded[i], encoded[j] = encoded[j], encoded[i]
	}
	return string(encoded)
}

// SecureRandomAlphanumeric mirrors core's secureRandomAlphanumeric:
// base58(randomBytes(ceil(len*0.75))) sliced to len. Used for auth/email tokens.
func SecureRandomAlphanumeric(length int) (string, error) {
	n := (length*3 + 3) / 4 // ceil(length * 0.75)
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	encoded := Base58Encode(buf)
	if len(encoded) > length {
		encoded = encoded[:length]
	}
	return encoded, nil
}

// VerifyDetached is nacl.sign.detached.verify: signature (base64) over the raw
// UTF-8 bytes of signed, checked against the base64 signing key. Returns false
// on any malformed input rather than panicking.
func VerifyDetached(signed, signatureB64, signingKeyB64 string) bool {
	sig, err := base64.StdEncoding.DecodeString(signatureB64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return false
	}
	pub, err := base64.StdEncoding.DecodeString(signingKeyB64)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return false
	}
	return ed25519.Verify(pub, []byte(signed), sig)
}

// Open is nacl.sign.open: signed is base64 of (64-byte signature || message).
// Returns the recovered message bytes and true, or nil,false if the signature
// is invalid or the input is malformed.
func Open(signedB64, signingKeyB64 string) ([]byte, bool) {
	sealed, err := base64.StdEncoding.DecodeString(signedB64)
	if err != nil || len(sealed) < ed25519.SignatureSize {
		return nil, false
	}
	pub, err := base64.StdEncoding.DecodeString(signingKeyB64)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, false
	}
	msg := sealed[ed25519.SignatureSize:]
	if !ed25519.Verify(pub, msg, sealed[:ed25519.SignatureSize]) {
		return nil, false
	}
	return msg, true
}

// Pubkey is the client's Crypto.Pubkey in the exact key order the client
// serializes it in (keys.signingKey, keys.encryptionKey, then signature), so
// json.Marshal reproduces JSON.stringify byte-for-byte for base64 key strings.
type Pubkey struct {
	Keys      PubkeyKeys `json:"keys"`
	Signature *string    `json:"signature,omitempty"`
}

type PubkeyKeys struct {
	SigningKey    string `json:"signingKey"`
	EncryptionKey string `json:"encryptionKey"`
}

// GetPubkeyHashRaw hashes the pubkey exactly as the client sent it: compacting the
// request's JSON is what JSON.stringify(JSON.parse(body)) produces. Re-marshalling a
// decoded struct would reorder keys and so change the hash.
//
// A missing/empty pubkey returns "" rather than a shared sha256("") hash, so a
// malformed payload cannot pass a pubkey-id comparison by accident. Invalid
// (non-empty) JSON falls back to hashing its bytes.
func GetPubkeyHashRaw(raw json.RawMessage) string {
	if len(bytes.TrimSpace(raw)) == 0 {
		return ""
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return Sha256(string(raw))
	}
	return Sha256(buf.String())
}

// GetPubkeyHash is core's getPubkeyHash: sha256(JSON.stringify(pubkey)).
func GetPubkeyHash(p Pubkey) string {
	b, _ := json.Marshal(p)
	return Sha256(string(b))
}
