package graph

import "github.com/envkey/envkey/public/app/server-go/internal/db"

// authorizeUser mirrors authz.authorizeUser: an active user of one of the allowed
// types whose org role resolves in the graph.
func (c *Ctx) authorizeUser(userID string, allowedTypes []string) (*db.Object, *db.Object, bool) {
	user := c.G[userID]
	if user == nil || !containsStr(allowedTypes, bodyStr(user, "type")) {
		return nil, nil, false
	}
	if bodyInt(user, "deactivatedAt") != 0 || isDeleted(user) {
		return nil, nil, false
	}
	role := c.G[bodyStr(user, "orgRoleId")]
	if role == nil || bodyStr(role, "type") != "orgRole" {
		return nil, nil, false
	}
	return user, role, true
}

// UserAppRolesByApp maps each app to the app role a user holds on it
// (getUserAppRolesByAppId).
func (c *Ctx) UserAppRolesByApp(userID string) map[string]*db.Object {
	out := map[string]*db.Object{}
	for _, app := range GraphTypes(c.G)["apps"] {
		id, _ := app.Body["id"].(string)
		if role := c.AppRoleForUser(id, userID); role != nil {
			out[id] = role
		}
	}
	return out
}

// CanReadLocals mirrors authz.canReadLocals: whether a user may read another
// user's local overrides for an env parent.
func (c *Ctx) CanReadLocals(currentUserID, envParentID, localsUserID string) bool {
	_, orgRole, ok := c.authorizeUser(currentUserID, []string{"orgUser", "cliUser"})
	if !ok {
		return false
	}
	envParent := c.G[envParentID]
	if t := bodyStr(envParent, "type"); t != "app" && t != "block" {
		return false
	}
	canReadOrgBlock := bodyStr(envParent, "type") == "block" &&
		c.OrgPermissions(bodyStr(orgRole, "id"))["blocks_read_all"]
	envParentPerms := c.EnvParentPermissions(envParentID, currentUserID)
	if currentUserID == localsUserID {
		return canReadOrgBlock || envParentPerms["app_read_own_locals"]
	}
	return canReadOrgBlock || envParentPerms["app_read_user_locals"]
}

// CanCreateDeviceGrant mirrors authz.canCreateDeviceGrant.
//
// The org_approve_devices_for_permitted branch checks each app the *grantee* has a
// role on. The TS had a copy-paste bug there (both maps were the grantor's), fixed
// upstream alongside this port's test — see
// public/app/tests/__tests__/unit/authz_device_grants.test.ts.
func (c *Ctx) CanCreateDeviceGrant(currentUserID, granteeID string) bool {
	_, orgRole, ok := c.authorizeUser(currentUserID, []string{"orgUser", "cliUser"})
	if !ok {
		return false
	}
	target, _, ok := c.authorizeUser(granteeID, []string{"orgUser"})
	if !ok {
		return false
	}

	perms := c.OrgPermissions(bodyStr(orgRole, "id"))
	isInviter := bodyStr(target, "invitedById") == currentUserID

	// only users who have actually joined can have devices granted
	if !bodyBool(target, "isCreator") && bodyInt(target, "inviteAcceptedAt") == 0 {
		return false
	}
	if perms["org_manage_user_devices"] {
		return true
	}
	if !bodyBool(orgRole, "canInviteAllOrgRoles") &&
		!containsStr(bodyStrSlice(orgRole, "canInviteOrgRoleIds"), bodyStr(target, "orgRoleId")) &&
		!isInviter {
		return false
	}
	if !perms["org_approve_devices_for_permitted"] {
		return false
	}

	grantorRoles := c.UserAppRolesByApp(currentUserID)
	for appID, targetRole := range c.UserAppRolesByApp(granteeID) {
		grantorRole, ok := grantorRoles[appID]
		if !ok {
			return false
		}
		if !c.AppPermissions(bodyStr(grantorRole, "id"))["app_approve_user_devices"] {
			return false
		}
		if !containsStr(bodyStrSlice(grantorRole, "canInviteAppRoleIds"), bodyStr(targetRole, "id")) {
			return false
		}
	}
	return true
}

func containsStr(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}

// ClearOrphanedLocals mirrors graph.clearOrphanedLocals: for every active
// app/block, drop localsUpdatedAtByUserId/localsEncryptedBy entries for users who
// can no longer read their own locals, and hard-delete the matching local
// override indices.
func (c *Ctx) ClearOrphanedLocals(now int64) db.ObjectTransactionItems {
	var items db.ObjectTransactionItems
	byType := GraphTypes(c.G)
	parents := append(append([]*db.Object{}, byType["apps"]...), byType["blocks"]...)
	for _, parent := range parents {
		if isDeleted(parent) {
			continue
		}
		updated, _ := parent.Body["localsUpdatedAtByUserId"].(map[string]any)
		var clear []string
		for localsUserID := range updated {
			user := c.G[localsUserID]
			if user != nil && !isDeleted(user) &&
				c.CanReadLocals(localsUserID, bodyStr(parent, "id"), localsUserID) {
				continue
			}
			clear = append(clear, localsUserID)
		}
		if len(clear) == 0 {
			continue
		}
		id := bodyStr(parent, "id")
		next := Replace(c.G, id)
		ts, _ := next.Body["localsUpdatedAtByUserId"].(map[string]any)
		enc, _ := next.Body["localsEncryptedBy"].(map[string]any)
		for _, localsUserID := range clear {
			delete(ts, localsUserID)
			delete(enc, localsUserID)
			idx := "localOverrides|" + localsUserID + "|" + id
			items.HardDeleteSecondaryIndexScopes = append(items.HardDeleteSecondaryIndexScopes, idx)
			items.HardDeleteTertiaryIndexScopes = append(items.HardDeleteTertiaryIndexScopes, idx)
		}
		next.Body["updatedAt"] = now
		next.UpdatedAt = now
		c.G[id] = next
	}
	return items
}
