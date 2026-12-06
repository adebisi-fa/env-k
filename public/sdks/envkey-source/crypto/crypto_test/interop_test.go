package crypto_test

// Interop gate for the config-envelope write path.
//
// Direction 1 (TS -> Go): TestTSInteropFixtures reads
// testdata/ts_to_go.json, produced by the real TS crypto implementation via
// scripts/parity/gen_crypto_fixtures.sh, and decrypts every ciphertext.
//
// Direction 2 (Go -> TS): TestWriteGoInteropFixture writes
// testdata/go_to_ts.json from the Go implementation (skipped unless
// ENVK_WRITE_GO_CRYPTO_FIXTURE is set); scripts/parity/verify_go_crypto.ts
// decrypts it with @core/lib/crypto/inline. Both fixture files are synthetic
// and committed.

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/curve25519"
	"golang.org/x/crypto/ed25519"
)

type fixtureKeypair struct {
	Pubkey  crypto.Pubkey  `json:"pubkey"`
	Privkey crypto.Privkey `json:"privkey"`
}

type fixtureBox struct {
	Name      string               `json:"name"`
	Sender    string               `json:"sender"`
	Recipient string               `json:"recipient"`
	Plaintext string               `json:"plaintext"`
	Encrypted crypto.EncryptedData `json:"encrypted"`
}

type fixtureSymmetric struct {
	Name      string               `json:"name"`
	Key       string               `json:"key"`
	Plaintext string               `json:"plaintext"`
	Encrypted crypto.EncryptedData `json:"encrypted"`
}

type fixtureKDF struct {
	Name       string `json:"name"`
	Passphrase string `json:"passphrase"`
	Salt       string `json:"salt"`
	Iterations int    `json:"iterations"`
	DerivedKey string `json:"derivedKey"`
}

type fixturePassphrase struct {
	Name       string                         `json:"name"`
	Passphrase string                         `json:"passphrase"`
	Plaintext  string                         `json:"plaintext"`
	Encrypted  crypto.PassphraseEncryptedData `json:"encrypted"`
}

type fixtureSigned struct {
	Name     string          `json:"name"`
	Signer   string          `json:"signer"`
	Data     json.RawMessage `json:"data"`
	DataJSON string          `json:"dataJson"`
	Signed   string          `json:"signed"`
}

type fixtureEnvelopeEntry struct {
	Name       string                `json:"name"`
	Sender     string                `json:"sender"`
	Keyables   map[string][]string   `json:"keyables"`
	Plaintexts map[string]string     `json:"plaintexts"`
	Initial    crypto.ConfigEnvelope `json:"initial"`
	Rotated    struct {
		Parts    []string              `json:"parts"`
		Envelope crypto.ConfigEnvelope `json:"envelope"`
	} `json:"rotated"`
}

type fixtureFile struct {
	Description   string                    `json:"description"`
	Generator     string                    `json:"generator"`
	Deterministic []string                  `json:"deterministic"`
	NonceRandom   []string                  `json:"nonceRandom"`
	Keypairs      map[string]fixtureKeypair `json:"keypairs"`
	Box           []fixtureBox              `json:"box"`
	Symmetric     []fixtureSymmetric        `json:"symmetric"`
	KDF           []fixtureKDF              `json:"kdf"`
	Passphrase    []fixturePassphrase       `json:"passphrase"`
	Signed        []fixtureSigned           `json:"signed"`
	Envelopes     []fixtureEnvelopeEntry    `json:"envelopes"`
}

func loadFixture(t *testing.T, path string) *fixtureFile {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err, "read fixture %s", path)
	var fixture fixtureFile
	require.NoError(t, json.Unmarshal(data, &fixture), "parse fixture %s", path)
	require.NotEmpty(t, fixture.Keypairs)
	require.NotEmpty(t, fixture.Envelopes)
	return &fixture
}

func b64(bytes []byte) string { return base64.StdEncoding.EncodeToString(bytes) }

func mustB64(t *testing.T, s string) []byte {
	t.Helper()
	decoded, err := base64.StdEncoding.DecodeString(s)
	require.NoError(t, err)
	return decoded
}

