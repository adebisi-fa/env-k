package rbac

import "testing"

func ptr(s string) *string { return &s }

func TestGetOrgPermissionsDefaultRoles(t *testing.T) {
	graph := map[string]OrgRole{
		"basic": {Type: "orgRole", IsDefault: true, DefaultName: "Basic User"},
		"admin": {Type: "orgRole", IsDefault: true, DefaultName: "Org Admin"},
		"owner": {Type: "orgRole", IsDefault: true, DefaultName: "Org Owner"},
	}
	basic := GetOrgPermissions(graph, "basic")
	if !basic["apps_read_permitted"] || basic["org_delete"] {
		t.Errorf("basic user wrong: %v", basic)
	}
	admin := GetOrgPermissions(graph, "admin")
	// admin ⊇ basic, adds org_manage_users, but not owner-only org_delete
	if !admin["apps_read_permitted"] || !admin["org_manage_users"] || admin["org_delete"] {
		t.Errorf("org admin wrong: %v", admin)
	}
	owner := GetOrgPermissions(graph, "owner")
	if !owner["org_delete"] || !owner["org_manage_billing"] {
		t.Errorf("org owner should have all: %v", owner)
	}
}

func TestGetOrgPermissionsCustom(t *testing.T) {
	graph := map[string]OrgRole{
		"custom": {Type: "orgRole", Permissions: []string{"org_rename", "org_read_logs"}},
	}
	got := GetOrgPermissions(graph, "custom")
	if len(got) != 2 || !got["org_rename"] || !got["org_read_logs"] {
		t.Errorf("custom role = %v", got)
	}
}

func TestGetOrgPermissionsExtends(t *testing.T) {
	graph := map[string]OrgRole{
		"admin": {Type: "orgRole", IsDefault: true, DefaultName: "Org Admin"},
		"child": {
			Type:              "orgRole",
			ExtendsRoleId:     ptr("admin"),
			AddPermissions:    []string{"org_delete"},
			RemovePermissions: []string{"org_manage_users"},
		},
	}
	got := GetOrgPermissions(graph, "child")
	// inherits admin, removes org_manage_users, adds org_delete
	if !got["org_delete"] {
		t.Error("child should have added org_delete")
	}
	if got["org_manage_users"] {
		t.Error("child should have removed org_manage_users")
	}
	if !got["apps_read_permitted"] {
		t.Error("child should inherit admin's apps_read_permitted")
	}
}

func TestGetOrgPermissionsEdgeCases(t *testing.T) {
	graph := map[string]OrgRole{
		"notrole": {Type: "appRole"},
		"empty":   {Type: "orgRole", ExtendsRoleId: ptr("")},
	}
	if len(GetOrgPermissions(graph, "missing")) != 0 {
		t.Error("missing role should be empty")
	}
	if len(GetOrgPermissions(graph, "notrole")) != 0 {
		t.Error("non-orgRole should be empty")
	}
	if len(GetOrgPermissions(graph, "empty")) != 0 {
		t.Error("empty-string extendsRoleId should be empty (matches TS === undefined guard)")
	}
}

func TestCyclicExtendsDoesNotRecurseForever(t *testing.T) {
	graph := map[string]OrgRole{
		"a": {Type: "orgRole", ExtendsRoleId: ptr("b"), AddPermissions: []string{"org_rename"}},
		"b": {Type: "orgRole", ExtendsRoleId: ptr("a"), AddPermissions: []string{"org_read_logs"}},
	}
	got := GetOrgPermissions(graph, "a")
	if !got["org_rename"] || !got["org_read_logs"] || got["org_delete"] {
		t.Errorf("cyclic chain = %v", got)
	}
}
