package envs

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/auth"
	"github.com/envkey/envkey/public/app/server/internal/db"
)

func obj(body map[string]any) *db.Object { return &db.Object{Body: body} }

func envActionGraph() map[string]*db.Object {
	return map[string]*db.Object{
		"org":   obj(map[string]any{"type": "org", "id": "org", "serverEnvkeyCount": float64(1)}),
		"app":   obj(map[string]any{"type": "app", "id": "app"}),
		"block": obj(map[string]any{"type": "block", "id": "block"}),
		"appBlock": obj(map[string]any{"type": "appBlock", "id": "appBlock",
			"appId": "app", "blockId": "block"}),
		"ownerRole": obj(map[string]any{"type": "orgRole", "id": "ownerRole",
			"isDefault": true, "defaultName": "Org Owner", "autoAppRoleId": "fullAppRole"}),
		"basicRole": obj(map[string]any{"type": "orgRole", "id": "basicRole",
			"isDefault": true, "defaultName": "Basic User"}),
		"fullAppRole": obj(map[string]any{"type": "appRole", "id": "fullAppRole",
			"isDefault": true, "defaultName": "Admin", "hasFullEnvironmentPermissions": true}),
		"readOnlyRole": obj(map[string]any{"type": "appRole", "id": "readOnlyRole",
			"permissions": []any{"app_read"}}),
		"devEnvRole": obj(map[string]any{"type": "environmentRole", "id": "devEnvRole",
			"isDefault": true, "defaultName": "Development"}),
		"env": obj(map[string]any{"type": "environment", "id": "env", "envParentId": "app",
			"environmentRoleId": "devEnvRole", "updatedAt": 1,
			"reencryptionRequiredAt": float64(5), "upgradedCrypto-2.1.0": true}),
		"sub": obj(map[string]any{"type": "environment", "id": "sub", "envParentId": "app",
			"parentEnvironmentId": "env", "isSub": true, "environmentRoleId": "devEnvRole",
			"upgradedCrypto-2.1.0": true}),
		"blockEnv": obj(map[string]any{"type": "environment", "id": "blockEnv",
			"envParentId": "block", "environmentRoleId": "devEnvRole",
			"envUpdatedAt": 50, "upgradedCrypto-2.1.0": true}),
		"server": obj(map[string]any{"type": "server", "id": "server", "appId": "app",
			"environmentId": "env", "name": "srv"}),
		"localKey": obj(map[string]any{"type": "localKey", "id": "localKey", "appId": "app",
			"environmentId": "env", "userId": "owner", "deviceId": "dev"}),
		"geServer": obj(map[string]any{"type": "generatedEnvkey", "id": "geServer",
			"keyableParentId": "server", "keyableParentType": "server", "appId": "app",
			"environmentId": "env", "envkeyIdPart": "partserver"}),
		"geLocal": obj(map[string]any{"type": "generatedEnvkey", "id": "geLocal",
			"keyableParentId": "localKey", "keyableParentType": "localKey", "appId": "app",
			"environmentId": "env", "envkeyIdPart": "partlocal"}),
		"owner": obj(map[string]any{"type": "orgUser", "id": "owner", "orgRoleId": "ownerRole",
			"isCreator": true, "inviteAcceptedAt": 1}),
		"basic": obj(map[string]any{"type": "orgUser", "id": "basic", "orgRoleId": "basicRole",
			"inviteAcceptedAt": 1}),
		"grantBasic": obj(map[string]any{"type": "appUserGrant", "id": "grantBasic",
			"appId": "app", "userId": "basic", "appRoleId": "readOnlyRole"}),
	}
}

func envActionContext(userID string, withDevice bool) *api.Context {
	c := &api.Context{
		Ctx: context.Background(),
		Now: 1000,
		Auth: &auth.Context{
			Type: "tokenAuthContext",
			Org:  obj(map[string]any{"type": "org", "id": "org"}),
			User: obj(map[string]any{"type": "orgUser", "id": userID}),
		},
		Action: &api.Action{Type: "envkey/api/TEST"},
	}
	if withDevice {
		c.Auth.OrgUserDevice = obj(map[string]any{"type": "orgUserDevice", "id": "dev"})
	}
	return c
}

func assertUnauthorized(t *testing.T, err error) {
	t.Helper()
	var apiErr *api.Error
	if !errors.As(err, &apiErr) || apiErr.Status != 403 {
		t.Fatalf("err = %v, want 403", err)
	}
}

