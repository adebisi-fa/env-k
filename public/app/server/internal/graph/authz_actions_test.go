package graph

import (
	"testing"

	"github.com/envkey/envkey/public/app/server/internal/db"
)

func authzActionsFixture() *Ctx {
	g := map[string]*db.Object{
		"org":   o(map[string]any{"type": "org", "id": "org"}),
		"app":   o(map[string]any{"type": "app", "id": "app"}),
		"block": o(map[string]any{"type": "block", "id": "block"}),
		"appBlock": o(map[string]any{"type": "appBlock", "id": "appBlock",
			"appId": "app", "blockId": "block"}),
		"ownerRole": o(map[string]any{"type": "orgRole", "id": "ownerRole",
			"isDefault": true, "defaultName": "Org Owner", "autoAppRoleId": "fullAppRole"}),
		"adminRole": o(map[string]any{"type": "orgRole", "id": "adminRole",
			"isDefault": true, "defaultName": "Org Admin"}),
		"basicRole": o(map[string]any{"type": "orgRole", "id": "basicRole",
			"isDefault": true, "defaultName": "Basic User"}),
		"fullAppRole": o(map[string]any{"type": "appRole", "id": "fullAppRole",
			"isDefault": true, "defaultName": "Admin", "hasFullEnvironmentPermissions": true}),
		"envManagerRole": o(map[string]any{"type": "appRole", "id": "envManagerRole",
			"hasFullEnvironmentPermissions": true,
			"permissions":                   []any{"app_read", "app_manage_environments", "app_manage_servers", "app_manage_local_keys"}}),
		"readOnlyRole": o(map[string]any{"type": "appRole", "id": "readOnlyRole",
			"permissions": []any{"app_read"}}),
		"devEnvRole": o(map[string]any{"type": "environmentRole", "id": "devEnvRole",
			"isDefault": true, "defaultName": "Development"}),
		"e1": o(map[string]any{"type": "environment", "id": "e1", "envParentId": "app",
			"environmentRoleId": "devEnvRole", "upgradedCrypto-2.1.0": true}),
		"sub": o(map[string]any{"type": "environment", "id": "sub", "envParentId": "app",
			"parentEnvironmentId": "e1", "isSub": true, "environmentRoleId": "devEnvRole",
			"upgradedCrypto-2.1.0": true}),
		"be1": o(map[string]any{"type": "environment", "id": "be1", "envParentId": "block",
			"environmentRoleId": "devEnvRole", "upgradedCrypto-2.1.0": true}),
		"server": o(map[string]any{"type": "server", "id": "server", "appId": "app",
			"environmentId": "e1", "name": "srv"}),
		"localKey": o(map[string]any{"type": "localKey", "id": "localKey", "appId": "app",
			"environmentId": "e1", "userId": "envManager", "deviceId": "dev-1"}),
		"geServer": o(map[string]any{"type": "generatedEnvkey", "id": "geServer",
			"keyableParentId": "server", "keyableParentType": "server", "appId": "app",
			"environmentId": "e1", "envkeyIdPart": "abcdef"}),
		"geLocal": o(map[string]any{"type": "generatedEnvkey", "id": "geLocal",
			"keyableParentId": "localKey", "keyableParentType": "localKey", "appId": "app",
			"environmentId": "e1", "envkeyIdPart": "ghijkl"}),
		"owner": o(map[string]any{"type": "orgUser", "id": "owner", "orgRoleId": "ownerRole",
			"isCreator": true, "inviteAcceptedAt": 1}),
		"admin": o(map[string]any{"type": "orgUser", "id": "admin", "orgRoleId": "adminRole",
			"inviteAcceptedAt": 1}),
		"basic": o(map[string]any{"type": "orgUser", "id": "basic", "orgRoleId": "basicRole",
			"inviteAcceptedAt": 1}),
		"envManager": o(map[string]any{"type": "orgUser", "id": "envManager", "orgRoleId": "basicRole",
			"inviteAcceptedAt": 1}),
		"grantEnvManager": o(map[string]any{"type": "appUserGrant", "id": "grantEnvManager",
			"appId": "app", "userId": "envManager", "appRoleId": "envManagerRole"}),
		"grantBasicRead": o(map[string]any{"type": "appUserGrant", "id": "grantBasicRead",
			"appId": "app", "userId": "basic", "appRoleId": "readOnlyRole"}),
		"ownerDevice": o(map[string]any{"type": "orgUserDevice", "id": "ownerDevice",
			"userId": "owner", "name": "dev"}),
		"targetDevice": o(map[string]any{"type": "orgUserDevice", "id": "targetDevice",
			"userId": "owner", "name": "target"}),
	}
	return NewCtx(g)
}

