package server

import (
	"encoding/json"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// Committing a user's local overrides must write the locals envelope, not fail
// with "environment not found".
func TestCommitLocalsOverride(t *testing.T) {
	f := ownerFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["app-role-full"] = map[string]any{
		"type": "appRole", "id": "app-role-full", "hasFullEnvironmentPermissions": true,
		"permissions": []any{"app_read_own_locals", "app_read_user_locals", "app_write_user_locals"},
	}
	acct := f.store.accountState(testUserID)
	localsID := testAppID + "|" + testUserID
	envkeyPub, envkeyPriv, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	graph["lk-1"] = map[string]any{
		"type": "localKey", "id": "lk-1", "environmentId": testEnvID,
		"appId": testAppID, "userId": testUserID,
	}
	graph["ge-1"] = map[string]any{
		"type": "generatedEnvkey", "id": "ge-1", "keyableParentId": "lk-1",
		"pubkey": rawPubkeyForTest(t, envkeyPub),
	}

	localsKey, err := crypto.GenerateSymmetricKey()
	if err != nil {
		t.Fatal(err)
	}
	asMap(acct["envs"])[envComposite(localsID, "env")] = map[string]any{
		"key": localsKey,
		"env": map[string]any{"MONGO_URL": map[string]any{"val": "old"}},
	}
	asMap(acct["envs"])[envComposite(localsID, "meta")] = map[string]any{
		"key": localsKey,
		"env": map[string]any{"variables": map[string]any{"MONGO_URL": map[string]any{}}, "inherits": map[string]any{}},
	}
	csKey, err := crypto.GenerateSymmetricKey()
	if err != nil {
		t.Fatal(err)
	}
	asMap(acct["changesets"])[localsID] = map[string]any{"key": csKey, "changesets": []any{}}
	f.api.perAction = map[string]map[string]any{
		"envkey/api/UPDATE_ENVS": {"graphUpdatedAt": json.Number("300"), "diffs": []any{}},
	}

	if err := f.store.updateEntryVal(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": localsID, "entryKey": "MONGO_URL",
		"update": map[string]any{"val": "100.112.46.13"},
	}, 1); err != nil {
		t.Fatal(err)
	}
	if err := f.store.commitEnvs(testUserID, map[string]any{
		"pendingEnvironmentIds": []any{localsID},
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}

	blob := asMap(asMap(asMap(asMap(f.api.lastPayload["blobs"])[testAppID])["locals"])[testUserID])
	if blob == nil || blob["env"] == nil || blob["meta"] == nil {
		t.Fatalf("locals blob = %v", blob)
	}
	keys := asMap(asMap(asMap(asMap(asMap(f.api.lastPayload["keys"])["users"])[testUserID])[testDeviceID])[testAppID])
	localsKeys := asMap(asMap(keys)["locals"])
	userLocals := asMap(localsKeys[testUserID])
	if userLocals == nil || userLocals["env"] == nil {
		t.Fatalf("locals user keys = %v", localsKeys)
	}
	localKeyable := asMap(asMap(asMap(asMap(asMap(f.api.lastPayload["keys"])["keyableParents"])["lk-1"])["ge-1"])["localOverrides"])["data"]
	if localKeyable == nil {
		t.Fatalf("locals keyable overrides missing: %v", f.api.lastPayload["keys"])
	}
	if got := decryptWith(t, localKeyable, envkeyPriv, f.pubkey); got != localsKey {
		t.Fatalf("wrapped localOverrides key = %q, want %q", got, localsKey)
	}
}

// First local override: no locals keys exist yet; the commit must initialize
// the locals envelope before writing it.
func TestCommitLocalsOverrideInitializesKeys(t *testing.T) {
	f := ownerFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["app-role-full"] = map[string]any{
		"type": "appRole", "id": "app-role-full", "hasFullEnvironmentPermissions": true,
		"permissions": []any{"app_read_own_locals", "app_read_user_locals", "app_write_user_locals"},
	}
	localsID := testAppID + "|" + testUserID
	if err := f.store.updateEntryVal(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": localsID, "entryKey": "PROBE_LOCAL",
		"update": map[string]any{"val": "probe"},
	}, 1); err != nil {
		t.Fatal(err)
	}
	f.api.perAction = map[string]map[string]any{
		"envkey/api/UPDATE_ENVS": {"graphUpdatedAt": json.Number("300"), "diffs": []any{}},
	}
	if err := f.store.commitEnvs(testUserID, map[string]any{
		"pendingEnvironmentIds": []any{localsID},
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	blob := asMap(asMap(asMap(asMap(f.api.lastPayload["blobs"])[testAppID])["locals"])[testUserID])
	if blob == nil || blob["env"] == nil || blob["meta"] == nil {
		t.Fatalf("locals blob = %v", blob)
	}
}
