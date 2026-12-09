package server

import (
	"encoding/json"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

func TestUpdateEnvironmentRoleWrapsNewPermissions(t *testing.T) {
	f := loadedEnvFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["role-1"] = map[string]any{"type": "orgRole", "id": "role-1"}
	graph["env-role-1"] = map[string]any{"type": "environmentRole", "id": "env-role-1"}
	asMap(graph[testEnvID])["envUpdatedAt"] = 100
	graph["app-role-dev"] = map[string]any{
		"type": "appRole", "id": "app-role-dev",
		"permissions": []any{"app_read", "app_read_own_locals"},
	}
	graph["app-1|user-1"] = map[string]any{
		"type": "appUserGrant", "id": "app-1|user-1", "appId": testAppID,
		"userId": testUserID, "appRoleId": "app-role-dev",
	}
	graph["env-role-custom"] = map[string]any{"type": "environmentRole", "id": "env-role-custom"}
	graph["env-custom"] = map[string]any{
		"type": "environment", "id": "env-custom", "envParentId": testAppID,
		"environmentRoleId": "env-role-custom", "envUpdatedAt": 100,
	}
	graph["app-role-dev|env-role-custom"] = map[string]any{
		"type": "appRoleEnvironmentRole", "id": "app-role-dev|env-role-custom",
		"appRoleId": "app-role-dev", "environmentRoleId": "env-role-custom",
		"permissions": []any{"read_inherits"},
	}
	envs := asMap(f.store.accountState(testUserID)["envs"])
	envs[envComposite("env-custom", "env")] = map[string]any{"key": "custom-env-key", "env": map[string]any{}}
	envs[envComposite("env-custom", "meta")] = map[string]any{"key": "custom-meta-key", "env": map[string]any{}}

	f.api.proxy = map[string]any{
		"graphUpdatedAt": json.Number("120"),
		"diffs": []any{
			map[string]any{"op": "add", "path": "/app-role-dev|env-role-custom/permissions",
				"value": []any{"read", "read_meta", "read_inherits", "read_history"}},
			map[string]any{"op": "add", "path": "/env-role-custom/updatedAt", "value": json.Number("100")},
		},
	}

	err := f.store.updateEnvironmentRole(testUserID, "c1", map[string]any{
		"id": "env-role-custom",
		"appRoleEnvironmentRoles": map[string]any{
			"app-role-dev": []any{"read", "read_meta", "read_inherits", "read_history"},
		},
	}, nil, f.api, 100)
	if err != nil {
		t.Fatal(err)
	}

	if got := f.api.calls[len(f.api.calls)-1]; got != "envkey/api/RBAC_UPDATE_ENVIRONMENT_ROLE" {
		t.Fatalf("posted %q", got)
	}
	payload := f.api.lastPayload
	if asString(payload["id"]) != "env-role-custom" {
		t.Fatalf("payload = %v", payload)
	}
	parts := asMap(asMap(asMap(asMap(asMap(asMap(payload["keys"])["users"])[testUserID])["device-1"])[testAppID])["environments"])["env-custom"]
	partMap := asMap(parts)
	if partMap["env"] == nil || partMap["meta"] == nil {
		t.Fatalf("new permissions must wrap env+meta: %v", parts)
	}
	decrypt := func(leaf any) string {
		t.Helper()
		enc := asMap(leaf)
		var wire crypto.EncryptedData
		wire.Data = asString(enc["data"])
		wire.Nonce = asString(enc["nonce"])
		plain, err := crypto.Decrypt(&wire, f.pubkey, f.privkey)
		if err != nil {
			t.Fatalf("decrypt: %v", err)
		}
		return string(plain)
	}
	if got := decrypt(partMap["env"]); got != "custom-env-key" {
		t.Fatalf("env key = %q", got)
	}
	if got := decrypt(partMap["meta"]); got != "custom-meta-key" {
		t.Fatalf("meta key = %q", got)
	}

	// Status producers cleared.
	if _, ok := asMap(f.store.clientSlice("c1")["isUpdating"])["env-role-custom"]; ok {
		t.Fatal("isUpdating must clear on success")
	}
	// Response diff applied.
	rel := asMap(asMap(f.store.accountState(testUserID)["graph"])["app-role-dev|env-role-custom"])
	if len(asSlice(rel["permissions"])) != 4 {
		t.Fatalf("relation permissions = %v", rel["permissions"])
	}
}
