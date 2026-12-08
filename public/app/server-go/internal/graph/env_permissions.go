package graph

import (
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/rbac"
)

// AppRoleEnvironmentRolePermissions mirrors getAppRoleEnvironmentRolePermissions:
// full-permission app roles get everything, default app role + default env role
// use the static table, anything else reads the appRoleEnvironmentRole join object.
func (c *Ctx) AppRoleEnvironmentRolePermissions(appRoleID, envRoleID string) []string {
	appRole, ok := c.AppRoles[appRoleID]
	envRole := c.G[envRoleID]
	if !ok || envRole == nil || bodyStr(envRole, "type") != "environmentRole" {
		return nil
	}
	if appRole.HasFullEnvironmentPermissions {
		return rbac.EnvFullPermissions
	}
	if appRole.IsDefault && bodyBool(envRole, "isDefault") {
		return rbac.EnvPermissionsByDefaultRole[appRole.DefaultName][bodyStr(envRole, "defaultName")]
	}
	arer := c.AppRoleEnvRoles[appRoleID+"|"+envRoleID]
	if arer == nil {
		// TS throws on this (custom role with no join row = corrupt graph); Go
		// degrades to read_inherits rather than failing the whole request.
		return []string{"read_inherits"}
	}
	return append(bodyStrSlice(arer, "permissions"), "read_inherits")
}

// EnvironmentPermissions mirrors getEnvironmentPermissions: the permissions a
// user has on one environment, via its parent app's role pair or, for a block,
// via the org's block permissions and the connected-app environment intersection.
func (c *Ctx) EnvironmentPermissions(envID, userID string) map[string]bool {
	env := c.G[envID]
	user := c.G[userID]
	envParent := c.G[bodyStr(env, "envParentId")]
	if env == nil || user == nil || envParent == nil {
		return map[string]bool{}
	}

	var permissions map[string]bool
	switch bodyStr(envParent, "type") {
	case "app":
		appRole := c.AppRoleForUser(bodyStr(envParent, "id"), userID)
		if appRole == nil {
			return map[string]bool{}
		}
		permissions = toSet(c.AppRoleEnvironmentRolePermissions(
			bodyStr(appRole, "id"), bodyStr(env, "environmentRoleId")))
	case "block":
		orgPerms := c.OrgPermissions(bodyStr(user, "orgRoleId"))
		switch {
		case orgPerms["blocks_write_envs_all"]:
			permissions = toSet(rbac.AllEnvPermissions)
		case orgPerms["blocks_read_all"]:
			permissions = toSet(rbac.AllEnvReadPermissions)
		case orgPerms["blocks_write_envs_permitted"]:
			permissions = c.blockEnvPermsViaConnectedApps(env, userID)
		default:
			permissions = map[string]bool{}
		}
	default:
		return map[string]bool{}
	}

	isSub := bodyBool(env, "isSub")
	set := unionOf(permissions)
	if isSub {
		// a sub-environment only keeps a generic permission if the matching
		// branch-scoped one is also granted
		for _, pair := range [][2]string{
			{"write", "write_branches"},
			{"read", "read_branches"},
			{"read_meta", "read_branches_meta"},
			{"read_inherits", "read_branches_inherits"},
			{"read_history", "read_branches_history"},
		} {
			if set[pair[0]] && !set[pair[1]] {
				delete(set, pair[0])
			}
		}
	}

	// map branch-scoped permissions back to the generic ones
	branchToGeneric := map[string]string{
		"read_branches":          "read",
		"read_branches_history":  "read_history",
		"write_branches":         "write",
		"read_branches_inherits": "read_inherits",
		"read_branches_meta":     "read_meta",
	}
	res := map[string]bool{}
	for p := range set {
		if isSub {
			if g, ok := branchToGeneric[p]; ok {
				p = g
			}
		}
		res[p] = true
	}
	return res
}

// blockEnvPermsViaConnectedApps is the blocks_write_envs_permitted branch: start
// from all write permissions and, for each connected app that has a
// non-sub environment with the same environment role, intersect the write
// permissions and union the read permissions with that environment's permissions.
func (c *Ctx) blockEnvPermsViaConnectedApps(env *db.Object, userID string) map[string]bool {
	connected := c.ConnectedAppsForBlock(bodyStr(env, "envParentId"))
	if len(connected) == 0 {
		return map[string]bool{}
	}
	allWrite, allRead := toSet(rbac.AllEnvWritePermissions), toSet(rbac.AllEnvReadPermissions)
	agg := toSet(rbac.AllEnvWritePermissions)
	for _, app := range connected {
		match := c.matchingAppEnvironment(app, bodyStr(env, "environmentRoleId"))
		if match == nil {
			continue
		}
		appPerms := c.EnvironmentPermissions(bodyStr(match, "id"), userID)
		writes := intersect(intersect(agg, allWrite), intersect(appPerms, allWrite))
		reads := unionOf(intersect(agg, allRead), intersect(appPerms, allRead))
		agg = unionOf(writes, reads)
	}
	return agg
}

// matchingAppEnvironment finds the app environment that is not a sub-environment
// and shares the block environment's environment role.
func (c *Ctx) matchingAppEnvironment(app *db.Object, envRoleID string) *db.Object {
	for _, e := range c.EnvsByParent[bodyStr(app, "id")] {
		if !bodyBool(e, "isSub") && bodyStr(e, "environmentRoleId") == envRoleID {
			return e
		}
	}
	return nil
}

// PermittedBlocksForUser mirrors getPermittedBlocksForUser: blocks_read_all sees
// every block; otherwise a block is visible if the user has any permission on the
// block itself or on any of its environments.
func (c *Ctx) PermittedBlocksForUser(userID string) []*db.Object {
	user := c.G[userID]
	if user == nil {
		return nil
	}
	if c.OrgPermissions(bodyStr(user, "orgRoleId"))["blocks_read_all"] {
		return c.blocks
	}
	var out []*db.Object
	for _, block := range c.blocks {
		if len(c.EnvParentPermissions(bodyStr(block, "id"), userID)) > 0 {
			out = append(out, block)
			continue
		}
		for _, env := range c.EnvsByParent[bodyStr(block, "id")] {
			if len(c.EnvironmentPermissions(bodyStr(env, "id"), userID)) > 0 {
				out = append(out, block)
				break
			}
		}
	}
	return out
}