// TestTSInteropFixtures is the TS -> Go direction.
func TestTSInteropFixtures(t *testing.T) {
	fixture := loadFixture(t, "../testdata/ts_to_go.json")

	for _, f := range fixture.Box {
		sender := fixture.Keypairs[f.Sender]
		recipient := fixture.Keypairs[f.Recipient]
		decrypted, err := crypto.Decrypt(&f.Encrypted, &sender.Pubkey, &recipient.Privkey)
		require.NoError(t, err, "box %s: decrypt", f.Name)
		assert.Equal(t, f.Plaintext, string(decrypted), "box %s: plaintext", f.Name)

		if f.Sender != f.Recipient {
			wrong, err := crypto.Decrypt(&f.Encrypted, &recipient.Pubkey, &recipient.Privkey)
			assert.Error(t, err, "box %s: wrong sender key must fail", f.Name)
			assert.Nil(t, wrong)
		}
	}

	for _, f := range fixture.Symmetric {
		decrypted, err := crypto.DecryptSymmetric(&f.Encrypted, []byte(f.Key))
		require.NoError(t, err, "symmetric %s: decrypt", f.Name)
		assert.Equal(t, f.Plaintext, string(decrypted), "symmetric %s: plaintext", f.Name)

		_, err = crypto.DecryptSymmetric(&f.Encrypted, []byte("wrong-key"))
		assert.Error(t, err, "symmetric %s: wrong key must fail", f.Name)
	}

	for _, f := range fixture.KDF {
		assert.Equal(t, crypto.KDFIterations, f.Iterations, "kdf %s: iteration count must match TS", f.Name)
		derived, err := crypto.DeriveKey(f.Passphrase, f.Salt)
		require.NoError(t, err, "kdf %s: derive", f.Name)
		assert.Equal(t, f.DerivedKey, b64(derived), "kdf %s: derived key must be byte-equal to TS PBKDF2", f.Name)
	}

	for _, f := range fixture.Passphrase {
		decrypted, err := crypto.DecryptSymmetricWithPassphrase(&f.Encrypted, f.Passphrase)
		require.NoError(t, err, "passphrase %s: decrypt", f.Name)
		assert.Equal(t, f.Plaintext, string(decrypted), "passphrase %s: plaintext", f.Name)

		_, err = crypto.DecryptSymmetricWithPassphrase(&f.Encrypted, f.Passphrase+"-wrong")
		assert.Error(t, err, "passphrase %s: wrong passphrase must fail", f.Name)
	}

	for _, f := range fixture.Signed {
		pubkey := fixture.Keypairs[f.Signer].Pubkey
		message, err := crypto.VerifySignedCleartext(mustB64(t, f.Signed), &pubkey)
		require.NoError(t, err, "signed %s: verify", f.Name)
		assert.Equal(t, f.DataJSON, string(message), "signed %s: signed JSON bytes", f.Name)
	}

	for _, entry := range fixture.Envelopes {
		entry := entry
		assertEnvelopeDecrypts(t, "initial", &entry.Initial, &fixture.Keypairs, entry.Sender, entry.Keyables, entry.Plaintexts)
		assertEnvelopeDecrypts(t, "rotated", &entry.Rotated.Envelope, &fixture.Keypairs, entry.Sender, entry.Keyables, entry.Plaintexts)
		// Rotation proof on TS output: old wrapper opens the old key only, and
		// that key no longer opens the new ciphertext. Plaintext is unchanged.
		for _, composite := range entry.Rotated.Parts {
			oldKey, newKey := entry.Initial.Keys[composite], entry.Rotated.Envelope.Keys[composite]
			assert.NotEqual(t, oldKey, newKey, "rotation %s: key must change", composite)

			keyable := keyableForPart(entry.Keyables, composite)
			require.NotEmpty(t, keyable, "rotation %s: keyable for part", composite)
			sender := fixture.Keypairs[entry.Sender]
			recipient := fixture.Keypairs[keyable]
			unwrappedOld, err := entry.Initial.UnwrapKey(keyable, composite, &recipient.Privkey, &sender.Pubkey)
			require.NoError(t, err, "rotation %s: unwrap old", composite)
			assert.Equal(t, oldKey, unwrappedOld, "rotation %s: old wrapper carries old key", composite)

			rotatedBlob := entry.Rotated.Envelope.Blobs[composite]
			_, err = crypto.DecryptSymmetric(&rotatedBlob, []byte(unwrappedOld))
			assert.Error(t, err, "rotation %s: old key must not open rotated blob", composite)

			unwrappedNew, err := entry.Rotated.Envelope.UnwrapKey(keyable, composite, &recipient.Privkey, &sender.Pubkey)
			require.NoError(t, err, "rotation %s: unwrap new", composite)
			assert.Equal(t, newKey, unwrappedNew, "rotation %s: new wrapper carries new key", composite)
			decrypted, err := crypto.DecryptSymmetric(&rotatedBlob, []byte(unwrappedNew))
			require.NoError(t, err, "rotation %s: new key opens rotated blob", composite)
			assert.Equal(t, entry.Plaintexts[composite], string(decrypted), "rotation %s: plaintext unchanged", composite)
		}
		t.Logf("rotation proof %q: %d part(s) rotated; old wrapper->old key rejected, new wrapper->new key opens unchanged plaintext",
			entry.Name, len(entry.Rotated.Parts))
	}
	t.Logf("TS->Go interop: %d box, %d symmetric, %d KDF, %d passphrase, %d signed, %d envelope fixture(s) verified",
		len(fixture.Box), len(fixture.Symmetric), len(fixture.KDF), len(fixture.Passphrase), len(fixture.Signed), len(fixture.Envelopes))
}

