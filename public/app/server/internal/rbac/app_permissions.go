package rbac

// allAppPermissions is Object.keys(appPermissions) in declaration order — the
// Admin / Org Admin / Org Owner default app roles get all of these.
var allAppPermissions = []string{
	"app_read", "app_rename", "app_manage_settings", "app_manage_users",
	"app_approve_user_devices", "app_manage_cli_users", "app_read_own_locals",
	"app_read_user_locals", "app_read_user_locals_history", "app_write_user_locals",
	"app_manage_blocks", "app_manage_environments", "app_manage_servers",
	"app_manage_local_keys", "app_read_logs", "app_manage_included_roles",
	"app_manage_firewall",
}

var defaultAppDeveloperPermissions = []string{
	"app_read", "app_manage_local_keys", "app_read_own_locals",
}

var defaultAppDevopsPermissions = append(append([]string{}, defaultAppDeveloperPermissions...),
	"app_manage_blocks", "app_manage_servers",
)

// AppPermissionsByDefaultRole mirrors APP_PERMISSIONS_BY_DEFAULT_ROLE.
var AppPermissionsByDefaultRole = map[string][]string{
	"Developer": defaultAppDeveloperPermissions,
	"DevOps":    defaultAppDevopsPermissions,
	"Admin":     allAppPermissions,
	"Org Admin": allAppPermissions,
	"Org Owner": allAppPermissions,
}

// GetAppPermissions mirrors graph/permissions.getAppPermissions.
func GetAppPermissions(graph map[string]AppRole, appRoleId string) map[string]bool {
	return resolveRolePerms("appRole", func(id string) (roleFields, bool) {
		r, ok := graph[id]
		if !ok {
			return roleFields{}, false
		}
		return r.fields(), true
	}, appRoleId, AppPermissionsByDefaultRole)
}
