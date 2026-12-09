package rbac

import "testing"

func TestGetAppPermissions(t *testing.T) {
	graph := map[string]AppRole{
		"dev":    {Type: "appRole", IsDefault: true, DefaultName: "Developer"},
		"devops": {Type: "appRole", IsDefault: true, DefaultName: "DevOps"},
		"admin":  {Type: "appRole", IsDefault: true, DefaultName: "Admin"},
		"custom": {Type: "appRole", Permissions: []string{"app_read", "app_read_logs"}},
		"child": {
			Type:              "appRole",
			ExtendsRoleId:     ptr("dev"),
			AddPermissions:    []string{"app_manage_servers"},
			RemovePermissions: []string{"app_read_own_locals"},
		},
	}
	dev := GetAppPermissions(graph, "dev")
	if !dev["app_read"] || dev["app_manage_servers"] {
		t.Errorf("developer wrong: %v", dev)
	}
	devops := GetAppPermissions(graph, "devops")
	if !devops["app_manage_servers"] || !devops["app_read"] {
		t.Errorf("devops wrong: %v", devops)
	}
	admin := GetAppPermissions(graph, "admin")
	if !admin["app_manage_firewall"] || !admin["app_read"] {
		t.Errorf("admin should have all: %v", admin)
	}
	custom := GetAppPermissions(graph, "custom")
	if len(custom) != 2 || !custom["app_read_logs"] {
		t.Errorf("custom = %v", custom)
	}
	child := GetAppPermissions(graph, "child")
	if !child["app_manage_servers"] || child["app_read_own_locals"] || !child["app_read"] {
		t.Errorf("child (extends dev, +servers, -read_own_locals) = %v", child)
	}
	if len(GetAppPermissions(graph, "missing")) != 0 {
		t.Error("missing app role should be empty")
	}
}