func TestCanDeleteEnvironment(t *testing.T) {
	c := authzActionsFixture()
	if !c.CanDeleteEnvironment("owner", "e1") {
		t.Fatal("owner cannot delete base environment")
	}
	if c.CanDeleteEnvironment("basic", "e1") {
		t.Fatal("read-only user must not delete base environment")
	}
	if !c.CanDeleteEnvironment("envManager", "e1") {
		t.Fatal("envManager with app_manage_environments should delete base environment")
	}
	if !c.CanDeleteEnvironment("owner", "sub") {
		t.Fatal("owner cannot delete sub-environment")
	}
	if c.CanDeleteEnvironment("owner", "missing") {
		t.Fatal("missing environment must be denied")
	}
}

func TestCanUpdateEnvironmentSettings(t *testing.T) {
	c := authzActionsFixture()
	if !c.CanUpdateEnvironmentSettings("owner", "e1") {
		t.Fatal("owner cannot update app environment settings")
	}
	if !c.CanUpdateEnvironmentSettings("envManager", "e1") {
		t.Fatal("envManager cannot update app environment settings")
	}
	if c.CanUpdateEnvironmentSettings("basic", "e1") {
		t.Fatal("read-only user must not update environment settings")
	}
	if c.CanUpdateEnvironmentSettings("owner", "sub") {
		t.Fatal("sub-environment settings must be rejected")
	}
	if !c.CanUpdateEnvironmentSettings("owner", "be1") {
		t.Fatal("owner should update block environment settings via org permission")
	}
}

func TestCanCreateOrDeleteVariableGroup(t *testing.T) {
	c := authzActionsFixture()
	if !c.CanCreateOrDeleteVariableGroup("owner", "app", "") {
		t.Fatal("owner cannot manage app variable groups")
	}
	if !c.CanCreateOrDeleteVariableGroup("envManager", "app", "sub") {
		t.Fatal("envManager cannot manage sub-environment variable groups")
	}
	if c.CanCreateOrDeleteVariableGroup("basic", "app", "") {
		t.Fatal("read-only user must not manage app variable groups")
	}
	if !c.CanCreateOrDeleteVariableGroup("owner", "block", "") {
		t.Fatal("owner should manage block variable groups")
	}
	if c.CanCreateOrDeleteVariableGroup("owner", "missing", "") {
		t.Fatal("missing env parent must be denied")
	}
}

func TestCanDeleteServerAndRevokeKey(t *testing.T) {
	c := authzActionsFixture()
	if !c.CanDeleteServer("owner", "server") {
		t.Fatal("owner cannot delete server")
	}
	if !c.CanDeleteServer("envManager", "server") {
		t.Fatal("envManager with app_manage_servers cannot delete server")
	}
	if c.CanDeleteServer("basic", "server") {
		t.Fatal("read-only user must not delete server")
	}
	if !c.CanRevokeKey("owner", "geServer") {
		t.Fatal("owner cannot revoke server key")
	}
	if !c.CanRevokeKey("envManager", "geLocal") {
		t.Fatal("envManager cannot revoke local key")
	}
	if c.CanRevokeKey("basic", "geServer") {
		t.Fatal("read-only user must not revoke key")
	}
	if c.CanRevokeKey("owner", "gone") {
		t.Fatal("missing generated key must be denied")
	}
}

func TestCanRevokeTrustedUserPubkey(t *testing.T) {
	c := authzActionsFixture()
	if !c.CanRevokeTrustedUserPubkey("owner", "targetDevice") {
		t.Fatal("owner cannot revoke unused trusted device pubkey")
	}
	if !c.CanRevokeTrustedUserPubkey("admin", "targetDevice") {
		t.Fatal("org admin cannot revoke unused trusted device pubkey")
	}
	if c.CanRevokeTrustedUserPubkey("basic", "targetDevice") {
		t.Fatal("basic user must not revoke trusted pubkey")
	}
	c.G["targetDeviceUsed"] = o(map[string]any{"type": "orgUserDevice", "id": "targetDeviceUsed",
		"userId": "owner"})
	c.G["e1"].Body["encryptedById"] = "targetDeviceUsed"
	if c.CanRevokeTrustedUserPubkey("owner", "targetDeviceUsed") {
		t.Fatal("device with encrypted env material must not be revocable")
	}
}
