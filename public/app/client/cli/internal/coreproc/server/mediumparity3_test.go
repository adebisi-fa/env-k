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

// importOrgFixture seeds a minimal cross-org archive for a real import run.
func importOrgFixture(t *testing.T) (*testFixture, map[string]any) {
	t.Helper()
	f := ownerFixture(t)
	acct := f.store.accountState(testUserID)
	archive := map[string]any{
		"org": map[string]any{"id": "archive-org", "name": "Archive Org"},
	}
	acct["filteredOrgArchive"] = archive
	acct["unfilteredOrgArchive"] = archive
	f.api.perAction = map[string]map[string]any{
		actionStartedOrgImport:  {"graphUpdatedAt": json.Number("300"), "diffs": []any{}},
		actionFinishedOrgImport: {"graphUpdatedAt": json.Number("301"), "diffs": []any{}},
	}
	return f, archive
}

func importedCalls(f *testFixture, actionType string) []map[string]any {
	var out []map[string]any
	for i, call := range f.api.calls {
		if call == actionType && i < len(f.api.payloads) {
			out = append(out, f.api.payloads[i])
		}
	}
	return out
}

// importCliUsers=false must skip CLI users through the real import, not just
// through the selection helper.
func TestImportOrgHonorsImportCliUsersFalse(t *testing.T) {
	f, archive := importOrgFixture(t)
	archive["defaultOrgRoles"] = []any{map[string]any{"id": "role-1", "defaultName": "Org Owner"}}
	archive["cliUsers"] = []any{map[string]any{"id": "arch-cli", "name": "import-cli", "orgRoleId": "role-1"}}
	f.api.perAction["envkey/api/CREATE_CLI_USER"] = map[string]any{
		"graphUpdatedAt": json.Number("302"), "diffs": []any{},
	}

	if _, err := f.store.importOrg(testUserID, "c1",
		map[string]any{"importCliUsers": false}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if calls := importedCalls(f, "envkey/api/CREATE_CLI_USER"); len(calls) != 0 {
		t.Fatalf("importCliUsers=false created CLI users: %v", calls)
	}
}

// importCliUsers=true must reach CREATE_CLI_USER through the real import.
func TestImportOrgImportsSelectedCliUsers(t *testing.T) {
	f, archive := importOrgFixture(t)
	archive["defaultOrgRoles"] = []any{map[string]any{"id": "role-1", "defaultName": "Org Owner"}}
	archive["cliUsers"] = []any{map[string]any{"id": "arch-cli", "name": "import-cli", "orgRoleId": "role-1"}}
	f.api.perAction["envkey/api/CREATE_CLI_USER"] = map[string]any{
		"graphUpdatedAt": json.Number("302"), "diffs": []any{},
	}

	if _, err := f.store.importOrg(testUserID, "c1",
		map[string]any{"importCliUsers": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	calls := importedCalls(f, "envkey/api/CREATE_CLI_USER")
	if len(calls) != 1 || asString(calls[0]["name"]) != "import-cli" {
		t.Fatalf("CREATE_CLI_USER calls = %v", calls)
	}
}

// Default environment-role settings from the archive are applied through the
// real import, not by calling the sync helper directly.
func TestImportOrgAppliesDefaultEnvironmentRoleSettings(t *testing.T) {
	f, archive := importOrgFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["env-role-dev"] = map[string]any{
		"type": "environmentRole", "id": "env-role-dev",
		"isDefault": true, "defaultName": "Development",
		"settings": map[string]any{"requireLockout": false},
	}
	archive["defaultEnvironmentRoles"] = []any{map[string]any{
		"id": "arch-dev", "defaultName": "Development",
		"settings": map[string]any{"requireLockout": true},
	}}
	f.api.perAction["envkey/api/RBAC_UPDATE_ENVIRONMENT_ROLE_SETTINGS"] = map[string]any{
		"graphUpdatedAt": json.Number("302"), "diffs": []any{},
	}

	if _, err := f.store.importOrg(testUserID, "c1", map[string]any{}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	calls := importedCalls(f, "envkey/api/RBAC_UPDATE_ENVIRONMENT_ROLE_SETTINGS")
	if len(calls) != 1 {
		t.Fatalf("role settings calls = %v", calls)
	}
	if asString(calls[0]["id"]) != "env-role-dev" || asMap(calls[0]["settings"])["requireLockout"] != true {
		t.Fatalf("role settings payload = %v", calls[0])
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