func assertEnvelopeDecrypts(
	t *testing.T,
	label string,
	envelope *crypto.ConfigEnvelope,
	keypairs *map[string]fixtureKeypair,
	sender string,
	keyables map[string][]string,
	plaintexts map[string]string,
) {
	t.Helper()
	senderKeypair := (*keypairs)[sender]
	for composite := range envelope.Keys {
		plaintext, ok := plaintexts[composite]
		require.True(t, ok, "%s: plaintext for %s", label, composite)
		decrypted, err := envelope.DecryptBlob(composite)
		require.NoError(t, err, "%s: decrypt blob %s", label, composite)
		assert.Equal(t, plaintext, string(decrypted), "%s: blob %s plaintext", label, composite)
	}
	for keyable, parts := range keyables {
		recipient := (*keypairs)[keyable]
		for _, composite := range parts {
			unwrapped, err := envelope.UnwrapKey(keyable, composite, &recipient.Privkey, &senderKeypair.Pubkey)
			require.NoError(t, err, "%s: unwrap %s/%s", label, keyable, composite)
			assert.Equal(t, envelope.Keys[composite], unwrapped, "%s: wrapped key %s/%s", label, keyable, composite)
		}
	}
}

func keyableForPart(keyables map[string][]string, composite string) string {
	for keyable, parts := range keyables {
		for _, part := range parts {
			if part == composite {
				return keyable
			}
		}
	}
	return ""
}

