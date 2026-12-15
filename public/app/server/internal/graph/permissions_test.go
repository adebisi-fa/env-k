package graph

import (
	"testing"

	"github.com/envkey/envkey/public/app/server/internal/db"
)

func o(body map[string]any) *db.Object { return &db.Object{Body: body} }

func graphFixture() *Ctx {
	g := map[string]*db.Object{
		"org": o(map[string]any{"type": "org", "id": "org"}),
		"ownerRole": o(map[string]any{"type": "orgRole", "id": "ownerRole", "isDefault": true,
			"defaultName": "Org Owner", "autoAppRoleId": "adminRole"}),
		"basicRole": o(map[string]any{"type": "orgRole", "id": "basicRole", "isDefault": true,
			"defaultName": "Basic User"}),
		"adminRole": o(map[string]any{"type": "appRole", "id": "adminRole", "isDefault": true,
			"defaultName": "Admin", "hasFullEnvironmentPermissions": true}),
		"devRole": o(map[string]any{"type": "appRole", "id": "devRole", "isDefault": true,
			"defaultName": "Developer"}),
		"customRole": o(map[string]any{"type": "appRole", "id": "customRole",
			"permissions": []any{"app_read"}}),
		"devEnvRole": o(map[string]any{"type": "environmentRole", "id": "devEnvRole",
			"isDefault": true, "defaultName": "Development"}),
		"prodEnvRole": o(map[string]any{"type": "environmentRole", "id": "prodEnvRole",
			"isDefault": true, "defaultName": "Production"}),
		"customEnvRole": o(map[string]any{"type": "environmentRole", "id": "customEnvRole"}),
		"arer": o(map[string]any{"type": "appRoleEnvironmentRole", "id": "arer",
			"appRoleId": "customRole", "environmentRoleId": "customEnvRole",
			"permissions": []any{"write"}}),
		"appA":   o(map[string]any{"type": "app", "id": "appA"}),
		"blockB": o(map[string]any{"type": "block", "id": "blockB"}),
		"blockC": o(map[string]any{"type": "block", "id": "blockC"}),
		"appBlock": o(map[string]any{"type": "appBlock", "id": "appBlock",
			"appId": "appA", "blockId": "blockB"}),
		"e1": o(map[string]any{"type": "environment", "id": "e1", "envParentId": "appA",
			"environmentRoleId": "devEnvRole"}),
		"e2": o(map[string]any{"type": "environment", "id": "e2", "envParentId": "appA",
			"environmentRoleId": "prodEnvRole"}),
		"s1": o(map[string]any{"type": "environment", "id": "s1", "envParentId": "appA",
			"environmentRoleId": "devEnvRole", "isSub": true}),
		"e3": o(map[string]any{"type": "environment", "id": "e3", "envParentId": "blockB",
			"environmentRoleId": "devEnvRole"}),
		"e4": o(map[string]any{"type": "environment", "id": "e4", "envParentId": "blockB",
			"environmentRoleId": "customEnvRole"}),
		"owner":    o(map[string]any{"type": "orgUser", "id": "owner", "orgRoleId": "ownerRole"}),
		"basic":    o(map[string]any{"type": "orgUser", "id": "basic", "orgRoleId": "basicRole"}),
		"stranger": o(map[string]any{"type": "orgUser", "id": "stranger", "orgRoleId": "basicRole"}),
		"grant": o(map[string]any{"type": "appUserGrant", "id": "grant",
			"userId": "basic", "appId": "appA", "appRoleId": "devRole"}),
	}
	return NewCtx(g)
}

func ids(objs []*db.Object) []string {
	var out []string
	for _, o := range objs {
		out = append(out, bodyStr(o, "id"))
	}
	return out
}

func TestAppRoleForUser(t *testing.T) {
	c := graphFixture()
	if got := bodyStr(c.AppRoleForUser("appA", "owner"), "id"); got != "adminRole" {
		t.Errorf("owner app role = %q, want adminRole (autoAppRoleId)", got)
	}
	if got := bodyStr(c.AppRoleForUser("appA", "basic"), "id"); got != "devRole" {
		t.Errorf("basic app role = %q, want devRole (grant)", got)
	}
	if r := c.AppRoleForUser("appA", "stranger"); r != nil {
		t.Errorf("stranger should have no app role, got %v", bodyStr(r, "id"))
	}
}

