package crypto_test

// Gate for the TS wire-format signed payloads.
//
// Byte equality is possible because NaCl ed25519 sign is deterministic: the
// same key and the same pre-signing bytes produce the same signature. The
// fixture stores the exact JSON bytes the TS signature covers, so these tests
// prove both the serializer (order, optional fields, HTML escaping) and the
// signer match the frozen TS CLI capture.

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type signedFixtureEntry struct {
	PubkeyID string          `json:"pubkeyId"`
	Trusted  json.RawMessage `json:"trusted"`
}

type signedFixtureInputs struct {
	ChainKind     string               `json:"chainKind"`
	Entries       []signedFixtureEntry `json:"entries"`
	SignerPubkey  crypto.Pubkey        `json:"signerPubkey"`
	SignerPrivkey crypto.Privkey       `json:"signerPrivkey"`
}

type signedFixtureCapture struct {
	Name            string              `json:"name"`
	SignedClass     string              `json:"signedClass"`
	ActionType      string              `json:"actionType"`
	SignedField     string              `json:"signedField"`
	RequestBody     json.RawMessage     `json:"requestBody"`
	Inputs          signedFixtureInputs `json:"inputs"`
	ExpectedMessage string              `json:"expectedMessage"`
	ExpectedData    string              `json:"expectedData"`
}

type signedFixtureVector struct {
	Name            string               `json:"name"`
	Entries         []signedFixtureEntry `json:"entries"`
	SignerPubkey    crypto.Pubkey        `json:"signerPubkey"`
	SignerPrivkey   crypto.Privkey       `json:"signerPrivkey"`
	ExpectedMessage string               `json:"expectedMessage"`
	ExpectedData    string               `json:"expectedData"`
}

type signedFixture struct {
	Description string                 `json:"description"`
	Captures    []signedFixtureCapture `json:"captures"`
	Vectors     []signedFixtureVector  `json:"vectors"`
}

func loadSignedPayloadFixture(t *testing.T) signedFixture {
	t.Helper()
	raw, err := os.ReadFile("../testdata/signed_payloads.json")
	require.NoError(t, err)
	var fixture signedFixture
	require.NoError(t, json.Unmarshal(raw, &fixture))
	return fixture
}

func signedMessage(t *testing.T, data string) string {
	t.Helper()
	signed, err := base64.StdEncoding.DecodeString(data)
	require.NoError(t, err)
	require.Greater(t, len(signed), 64)
	return string(signed[64:])
}

// chainFromFixture rebuilds the ordered TrustChain exactly as the fixture
// serializes it (JSON array element order is the TS wire order).
func chainFromFixture(t *testing.T, entries []signedFixtureEntry) *crypto.TrustChain {
	t.Helper()
	chain := &crypto.TrustChain{}
	for _, entry := range entries {
		var parts []json.RawMessage
		require.NoError(t, json.Unmarshal(entry.Trusted, &parts))
		require.GreaterOrEqual(t, len(parts), 2, "trusted entry needs type + pubkey")

		var trusted crypto.TrustedPubkey
		require.NoError(t, json.Unmarshal(parts[0], &trusted.Type))
		var pubkey crypto.Pubkey
		require.NoError(t, json.Unmarshal(parts[1], &pubkey))
		trusted.Pubkey = &pubkey

		switch len(parts) {
		case 2:
			// ["root", pubkey]
		case 3:
			// ["cliUser"|"recoveryKey"|"invite"|"deviceGrant", pubkey, id]
			require.NoError(t, json.Unmarshal(parts[2], &trusted.SignedByID))
		case 4:
			// ["orgUserDevice", pubkey, invitePubkey, id]
			var invite crypto.Pubkey
			require.NoError(t, json.Unmarshal(parts[2], &invite))
			trusted.InvitePubkey = &invite
			require.NoError(t, json.Unmarshal(parts[3], &trusted.SignedByID))
		default:
			t.Fatalf("unexpected trust entry arity %d", len(parts))
		}

		chain.Entries = append(chain.Entries, crypto.TrustEntry{
			PubkeyID: entry.PubkeyID,
			Trusted:  trusted,
		})
	}
	return chain
}

func signForClass(t *testing.T, class string, chain *crypto.TrustChain, privkey *crypto.Privkey) *crypto.SignedData {
	t.Helper()
	var signed *crypto.SignedData
	var err error
	switch class {
	case "config-update":
		signed, err = crypto.SignUpdateEnvsTrustChain(chain, privkey)
	case "access-grant":
		signed, err = crypto.SignGenerateKeyTrustedRoot(chain, privkey)
	default:
		t.Fatalf("unknown signed class %q", class)
	}
	require.NoError(t, err)
	return signed
}

