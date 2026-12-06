package crypto_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTrustChainWireRoundTrip covers the tuple shapes task 2.2 only tested on
// the marshal side: root (2), cliUser/recoveryKey (3) and orgUserDevice (4)
// entries survive a JSON round trip in wire order.
func TestTrustChainWireRoundTrip(t *testing.T) {
	root := &crypto.Pubkey{Keys: crypto.EncryptionAndSigningKeys{
		SigningKey: "root-signing", EncryptionKey: "root-encryption",
	}}
	device := &crypto.Pubkey{Keys: crypto.EncryptionAndSigningKeys{
		SigningKey: "device-signing", EncryptionKey: "device-encryption",
	}, Signature: "device-signature"}
	invite := &crypto.Pubkey{Keys: crypto.EncryptionAndSigningKeys{
		SigningKey: "invite-signing", EncryptionKey: "invite-encryption",
	}, Signature: "invite-signature"}

	chain := &crypto.TrustChain{Entries: []crypto.TrustEntry{
		{PubkeyID: "root-id", Trusted: crypto.TrustedPubkey{Type: "root", Pubkey: root}},
		{PubkeyID: "recovery-id", Trusted: crypto.TrustedPubkey{
			Type: "recoveryKey", Pubkey: device, SignedByID: "root-id",
		}},
		{PubkeyID: "device-id", Trusted: crypto.TrustedPubkey{
			Type: "orgUserDevice", Pubkey: device, InvitePubkey: invite, SignedByID: "recovery-id",
		}},
	}}

	encoded, err := json.Marshal(chain)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `["root",{"keys":`)
	assert.Contains(t, string(encoded), `["orgUserDevice",{"keys":`)

	var parsed crypto.TrustChain
	require.NoError(t, json.Unmarshal(encoded, &parsed))
	require.Len(t, parsed.Entries, len(chain.Entries))
	for i := range chain.Entries {
		assert.Equal(t, chain.Entries[i].PubkeyID, parsed.Entries[i].PubkeyID)
		assert.Equal(t, chain.Entries[i].Trusted.Type, parsed.Entries[i].Trusted.Type)
		assert.Equal(t, chain.Entries[i].Trusted.Pubkey, parsed.Entries[i].Trusted.Pubkey)
		assert.Equal(t, chain.Entries[i].Trusted.InvitePubkey, parsed.Entries[i].Trusted.InvitePubkey)
		assert.Equal(t, chain.Entries[i].Trusted.SignedByID, parsed.Entries[i].Trusted.SignedByID)
	}

	reencoded, err := json.Marshal(&parsed)
	require.NoError(t, err)
	assert.Equal(t, string(encoded), string(reencoded))

	malformed := []string{
		`{"x":["recoveryKey",{"keys":{"signingKey":"s","encryptionKey":"e"}}]}`,
		`{"x":["root",{"keys":{"signingKey":"s","encryptionKey":"e"}},"extra"]}`,
		`{"x":["orgUserDevice",{"keys":{"signingKey":"s","encryptionKey":"e"}},{"keys":{"signingKey":"i","encryptionKey":"i"}}]}`,
		`[]`,
		`null`,
		`{"x":["root",{"keys":{"signingKey":"s","encryptionKey":"e"}}],"x":["root",{"keys":{"signingKey":"s","encryptionKey":"e"}}]}`,
	}
	for _, raw := range malformed {
		var parsed crypto.TrustChain
		assert.Error(t, json.Unmarshal([]byte(raw), &parsed), raw)
	}
}

// TestPubkeyHashWireShape covers TS getPubkeyHash: the signature field is part
// of the hash when present and absent (not empty) when unsigned.
func TestPubkeyHashWireShape(t *testing.T) {
	pubkey := &crypto.Pubkey{Keys: crypto.EncryptionAndSigningKeys{
		SigningKey: "s", EncryptionKey: "e",
	}}

	hash, err := crypto.PubkeyHash(pubkey)
	require.NoError(t, err)
	expected := sha256.Sum256([]byte(`{"keys":{"signingKey":"s","encryptionKey":"e"}}`))
	assert.Equal(t, hex.EncodeToString(expected[:]), hash)

	withSignature := *pubkey
	withSignature.Signature = "sig"
	signedHash, err := crypto.PubkeyHash(&withSignature)
	require.NoError(t, err)
	assert.NotEqual(t, hash, signedHash)

	_, err = crypto.PubkeyHash(nil)
	assert.Error(t, err)
}