// TestWriteGoInteropFixture is a generator, not an assertion. The committed
// testdata/go_to_ts.json is verified by scripts/parity/verify_go_crypto.ts.
func TestWriteGoInteropFixture(t *testing.T) {
	outPath := os.Getenv("ENVK_WRITE_GO_CRYPTO_FIXTURE")
	if outPath == "" {
		t.Skip("set ENVK_WRITE_GO_CRYPTO_FIXTURE=<path> to regenerate go_to_ts.json")
	}

	keypairs := map[string]fixtureKeypair{
		"deviceA":           boxKeypairFromSeed(t, "0IA27I3QC/7NL/Gp+uI9mmf7BLUwao0TP+46hw6stKI="),
		"deviceB":           boxKeypairFromSeed(t, "3o8DLWp4/wn0lwjIPJHHI1F9AZMJPGWZC6sihRoJEqk="),
		"generatedEnvkey1":  boxKeypairFromSeed(t, "OF6M1/hKi8ET/iLDId+KAY1oWCynNhinN1vie7Xzdcc="),
		"senderDevice":      boxKeypairFromSeed(t, "5P1qi+JpxXAO6Cv2hRxAmNMr8mVs35h3cyrMHC/lM9U="),
		"trustedRootSigner": signKeypairFromSeed(t, "OcjCTlVfnetHQ5ciFCfyrJhsd7NLKE8/Bs53erPMz8Q="),
	}
	sender := keypairs["senderDevice"]

	boxFixtures := make([]fixtureBox, 0, 3)
	addBox := func(name, from, to, plaintext string) {
		fromKeypair, toKeypair := keypairs[from], keypairs[to]
		encrypted, err := crypto.Encrypt([]byte(plaintext), &toKeypair.Pubkey, &fromKeypair.Privkey)
		require.NoError(t, err)
		boxFixtures = append(boxFixtures, fixtureBox{Name: name, Sender: from, Recipient: to, Plaintext: plaintext, Encrypted: *encrypted})
	}
	addBox("box-ascii", "senderDevice", "deviceA", "go -> TS box payload")
	addBox("box-unicode", "deviceA", "deviceB", "héllo → 世界 ✓ from Go\nsecond line")
	addBox("box-json", "generatedEnvkey1", "senderDevice", `{"API_HOST":"https://synthetic.example","COUNT":"3"}`)

	symmetricFixtures := make([]fixtureSymmetric, 0, 2)
	addSymmetric := func(name, key, plaintext string) {
		symmetricFixtures = append(symmetricFixtures, fixtureSymmetric{
			Name: name, Key: key, Plaintext: plaintext,
			Encrypted: *crypto.EncryptSymmetric([]byte(plaintext), []byte(key)),
		})
	}
	addSymmetric("symmetric-env-json", "Go5Kp2Wq8RtVxYbNc3LmTz", `{"API_HOST":"https://synthetic.example","DEBUG":"false"}`)
	addSymmetric("symmetric-unicode", "X1nQxW8vT4yZcE6hK2pRfD", "go unicode secret: 日本語 — ünïcödé\nwith newline")

	kdfFixtures := make([]fixtureKDF, 0, 2)
	addKDF := func(name, passphrase, salt string) {
		derived, err := crypto.DeriveKey(passphrase, salt)
		require.NoError(t, err)
		kdfFixtures = append(kdfFixtures, fixtureKDF{
			Name: name, Passphrase: passphrase, Salt: salt,
			Iterations: crypto.KDFIterations, DerivedKey: b64(derived),
		})
	}
	addKDF("kdf-ascii", "synthetic correct horse battery staple", b64(sha256Bytes("envk-kdf-salt-ascii")[:24]))
	addKDF("kdf-unicode", "pässphrase-日本語-✓", b64(sha256Bytes("envk-kdf-salt-unicode")[:24]))

	passphraseFixtures := make([]fixturePassphrase, 0, 2)
	addPassphrase := func(name, passphrase, plaintext string) {
		encrypted, err := crypto.EncryptSymmetricWithPassphrase([]byte(plaintext), passphrase)
		require.NoError(t, err)
		passphraseFixtures = append(passphraseFixtures, fixturePassphrase{
			Name: name, Passphrase: passphrase, Plaintext: plaintext, Encrypted: *encrypted,
		})
	}
	addPassphrase("passphrase-ascii", "synthetic passphrase 12345", `{"keys":{"signingKey":"synthetic","encryptionKey":"synthetic"}}`)
	addPassphrase("passphrase-unicode", "pässphrase-日本語-✓", "go unicode passphrase payload ✓")

	trustChainData := map[string]interface{}{
		"trustedRoot": map[string]interface{}{keypairs["trustedRootSigner"].Pubkey.Keys.SigningKey: "root"},
		"trustChain":  map[string]interface{}{"deviceA": "signed-by-root"},
	}
	dataJSON, err := json.Marshal(trustChainData)
	require.NoError(t, err)
	trustedRootSigner := keypairs["trustedRootSigner"]
	signed, err := crypto.SignJson(trustChainData, &trustedRootSigner.Privkey)
	require.NoError(t, err)
	signedFixtures := []fixtureSigned{{
		Name: "signed-trust-chain", Signer: "trustedRootSigner",
		Data: dataJSON, DataJSON: string(dataJSON), Signed: signed.Data,
	}}

	const (
		envA           = "synthetic-env-a"
		envB           = "synthetic-env-b"
		envPart        = envA + "||env"
		metaPart       = envA + "||meta"
		inheritsPart   = envA + "||inherits"
		changesetsPart = envA + "||changesets"
		overridePart   = envB + "||inheritanceOverrides||" + envA
	)
	plaintexts := map[string][]byte{
		envPart:        []byte(`{"API_HOST":"https://synthetic.example","PORT":"8080"}`),
		metaPart:       []byte(`{"name":"Synthetic Development","isSub":false}`),
		inheritsPart:   []byte(`{}`),
		changesetsPart: []byte(`[{"actions":[{"type":"IMPORT_ENVIRONMENT"}],"message":"synthetic commit"}]`),
		overridePart:   []byte(`{"API_HOST":"https://override.example"}`),
	}
	deviceA, deviceB, generatedEnvkey1 := keypairs["deviceA"], keypairs["deviceB"], keypairs["generatedEnvkey1"]
	keyables := []crypto.KeyableKeyTarget{
		{Id: "deviceA", Pubkey: &deviceA.Pubkey, Parts: []string{envPart, metaPart, changesetsPart}},
		{Id: "deviceB", Pubkey: &deviceB.Pubkey, Parts: []string{envPart, inheritsPart}},
		{Id: "generatedEnvkey1", Pubkey: &generatedEnvkey1.Pubkey, Parts: []string{envPart, overridePart}},
	}
	initial, err := crypto.NewConfigEnvelope(plaintexts, keyables, &sender.Privkey)
	require.NoError(t, err)
	rotated := cloneEnvelope(t, initial)
	require.NoError(t, rotated.RotateKeys([]string{envPart, changesetsPart}, plaintexts, keyables, &sender.Privkey))

	fixture := fixtureFile{
		Description:   "Go -> TS crypto interop fixtures generated from the Go config-envelope write path. Synthetic data only.",
		Generator:     "scripts/parity/gen_crypto_fixtures.sh",
		Deterministic: []string{"keypairs", "kdf[].derivedKey", "plaintexts"},
		NonceRandom: []string{
			"box[].encrypted", "symmetric[].encrypted", "passphrase[].encrypted",
			"envelopes[].initial/rotated",
		},
		Keypairs:   keypairs,
		Box:        boxFixtures,
		Symmetric:  symmetricFixtures,
		KDF:        kdfFixtures,
		Passphrase: passphraseFixtures,
		Signed:     signedFixtures,
	}
	entry := fixtureEnvelopeEntry{
		Name:       "config-envelope-rotate-env-and-changesets",
		Sender:     "senderDevice",
		Keyables:   map[string][]string{},
		Plaintexts: map[string]string{},
		Initial:    *initial,
	}
	for _, keyable := range keyables {
		entry.Keyables[keyable.Id] = keyable.Parts
	}
	for composite, plaintext := range plaintexts {
		entry.Plaintexts[composite] = string(plaintext)
	}
	entry.Rotated.Parts = []string{envPart, changesetsPart}
	entry.Rotated.Envelope = *rotated
	fixture.Envelopes = []fixtureEnvelopeEntry{entry}

	encoded, err := json.MarshalIndent(fixture, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(outPath, append(encoded, '\n'), 0o644))
	t.Logf("wrote %s", outPath)
}

