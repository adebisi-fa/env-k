package graph

import (
	"sort"
	"strings"

	"github.com/envkey/envkey/public/app/server-go/internal/db"
)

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

// EnvironmentCompositeID mirrors environmentCompositeId: role id, plus the
// lower-cased sub name for sub environments.
func EnvironmentCompositeID(env *db.Object) string {
	s := bodyStr(env, "environmentRoleId")
	if bodyBool(env, "isSub") {
		s += "|" + strings.ToLower(bodyStr(env, "subName"))
	}
	return s
}

// ConnectedBlockEnvironmentsForApp mirrors getConnectedBlockEnvironmentsForApp:
// the block environments overlapping the app's environments (by role/sub-name
// composite), sorted by block order. Filters app environments by id or role
// when given.
func (c *Ctx) ConnectedBlockEnvironmentsForApp(appID, blockID, environmentID, environmentRoleID string) []*db.Object {
	appEnvs := c.EnvsByParent[appID]
	if environmentID != "" || environmentRoleID != "" {
		filtered := make([]*db.Object, 0, len(appEnvs))
		for _, e := range appEnvs {
			if (environmentID != "" && bodyStr(e, "id") == environmentID) ||
				(environmentRoleID != "" && bodyStr(e, "environmentRoleId") == environmentRoleID) {
				filtered = append(filtered, e)
			}
		}
		appEnvs = filtered
	}

	var blockIDs []string
	indexByBlock := map[string]int{}
	if blockID != "" {
		blockIDs = []string{blockID}
	} else {
		for _, b := range c.ConnectedBlocksForApp(appID) {
			blockIDs = append(blockIDs, bodyStr(b, "id"))
		}
	}
	for i, id := range blockIDs {
		indexByBlock[id] = i
	}
	var blockEnvs []*db.Object
	for _, bid := range blockIDs {
		blockEnvs = append(blockEnvs, c.EnvsByParent[bid]...)
	}
	byComposite := map[string][]*db.Object{}
	for _, e := range blockEnvs {
		k := EnvironmentCompositeID(e)
		byComposite[k] = append(byComposite[k], e)
	}

	var connected []*db.Object
	for _, appEnv := range appEnvs {
		conn := byComposite[EnvironmentCompositeID(appEnv)]
		if bodyBool(appEnv, "isSub") && len(conn) == 0 {
			if parent := c.G[bodyStr(appEnv, "parentEnvironmentId")]; parent != nil {
				conn = byComposite[EnvironmentCompositeID(parent)]
			}
		}
		connected = append(connected, conn...)
	}
	sort.SliceStable(connected, func(i, j int) bool {
		return indexByBlock[bodyStr(connected[i], "envParentId")] < indexByBlock[bodyStr(connected[j], "envParentId")]
	})
	return connected
}
