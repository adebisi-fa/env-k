package server

import (
	"encoding/json"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// COMMIT_ENVS writes inheritance-override blobs instead of empty state.
func TestCommitEnvsWritesInheritanceOverrides(t *testing.T) {
	f := ownerFixture(t)
	acct := f.store.accountState(testUserID)
	graph := acct["graph"].(map[string]any)
	graph["env-2"] = map[string]any{
		"type": "environment", "id": "env-2", "envParentId": testAppID,
		"environmentRoleId": "env-role-1", "envUpdatedAt": 100,
	}
	overrideKey, err := crypto.GenerateSymmetricKey()
	if err != nil {
		t.Fatal(err)
	}
	acct["envs"].(map[string]any)[configComposite(testEnvID, "env", "env-2")] =
		map[string]any{"key": overrideKey, "env": map[string]any{}}
	acct["envs"].(map[string]any)[envComposite("env-2", "env")] = map[string]any{
		"key": "env-2-key", "env": map[string]any{"FOO": map[string]any{"val": "two"}},
	}
	if err := f.store.updateEntryVal(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": testEnvID, "entryKey": "FOO",
		"update": map[string]any{"val": "one", "inheritsEnvironmentId": "env-2"},
	}, 1); err != nil {
		t.Fatal(err)
	}
	if err := f.store.commitEnvs(testUserID, map[string]any{
		"pendingEnvironmentIds": []any{testEnvID},
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	blob := asMap(asMap(asMap(asMap(f.api.updatePayload["blobs"])[testAppID])["environments"])[testEnvID])
	override := asMap(asMap(blob["inheritanceOverrides"])["env-2"])
	if override == nil {
		t.Fatalf("inheritanceOverrides missing: %v", blob)
	}
	var sealed crypto.EncryptedData
	sealed.Data = asString(override["data"])
	sealed.Nonce = asString(override["nonce"])
	plain, err := crypto.DecryptSymmetric(&sealed, []byte(overrideKey))
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal(plain, &data); err != nil {
		t.Fatal(err)
	}
	if asMap(data["FOO"]) == nil {
		t.Fatalf("override data = %s", plain)
	}
}

// Optimized empty init writes plaintext empty blobs with nonce "".
func TestInitEnvsOptimizedEmptyWritesPlaintextBlobs(t *testing.T) {
	f := ownerFixture(t)
	acct := f.store.accountState(testUserID)
	graph := acct["graph"].(map[string]any)
	asMap(graph[testOrgID])["optimizeEmptyEnvs"] = true
	graph["env-empty"] = map[string]any{
		"type": "environment", "id": "env-empty", "envParentId": testAppID,
		"environmentRoleId": "env-role-1",
	}
	result, err := f.store.initEnvParams(testUserID, []string{"env-empty"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	blob := asMap(asMap(asMap(result.blobs[testAppID])["environments"])["env-empty"])
	for _, part := range []string{"env", "meta", "inherits"} {
		data := asMap(blob[part])
		if data == nil || asString(data["nonce"]) != "" || asString(data["data"]) == "" {
			t.Fatalf("%s empty blob = %v", part, data)
		}
		if !isValidEmptyVal(asString(data["data"])) {
			t.Fatalf("%s data = %q, not a valid empty value", part, data["data"])
		}
	}
	if asMap(blob["changesetsById"]) == nil {
		t.Fatal("empty init must write changesetsById:{}")
	}
}

// importCliUsers=false drops CLI users and their grants.
func TestImportCliUsersSelection(t *testing.T) {
	sel := map[string]bool{"cli-1": true}
	if selectedByImport(false, sel, "cli-1") {
		t.Fatal("importCliUsers=false must drop CLI users")
	}
	if !selectedByImport(true, sel, "cli-1") {
		t.Fatal("importCliUsers=true must keep the selection")
	}
	if selectedByImport(true, map[string]bool{"other": true}, "cli-1") {
		t.Fatal("id selection must still filter")
	}
}

// Default environment-role settings from the archive are applied when they
// differ from the target role.
func TestSyncDefaultEnvironmentRoleSettings(t *testing.T) {
	f := ownerFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["env-role-default"] = map[string]any{
		"type": "environmentRole", "id": "env-role-default",
		"isDefault": true, "defaultName": "Development",
		"settings": map[string]any{"requireLockout": false},
	}
	archiveRoles := []map[string]any{{
		"id": "archive-role", "defaultName": "Development",
		"settings": map[string]any{"requireLockout": true},
	}}
	idMap := map[string]string{"archive-role": "env-role-default"}
	f.api.perAction = map[string]map[string]any{
		"envkey/api/RBAC_UPDATE_ENVIRONMENT_ROLE_SETTINGS": {"type": "graphDiffs", "diffs": []any{}, "graphUpdatedAt": json.Number("120")},
	}
	if err := f.store.syncDefaultEnvironmentRoleSettings(testUserID, archiveRoles, idMap, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if asMap(f.api.lastPayload["settings"])["requireLockout"] != true {
		t.Fatalf("payload = %v", f.api.lastPayload)
	}
}

// License maxUsers blocks imports that exceed the active-user limit.
func TestImportExceedsMaxUsers(t *testing.T) {
	f := ownerFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["license-1"] = map[string]any{
		"type": "license", "id": "license-1", "maxUsers": json.Number("2"),
	}
	asMap(graph[testOrgID])["activeUserOrInviteCount"] = json.Number("1")
	archive := map[string]any{
		"orgUsers": []any{map[string]any{"id": "u1"}, map[string]any{"id": "u2"}},
		"cliUsers": []any{},
	}
	if !importExceedsMaxUsers(graph, archive, true, true, nil, nil, false) {
		t.Fatal("1 active + 2 imported users exceeds maxUsers=2")
	}
	if importExceedsMaxUsers(graph, archive, true, true, nil, nil, true) {
		t.Fatal("v1 upgrade into existing org skips the limit")
	}
}