func cloneEnvelope(t *testing.T, envelope *crypto.ConfigEnvelope) *crypto.ConfigEnvelope {
	t.Helper()
	encoded, err := json.Marshal(envelope)
	require.NoError(t, err)
	var clone crypto.ConfigEnvelope
	require.NoError(t, json.Unmarshal(encoded, &clone))
	return &clone
}

func boxKeypairFromSeed(t *testing.T, seedB64 string) fixtureKeypair {
	t.Helper()
	seed := mustB64(t, seedB64)
	require.Len(t, seed, 32)
	var priv, pub [32]byte
	copy(priv[:], seed)
	curve25519.ScalarBaseMult(&pub, &priv)
	return fixtureKeypair{
		Pubkey:  crypto.Pubkey{Keys: crypto.EncryptionAndSigningKeys{EncryptionKey: b64(pub[:])}},
		Privkey: crypto.Privkey{Keys: crypto.EncryptionAndSigningKeys{EncryptionKey: b64(priv[:])}},
	}
}

func signKeypairFromSeed(t *testing.T, seedB64 string) fixtureKeypair {
	t.Helper()
	seed := mustB64(t, seedB64)
	require.Len(t, seed, 32)
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	return fixtureKeypair{
		Pubkey:  crypto.Pubkey{Keys: crypto.EncryptionAndSigningKeys{SigningKey: b64(pub)}},
		Privkey: crypto.Privkey{Keys: crypto.EncryptionAndSigningKeys{SigningKey: b64(priv)}},
	}
}

