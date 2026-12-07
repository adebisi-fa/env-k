package graph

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