func TestEnvParentPermissions(t *testing.T) {
	c := graphFixture()
	if !c.EnvParentPermissions("appA", "owner")["app_manage_firewall"] {
		t.Error("owner should have all app permissions on appA")
	}
	basic := c.EnvParentPermissions("appA", "basic")
	if !basic["app_read"] || basic["app_manage_blocks"] {
		t.Errorf("basic (Developer) = %v", basic)
	}
	if len(c.EnvParentPermissions("appA", "stranger")) != 0 {
		t.Error("stranger should have no app permissions")
	}
	// block: intersection over the one connected app (appA)
	if !c.EnvParentPermissions("blockB", "basic")["app_read"] {
		t.Error("basic should inherit appA permissions through blockB")
	}
	if len(c.EnvParentPermissions("blockB", "stranger")) != 0 {
		t.Error("stranger should have no block permissions")
	}
}

func TestAppRoleEnvironmentRolePermissions(t *testing.T) {
	c := graphFixture()
	if len(c.AppRoleEnvironmentRolePermissions("adminRole", "prodEnvRole")) !=
		len(c.AppRoleEnvironmentRolePermissions("adminRole", "devEnvRole")) {
		t.Error("full-permission app role should return the same set for any env role")
	}
	if !toSet(c.AppRoleEnvironmentRolePermissions("devRole", "devEnvRole"))["write"] {
		t.Error("Developer/Development should include write")
	}
	if toSet(c.AppRoleEnvironmentRolePermissions("devRole", "prodEnvRole"))["write"] {
		t.Error("Developer/Production should be meta-only")
	}
	custom := toSet(c.AppRoleEnvironmentRolePermissions("customRole", "customEnvRole"))
	if !custom["write"] || !custom["read_inherits"] || len(custom) != 2 {
		t.Errorf("custom join row = %v, want write + read_inherits", custom)
	}
}

func TestEnvironmentPermissions(t *testing.T) {
	c := graphFixture()

	dev := c.EnvironmentPermissions("e1", "basic")
	if !dev["write"] || !dev["read"] || dev["write_branches"] {
		t.Errorf("Developer on Development env = %v", dev)
	}

	prod := c.EnvironmentPermissions("e2", "basic")
	if len(prod) != 4 || !prod["read_meta"] || prod["read"] {
		t.Errorf("Developer on Production env = %v, want meta-only", prod)
	}

	// sub-environment: write is dropped without write_branches, branches map back
	sub := c.EnvironmentPermissions("s1", "basic")
	if sub["write"] || !sub["read"] || !sub["read_meta"] || !sub["read_history"] {
		t.Errorf("sub-env (Developer/Development) = %v", sub)
	}

	if full := c.EnvironmentPermissions("e2", "owner"); !full["write_branches"] {
		t.Error("Admin app role should have full env permissions on a prod env")
	}

	// block env, blocks_write_envs_permitted: e3 mirrors appA/e1 through the
	// connection, so basic inherits it. e4 has no appA counterpart, so the
	// connected-app reduce never runs and returns its initial value — all write
	// permissions. Verified against the TS (getEnvironmentPermissions), quirk and
	// all: the parity gate is the TS output, not what the rule "should" be.
	if perms := c.EnvironmentPermissions("e3", "basic"); !perms["write"] {
		t.Errorf("block env e3 for basic = %v, want the appA/dev env permissions", perms)
	}
	if perms := c.EnvironmentPermissions("e4", "basic"); !perms["write"] || !perms["write_branches"] || len(perms) != 2 {
		t.Errorf("block env e4 for basic = %v, want write + write_branches", perms)
	}
	if perms := c.EnvironmentPermissions("e3", "stranger"); len(perms) != 0 {
		t.Errorf("block env e3 for stranger = %v, want empty", perms)
	}
	if perms := c.EnvironmentPermissions("e4", "stranger"); len(perms) != 2 {
		t.Errorf("block env e4 for stranger = %v, want the unmatched-env write pair", perms)
	}
	// Org Owner has blocks_write_envs_all → everything on any block env
	if perms := c.EnvironmentPermissions("e4", "owner"); !perms["write_branches"] {
		t.Errorf("owner on block env = %v, want all permissions", perms)
	}
}