func TestSignedPayloadCapturesByteMatchTS(t *testing.T) {
	fixture := loadSignedPayloadFixture(t)
	require.Len(t, fixture.Captures, 2, "expected access-grant and config-update captures")
	require.Len(t, fixture.Vectors, 2)

	classes := map[string]bool{}
	for _, capture := range fixture.Captures {
		capture := capture
		t.Run(capture.Name, func(t *testing.T) {
			classes[capture.SignedClass] = true
			chain := chainFromFixture(t, capture.Inputs.Entries)
			inputs := capture.Inputs

			signed := signForClass(t, capture.SignedClass, chain, &inputs.SignerPrivkey)

			// Byte-identical signed data to the TS capture.
			assert.Equal(t, capture.ExpectedData, signed.Data)

			// The signed data is the TS message bytes, no re-serialization drift.
			assert.Equal(t, capture.ExpectedMessage, signedMessage(t, signed.Data))

			// And it verifies to exactly the captured message with the captured key.
			verified, err := crypto.VerifySignedCleartext(mustB64(t, signed.Data), &inputs.SignerPubkey)
			require.NoError(t, err)
			assert.Equal(t, []byte(capture.ExpectedMessage), verified)

			// Deterministic source -> same bytes on a second run.
			again := signForClass(t, capture.SignedClass, chain, &inputs.SignerPrivkey)
			assert.Equal(t, signed.Data, again.Data)

			// The captured request body carries that exact signed value.
			var body map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(capture.RequestBody, &body))
			var payload map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(body["payload"], &payload))
			field := strings.TrimPrefix(capture.SignedField, "payload.")
			field = strings.TrimSuffix(field, ".data")
			var signedPayload crypto.SignedData
			require.NoError(t, json.Unmarshal(payload[field], &signedPayload))
			assert.Equal(t, capture.ExpectedData, signedPayload.Data)
		})
	}

	assert.True(t, classes["access-grant"], "access-grant signed class covered")
	assert.True(t, classes["config-update"], "config-update signed class covered")
}

func TestSignedPayloadTSVectors(t *testing.T) {
	fixture := loadSignedPayloadFixture(t)
	for _, vector := range fixture.Vectors {
		vector := vector
		t.Run(vector.Name, func(t *testing.T) {
			chain := chainFromFixture(t, vector.Entries)
			signed, err := crypto.SignJsonTS(chain, &vector.SignerPrivkey)
			require.NoError(t, err)

			assert.Equal(t, vector.ExpectedData, signed.Data)
			assert.Equal(t, vector.ExpectedMessage, signedMessage(t, signed.Data))
		})
	}
}

func TestSignedPayloadWrongKeyFails(t *testing.T) {
	fixture := loadSignedPayloadFixture(t)
	capture := fixture.Captures[0]
	chain := chainFromFixture(t, capture.Inputs.Entries)

	wrong := fixture.Vectors[0].SignerPrivkey
	signed, err := crypto.SignUpdateEnvsTrustChain(chain, &wrong)
	require.NoError(t, err)

	_, err = crypto.VerifySignedCleartext(mustB64(t, signed.Data), &capture.Inputs.SignerPubkey)
	assert.Error(t, err, "signature made with a different key must not verify")
	assert.NotEqual(t, capture.ExpectedData, signed.Data)
}

func TestSignedPayloadTamperedMessageFails(t *testing.T) {
	fixture := loadSignedPayloadFixture(t)
	signed := mustB64(t, fixture.Captures[0].ExpectedData)

	t.Run("message byte", func(t *testing.T) {
		tampered := append([]byte{}, signed...)
		tampered[len(tampered)-1] ^= 0xff
		_, err := crypto.VerifySignedCleartext(tampered, &fixture.Captures[0].Inputs.SignerPubkey)
		assert.Error(t, err)
	})

	t.Run("signature byte", func(t *testing.T) {
		tampered := append([]byte{}, signed...)
		tampered[0] ^= 0xff
		_, err := crypto.VerifySignedCleartext(tampered, &fixture.Captures[0].Inputs.SignerPubkey)
		assert.Error(t, err)
	})
}