func sha256Bytes(s string) []byte {
	digest := sha256.Sum256([]byte(s))
	return digest[:]
}

// TestConfigEnvelopeRules covers the Go-only semantics: generated key shape,
// per-part keys, explicit keyable part sets, rotation, and tamper rejection.
func TestConfigEnvelopeRules(t *testing.T) {
	keyA := boxKeypairFromSeed(t, "0IA27I3QC/7NL/Gp+uI9mmf7BLUwao0TP+46hw6stKI=")
	keyB := boxKeypairFromSeed(t, "3o8DLWp4/wn0lwjIPJHHI1F9AZMJPGWZC6sihRoJEqk=")
	sender := boxKeypairFromSeed(t, "5P1qi+JpxXAO6Cv2hRxAmNMr8mVs35h3cyrMHC/lM9U=")

	key, err := crypto.GenerateSymmetricKey()
	require.NoError(t, err)
	assert.Len(t, key, 22)
	for _, c := range key {
		assert.True(t, strings.ContainsRune("123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz", c), "base58 character %q", c)
	}
	other, err := crypto.GenerateSymmetricKey()
	require.NoError(t, err)
	assert.NotEqual(t, key, other)

	plaintexts := map[string][]byte{
		"envA||env":        []byte(`{"A":"1"}`),
		"envA||meta":       []byte(`{"name":"dev"}`),
		"envA||changesets": []byte(`[{"message":"go"}]`),
	}
	keyables := []crypto.KeyableKeyTarget{
		{Id: "deviceA", Pubkey: &keyA.Pubkey, Parts: []string{"envA||env", "envA||meta", "envA||changesets"}},
		{Id: "deviceB", Pubkey: &keyB.Pubkey, Parts: []string{"envA||env"}},
	}
	envelope, err := crypto.NewConfigEnvelope(plaintexts, keyables, &sender.Privkey)
	require.NoError(t, err)
	assert.Len(t, envelope.Keys, 3)
	assert.NotEqual(t, envelope.Keys["envA||env"], envelope.Keys["envA||meta"], "per-part keys must differ")
	assert.Len(t, envelope.WrappedKeys["deviceA"], 3)
	assert.Len(t, envelope.WrappedKeys["deviceB"], 1)

	for composite, plaintext := range plaintexts {
		decrypted, err := envelope.DecryptBlob(composite)
		require.NoError(t, err)
		assert.Equal(t, string(plaintext), string(decrypted))
	}
	unwrapped, err := envelope.UnwrapKey("deviceB", "envA||env", &keyB.Privkey, &sender.Pubkey)
	require.NoError(t, err)
	assert.Equal(t, envelope.Keys["envA||env"], unwrapped)

	_, err = envelope.UnwrapKey("deviceB", "envA||env", &keyA.Privkey, &sender.Pubkey)
	assert.Error(t, err, "wrong recipient must not unwrap")
	_, err = envelope.UnwrapKey("deviceB", "envA||meta", &keyB.Privkey, &sender.Pubkey)
	assert.Error(t, err, "unwrapped part selection")

	tampered := envelope.Blobs["envA||env"]
	tampered.Data = tampered.Data[:len(tampered.Data)-4] + "AAAA"
	_, err = crypto.DecryptSymmetric(&tampered, []byte(envelope.Keys["envA||env"]))
	assert.Error(t, err, "tampered ciphertext must not open")

	// Pending-update path: reuse keys, no new wrappers.
	pending, err := crypto.SealConfigEnvelope(
		map[string][]byte{"envA||env": []byte(`{"A":"2"}`)},
		map[string]string{"envA||env": envelope.Keys["envA||env"]},
		nil, nil,
	)
	require.NoError(t, err)
	assert.Empty(t, pending.WrappedKeys)
	decrypted, err := pending.DecryptBlob("envA||env")
	require.NoError(t, err)
	assert.Equal(t, `{"A":"2"}`, string(decrypted))

	_, err = crypto.SealConfigEnvelope(plaintexts, map[string]string{}, keyables, &sender.Privkey)
	assert.Error(t, err, "missing keys must be rejected")

	// Rotation: old wrapper -> old key -> cannot open new blob.
	oldKey := envelope.Keys["envA||env"]
	rotated := cloneEnvelope(t, envelope)
	require.NoError(t, rotated.RotateKeys([]string{"envA||env"}, plaintexts, keyables, &sender.Privkey))
	assert.NotEqual(t, oldKey, rotated.Keys["envA||env"])
	assert.Equal(t, envelope.Keys["envA||meta"], rotated.Keys["envA||meta"], "unlisted part keeps its key")

	oldWrapped, ok := envelope.WrappedKeys["deviceA"]["envA||env"]
	require.True(t, ok)
	unwrappedOld, err := crypto.Decrypt(&oldWrapped, &sender.Pubkey, &keyA.Privkey)
	require.NoError(t, err)
	assert.Equal(t, oldKey, string(unwrappedOld))
	rotatedBlob := rotated.Blobs["envA||env"]
	_, err = crypto.DecryptSymmetric(&rotatedBlob, unwrappedOld)
	assert.Error(t, err, "rotated blob must not open with the old key")

	unwrappedNew, err := rotated.UnwrapKey("deviceA", "envA||env", &keyA.Privkey, &sender.Pubkey)
	require.NoError(t, err)
	decrypted, err = crypto.DecryptSymmetric(&rotatedBlob, []byte(unwrappedNew))
	require.NoError(t, err)
	assert.Equal(t, string(plaintexts["envA||env"]), string(decrypted), "rotated plaintext unchanged")
	t.Logf("rotation proof: envA||env key rotated, old key rejected on new blob, new key opens unchanged plaintext")

	// Passphrase KDF round-trip and wrong-passphrase rejection.
	encrypted, err := crypto.EncryptSymmetricWithPassphrase([]byte("passphrase payload"), "synthetic passphrase")
	require.NoError(t, err)
	assert.Len(t, mustB64(t, encrypted.Salt), crypto.KDFSaltLength)
	decrypted, err = crypto.DecryptSymmetricWithPassphrase(encrypted, "synthetic passphrase")
	require.NoError(t, err)
	assert.Equal(t, "passphrase payload", string(decrypted))
	_, err = crypto.DecryptSymmetricWithPassphrase(encrypted, "wrong passphrase")
	assert.Error(t, err)
}

