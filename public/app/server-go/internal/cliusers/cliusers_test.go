package cliusers

import (
	"testing"

	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
)

func TestCanCreateRejectsOrgRoleWithoutCliUsers(t *testing.T) {
	g := map[string]*db.Object{
		"current": {Body: map[string]any{"type": "orgUser", "id": "current",
			"orgRoleId": "adminRole"}},
		"adminRole": {Body: map[string]any{"type": "orgRole", "id": "adminRole",
			"permissions":          []any{"org_manage_cli_users"},
			"canInviteAllOrgRoles": true}},
		"ownerRole": {Body: map[string]any{"type": "orgRole", "id": "ownerRole",
			"canHaveCliUsers": false}},
	}
	p := createPayload{OrgRoleId: "ownerRole"}
	if canCreate(graph.NewCtx(g), g, "current", p) {
		t.Fatal("canCreate accepted an org role with canHaveCliUsers=false")
	}
}