func TestTrustChainInsertionOrderMatters(t *testing.T) {
	fixture := loadSignedPayloadFixture(t)
	var ordered *signedFixtureVector
	for i := range fixture.Vectors {
		if fixture.Vectors[i].Name == "ts-signjson-ordered-chain" {
			ordered = &fixture.Vectors[i]
		}
	}
	require.NotNil(t, ordered)
	require.Len(t, ordered.Entries, 2)

	chain := chainFromFixture(t, ordered.Entries)
	signed, err := crypto.SignJsonTS(chain, &ordered.SignerPrivkey)
	require.NoError(t, err)
	assert.Equal(t, ordered.ExpectedData, signed.Data)

	forward := chain.Entries
	reversed := &crypto.TrustChain{
		Entries: []crypto.TrustEntry{forward[1], forward[0]},
	}
	reversedSigned, err := crypto.SignJsonTS(reversed, &ordered.SignerPrivkey)
	require.NoError(t, err)

	assert.NotEqual(t, signed.Data, reversedSigned.Data,
		"Go must preserve fixture entry order, not sort map keys")
	assert.NotEqual(t, signedMessage(t, signed.Data), signedMessage(t, reversedSigned.Data))
}

func TestSignJsonTSDoesNotHTMLEscape(t *testing.T) {
	fixture := loadSignedPayloadFixture(t)
	var html *signedFixtureVector
	for i := range fixture.Vectors {
		if fixture.Vectors[i].Name == "ts-signjson-html-chars" {
			html = &fixture.Vectors[i]
		}
	}
	require.NotNil(t, html)
	require.Contains(t, html.ExpectedMessage, "a&b<c>d")

	chain := chainFromFixture(t, html.Entries)
	signed, err := crypto.SignJsonTS(chain, &html.SignerPrivkey)
	require.NoError(t, err)
	assert.Equal(t, html.ExpectedData, signed.Data)

	message := signedMessage(t, signed.Data)
	assert.Contains(t, message, "a&b<c>d")
	assert.NotContains(t, message, `\u003c`)
	assert.NotContains(t, message, `\u003e`)
	assert.NotContains(t, message, `\u0026`)

	// The legacy SignJson path HTML-escapes; this is exactly why the new path
	// exists and proves the bytes differ (the hazard is covered by a test).
	legacy, err := crypto.SignJson(chain, &html.SignerPrivkey)
	require.NoError(t, err)
	assert.NotEqual(t, html.ExpectedData, legacy.Data)
	legacyMessage := signedMessage(t, legacy.Data)
	assert.NotEqual(t, html.ExpectedMessage, legacyMessage)
	assert.Contains(t, legacyMessage, `\u003c`)
	assert.Contains(t, legacyMessage, `\u003e`)
	assert.Contains(t, legacyMessage, `\u0026`)
}

func TestTrustedPubkeyOmitsEmptySignature(t *testing.T) {
	chain := crypto.TrustChain{Entries: []crypto.TrustEntry{{
		PubkeyID: "root-key-id",
		Trusted: crypto.TrustedPubkey{
			Type: "root",
			Pubkey: &crypto.Pubkey{Keys: crypto.EncryptionAndSigningKeys{
				SigningKey:    "synthetic-signing-key",
				EncryptionKey: "synthetic-encryption-key",
			}},
		},
	}}}
	encoded, err := json.Marshal(chain)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), `"signature"`)
	assert.Contains(t, string(encoded), `"signingKey"`)
	assert.Contains(t, string(encoded), `"encryptionKey"`)

	chain.Entries[0].Trusted.Pubkey.Signature = "signed"
	encoded, err = json.Marshal(chain)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"signature":"signed"`)
}

// TestSignJsonDetachedTS: the auth-signature variant signs the same bytes TS
// does (no HTML escaping) and verifies with the matching public key.
func TestSignJsonDetachedTS(t *testing.T) {
	pubkey, privkey, err := crypto.GenerateKeypair()
	require.NoError(t, err)

	payload := []string{"tok<&>en", "user-1", "org-1", "device-1"}
	sig, err := crypto.SignJsonDetachedTS(payload, privkey)
	require.NoError(t, err)

	// Exactly the TS bytes: JSON.stringify(payload) with no \u003c escapes.
	msg := []byte(`["tok<&>en","user-1","org-1","device-1"]`)
	pubBytes, err := base64.StdEncoding.DecodeString(pubkey.Keys.SigningKey)
	require.NoError(t, err)
	sigBytes, err := base64.StdEncoding.DecodeString(sig)
	require.NoError(t, err)
	assert.True(t, ed25519.Verify(pubBytes, msg, sigBytes))

	// The legacy variant HTML-escapes the same payload (different bytes).
	legacy, err := crypto.SignJsonDetached(payload, privkey)
	require.NoError(t, err)
	assert.NotEqual(t, sig, legacy)
}
