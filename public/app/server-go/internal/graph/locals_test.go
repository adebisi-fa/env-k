package graph

import (
	"testing"

	"github.com/envkey/envkey/public/app/server-go/internal/db"
)

func TestClearOrphanedLocals(t *testing.T) {
	g := map[string]*db.Object{
		"org": o(map[string]any{"type": "org", "id": "org"}),
		"ownerRole": o(map[string]any{"type": "orgRole", "id": "ownerRole",
			"isDefault": true, "defaultName": "Org Owner", "autoAppRoleId": "adminRole"}),
		"basicRole": o(map[string]any{"type": "orgRole", "id": "basicRole",
			"isDefault": true, "defaultName": "Basic User"}),
		"adminRole": o(map[string]any{"type": "appRole", "id": "adminRole",
			"isDefault": true, "defaultName": "Admin"}),
		"app": o(map[string]any{"type": "app", "id": "app",
			"localsUpdatedAtByUserId": map[string]any{"basic": 1, "owner": 1},
			"localsEncryptedBy":       map[string]any{"basic": "b", "owner": "o"}}),
		"basic": o(map[string]any{"type": "orgUser", "id": "basic", "orgRoleId": "basicRole"}),
		"owner": o(map[string]any{"type": "orgUser", "id": "owner", "orgRoleId": "ownerRole"}),
	}
	c := NewCtx(g)
	c.ClearOrphanedLocals(100)
	parent := g["app"]
	if _, ok := parent.Body["localsUpdatedAtByUserId"].(map[string]any)["basic"]; ok {
		t.Error("basic user's local-override entry was kept")
	}
	if _, ok := parent.Body["localsUpdatedAtByUserId"].(map[string]any)["owner"]; !ok {
		t.Error("owner's local-override entry was cleared")
	}
}
