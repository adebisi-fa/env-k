package graph

import "github.com/envkey/envkey/public/app/server-go/internal/db"

func inList(v any, want string) bool {
	list, _ := v.([]any)
	for _, x := range list {
		if s, ok := x.(string); ok && s == want {
			return true
		}
	}
	return false
}

// CanManageOrgUser mirrors authz.canManageOrgUser: org_manage_users over the
// target's role, or an inviter managing a not-yet-accepted invitee within the
// apps they can manage.
func (c *Ctx) CanManageOrgUser(currentUserID, orgUserID string) bool {
	_, currentRole, ok := c.authorizeUser(currentUserID, []string{"orgUser", "cliUser"})
	if !ok {
		return false
	}
	orgUser, _, ok := c.authorizeUser(orgUserID, []string{"orgUser"})
	if !ok {
		return false
	}
	perms := c.OrgPermissions(bodyStr(currentRole, "id"))
	allRoles, _ := currentRole.Body["canManageAllOrgRoles"].(bool)
	if perms["org_manage_users"] &&
		(allRoles || inList(currentRole.Body["canManageOrgRoleIds"], bodyStr(orgUser, "orgRoleId"))) {
		return true
	}

	inviteAll, _ := currentRole.Body["canInviteAllOrgRoles"].(bool)
	inviterCanManage := perms["org_invite_users_to_permitted_apps"] &&
		bodyStr(orgUser, "invitedById") == currentUserID &&
		!nonzero(orgUser.Body["inviteAcceptedAt"]) &&
		(inviteAll || inList(currentRole.Body["canInviteOrgRoleIds"], bodyStr(orgUser, "orgRoleId")))
	if !inviterCanManage {
		return false
	}
	for _, app := range GraphTypes(c.G)["apps"] {
		targetAppRole := c.AppRoleForUser(bodyStr(app, "id"), orgUserID)
		currentAppRole := c.AppRoleForUser(bodyStr(app, "id"), currentUserID)
		if targetAppRole == nil {
			continue
		}
		if currentAppRole == nil ||
			!c.EnvParentPermissions(bodyStr(app, "id"), currentUserID)["app_manage_users"] {
			return false
		}
		if !inList(currentAppRole.Body["canInviteAppRoleIds"], bodyStr(targetAppRole, "id")) {
			return false
		}
	}
	return true
}

func nonzero(v any) bool {
	switch n := v.(type) {
	case float64:
		return n != 0
	case int64:
		return n != 0
	}
	return false
}

// EncryptedByEnvironmentIDs mirrors getEncryptedByEnvironmentIds.
func (c *Ctx) EncryptedByEnvironmentIDs(deviceID string) []string {
	var ids []string
	for _, env := range GraphTypes(c.G)["environments"] {
		if bodyStr(env, "encryptedById") == deviceID {
			ids = append(ids, bodyStr(env, "id"))
		}
	}
	return ids
}

// EncryptedByLocalIDs mirrors getEncryptedByLocalIds: apps/blocks whose locals
// were encrypted by the device.
func (c *Ctx) EncryptedByLocalIDs(deviceID string) []string {
	var ids []string
	byType := GraphTypes(c.G)
	for _, group := range [][]*db.Object{byType["apps"], byType["blocks"]} {
		for _, ep := range group {
			locals, _ := ep.Body["localsEncryptedBy"].(map[string]any)
			for localsUserID, v := range locals {
				if s, _ := v.(string); s == deviceID {
					ids = append(ids, bodyStr(ep, "id")+"|"+localsUserID)
				}
			}
		}
	}
	return ids
}

// SignedByIDs mirrors getSignedByKeyableIds / getSignedByNonLocalKeyableIds
// (nonLocal skips generated envkeys for local keys).
func (c *Ctx) SignedByIDs(deviceID string, nonLocal bool) []string {
	var ids []string
	for _, o := range c.G {
		if bodyStr(o, "signedById") != deviceID {
			continue
		}
		if nonLocal && bodyStr(o, "type") == "generatedEnvkey" &&
			bodyStr(o, "keyableParentType") == "localKey" {
			continue
		}
		ids = append(ids, bodyStr(o, "id"))
	}
	return ids
}

// ActiveOrgUser mirrors getActiveOrgUsers membership: not deleted, not
// deactivated, and accepted (or the creator).
func ActiveOrgUser(o *db.Object) bool {
	if o == nil || (o.DeletedAt != nil && *o.DeletedAt != 0) {
		return false
	}
	if nonzero(o.Body["deactivatedAt"]) {
		return false
	}
	return bodyBool(o, "isCreator") || nonzero(o.Body["inviteAcceptedAt"])
}

// ActiveOrgUserDevice mirrors getActiveOrgUserDevicesByUserId membership.
func ActiveOrgUserDevice(o *db.Object) bool {
	return o != nil && (o.DeletedAt == nil || *o.DeletedAt == 0) &&
		!nonzero(o.Body["deactivatedAt"])
}

// DeviceIsImmediatelyDeletable mirrors getDeviceIsImmediatelyDeletable: nothing
// (envs, locals, keyable objects) still encrypted or signed by the device.
func (c *Ctx) DeviceIsImmediatelyDeletable(deviceID string) bool {
	return len(c.EncryptedByEnvironmentIDs(deviceID)) == 0 &&
		len(c.EncryptedByLocalIDs(deviceID)) == 0 &&
		len(c.SignedByIDs(deviceID, false)) == 0
}

