package graph

import (
	"sort"
	"strings"

	"github.com/envkey/envkey/public/app/server/internal/db"
)

// groupIDsForObject returns active group membership group ids for an object.
func (c *Ctx) groupIDsForObject(objectID string) []string {
	var ids []string
	for _, m := range c.GroupMembershipsByObjectID[objectID] {
		if !isDeleted(m) {
			ids = append(ids, bodyStr(m, "groupId"))
		}
	}
	return ids
}

func (c *Ctx) appRoleOrderIndex(appRoleID string) int64 {
	if role := c.G[appRoleID]; role != nil {
		return bodyInt(role, "orderIndex")
	}
	return 0
}

func (c *Ctx) lowestOrderRole(candidates []*db.Object) *db.Object {
	if len(candidates) == 0 {
		return nil
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return c.appRoleOrderIndex(bodyStr(candidates[i], "appRoleId")) <
			c.appRoleOrderIndex(bodyStr(candidates[j], "appRoleId"))
	})
	return candidates[0]
}

// appUserGroupAssoc mirrors getAppUserGroupAssoc: direct app-user-group, app
// group-user, then app-group/user-group associations, choosing the lowest
// app-role orderIndex within each tier.
func (c *Ctx) appUserGroupAssoc(appID, userID string) *db.Object {
	userGroupIDs := c.groupIDsForObject(userID)
	var candidates []*db.Object
	for _, userGroupID := range userGroupIDs {
		if assoc := c.AppUserGroups[appID+"|"+userGroupID]; assoc != nil && !isDeleted(assoc) {
			candidates = append(candidates, assoc)
		}
	}
	if assoc := c.lowestOrderRole(candidates); assoc != nil {
		return assoc
	}
	appGroupIDs := c.groupIDsForObject(appID)
	candidates = nil
	for _, appGroupID := range appGroupIDs {
		if assoc := c.AppGroupUsers[appGroupID+"|"+userID]; assoc != nil && !isDeleted(assoc) {
			candidates = append(candidates, assoc)
		}
	}
	if assoc := c.lowestOrderRole(candidates); assoc != nil {
		return assoc
	}
	candidates = nil
	for _, userGroupID := range userGroupIDs {
		for _, appGroupID := range appGroupIDs {
			if assoc := c.AppGroupUserGroups[appGroupID+"|"+userGroupID]; assoc != nil && !isDeleted(assoc) {
				candidates = append(candidates, assoc)
			}
		}
	}
	return c.lowestOrderRole(candidates)
}

// appBlockGroupAssoc mirrors getAppBlockGroupAssoc: app-to-block-group,
// app-group-to-block, then app-group-to-block-group, most specific first.
func (c *Ctx) appBlockGroupAssoc(appID, blockID string) *db.Object {
	blockGroupIDs := c.groupIDsForObject(blockID)
	appGroupIDs := c.groupIDsForObject(appID)
	for _, blockGroupID := range blockGroupIDs {
		if assoc := c.AppBlockGroups[appID+"|"+blockGroupID]; assoc != nil && !isDeleted(assoc) {
			return assoc
		}
	}
	for _, appGroupID := range appGroupIDs {
		if assoc := c.AppGroupBlocks[appGroupID+"|"+blockID]; assoc != nil && !isDeleted(assoc) {
			return assoc
		}
	}
	for _, blockGroupID := range blockGroupIDs {
		for _, appGroupID := range appGroupIDs {
			if assoc := c.AppGroupBlockGroups[appGroupID+"|"+blockGroupID]; assoc != nil && !isDeleted(assoc) {
				return assoc
			}
		}
	}
	return nil
}

// AppRoleForUser resolves the app role a user holds for an app: the org role's
// autoAppRoleId (org admin/owner see every app), else a direct appUserGrant,
// else the group/team association path (getAppUserGroupAssoc).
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
	} else if assoc := c.appUserGroupAssoc(appID, userID); assoc != nil {
		appRoleID = bodyStr(assoc, "appRoleId")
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

// ConnectedAppsForBlock lists the apps connected to a block by an appBlock or
// group association. ConnectedBlocksForApp mirrors getConnectedBlocksForApp;
// ordering is skipped because callers use the set for query scopes.
func (c *Ctx) ConnectedBlocksForApp(appID string) []*db.Object {
	var res []*db.Object
	for _, o := range c.G {
		if bodyStr(o, "type") != "block" || isDeleted(o) {
			continue
		}
		blockID := bodyStr(o, "id")
		if ab := c.AppBlocks[appID+"|"+blockID]; (ab != nil && !isDeleted(ab)) ||
			c.appBlockGroupAssoc(appID, blockID) != nil {
			res = append(res, o)
		}
	}
	return res
}

func (c *Ctx) ConnectedAppsForBlock(blockID string) []*db.Object {
	var out []*db.Object
	for _, o := range c.G {
		if bodyStr(o, "type") != "app" || isDeleted(o) {
			continue
		}
		appID := bodyStr(o, "id")
		if ab := c.AppBlocks[appID+"|"+blockID]; (ab != nil && !isDeleted(ab)) ||
			c.appBlockGroupAssoc(appID, blockID) != nil {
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