// TestRotateKeysRequiresKeyablesAndKeepsWrappers is the regression test for
// the nil-keyable rotation bug: rotating without recipients must fail before
// stripping the old wrappers, leaving the envelope usable.
func TestRotateKeysRequiresKeyablesAndKeepsWrappers(t *testing.T) {
	keyA := boxKeypairFromSeed(t, "0IA27I3QC/7NL/Gp+uI9mmf7BLUwao0TP+46hw6stKI=")
	sender := boxKeypairFromSeed(t, "5P1qi+JpxXAO6Cv2hRxAmNMr8mVs35h3cyrMHC/lM9U=")
	plaintexts := map[string][]byte{
		"envA||env":        []byte(`{"A":"1"}`),
		"envA||meta":       []byte(`{"name":"dev"}`),
		"envA||changesets": []byte(`[{"message":"go"}]`),
	}
	keyables := []crypto.KeyableKeyTarget{
		{Id: "deviceA", Pubkey: &keyA.Pubkey, Parts: []string{"envA||env", "envA||meta", "envA||changesets"}},
	}
	envelope, err := crypto.NewConfigEnvelope(plaintexts, keyables, &sender.Privkey)
	require.NoError(t, err)

	before, err := json.Marshal(envelope)
	require.NoError(t, err)

	for name, targets := range map[string][]crypto.KeyableKeyTarget{
		"nil keyables":       nil,
		"empty keyable list": {},
	} {
		err := envelope.RotateKeys([]string{"envA||env"}, plaintexts, targets, &sender.Privkey)
		assert.Error(t, err, "%s must be rejected", name)

		after, err := json.Marshal(envelope)
		require.NoError(t, err)
		assert.JSONEq(t, string(before), string(after), "%s must not mutate the envelope", name)
	}

	// The old wrapper must still open the part after the failed rotations.
	wrapped, ok := envelope.WrappedKeys["deviceA"]["envA||env"]
	require.True(t, ok, "old wrapper must not be stripped")
	key, err := crypto.Decrypt(&wrapped, &sender.Pubkey, &keyA.Privkey)
	require.NoError(t, err)
	blob := envelope.Blobs["envA||env"]
	decrypted, err := crypto.DecryptSymmetric(&blob, key)
	require.NoError(t, err)
	assert.Equal(t, string(plaintexts["envA||env"]), string(decrypted))
	t.Logf("rotation guard: nil/empty keyables rejected before mutation; old wrapper still opens the part")
}