func TestDeleteEnvironmentActions(t *testing.T) {
	g := envActionGraph()
	c := envActionContext("owner", true)
	payload := json.RawMessage(`{"id":"env"}`)
	if err := DeleteEnvironment.Authorize(c, payload, g); err != nil {
		t.Fatal(err)
	}
	res, err := DeleteEnvironment.Update(c, payload, g, c.Now)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"env", "sub", "server", "localKey", "geServer", "geLocal"} {
		if g[id] == nil || g[id].DeletedAt == nil || *g[id].DeletedAt != c.Now {
			t.Errorf("%s not soft-deleted: %+v", id, g[id])
		}
	}
	wantScopes := []string{
		"encryptedBlobs|org|env|app|env",
		"encryptedBlobs|org|changeset|app|env",
		"encryptedKeys|org|env|app|env",
		"encryptedKeys|org|changeset|app|env",
	}
	for _, want := range wantScopes {
		found := false
		for _, s := range res.Items.HardDeleteScopes {
			joined := s.Pkey
			if s.Scope != "" {
				joined += "|" + s.Scope
			}
			if joined == want {
				found = true
			}
		}
		if !found {
			t.Errorf("missing hard-delete scope %s in %+v", want, res.Items.HardDeleteScopes)
		}
	}
	if len(res.ClearEnvkeySockets) != 2 {
		t.Fatalf("clear envkey sockets = %+v, want 2", res.ClearEnvkeySockets)
	}
	if len(res.LogTargets) == 0 || res.LogTargets[0] != "app" {
		t.Fatalf("log targets = %v", res.LogTargets)
	}

	// denied role
	g2 := envActionGraph()
	denied := envActionContext("basic", false)
	if err := DeleteEnvironment.Authorize(denied, payload, g2); err == nil {
		t.Fatal("read-only user delete authorized")
	} else {
		assertUnauthorized(t, err)
	}
}

func TestUpdateEnvironmentSettingsHandler(t *testing.T) {
	g := envActionGraph()
	c := envActionContext("owner", false)
	payload := json.RawMessage(`{"id":"env","settings":{"requireLockout":true}}`)
	if err := UpdateEnvironmentSettings.Authorize(c, payload, g); err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateEnvironmentSettings.Update(c, payload, g, c.Now); err != nil {
		t.Fatal(err)
	}
	settings, _ := g["env"].Body["settings"].(map[string]any)
	if settings["requireLockout"] != true || g["env"].Body["updatedAt"] != int64(c.Now) {
		t.Fatalf("updated env = %+v", g["env"].Body)
	}
	denied := envActionContext("basic", false)
	if err := UpdateEnvironmentSettings.Authorize(denied, payload, g); err == nil {
		t.Fatal("read-only user settings update authorized")
	} else {
		assertUnauthorized(t, err)
	}
	subPayload := json.RawMessage(`{"id":"sub","settings":{}}`)
	if err := UpdateEnvironmentSettings.Authorize(c, subPayload, g); err == nil {
		t.Fatal("sub-environment settings update authorized")
	}
	// Block environment requires the org blocks_manage_environments permission.
	blockPayload := json.RawMessage(`{"id":"blockEnv","settings":{"requireLockout":false}}`)
	if err := UpdateEnvironmentSettings.Authorize(c, blockPayload, g); err != nil {
		t.Fatalf("owner block settings authorized: %v", err)
	}
	if _, err := UpdateEnvironmentSettings.Update(c, blockPayload, g, c.Now+1); err != nil {
		t.Fatal(err)
	}
	if bodyBoolOf(g["blockEnv"], "isSub") || g["blockEnv"].Body["updatedAt"] != int64(c.Now+1) {
		t.Fatalf("block env not updated: %+v", g["blockEnv"].Body)
	}
}

func TestVariableGroupHandlers(t *testing.T) {
	g := envActionGraph()
	c := envActionContext("owner", false)
	create := json.RawMessage(`{"envParentId":"app","name":"Group A"}`)
	if err := CreateVariableGroup.Authorize(c, create, g); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateVariableGroup.Update(c, create, g, c.Now); err != nil {
		t.Fatal(err)
	}
	var groupID string
	for id, o := range g {
		if o.Body["type"] == "variableGroup" {
			groupID = id
		}
	}
	if groupID == "" || g[groupID].Body["name"] != "Group A" {
		t.Fatalf("variable group not created: id=%q graph=%v", groupID, g[groupID])
	}
	del := json.RawMessage(`{"id":"` + groupID + `"}`)
	if err := DeleteVariableGroup.Authorize(c, del, g); err != nil {
		t.Fatal(err)
	}
	if _, err := DeleteVariableGroup.Update(c, del, g, c.Now); err != nil {
		t.Fatal(err)
	}
	if g[groupID].DeletedAt == nil || *g[groupID].DeletedAt != c.Now {
		t.Fatalf("variable group not soft-deleted: %+v", g[groupID])
	}
	denied := envActionContext("basic", false)
	if err := CreateVariableGroup.Authorize(denied, create, g); err == nil {
		t.Fatal("read-only user create variable group authorized")
	} else {
		assertUnauthorized(t, err)
	}
}

