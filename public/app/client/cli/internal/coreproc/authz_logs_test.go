package coreproc

import "testing"

func logsAuthzTestGraph(orgPerms, appPerms []string) Graph {
	return Graph{
		"u1":   {Type: TypeOrgUser, ID: "u1", OrgRoleID: "or1"},
		"or1":  {Type: TypeOrgRole, ID: "or1", AutoAppRoleID: "ar1", Permissions: orgPerms},
		"ar1":  {Type: TypeAppRole, ID: "ar1", Permissions: appPerms},
		"a1":   {Type: TypeApp, ID: "a1", Name: "app"},
		"e1":   {Type: TypeEnvironment, ID: "e1", EnvParentID: "a1"},
		"b1":   {Type: TypeBlock, ID: "b1", Name: "block"},
		"cu1":  {Type: TypeCliUser, ID: "cu1", OrgRoleID: "or1"},
		"ge1":  {Type: TypeGeneratedEnvkey, ID: "ge1"},
		"srv1": {Type: TypeServer, ID: "srv1"},
	}
}

func TestCanFetchLogsOrgScope(t *testing.T) {
	g := logsAuthzTestGraph([]string{"org_read_logs"}, nil)
	if !g.CanFetchLogs("u1", "o1", LogsAuthzParams{LoggableTypes: []string{"authAction"}}) {
		t.Fatal("org_read_logs must allow org-scoped logs")
	}
	if !g.CanFetchLogs("u1", "o1", LogsAuthzParams{
		LoggableTypes: []string{"authAction"}, TargetIDs: []string{"e1"},
	}) {
		t.Fatal("org_read_logs must allow target-scoped logs")
	}
}

func TestCanFetchLogsTargetScopedAppPermission(t *testing.T) {
	g := logsAuthzTestGraph(nil, []string{"app_read_logs"})
	for _, target := range []string{"e1", "a1", "e1|u1"} {
		if !g.CanFetchLogs("u1", "o1", LogsAuthzParams{
			LoggableTypes: []string{"fetchEnvsAction"}, TargetIDs: []string{target},
		}) {
			t.Fatalf("app_read_logs must allow target %q", target)
		}
	}
	for _, target := range []string{"ge1", "cu1", "srv1", "missing"} {
		if g.CanFetchLogs("u1", "o1", LogsAuthzParams{
			LoggableTypes: []string{"fetchEnvsAction"}, TargetIDs: []string{target},
		}) {
			t.Fatalf("target %q must not pass without org_read_logs", target)
		}
	}
}

func TestCanFetchLogsUserFilterRequiresOrgPermission(t *testing.T) {
	g := logsAuthzTestGraph(nil, []string{"app_read_logs"})
	if g.CanFetchLogs("u1", "o1", LogsAuthzParams{
		LoggableTypes: []string{"authAction"}, UserIDs: []string{"u1"},
	}) {
		t.Fatal("a user filter without targetIds requires org_read_logs")
	}
}

func TestCanFetchLogsUnscopedFallbacks(t *testing.T) {
	g := logsAuthzTestGraph(nil, nil)
	if !g.CanFetchLogs("u1", "o1", LogsAuthzParams{LoggableTypes: []string{"authAction"}}) {
		t.Fatal("loggable types with no filters fall through as allowed (TS parity)")
	}

	g = logsAuthzTestGraph([]string{"org_read_logs"}, nil)
	if !g.CanFetchLogs("u1", "o1", LogsAuthzParams{OrgIDs: []string{"o1"}}) {
		t.Fatal("orgIds [currentOrgId] requires org_read_logs")
	}
	if g.CanFetchLogs("u1", "o1", LogsAuthzParams{}) {
		t.Fatal("host-scope logs require self_hosted_read_host_logs")
	}

	g = logsAuthzTestGraph([]string{"self_hosted_read_host_logs"}, nil)
	if !g.CanFetchLogs("u1", "o1", LogsAuthzParams{}) {
		t.Fatal("self_hosted_read_host_logs must allow host-scope logs")
	}
}

func TestCanFetchLogsRequiresActiveUserAndRole(t *testing.T) {
	g := logsAuthzTestGraph([]string{"org_read_logs"}, nil)
	u := g["u1"]
	u.DeactivatedAt = 1
	g["u1"] = u
	if g.CanFetchLogs("u1", "o1", LogsAuthzParams{LoggableTypes: []string{"authAction"}}) {
		t.Fatal("deactivated user must be rejected")
	}

	g = logsAuthzTestGraph([]string{"org_read_logs"}, nil)
	u = g["u1"]
	u.DeletedAt = 1
	g["u1"] = u
	if g.CanFetchLogs("u1", "o1", LogsAuthzParams{LoggableTypes: []string{"authAction"}}) {
		t.Fatal("deleted user must be rejected")
	}

	g = logsAuthzTestGraph([]string{"org_read_logs"}, nil)
	delete(g, "or1")
	if g.CanFetchLogs("u1", "o1", LogsAuthzParams{LoggableTypes: []string{"authAction"}}) {
		t.Fatal("missing org role must be rejected")
	}
}
