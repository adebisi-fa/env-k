package graph

import (
	"testing"

	"github.com/envkey/envkey/public/app/server-go/internal/db"
)

func obj(typ, id string) *db.Object {
	return &db.Object{Body: map[string]any{"type": typ, "id": id}}
}

func TestGraphTypes(t *testing.T) {
	g := map[string]*db.Object{
		"o1":  obj("org", "o1"),
		"u1":  obj("orgUser", "u1"),
		"u2":  obj("orgUser", "u2"),
		"a1":  obj("app", "a1"),
		"er":  obj("environmentRole", "er"),
		"er2": obj("appRoleEnvironmentRole", "er2"),
		"x":   {Body: map[string]any{}}, // no type → skipped
	}
	bt := GraphTypes(g)
	checks := map[string]int{"orgs": 1, "orgUsers": 2, "apps": 1, "environmentRoles": 1, "appRoleEnvironmentRoles": 1}
	for k, want := range checks {
		if len(bt[k]) != want {
			t.Errorf("group %q = %d, want %d", k, len(bt[k]), want)
		}
	}
	if bt.Org() == nil || bt.Org().Body["id"] != "o1" {
		t.Error("Org() should return the org object")
	}
	if ids := bt.IDs("orgUsers"); len(ids) != 2 {
		t.Errorf("orgUser ids = %v", ids)
	}
}