// DeleteDeviceGraph mirrors graph.deleteDevice: drop the device's local keys and
// their generated envkeys, clear its pending root-pubkey-replacement entries, and
// either delete the device outright or deactivate it. Returns the delete ids.
func (c *Ctx) DeleteDeviceGraph(deviceID string, now int64) []string {
	byType := GraphTypes(c.G)
	var deleteIDs []string
	localKeyIDs := map[string]bool{}
	for _, lk := range byType["localKeys"] {
		if bodyStr(lk, "deviceId") == deviceID {
			id := bodyStr(lk, "id")
			deleteIDs = append(deleteIDs, id)
			localKeyIDs[id] = true
		}
	}
	for _, ge := range byType["generatedEnvkeys"] {
		if localKeyIDs[bodyStr(ge, "keyableParentId")] {
			deleteIDs = append(deleteIDs, bodyStr(ge, "id"))
		}
	}

	for _, r := range byType["rootPubkeyReplacements"] {
		processed, _ := r.Body["processedAtById"].(map[string]any)
		if _, ok := processed[deviceID]; !ok {
			continue
		}
		next := Replace(c.G, bodyStr(r, "id"))
		delete(next.Body["processedAtById"].(map[string]any), deviceID)
		next.Body["updatedAt"] = now
		next.UpdatedAt = now
		c.G[bodyStr(r, "id")] = next
		allDone := true
		remaining, _ := next.Body["processedAtById"].(map[string]any)
		for _, v := range remaining {
			if b, _ := v.(bool); b {
				allDone = false
				break
			}
		}
		if allDone || len(remaining) == 0 {
			deleteIDs = append(deleteIDs, bodyStr(r, "id"))
		}
	}

	if c.DeviceIsImmediatelyDeletable(deviceID) {
		deleteIDs = append(deleteIDs, deviceID)
	} else {
		device := Replace(c.G, deviceID)
		device.Body["deactivatedAt"] = now
		device.Body["updatedAt"] = now
		device.UpdatedAt = now
		c.G[deviceID] = device
	}
	DeleteGraphObjects(c.G, deleteIDs, now)
	return deleteIDs
}

// CanRevokeDevice mirrors authz.canRevokeDevice: org_manage_user_devices over the
// target's role, never removing the last owner's last device.
func (c *Ctx) CanRevokeDevice(currentUserID, deviceID string) bool {
	_, currentRole, ok := c.authorizeUser(currentUserID, []string{"orgUser", "cliUser"})
	if !ok {
		return false
	}
	device := c.G[deviceID]
	if device == nil || bodyStr(device, "type") != "orgUserDevice" {
		return false
	}
	targetUser := c.G[bodyStr(device, "userId")]
	if targetUser == nil {
		return false
	}
	role := c.G[bodyStr(targetUser, "orgRoleId")]
	if role == nil {
		return false
	}
	if isDefault, _ := role.Body["isDefault"].(bool); isDefault && bodyStr(role, "defaultName") == "Org Owner" {
		owners := 0
		for _, u := range GraphTypes(c.G)["orgUsers"] {
			if ActiveOrgUser(u) && bodyStr(u, "orgRoleId") == bodyStr(role, "id") {
				owners++
			}
		}
		if owners == 1 {
			devices := 0
			for _, d := range GraphTypes(c.G)["orgUserDevices"] {
				if bodyStr(d, "userId") == bodyStr(targetUser, "id") && ActiveOrgUserDevice(d) {
					devices++
				}
			}
			if devices == 1 {
				return false
			}
		}
	}
	perms := c.OrgPermissions(bodyStr(currentRole, "id"))
	allRoles, _ := currentRole.Body["canManageAllOrgRoles"].(bool)
	return perms["org_manage_user_devices"] &&
		(allRoles || inList(currentRole.Body["canManageOrgRoleIds"], bodyStr(targetUser, "orgRoleId")))
}

// CanManageRoleOf mirrors the org_manage_user_devices tail of the grant/device
// revokers: the caller manages devices and current role covers the target role.
func (c *Ctx) CanManageRoleOf(currentUserID, targetOrgRoleID string) (*db.Object, *db.Object, bool) {
	_, currentRole, ok := c.authorizeUser(currentUserID, []string{"orgUser", "cliUser"})
	if !ok {
		return nil, nil, false
	}
	perms := c.OrgPermissions(bodyStr(currentRole, "id"))
	allRoles, _ := currentRole.Body["canManageAllOrgRoles"].(bool)
	allowed := perms["org_manage_user_devices"] &&
		(allRoles || inList(currentRole.Body["canManageOrgRoleIds"], targetOrgRoleID))
	if !allowed {
		return nil, nil, false
	}
	return nil, currentRole, true
}

// canAuthorize reports whether the user is an active user (self-removal gate).
func (c *Ctx) CanAuthorize(userID string) bool {
	_, _, ok := c.authorizeUser(userID, []string{"orgUser", "cliUser"})
	return ok
}

// AuthorizeActiveUser is the exported authorizeUser for callers outside this
// package (active orgUser or cliUser with a resolvable org role).
func (c *Ctx) AuthorizeActiveUser(userID string) (*db.Object, *db.Object, bool) {
	return c.authorizeUser(userID, []string{"orgUser", "cliUser"})
}

// Nonzero reports whether a JSON number-like body value is non-zero.
func Nonzero(v any) bool { return nonzero(v) }

// BodyBool reports a boolean body value.
func BodyBool(o *db.Object, k string) bool {
	if o == nil {
		return false
	}
	b, _ := o.Body[k].(bool)
	return b
}
