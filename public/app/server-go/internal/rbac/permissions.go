// Package rbac ports the RBAC permission model. This increment covers the org
// permission tables + getOrgPermissions (the piece the auth context needs); the
// app/environment permission tables arrive with their consuming clusters.
package rbac

// OrgRole is the subset of the orgRole graph object getOrgPermissions reads.
type OrgRole struct {
	Type              string
	IsDefault         bool
	DefaultName       string
	Permissions       []string
	AddPermissions    []string
	RemovePermissions []string
	ExtendsRoleId     *string // nil == undefined
}

// allOrgPermissions is Object.keys(orgPermissions) in declaration order — the
// Org Owner default role gets all of these.
var allOrgPermissions = []string{
	"org_rename", "org_manage_settings", "org_manage_auth_settings",
	"org_manage_billing", "org_manage_users", "org_manage_user_devices",
	"org_invite_users_to_permitted_apps", "org_approve_devices_for_permitted",
	"org_manage_cli_users", "org_create_cli_users_for_permitted_apps",
	"org_manage_app_roles", "org_manage_org_roles", "org_manage_environment_roles",
	"org_manage_teams", "org_manage_app_groups", "org_manage_block_groups",
	"org_read_logs", "org_manage_firewall", "org_generate_recovery_key",
	"org_clear_tokens", "org_archive_import_export", "org_manage_integrations",
	"org_delete",
	"apps_create", "apps_delete", "apps_read_permitted",
	"blocks_create", "blocks_read_all", "blocks_rename", "blocks_manage_settings",
	"blocks_write_envs_all", "blocks_write_envs_permitted",
	"blocks_manage_connections_permitted", "blocks_manage_environments",
	"blocks_delete",
	"self_hosted_upgrade", "self_hosted_manage_host", "self_hosted_read_host_logs",
}

var defaultOrgBasicUserPermissions = []string{
	"apps_read_permitted",
	"org_invite_users_to_permitted_apps",
	"org_create_cli_users_for_permitted_apps",
	"org_approve_devices_for_permitted",
	"blocks_write_envs_permitted",
	"blocks_manage_connections_permitted",
	"org_generate_recovery_key",
}

var defaultOrgAdminPermissions = append(append([]string{}, defaultOrgBasicUserPermissions...),
	"apps_create", "apps_delete", "blocks_create", "blocks_read_all",
	"blocks_rename", "blocks_manage_settings", "blocks_write_envs_all",
	"blocks_delete", "blocks_manage_environments", "org_manage_users",
	"org_manage_user_devices", "org_manage_cli_users", "org_read_logs",
	"org_manage_app_roles", "org_manage_teams", "org_manage_app_groups",
	"org_manage_block_groups", "org_manage_environment_roles",
)

// OrgPermissionsByDefaultRole mirrors ORG_PERMISSIONS_BY_DEFAULT_ROLE.
var OrgPermissionsByDefaultRole = map[string][]string{
	"Basic User": defaultOrgBasicUserPermissions,
	"Org Admin":  defaultOrgAdminPermissions,
	"Org Owner":  allOrgPermissions,
}

// GetOrgPermissions mirrors graph/permissions.getOrgPermissions: the effective
// org permission set for a role, resolving default roles and the extends-chain
// (add ∪ (parent − remove)). Returns a set (order-insensitive).
func GetOrgPermissions(graph map[string]OrgRole, orgRoleId string) map[string]bool {
	orgRole, ok := graph[orgRoleId]
	if !ok || orgRole.Type != "orgRole" {
		return map[string]bool{}
	}
	if orgRole.IsDefault {
		return toSet(OrgPermissionsByDefaultRole[orgRole.DefaultName])
	}
	if orgRole.ExtendsRoleId != nil && *orgRole.ExtendsRoleId != "" {
		parent := GetOrgPermissions(graph, *orgRole.ExtendsRoleId)
		out := map[string]bool{}
		for p := range parent {
			out[p] = true
		}
		for _, p := range orgRole.RemovePermissions {
			delete(out, p)
		}
		for _, p := range orgRole.AddPermissions {
			out[p] = true
		}
		return out
	}
	if orgRole.ExtendsRoleId == nil {
		return toSet(orgRole.Permissions)
	}
	return map[string]bool{}
}

func toSet(ps []string) map[string]bool {
	s := make(map[string]bool, len(ps))
	for _, p := range ps {
		s[p] = true
	}
	return s
}
