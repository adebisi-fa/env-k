package graph

import (
	"testing"

	"github.com/envkey/envkey/public/app/server-go/internal/db"
)

func o(body map[string]any) *db.Object { return &db.Object{Body: body} }

func TestGetAppRoleForUserOrInvitee(t *testing.T) {
	g := map[string]*db.Object{
		"org":       o(map[string]any{"type": "org", "id": "org"}),
		"ownerRole": o(map[string]any{"type": "orgRole", "id": "ownerRole", "autoAppRoleId": "devRole"}),
		"basicRole": o(map[string]any{"type": "orgRole", "id": "basicRole"}),
		"devRole":   o(map[string]any{"type": "appRole", "id": "devRole", "isDefault": true, "defaultName": "Developer"}),
		"app":       o(map[string]any{"type": "app", "id": "app"}),
		"owner":     o(map[string]any{"type": "orgUser", "id": "owner", "orgRoleId": "ownerRole"}),
		"basic":     o(map[string]any{"type": "orgUser", "id": "basic", "orgRoleId": "basicRole"}),
		"grant":     o(map[string]any{"type": "appUserGrant", "id": "grant", "userId": "basic", "appId": "app", "appRoleId": "devRole"}),
	}
	grants := AppUserGrantsByComposite(g)

	// owner: autoAppRoleId → devRole
	if r := GetAppRoleForUserOrInvitee(g, grants, "app", "owner"); bodyStr(r, "id") != "devRole" {
		t.Errorf("owner app role = %v, want devRole", r)
	}
	// basic with grant → devRole
	if r := GetAppRoleForUserOrInvitee(g, grants, "app", "basic"); bodyStr(r, "id") != "devRole" {
		t.Errorf("basic app role = %v, want devRole", r)
	}
	// basic without grant → nil
	delete(g, "grant")
	if r := GetAppRoleForUserOrInvitee(g, AppUserGrantsByComposite(g), "app", "basic"); r != nil {
		t.Errorf("basic without grant should be nil, got %v", r)
	}
}

func TestGetEnvParentPermissions(t *testing.T) {
	g := map[string]*db.Object{
		"ownerRole": o(map[string]any{"type": "orgRole", "id": "ownerRole", "autoAppRoleId": "devRole"}),
		"devRole":   o(map[string]any{"type": "appRole", "id": "devRole", "isDefault": true, "defaultName": "Developer"}),
		"app":       o(map[string]any{"type": "app", "id": "app"}),
		"owner":     o(map[string]any{"type": "orgUser", "id": "owner", "orgRoleId": "ownerRole"}),
	}
	grants := AppUserGrantsByComposite(g)
	perms := GetEnvParentPermissions(g, grants, "app", "owner")
	if !perms["app_read"] {
		t.Errorf("owner on app should have app_read, got %v", perms)
	}
	if perms["app_manage_servers"] { // Developer lacks this
		t.Errorf("Developer should not have app_manage_servers")
	}
	// non-app envParent → empty
	if len(GetEnvParentPermissions(g, grants, "owner", "owner")) != 0 {
		t.Error("non-app envParent should be empty")
	}
}
