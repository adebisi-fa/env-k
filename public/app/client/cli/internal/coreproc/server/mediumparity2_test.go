package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// FETCH_ENVS {keysOnly} decrypts keys without requiring blobs.
func TestFetchEnvsKeysOnlySkipsBlobs(t *testing.T) {
	f := loadedEnvFixture(t)
	fetchCopy, err := deepCopyJSON(f.fetch)
	if err != nil {
		t.Fatal(err)
	}
	fetch := asMap(fetchCopy)
	delete(asMap(fetch["envs"]), "blobs")
	f.api.fetch = fetch

	res, err := f.store.fetchEnvs(testUserID, map[string]any{
		"byEnvParentId": map[string]any{testAppID: map[string]any{"envs": true}},
		"keysOnly":      true,
	}, nil, f.api)
	if err != nil {
		t.Fatal(err)
	}
	entry := asMap(asMap(res["envs"])[envComposite(testEnvID, "env")])
	if asString(entry["key"]) != f.envKey {
		t.Fatal("keysOnly must retain the decrypted key")
	}
	if len(asMap(entry["env"])) != 0 {
		t.Fatalf("keysOnly env = %v, want empty", entry["env"])
	}
}

// Unkeyed empty blobs must be one of the protocol's exact empty values.
func TestFetchEnvsRejectsInvalidEmptyBlob(t *testing.T) {
	f := loadedEnvFixture(t)
	fetchCopy, err := deepCopyJSON(f.fetch)
	if err != nil {
		t.Fatal(err)
	}
	fetch := asMap(fetchCopy)
	blobs := asMap(fetch["envs"])
	blob := map[string]any{
		"type": "encryptedBlob", "encryptedById": testDeviceID,
		"data": map[string]any{"data": `{"variables":{"X":{"val":"leak"}}}`, "nonce": ""},
	}
	asMap(blobs["blobs"])[envComposite("empty-1", "env")] = blob
	f.api.fetch = fetch

	_, err = f.store.fetchEnvs(testUserID, map[string]any{
		"byEnvParentId": map[string]any{testAppID: map[string]any{"envs": true}},
	}, nil, f.api)
	if err == nil || !strings.Contains(err.Error(), "invalid empty value") {
		t.Fatalf("err = %v, want invalid empty value", err)
	}
}

// A full changeset fetch stamps changesetsFetchedAt.
func TestFetchEnvsStampsChangesetsFetchedAt(t *testing.T) {
	f := loadedEnvFixture(t)
	changesetKey, err := crypto.GenerateSymmetricKey()
	if err != nil {
		t.Fatal(err)
	}
	wrapped, err := crypto.Encrypt([]byte(changesetKey), f.pubkey, f.privkey)
	if err != nil {
		t.Fatal(err)
	}
	plain := []byte(`[{"actions":[],"message":"m"}]`)
	sealed := crypto.EncryptSymmetric(plain, []byte(changesetKey))
	fetch := map[string]any{
		"type": "envsAndOrChangesets", "timestamp": 150,
		"envs": map[string]any{"keys": map[string]any{}, "blobs": map[string]any{}},
		"changesets": map[string]any{
			"keys": map[string]any{
				testEnvID: map[string]any{
					"type": "userEncryptedKey", "encryptedById": testDeviceID,
					"data": encryptedDataForTest(t, wrapped),
				},
			},
			"blobs": map[string]any{
				testEnvID: []any{map[string]any{
					"type": "encryptedBlob", "encryptedById": testDeviceID,
					"createdAt": json.Number("150"), "changesetId": "cs-1",
					"data": encryptedDataForTest(t, sealed),
				}},
			},
		},
	}
	f.api.fetch = fetch
	if _, err := f.store.fetchEnvs(testUserID, map[string]any{
		"byEnvParentId": map[string]any{testAppID: map[string]any{"envs": true, "changesets": true}},
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	got := numberString(asMap(f.store.accountState(testUserID)["changesetsFetchedAt"])[testAppID])
	if got != "150" {
		t.Fatalf("changesetsFetchedAt = %q, want 150", got)
	}
}

// envBase merges env + meta + inherits composites like getEnvWithMeta.
func TestEnvBaseMergesMetaAndInherits(t *testing.T) {
	f := loadedEnvFixture(t)
	acct := f.store.accountState(testUserID)
	acct["envs"].(map[string]any)[envComposite(testEnvID, "meta")] = map[string]any{
		"key": "meta-key",
		"env": map[string]any{
			"variables": map[string]any{"FOO": map[string]any{"isEmpty": true}},
			"inherits":  map[string]any{"env-2": []any{"BAR"}},
		},
	}
	acct["envs"].(map[string]any)[envComposite(testEnvID, "inherits")] = map[string]any{
		"key": "inherits-key",
		"env": map[string]any{"inherits": map[string]any{"env-3": []any{"BAZ"}}},
	}

	env, err := f.store.envBase(testUserID, testEnvID)
	if err != nil {
		t.Fatal(err)
	}
	cell := asMap(asMap(env["variables"])["FOO"])
	if asString(cell["val"]) != "one" || cell["isEmpty"] != true {
		t.Fatalf("merged cell = %v, want val+isEmpty", cell)
	}
	if asMap(env["inherits"])["env-3"] == nil {
		t.Fatalf("inherits = %v, want inherits composite", env["inherits"])
	}
}
