package apps

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/auth"
	"github.com/envkey/envkey/public/app/server/internal/db"
)

func appKeyTestCtx(orgID, userID string, prev map[string]*db.Object) *api.Context {
	org := &db.Object{Body: map[string]any{"id": orgID, "type": "org"}}
	return &api.Context{
		Ctx:    context.Background(),
		Now:    1000,
		Prev:   prev,
		Auth:   &auth.Context{Type: "tokenAuthContext", Org: org, User: &db.Object{Body: map[string]any{"id": userID, "type": "orgUser"}}},
		Action: &api.Action{Type: "envkey/api/GRANT_APP_ACCESS"},
	}
}

func appKeyGraph() map[string]*db.Object {
	return map[string]*db.Object{
		"org-1": &db.Object{Body: map[string]any{"id": "org-1", "type": "org"}},
		"role-1": &db.Object{Body: map[string]any{"id": "role-1", "type": "orgRole", "isDefault": true, "defaultName": "Basic User",
			"permissions": []any{"blocks_write_envs_permitted"}}},
		"user-1": &db.Object{Body: map[string]any{"id": "user-1", "type": "orgUser", "orgRoleId": "role-1"}},
		"dev-1":  &db.Object{Body: map[string]any{"id": "dev-1", "type": "orgUserDevice", "userId": "user-1"}},
		"app-1":  &db.Object{Body: map[string]any{"id": "app-1", "type": "app"}},
		"env-1": &db.Object{Body: map[string]any{"id": "env-1", "type": "environment", "envParentId": "app-1",
			"environmentRoleId": "env-role-1", "envUpdatedAt": float64(100)}},
		"env-role-1":       &db.Object{Body: map[string]any{"id": "env-role-1", "type": "environmentRole"}},
		"app-role-full":    &db.Object{Body: map[string]any{"id": "app-role-full", "type": "appRole", "hasFullEnvironmentPermissions": true}},
		"app-role-limited": &db.Object{Body: map[string]any{"id": "app-role-limited", "type": "appRole"}},
		"grant-1": &db.Object{Body: map[string]any{"id": "grant-1", "type": "appUserGrant",
			"appId": "app-1", "userId": "user-1", "appRoleId": "app-role-full"}},
	}
}

func hasAppKeyScope(scopes []db.Scope, pkey, scope string) bool {
	for _, s := range scopes {
		if s.Pkey == pkey && s.Scope == scope {
			return true
		}
	}
	return false
}

func TestGrantAppAccessDeletesKeysLostByRoleChange(t *testing.T) {
	g := appKeyGraph()
	prev := make(map[string]*db.Object, len(g))
	for id, o := range g {
		prev[id] = o
	}
	c := appKeyTestCtx("org-1", "admin", prev)
	res, err := GrantAppAccess.Update(c, json.RawMessage(
		`{"appId":"app-1","userId":"user-1","appRoleId":"app-role-limited"}`), g, c.Now)
	if err != nil {
		t.Fatal(err)
	}
	if !hasAppKeyScope(res.Items.HardDeleteScopes, "encryptedKeys|org-1|user-1|dev-1", "env|app-1|env-1|env") {
		t.Fatalf("lost env key not deleted: %+v", res.Items.HardDeleteScopes)
	}
}

func TestDeleteAppDeletesKeysLostThroughConnectedBlocks(t *testing.T) {
	g := appKeyGraph()
	g["block-1"] = &db.Object{Body: map[string]any{"id": "block-1", "type": "block"}}
	g["block-env"] = &db.Object{Body: map[string]any{"id": "block-env", "type": "environment",
		"envParentId": "block-1", "environmentRoleId": "env-role-1", "envUpdatedAt": float64(100)}}
	g["app-block"] = &db.Object{Body: map[string]any{"id": "app-block", "type": "appBlock",
		"appId": "app-1", "blockId": "block-1"}}
	prev := make(map[string]*db.Object, len(g))
	for id, o := range g {
		prev[id] = o
	}
	c := appKeyTestCtx("org-1", "admin", prev)
	c.Action = &api.Action{Type: "envkey/api/DELETE_APP"}
	res, err := DeleteApp.Update(c, json.RawMessage(`{"id":"app-1"}`), g, c.Now)
	if err != nil {
		t.Fatal(err)
	}
	if !hasAppKeyScope(res.Items.HardDeleteScopes, "encryptedKeys|org-1|user-1|dev-1", "env|block-1|block-env|env") {
		t.Fatalf("lost connected-block key not deleted: %+v", res.Items.HardDeleteScopes)
	}
}
