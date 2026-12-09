package server

import (
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// DECRYPT_ORG_ARCHIVE (§7.4): file decrypt + already-imported filtering.

func writeArchiveFixture(t *testing.T, archive map[string]any, encryptionKey string) string {
	t.Helper()
	raw, err := json.Marshal(archive)
	if err != nil {
		t.Fatal(err)
	}
	key := sha256.Sum256([]byte(encryptionKey))
	encrypted := crypto.EncryptSymmetric(raw, key[:])
	blob, err := json.Marshal(encrypted)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "archive.json")
	if err := os.WriteFile(path, blob, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDecryptOrgArchiveFiltersAndSorts(t *testing.T) {
	f := loadedEnvFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["app-imported"] = map[string]any{"type": "app", "id": "app-imported", "name": "Old", "importId": "app-imported"}
	graph["user-existing"] = map[string]any{"type": "orgUser", "id": "user-existing", "email": "existing@test"}

	archive := map[string]any{
		"schemaVersion": 1,
		"org":           map[string]any{"name": "Archived"},
		"apps": []any{
			map[string]any{"id": "a-b", "name": "B"},
			map[string]any{"id": "a-a", "name": "A"},
			map[string]any{"id": "app-imported", "name": "C"},
		},
		"blocks":    []any{map[string]any{"id": "b1", "name": "Block"}},
		"appBlocks": []any{map[string]any{"appId": "a-a", "blockId": "b1"}},
		"orgUsers": []any{
			map[string]any{"id": "u-existing", "email": "existing@test", "lastName": "A", "firstName": "A"},
			map[string]any{"id": "u-z", "email": "z@test", "lastName": "Z", "firstName": "A"},
			map[string]any{"id": "u-a", "email": "a@test", "lastName": "A", "firstName": "B"},
		},
		"cliUsers":         []any{map[string]any{"id": "c1", "name": "cli"}},
		"baseEnvironments": []any{map[string]any{"id": "e1", "name": "Dev"}},
	}
	path := writeArchiveFixture(t, archive, "export-key-123")

	res, err := f.store.decryptOrgArchive(testUserID, map[string]any{
		"filePath": path, "encryptionKey": "export-key-123",
	})
	if err != nil {
		t.Fatal(err)
	}
	acct := f.store.accountState(testUserID)
	if asMap(acct["unfilteredOrgArchive"]) == nil || asMap(acct["filteredOrgArchive"]) == nil {
		t.Fatal("success producers must store unfiltered + filtered archives")
	}
	if _, ok := acct["isDecryptingOrgArchive"]; ok {
		t.Fatal("end producer must clear isDecryptingOrgArchive")
	}
	filtered := asMap(res["filtered"])
	apps := asSlice(filtered["apps"])
	if len(apps) != 2 {
		t.Fatalf("filtered apps = %v, want 2 (imported dropped)", apps)
	}
	if asString(asMap(apps[0])["name"]) != "A" || asString(asMap(apps[1])["name"]) != "B" {
		t.Fatalf("filtered apps must sort by name: %v", apps)
	}
	orgUsers := asSlice(filtered["orgUsers"])
	if len(orgUsers) != 2 {
		t.Fatalf("filtered orgUsers = %v, want 2 (existing email dropped)", orgUsers)
	}
	if asString(asMap(orgUsers[0])["lastName"]) != "A" || asString(asMap(orgUsers[1])["lastName"]) != "Z" {
		t.Fatalf("filtered orgUsers must sort by lastName firstName: %v", orgUsers)
	}
	if asMap(filtered["org"]) == nil || filtered["schemaVersion"] == nil {
		t.Fatal("unfiltered archive fields must be carried over")
	}
}

func TestDecryptOrgArchiveInvalidKey(t *testing.T) {
	f := loadedEnvFixture(t)
	path := writeArchiveFixture(t, map[string]any{"apps": []any{}}, "right-key")
	_, err := f.store.decryptOrgArchive(testUserID, map[string]any{
		"filePath": path, "encryptionKey": "wrong-key",
	})
	if err == nil || err.Error() != "Invalid encryption key" {
		t.Fatalf("err = %v, want Invalid encryption key", err)
	}
	acct := f.store.accountState(testUserID)
	if asMap(acct["decryptOrgArchiveError"]) == nil {
		t.Fatal("failure producer must store decryptOrgArchiveError")
	}
	if _, ok := acct["isDecryptingOrgArchive"]; ok {
		t.Fatal("end producer must clear isDecryptingOrgArchive on failure")
	}
}
