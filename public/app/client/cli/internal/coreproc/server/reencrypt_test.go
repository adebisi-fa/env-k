package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

func TestReencryptEnvsRotatesKeys(t *testing.T) {
	f := ownerFixture(t)
	// Give the account a changeset to re-encrypt.
	oldEnvKey := asString(f.store.envEntry(testUserID, envComposite(testEnvID, "env"))["key"])
	oldChangesetKey := asString(asMap(asMap(f.store.accountState(testUserID)["changesets"])[testEnvID])["key"])
	if oldChangesetKey == "" {
		t.Fatal("fixture must carry a changeset key")
	}
	asMap(asMap(f.store.accountState(testUserID)["changesets"])[testEnvID])["changesets"] = []any{
		map[string]any{
			"id": "cs-1", "createdAt": 5, "createdById": testUserID,
			"actions": []any{map[string]any{"type": "envkey/client/UPDATE_ENTRY_VAL"}},
			"message": "first",
		},
	}
	f.api.perAction = map[string]map[string]any{
		"envkey/api/REENCRYPT_ENVS": {"graphUpdatedAt": json.Number("190"), "diffs": []any{}},
	}

	if _, err := f.store.reencryptEnvs(testUserID, "c1", map[string]any{
		"environmentIds": []any{testEnvID},
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if got := f.api.calls[len(f.api.calls)-1]; got != "envkey/api/REENCRYPT_ENVS" {
		t.Fatalf("posted %q", got)
	}
	payload := f.api.lastPayload
	newEnvKey := asString(f.store.envEntry(testUserID, envComposite(testEnvID, "env"))["key"])
	if newEnvKey == "" || newEnvKey == oldEnvKey {
		t.Fatalf("env key was not rotated: %q -> %q", oldEnvKey, newEnvKey)
	}

	// The wrapped env key decrypts to the new key.
	parts := asMap(asMap(asMap(asMap(asMap(asMap(payload["keys"])["users"])[testUserID])["device-1"])[testAppID])["environments"])
	wrapped := asMap(asMap(parts[testEnvID])["env"])
	plainKey := decryptWith(t, wrapped, f.privkey, f.pubkey)
	if plainKey != newEnvKey {
		t.Fatalf("wrapped key = %q, want %q", plainKey, newEnvKey)
	}

	// The changeset blob is re-sealed under the new changeset key with the TS
	// payload shape.
	newChangesetKey := asString(asMap(asMap(f.store.accountState(testUserID)["changesets"])[testEnvID])["key"])
	if newChangesetKey == "" || newChangesetKey == oldChangesetKey {
		t.Fatalf("changeset key was not rotated")
	}
	blobs := asMap(asMap(asMap(payload["blobs"])[testAppID])["environments"])
	csBlob := asMap(asMap(asMap(blobs[testEnvID])["changesetsById"])["cs-1"])
	var sealed crypto.EncryptedData
	sealed.Data = asString(asMap(csBlob["data"])["data"])
	sealed.Nonce = asString(asMap(csBlob["data"])["nonce"])
	plain, err := crypto.DecryptSymmetric(&sealed, []byte(newChangesetKey))
	if err != nil {
		t.Fatal(err)
	}
	var payloads []map[string]any
	if err := json.Unmarshal(plain, &payloads); err != nil {
		t.Fatal(err)
	}
	if len(payloads) != 1 || asString(payloads[0]["message"]) != "first" {
		t.Fatalf("changeset payloads = %s", plain)
	}
	if asString(f.store.clientSlice("c1")["isReencryptingEnvs"]) != "" {
		t.Fatal("isReencryptingEnvs must clear")
	}
}

// Rotation must backfill a keys-only env before re-sealing, or it writes an
// empty environment to the server.
func TestReencryptEnvsFetchesEmptyEnvs(t *testing.T) {
	f := ownerFixture(t)
	acct := f.store.accountState(testUserID)
	delete(asMap(acct["envs"]), envComposite(testEnvID, "env"))
	f.api.perAction = map[string]map[string]any{
		"envkey/api/REENCRYPT_ENVS": {"graphUpdatedAt": json.Number("190"), "diffs": []any{}},
	}
	if _, err := f.store.reencryptEnvs(testUserID, "c1", map[string]any{
		"environmentIds": []any{testEnvID},
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	newEnvKey := asString(f.store.envEntry(testUserID, envComposite(testEnvID, "env"))["key"])
	blob := asMap(asMap(asMap(asMap(asMap(f.api.lastPayload["blobs"])[testAppID])["environments"])[testEnvID])["env"])
	var sealed crypto.EncryptedData
	sealed.Data = asString(blob["data"])
	sealed.Nonce = asString(blob["nonce"])
	plain, err := crypto.DecryptSymmetric(&sealed, []byte(newEnvKey))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(plain), `"FOO"`) {
		t.Fatalf("rotated env lost variables: %s", plain)
	}
}

// Rotation keeps an optimized-empty environment keyless and writes plaintext
// empty blobs, matching TS envParamsForEnvironments with rotateKeys.
func TestRotationPreservesOptimizedEmptyEnv(t *testing.T) {
	f := ownerFixture(t)
	acct := f.store.accountState(testUserID)
	graph := asMap(acct["graph"])
	asMap(graph[testOrgID])["optimizeEmptyEnvs"] = true
	graph["env-empty"] = map[string]any{
		"type": "environment", "id": "env-empty", "envParentId": testAppID,
		"environmentRoleId": "env-role-1", "envUpdatedAt": 100,
	}
	envs := asMap(acct["envs"])
	envs[envComposite("env-empty", "env")] = map[string]any{"key": "", "env": map[string]any{}}
	envs[envComposite("env-empty", "meta")] = map[string]any{
		"key": "", "env": map[string]any{"variables": map[string]any{}, "inherits": map[string]any{}},
	}
	envs[envComposite("env-empty", "inherits")] = map[string]any{
		"key": "", "env": map[string]any{"inherits": map[string]any{}},
	}
	asMap(acct["changesets"])["env-empty"] = map[string]any{"key": "old-cs-key", "changesets": []any{}}

	_, blobs, envsAfter, _, err := f.store.envParamsForRotation(testUserID, []string{"env-empty"})
	if err != nil {
		t.Fatal(err)
	}
	blob := asMap(asMap(asMap(blobs[testAppID])["environments"])["env-empty"])
	for _, part := range []string{"env", "meta", "inherits"} {
		sealed := asMap(blob[part])
		if sealed == nil || asString(sealed["nonce"]) != "" || !isValidEmptyVal(asString(sealed["data"])) {
			t.Fatalf("rotated empty %s blob = %v", part, sealed)
		}
	}
	if key := asString(asMap(envsAfter[envComposite("env-empty", "env")])["key"]); key != "" {
		t.Fatalf("rotation minted env key for optimized-empty env: %q", key)
	}
}

// A graph flag queues an env for rotation after the next successful action.
func TestEnvironmentsQueuedForReencryption(t *testing.T) {
	f := ownerFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	asMap(graph[testUserID])["orgRoleId"] = "role-1"
	asMap(graph[testEnvID])["reencryptionRequiredAt"] = 100
	ids := f.store.environmentsQueuedForReencryption(testUserID)
	found := false
	for _, id := range ids {
		if id == testEnvID {
			found = true
		}
	}
	if !found {
		t.Fatalf("queued ids = %v, want %s", ids, testEnvID)
	}
}

func TestReencryptEnvsEmptyTargetsSucceeds(t *testing.T) {
	f := ownerFixture(t)
	before := len(f.api.calls)
	res, err := f.store.reencryptEnvs(testUserID, "c1", map[string]any{}, nil, f.api)
	if err != nil {
		t.Fatal(err)
	}
	if res != nil || len(f.api.calls) != before {
		t.Fatal("empty rotation must succeed without posting")
	}
}

// A stale rotation target (never committed) is filtered before fetching or
// posting; an all-stale request succeeds with no API call.
func TestReencryptEnvsFiltersStaleTargets(t *testing.T) {
	f := ownerFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	delete(asMap(graph[testEnvID]), "envUpdatedAt")

	before := len(f.api.calls)
	res, err := f.store.reencryptEnvs(testUserID, "c1", map[string]any{
		"environmentIds": []any{testEnvID},
	}, nil, f.api)
	if err != nil {
		t.Fatal(err)
	}
	if res != nil || len(f.api.calls) != before {
		t.Fatalf("stale rotation posted: %v", f.api.calls)
	}
}