// TestKeyablePartsMustBeExplicit is the regression test for nil Parts
// silently meaning "all parts" (which would hand out inherits/changeset keys).
func TestKeyablePartsMustBeExplicit(t *testing.T) {
	keyA := boxKeypairFromSeed(t, "0IA27I3QC/7NL/Gp+uI9mmf7BLUwao0TP+46hw6stKI=")
	sender := boxKeypairFromSeed(t, "5P1qi+JpxXAO6Cv2hRxAmNMr8mVs35h3cyrMHC/lM9U=")
	plaintexts := map[string][]byte{
		"envA||env":      []byte(`{"A":"1"}`),
		"envA||inherits": []byte(`{}`),
	}
	nilParts := []crypto.KeyableKeyTarget{{Id: "deviceA", Pubkey: &keyA.Pubkey}}

	_, err := crypto.NewConfigEnvelope(plaintexts, nilParts, &sender.Privkey)
	require.Error(t, err, "nil Parts must be rejected")
	assert.Contains(t, err.Error(), "nil is not \"all parts\"")

	keys := map[string]string{"envA||env": "7fHk2QpR9sVxYbNc3LmTzA", "envA||inherits": "B1nQxW8vT4yZcE6hK2pRfD"}
	_, err = crypto.SealConfigEnvelope(plaintexts, keys, nilParts, &sender.Privkey)
	assert.Error(t, err, "SealConfigEnvelope must reject nil Parts")

	envelope, err := crypto.SealConfigEnvelope(plaintexts, keys, nil, nil)
	require.NoError(t, err)
	assert.Empty(t, envelope.WrappedKeys, "nil keyables means no wrappers, not all-parts wrappers")
	err = envelope.WrapKeys(nilParts, &sender.Privkey)
	assert.Error(t, err, "WrapKeys must reject nil Parts")
	assert.Empty(t, envelope.WrappedKeys, "failed wrapping must not add wrappers")
	t.Logf("keyable guard: nil Parts rejected by NewConfigEnvelope/SealConfigEnvelope/WrapKeys; no implicit all-parts")
}
