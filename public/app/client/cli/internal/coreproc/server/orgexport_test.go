package server

import (
	"crypto/sha256"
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
	key := sha256.Sum256([]byte(encryptionKey))
	plain, err := crypto.DecryptSymmetric(&encrypted, key[:])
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
