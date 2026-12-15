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

// decryptEnvs must verify encryptedById keyables before decrypting, like TS.
func TestFetchEnvsRejectsUntrustedEncryptedBy(t *testing.T) {
	f := loadedEnvFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["untrusted-device"] = map[string]any{
		"type": "orgUserDevice", "id": "untrusted-device", "userId": testUserID,
		"approvedByType": "invite", "inviteId": "missing-invite",
		"pubkey": rawPubkeyForTest(t, f.pubkey),
	}
	fetchCopy, err := deepCopyJSON(f.fetch)
	if err != nil {
		t.Fatal(err)
	}
	fetch := asMap(fetchCopy)
	for _, rawKey := range asMap(asMap(fetch["envs"])["keys"]) {
		asMap(rawKey)["encryptedById"] = "untrusted-device"
	}
	f.api.fetch = fetch

	if _, err := f.store.fetchEnvs(testUserID, map[string]any{
		"byEnvParentId": map[string]any{testAppID: map[string]any{"envs": true}},
	}, nil, f.api); err == nil {
		t.Fatal("untrusted encryptedById keyable must be rejected")
	}
}

// decryptChangesets must verify encryptedById keyables before decrypting, like TS.
func TestFetchEnvsRejectsUntrustedChangesetKeyable(t *testing.T) {
	f := loadedEnvFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["untrusted-device"] = map[string]any{
		"type": "orgUserDevice", "id": "untrusted-device", "userId": testUserID,
		"approvedByType": "invite", "inviteId": "missing-invite",
		"pubkey": rawPubkeyForTest(t, f.pubkey),
	}
	fetchCopy, err := deepCopyJSON(f.fetch)
	if err != nil {
		t.Fatal(err)
	}
	fetch := asMap(fetchCopy)
	for _, rawKey := range asMap(asMap(fetch["changesets"])["keys"]) {
		asMap(rawKey)["encryptedById"] = "untrusted-device"
	}
	f.api.fetch = fetch

	if _, err := f.store.fetchEnvs(testUserID, map[string]any{
		"byEnvParentId": map[string]any{testAppID: map[string]any{"envs": true, "changesets": true}},
	}, nil, f.api); err == nil {
		t.Fatal("untrusted changeset encryptedById keyable must be rejected")
	}
}

// Graph-action key wrapping fetches env keys only, without requiring blobs.
func TestGraphActionEnvFetchIsKeysOnly(t *testing.T) {
	f := loadedEnvFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["role-1"] = map[string]any{"type": "orgRole", "id": "role-1"}
	graph["env-role-1"] = map[string]any{"type": "environmentRole", "id": "env-role-1"}
	asMap(graph[testEnvID])["envUpdatedAt"] = 100
	graph["app-role-full"] = map[string]any{
		"type": "appRole", "id": "app-role-full",
		"hasFullEnvironmentPermissions": true,
		"permissions":                   []any{"app_read_own_locals"},
	}
	envs := asMap(f.store.accountState(testUserID)["envs"])
	for _, part := range []string{"env", "meta", "inherits"} {
		delete(envs, envComposite(testEnvID, part))
	}
	fetchCopy, err := deepCopyJSON(f.fetch)
	if err != nil {
		t.Fatal(err)
	}
	fetch := asMap(fetchCopy)
	delete(asMap(fetch["envs"]), "blobs")
	f.api.fetch = fetch
	f.api.proxy = map[string]any{
		"graphUpdatedAt": json.Number("111"),
		"diffs":          []any{},
	}

	if _, err := f.store.bulkGrant(testUserID, actionGrantAppsAccess, []any{
		map[string]any{"appId": testAppID, "userId": testUserID, "appRoleId": "app-role-full"},
	}, nil, f.api); err != nil {
		t.Fatalf("graph action keys-only fetch must not require blobs: %v", err)
	}
	if got := f.api.calls[len(f.api.calls)-1]; got != "envkey/api/BULK_GRAPH_ACTION" {
		t.Fatalf("posted %q", got)
	}
}

// Graph-action prepass must fetch changeset keys when only changesets are required.
func TestGraphActionFetchesChangesetOnlyRequirements(t *testing.T) {
	f := loadedEnvFixture(t)
	acct := f.store.accountState(testUserID)
	graph := acct["graph"].(map[string]any)
	graph["role-1"] = map[string]any{"type": "orgRole", "id": "role-1"}
	graph["env-role-1"] = map[string]any{"type": "environmentRole", "id": "env-role-1"}
	asMap(graph[testEnvID])["envUpdatedAt"] = 100
	graph["app-role-history"] = map[string]any{
		"type": "appRole", "id": "app-role-history", "permissions": []any{"app_read"},
	}
	graph["app-role-history|env-role-1"] = map[string]any{
		"type": "appRoleEnvironmentRole", "id": "app-role-history|env-role-1",
		"appRoleId": "app-role-history", "environmentRoleId": "env-role-1",
		"permissions": []any{"read_history"},
	}
	delete(asMap(acct["changesets"]), testEnvID)
	asMap(acct["envsFetchedAt"])[testAppID] = json.Number("100")
	delete(asMap(acct["changesetsFetchedAt"]), testAppID)
	f.api.proxy = map[string]any{"graphUpdatedAt": json.Number("111"), "diffs": []any{}}

	if _, err := f.store.bulkGrant(testUserID, actionGrantAppsAccess, []any{
		map[string]any{"appId": testAppID, "userId": testUserID, "appRoleId": "app-role-history"},
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	calls := f.api.calls
	if len(calls) < 2 || calls[len(calls)-2] != "envkey/api/FETCH_ENVS" {
		t.Fatalf("graph action did not fetch changeset-only keys first: %v", calls)
	}
	sub := asMap(asSlice(f.api.lastRawPayload)[0])
	parts := asMap(asMap(asMap(asMap(asMap(asMap(asMap(sub["payload"])["keys"])["users"])[testUserID])["device-1"])[testAppID])["environments"])
	cs := asMap(asMap(parts[testEnvID])["changesets"])
	if cs == nil || asString(cs["data"]) == "" {
		t.Fatalf("missing wrapped changeset key: %v", parts)
	}
	want := asString(asMap(asMap(acct["changesets"])[testEnvID])["key"])
	if got := decryptWith(t, cs, f.privkey, f.pubkey); got != want {
		t.Fatalf("wrapped changeset key = %q, want %q", got, want)
	}
}

// An env fetch with no changesets returned must not clear changesetsFetchedAt.
func TestFetchEnvsKeepsChangesetsFetchedAtWhenNoChangesetsReturned(t *testing.T) {
	f := loadedEnvFixture(t)
	acct := f.store.accountState(testUserID)
	asMap(acct["changesetsFetchedAt"])[testAppID] = json.Number("140")
	f.api.fetch = f.fetch

	if _, err := f.store.fetchEnvs(testUserID, map[string]any{
		"byEnvParentId": map[string]any{testAppID: map[string]any{"envs": true}},
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if got := numberString(asMap(acct["changesetsFetchedAt"])[testAppID]); got != "140" {
		t.Fatalf("changesetsFetchedAt = %q, want 140 preserved", got)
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