func TestGroupAppRoleAndBlockConnections(t *testing.T) {
	g := map[string]*db.Object{
		"basicRole": o(map[string]any{"type": "orgRole", "id": "basicRole", "isDefault": true, "defaultName": "Basic User"}),
		"devRole": o(map[string]any{"type": "appRole", "id": "devRole", "isDefault": true,
			"defaultName": "Developer", "permissions": []any{"app_read", "app_manage_blocks"}}),
		"appA":     o(map[string]any{"type": "app", "id": "appA"}),
		"blockB":   o(map[string]any{"type": "block", "id": "blockB"}),
		"appGrp":   o(map[string]any{"type": "group", "id": "appGrp", "objectType": "app"}),
		"userGrp":  o(map[string]any{"type": "group", "id": "userGrp", "objectType": "orgUser"}),
		"blockGrp": o(map[string]any{"type": "group", "id": "blockGrp", "objectType": "block"}),
		"mApp": o(map[string]any{"type": "groupMembership", "id": "mApp",
			"groupId": "appGrp", "objectId": "appA"}),
		"mUser": o(map[string]any{"type": "groupMembership", "id": "mUser",
			"groupId": "userGrp", "objectId": "basic"}),
		"mBlock": o(map[string]any{"type": "groupMembership", "id": "mBlock",
			"groupId": "blockGrp", "objectId": "blockB"}),
		"aug": o(map[string]any{"type": "appGroupUserGroup", "id": "aug",
			"appGroupId": "appGrp", "userGroupId": "userGrp", "appRoleId": "devRole"}),
		"abg": o(map[string]any{"type": "appGroupBlockGroup", "id": "abg",
			"appGroupId": "appGrp", "blockGroupId": "blockGrp"}),
		"basic": o(map[string]any{"type": "orgUser", "id": "basic", "orgRoleId": "basicRole"}),
	}
	c := NewCtx(g)
	if got := bodyStr(c.AppRoleForUser("appA", "basic"), "id"); got != "devRole" {
		t.Fatalf("group app role = %q, want devRole", got)
	}
	if got := ids(c.ConnectedBlocksForApp("appA")); len(got) != 1 || got[0] != "blockB" {
		t.Fatalf("connected blocks = %v, want blockB", got)
	}
	if got := ids(c.ConnectedAppsForBlock("blockB")); len(got) != 1 || got[0] != "appA" {
		t.Fatalf("connected apps = %v, want appA", got)
	}
	if perms := c.EnvParentPermissions("blockB", "basic"); !perms["app_read"] {
		t.Fatalf("basic block permissions via groups = %v", perms)
	}
}

func TestPermittedBlocksForUser(t *testing.T) {
	c := graphFixture()
	if got := ids(c.PermittedBlocksForUser("owner")); len(got) != 2 {
		t.Errorf("owner blocks = %v, want both (blocks_read_all)", got)
	}
	// basic sees blockB through the appA connection; blockC has no connection and
	// no environments, so only blocks_read_all reaches it.
	basic := ids(c.PermittedBlocksForUser("basic"))
	if len(basic) != 1 || basic[0] != "blockB" {
		t.Errorf("basic blocks = %v, want blockB via the appA connection", basic)
	}
	// stranger reaches blockB only through the e4 unmatched-environment quirk (see
	// TestEnvironmentPermissions); blockC stays hidden.
	stranger := ids(c.PermittedBlocksForUser("stranger"))
	if len(stranger) != 1 || stranger[0] != "blockB" {
		t.Errorf("stranger blocks = %v, want blockB (e4 quirk)", stranger)
	}
}
