package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

func TestExportOrgWritesEncryptedArchive(t *testing.T) {
	f := loadedEnvFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["role-1"] = map[string]any{"type": "orgRole", "id": "role-1", "name": "Owner", "isDefault": true, "defaultName": "Org Owner"}
	graph["env-role-1"] = map[string]any{"type": "environmentRole", "id": "env-role-1"}
	graph["app-role-full"] = map[string]any{"type": "appRole", "id": "app-role-full", "hasFullEnvironmentPermissions": true}

	path := filepath.Join(t.TempDir(), "org.envkey")
	res, err := f.store.exportOrg(testUserID, "c1", map[string]any{"filePath": path}, nil, f.api)
	if err != nil {
		t.Fatal(err)
	}
	encryptionKey := asString(asMap(res)["encryptionKey"])
	if len(encryptionKey) != 22 {
		t.Fatalf("encryptionKey = %q", encryptionKey)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var encrypted crypto.EncryptedData
	if err := json.Unmarshal(raw, &encrypted); err != nil {
		t.Fatal(err)
	}
	plain, err := crypto.DecryptSymmetric(&encrypted, []byte(encryptionKey))
	if err != nil {
		t.Fatalf("archive decrypt: %v", err)
	}
	var archive map[string]any
	if err := json.Unmarshal(plain, &archive); err != nil {
		t.Fatal(err)
	}
	if asString(archive["schemaVersion"]) != "1" {
		t.Fatalf("archive = %v", archive)
	}
	if asMap(archive["org"])["id"] != testOrgID {
		t.Fatalf("org = %v", archive["org"])
	}
	apps := asSlice(archive["apps"])
	if len(apps) != 1 || asString(asMap(apps[0])["id"]) != testAppID {
		t.Fatalf("apps = %v", apps)
	}
	envs := asMap(archive["envs"])
	env := asMap(envs[testEnvID])
	if asString(asMap(asMap(env["variables"])["FOO"])["val"]) != "one" {
		t.Fatalf("envs = %v", envs)
	}
	if _, ok := f.store.clientSlice("c1")["isExportingOrg"]; ok {
		t.Fatal("isExportingOrg must clear")
	}
}

func TestExportOrgExcludesDeactivatedUsers(t *testing.T) {
	f := loadedEnvFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["cli-live"] = map[string]any{"type": "cliUser", "id": "cli-live", "name": "Live", "orgRoleId": "role-1"}
	graph["cli-dead"] = map[string]any{
		"type": "cliUser", "id": "cli-dead", "name": "Dead",
		"deactivatedAt": 1700000000000, "orgRoleId": "role-1",
	}

	path := filepath.Join(t.TempDir(), "org.envkey")
	res, err := f.store.exportOrg(testUserID, "c1", map[string]any{"filePath": path}, nil, f.api)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var encrypted crypto.EncryptedData
	if err := json.Unmarshal(raw, &encrypted); err != nil {
		t.Fatal(err)
	}
	plain, err := crypto.DecryptSymmetric(&encrypted, []byte(asString(asMap(res)["encryptionKey"])))
	if err != nil {
		t.Fatal(err)
	}
	var archive map[string]any
	if err := json.Unmarshal(plain, &archive); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, rawUser := range asSlice(archive["cliUsers"]) {
		ids[asString(asMap(rawUser)["id"])] = true
	}
	if !ids["cli-live"] || ids["cli-dead"] {
		t.Fatalf("cliUsers = %v", ids)
	}
}

func TestExportOrgDebugKey(t *testing.T) {
	f := loadedEnvFixture(t)
	path := filepath.Join(t.TempDir(), "org.envkey")
	res, err := f.store.exportOrg(testUserID, "c1", map[string]any{
		"filePath": path, "debugData": true,
	}, nil, f.api)
	if err != nil {
		t.Fatal(err)
	}
	if asString(asMap(res)["encryptionKey"]) != "debug-key" {
		t.Fatalf("debug key = %v", asMap(res)["encryptionKey"])
	}
}

// Export merges the meta and inherits composites into the base env, like TS
// org_import_export.ts. A base-only export loses descriptions and inheritance
// links on re-import.
func TestExportOrgMergesInheritanceMetadata(t *testing.T) {
	f := ownerFixture(t)
	envs := asMap(f.store.accountState(testUserID)["envs"])
	envs[envComposite(testEnvID, "meta")] = map[string]any{
		"key": "meta-key",
		"env": map[string]any{
			"variables": map[string]any{
				"FOO": map[string]any{"description": "primary foo", "isRequired": true},
			},
		},
	}
	envs[envComposite(testEnvID, "inherits")] = map[string]any{
		"key": "inherits-key",
		"env": map[string]any{
			"inherits": map[string]any{"base-env": []any{"FOO"}},
		},
	}
	// Keep export from refetching and replacing the seeded composites.
	asMap(f.store.accountState(testUserID)["envsFetchedAt"])[testAppID] = 1000

	path := filepath.Join(t.TempDir(), "org.envkey")
	res, err := f.store.exportOrg(testUserID, "c1", map[string]any{"filePath": path}, nil, f.api)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var encrypted crypto.EncryptedData
	if err := json.Unmarshal(raw, &encrypted); err != nil {
		t.Fatal(err)
	}
	plain, err := crypto.DecryptSymmetric(&encrypted, []byte(asString(asMap(res)["encryptionKey"])))
	if err != nil {
		t.Fatal(err)
	}
	var archive map[string]any
	if err := json.Unmarshal(plain, &archive); err != nil {
		t.Fatal(err)
	}
	env := asMap(asMap(archive["envs"])[testEnvID])
	foo := asMap(asMap(env["variables"])["FOO"])
	if asString(foo["description"]) != "primary foo" || foo["isRequired"] != true {
		t.Fatalf("meta fields missing from export: %v", foo)
	}
	if asSlice(asMap(env["inherits"])["base-env"]) == nil {
		t.Fatalf("inherits composite missing from export: %v", env)
	}
}
