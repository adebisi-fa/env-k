package graph

import "github.com/envkey/envkey/public/app/server-go/internal/db"

// AppRoleForUser resolves the app role a user holds for an app: the org role's
// autoAppRoleId (org admin/owner see every app), else a direct appUserGrant.
// Mirrors getAppRoleForUserOrInvitee. The team/group path (getAppUserGroupAssoc:
// groupMemberships / appUserGroups / appGroupUsers) is a later layer — it needs a
// teams fixture to validate against; the current permitted-graph fixture has none.
func (c *Ctx) AppRoleForUser(appID, userID string) *db.Object {
	user := c.G[userID]
	if user == nil {
		return nil
	}
	orgRole := c.G[bodyStr(user, "orgRoleId")]
	var appRoleID string
	if auto := bodyStr(orgRole, "autoAppRoleId"); auto != "" {
		appRoleID = auto
	} else if grant := c.AppUserGrants[userID+"|"+appID]; grant != nil && !isDeleted(grant) {
		appRoleID = bodyStr(grant, "appRoleId")
	}
	if appRoleID == "" {
		return nil
	}
	return c.G[appRoleID]
}

// EnvParentPermissions returns the app permissions a user has on an app or block
// (mirrors getEnvParentPermissions).
func (c *Ctx) EnvParentPermissions(envParentID, userID string) map[string]bool {
	ep := c.G[envParentID]
	if ep == nil {
		return map[string]bool{}
	}
	switch bodyStr(ep, "type") {
	case "app":
		appRole := c.AppRoleForUser(envParentID, userID)
		if appRole == nil {
			return map[string]bool{}
		}
		return c.AppPermissions(bodyStr(appRole, "id"))
	case "block":
		return c.ConnectedAppPermissionsIntersectionForBlock(envParentID, userID)
	}
	return map[string]bool{}
}

// ConnectedAppsForBlock lists the apps connected to a block by an appBlock
// association. Group-based connections (getAppBlockGroupAssoc) are a later layer.
// ConnectedBlocksForApp mirrors getConnectedBlocksForApp: the blocks attached to
// an app. Group/team associations (getAppBlockGroupAssoc) are not ported yet, and
// the getBlockSortVal ordering is skipped — callers use the set for query scopes,
// which are order-insensitive.
func (c *Ctx) ConnectedBlocksForApp(appID string) []*db.Object {
	connected := map[string]bool{}
	for _, o := range c.G {
		if bodyStr(o, "type") == "appBlock" && !isDeleted(o) &&
			bodyStr(o, "envParentId") == appID {
			connected[bodyStr(o, "blockId")] = true
		}
	}
	var res []*db.Object
	for id := range connected {
		if b := c.G[id]; b != nil && bodyStr(b, "type") == "block" && !isDeleted(b) {
			res = append(res, b)
		}
	}
	return res
}

func (c *Ctx) ConnectedAppsForBlock(blockID string) []*db.Object {
	var out []*db.Object
	for _, o := range c.G {
		if bodyStr(o, "type") == "app" && c.AppBlocks[bodyStr(o, "id")+"|"+blockID] != nil {
			out = append(out, o)
		}
	}
	return out
}

// ConnectedAppPermissionsIntersectionForBlock intersects the user's app
// permissions across every app connected to the block.
func (c *Ctx) ConnectedAppPermissionsIntersectionForBlock(blockID, userID string) map[string]bool {
	var intersection map[string]bool
	for _, app := range c.ConnectedAppsForBlock(blockID) {
		perms := map[string]bool{}
		if appRole := c.AppRoleForUser(bodyStr(app, "id"), userID); appRole != nil {
			perms = c.AppPermissions(bodyStr(appRole, "id"))
		}
		if intersection == nil {
			intersection = perms
		} else {
			intersection = intersect(intersection, perms)
		}
	}
	if intersection == nil {
		return map[string]bool{}
	}
	return intersection
}
