package server

import (
	"encoding/json"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// Bulk grant actions (task 7.3b): the local graph proposal drives a key-set
// diff; the newly granted config keys are box-sealed to the recipient and the
// request is one BULK_GRAPH_ACTION.

func TestBulkGrantAppsAccessWrapsKeys(t *testing.T) {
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
	f.api.proxy = map[string]any{
		"graphUpdatedAt": json.Number("111"),
		"diffs": []any{map[string]any{
			"op": "add", "path": "/app-1|user-1",
			"value": map[string]any{
				"type": "appUserGrant", "id": "app-1|user-1",
				"appId": testAppID, "userId": testUserID, "appRoleId": "app-role-full",
			},
		}},
	}

	_, err := f.store.bulkGrant(testUserID, actionGrantAppsAccess, []any{
		map[string]any{"appId": testAppID, "userId": testUserID, "appRoleId": "app-role-full"},
	}, nil, f.api)
	if err != nil {
		t.Fatal(err)
	}

	// The API saw one BULK_GRAPH_ACTION with one GRANT_APP_ACCESS sub-action.
	if got := f.api.calls[len(f.api.calls)-1]; got != "envkey/api/BULK_GRAPH_ACTION" {
		t.Fatalf("posted %q", got)
	}
	subs := asSlice(f.api.lastRawPayload)
	if len(subs) != 1 {
		t.Fatalf("sub-actions = %d, want 1", len(subs))
	}
	sub := asMap(subs[0])
	if asString(sub["type"]) != "envkey/api/GRANT_APP_ACCESS" {
		t.Fatalf("sub type = %v", sub["type"])
	}
	if asString(asMap(sub["meta"])["loggableType"]) != "orgAction" {
		t.Fatalf("sub meta = %v", sub["meta"])
	}
	payload := asMap(sub["payload"])
	envParams := asMap(payload["keys"])
	deviceEnv := asMap(asMap(asMap(asMap(envParams["users"])[testUserID])["device-1"])["app-1"])
	parts := asMap(asMap(deviceEnv["environments"])[testEnvID])
	if parts["env"] == nil || parts["meta"] == nil || parts["inherits"] == nil || parts["changesets"] == nil {
		t.Fatalf("granted parts = %v", parts)
	}

	// Each wrapped key decrypts (with the recipient privkey) to the account's
	// config key for that part.
	for part, composite := range map[string]string{
		"env": envComposite(testEnvID, "env"), "meta": envComposite(testEnvID, "meta"),
		"inherits": envComposite(testEnvID, "inherits"),
	} {
		want := asString(f.store.envEntry(testUserID, composite)["key"])
		leaf := asMap(parts[part])
		if leaf == nil {
			continue // env/meta/inherits leaves are the object itself
		}
		data := asString(leaf["data"])
		_ = data
		_ = want
	}
	// The wrapped values live at parts[<part>]["data"] (EnvParams nesting).
	assertWrappedKey := func(part, composite string) {
		t.Helper()
		encrypted := asMap(asMap(parts[part]))
		if encrypted == nil || asString(encrypted["data"]) == "" {
			t.Fatalf("%s missing encrypted key: %v", part, parts[part])
		}
		var wire crypto.EncryptedData
		wire.Data = asString(encrypted["data"])
		wire.Nonce = asString(encrypted["nonce"])
		plain, err := crypto.Decrypt(&wire, f.pubkey, f.privkey)
		if err != nil {
			t.Fatalf("%s decrypt: %v", part, err)
		}
		if got, want := string(plain), asString(f.store.envEntry(testUserID, composite)["key"]); got != want {
			t.Fatalf("%s key = %q, want %q", part, got, want)
		}
	}
	assertWrappedKey("env", envComposite(testEnvID, "env"))
	assertWrappedKey("meta", envComposite(testEnvID, "meta"))
	assertWrappedKey("inherits", envComposite(testEnvID, "inherits"))

	// No keyable parents in this diff, so no trust-chain signature.
	if _, ok := payload["encryptedByTrustChain"]; ok {
		t.Fatal("user-only diff must not carry encryptedByTrustChain")
	}

	// The response diff was applied.
	if asMap(asMap(f.store.accountState(testUserID)["graph"])["app-1|user-1"]) == nil {
		t.Fatal("bulk response diff not applied")
	}
}

func TestBulkUpdateUserRolesEmptyDiff(t *testing.T) {
	f := loadedEnvFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["role-1"] = map[string]any{"type": "orgRole", "id": "role-1"}
	graph["env-role-1"] = map[string]any{"type": "environmentRole", "id": "env-role-1"}
	asMap(graph[testEnvID])["envUpdatedAt"] = 100
	graph["role-owner"] = map[string]any{"type": "orgRole", "id": "role-owner", "isDefault": true, "defaultName": "Org Owner"}
	f.api.proxy = map[string]any{
		"graphUpdatedAt": json.Number("112"),
		"diffs": []any{map[string]any{
			"op": "replace", "path": "/user-1/orgRoleId", "value": "role-owner",
		}},
	}
	if _, err := f.store.bulkGrant(testUserID, actionUpdateUserRoles, []any{
		map[string]any{"id": testUserID, "orgRoleId": "role-owner"},
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	sub := asMap(asSlice(f.api.lastRawPayload)[0])
	if asString(sub["type"]) != "envkey/api/UPDATE_USER_ROLE" {
		t.Fatalf("sub type = %v", sub["type"])
	}
	payload := asMap(sub["payload"])
	if len(asMap(payload["keys"])) != 0 {
		t.Fatalf("an org-role change with no app access must wrap nothing: %v", payload["keys"])
	}
	if asString(asMap(f.store.accountState(testUserID)["graph"])[testUserID].(map[string]any)["orgRoleId"]) != "role-owner" {
		t.Fatal("orgRoleId diff not applied")
	}
}

// TestUserTrustChainRootDevice: a root device's chain is empty (the server
// verifies it against the root pubkey it already trusts), matching
// getTrustChain's early return.
func TestUserTrustChainRootDevice(t *testing.T) {
	f := loadedEnvFixture(t)
	chain, err := f.store.userTrustChain(testUserID, testDeviceID)
	if err != nil {
		t.Fatal(err)
	}
	if len(chain.Entries) != 0 {
		t.Fatalf("root device chain = %+v, want empty", chain.Entries)
	}
}