func TestDeleteServerHandler(t *testing.T) {
	g := envActionGraph()
	c := envActionContext("owner", false)
	payload := json.RawMessage(`{"id":"server"}`)
	if err := DeleteServer.Authorize(c, payload, g); err != nil {
		t.Fatal(err)
	}
	res, err := DeleteServer.Update(c, payload, g, c.Now)
	if err != nil {
		t.Fatal(err)
	}
	if g["server"].DeletedAt == nil || g["geServer"].DeletedAt == nil {
		t.Fatal("server or generated envkey not soft-deleted")
	}
	if len(res.ClearEnvkeySockets) != 1 || res.ClearEnvkeySockets[0].GeneratedEnvkeyID != "geServer" {
		t.Fatalf("clear sockets = %+v", res.ClearEnvkeySockets)
	}
	found := false
	for _, s := range res.Items.HardDeleteScopes {
		if s.Pkey == "envkey|partserver" {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing envkey hard-delete scope: %+v", res.Items.HardDeleteScopes)
	}
	if count, _ := g["org"].Body["serverEnvkeyCount"].(int64); count != 0 {
		t.Fatalf("serverEnvkeyCount = %v, want 0", g["org"].Body["serverEnvkeyCount"])
	}

	g2 := envActionGraph()
	delete(g2, "geServer")
	res2, err := DeleteServer.Update(c, payload, g2, c.Now)
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.ClearEnvkeySockets) != 0 || len(res2.Items.HardDeleteScopes) != 0 {
		t.Fatalf("server without envkey produced cleanup: %+v", res2)
	}
	denied := envActionContext("basic", false)
	if err := DeleteServer.Authorize(denied, payload, envActionGraph()); err == nil {
		t.Fatal("read-only user delete server authorized")
	} else {
		assertUnauthorized(t, err)
	}
}

func TestRevokeKeyHandler(t *testing.T) {
	g := envActionGraph()
	c := envActionContext("owner", false)
	payload := json.RawMessage(`{"id":"geServer"}`)
	if err := RevokeKey.Authorize(c, payload, g); err != nil {
		t.Fatal(err)
	}
	res, err := RevokeKey.Update(c, payload, g, c.Now)
	if err != nil {
		t.Fatal(err)
	}
	if g["geServer"].DeletedAt == nil {
		t.Fatal("generated envkey not soft-deleted")
	}
	if len(res.ClearEnvkeySockets) != 1 || res.ClearEnvkeySockets[0].GeneratedEnvkeyID != "geServer" {
		t.Fatalf("clear sockets = %+v", res.ClearEnvkeySockets)
	}
	if len(res.Items.HardDeleteScopes) != 1 || res.Items.HardDeleteScopes[0].Pkey != "envkey|partserver" {
		t.Fatalf("hard-delete scopes = %+v", res.Items.HardDeleteScopes)
	}
	if len(res.LogTargets) != 4 || res.LogTargets[0] != "geServer" || res.LogTargets[1] != "server" {
		t.Fatalf("log targets = %v", res.LogTargets)
	}
	denied := envActionContext("basic", false)
	if err := RevokeKey.Authorize(denied, payload, envActionGraph()); err == nil {
		t.Fatal("read-only user revoke key authorized")
	} else {
		assertUnauthorized(t, err)
	}
	if err := RevokeKey.Authorize(c, json.RawMessage(`{"id":"missing"}`), envActionGraph()); err == nil {
		t.Fatal("missing key authorized")
	}
}

func TestReencryptEnvsHandler(t *testing.T) {
	g := envActionGraph()
	g["app"].Body["localsReencryptionRequiredAt"] = map[string]any{"owner": int64(5)}
	c := envActionContext("owner", true)
	payload := json.RawMessage(`{"blobs":{"app":{"environments":{"env":{"env":{"data":"e","nonce":"n"},"meta":{"data":"m","nonce":"n"},"inherits":{"data":"i","nonce":"n"}}},"locals":{"owner":{"env":{"data":"le","nonce":"n"},"meta":{"data":"lm","nonce":"n"}}}}}}`)
	res, err := ReencryptEnvs.Update(c, payload, g, c.Now)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := g["env"].Body["reencryptionRequiredAt"]; ok {
		t.Fatal("environment reencryptionRequiredAt not cleared")
	}
	if g["env"].Body["updatedAt"] != int64(c.Now) || g["env"].Body["encryptedById"] != "dev" {
		t.Fatalf("environment not stamped: %+v", g["env"].Body)
	}
	flags, _ := g["app"].Body["localsReencryptionRequiredAt"].(map[string]any)
	if _, ok := flags["owner"]; ok {
		t.Fatalf("locals reencryption flag not cleared: %+v", flags)
	}
	if g["app"].Body["updatedAt"] != int64(c.Now) {
		t.Fatalf("app not stamped: %+v", g["app"].Body)
	}
	if res.LogTargets == nil || len(res.LogTargets) != 0 {
		t.Fatalf("log targets = %#v, want explicit empty", res.LogTargets)
	}
}
