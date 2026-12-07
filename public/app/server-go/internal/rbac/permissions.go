package rbac

// roleFields is the subset of an org/app role object the permission resolver reads.
type roleFields struct {
	Type              string
	IsDefault         bool
	DefaultName       string
	Permissions       []string
	AddPermissions    []string
	RemovePermissions []string
	ExtendsRoleId     *string // nil == undefined
}

// OrgRole is the subset of the orgRole graph object getOrgPermissions reads.
type OrgRole struct {
	Type              string
	IsDefault         bool
	DefaultName       string
	Permissions       []string
	AddPermissions    []string
	RemovePermissions []string
	ExtendsRoleId     *string
}

func (r OrgRole) fields() roleFields {
	return roleFields{r.Type, r.IsDefault, r.DefaultName, r.Permissions, r.AddPermissions, r.RemovePermissions, r.ExtendsRoleId}
}

// AppRole is the subset of the appRole graph object getAppPermissions reads.
// HasFullEnvironmentPermissions is read by the environment-permission resolver,
// not the app-permission resolver.
type AppRole struct {
	Type              string
	IsDefault         bool
	DefaultName       string
	Permissions       []string
	AddPermissions    []string
	RemovePermissions []string
	ExtendsRoleId     *string

	HasFullEnvironmentPermissions bool
}

func (r AppRole) fields() roleFields {
	return roleFields{r.Type, r.IsDefault, r.DefaultName, r.Permissions, r.AddPermissions, r.RemovePermissions, r.ExtendsRoleId}
}

// resolveRolePerms is the shared algorithm behind getOrgPermissions /
// getAppPermissions: default-role lookup, the extends-chain union(add ∪ (parent −
// remove)), custom-role permissions, and the TS '=== undefined' guard (empty-string
// extendsRoleId → empty set).
func resolveRolePerms(wantType string, lookup func(string) (roleFields, bool), roleId string, defaultTable map[string][]string) map[string]bool {
	return resolveRolePermsSeen(wantType, lookup, roleId, defaultTable, map[string]bool{})
}

// resolveRolePermsSeen guards the extends walk against cyclic role chains. The
// TS recursion throws a RangeError per request; Go stack exhaustion would kill
// the process, so stop at the first revisit and resolve as an empty parent.
func resolveRolePermsSeen(wantType string, lookup func(string) (roleFields, bool), roleId string, defaultTable map[string][]string, seen map[string]bool) map[string]bool {
	role, ok := lookup(roleId)
	if !ok || role.Type != wantType {
		return map[string]bool{}
	}
	if role.IsDefault {
		return toSet(defaultTable[role.DefaultName])
	}
	if role.ExtendsRoleId != nil && *role.ExtendsRoleId != "" {
		if seen[roleId] {
			return map[string]bool{}
		}
		seen[roleId] = true
		parent := resolveRolePermsSeen(wantType, lookup, *role.ExtendsRoleId, defaultTable, seen)
		out := make(map[string]bool, len(parent))
		for p := range parent {
			out[p] = true
		}
		for _, p := range role.RemovePermissions {
			delete(out, p)
		}
		for _, p := range role.AddPermissions {
			out[p] = true
		}
		return out
	}
	if role.ExtendsRoleId == nil {
		return toSet(role.Permissions)
	}
	return map[string]bool{}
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

// GetOrgPermissions mirrors graph/permissions.getOrgPermissions.
func GetOrgPermissions(graph map[string]OrgRole, orgRoleId string) map[string]bool {
	return resolveRolePerms("orgRole", func(id string) (roleFields, bool) {
		r, ok := graph[id]
		if !ok {
			return roleFields{}, false
		}
		return r.fields(), true
	}, orgRoleId, OrgPermissionsByDefaultRole)
}

func toSet(ps []string) map[string]bool {
	s := make(map[string]bool, len(ps))
	for _, p := range ps {
		s[p] = true
	}
	return s
}
