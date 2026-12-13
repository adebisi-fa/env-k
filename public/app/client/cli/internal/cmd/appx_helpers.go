package cmd

// Shared app-command helpers: the authz/scope subset the apps commands need
// (core/src/lib/graph/authz scopes/apps.ts and authorizers/apps.ts) plus the
// create-app flow from cli-ts/src/lib/apps.ts.

import (
	"fmt"
	"sort"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/prompt"
)

// appxContains reports whether list holds id.
func appxContains(list []string, id string) bool {
	for _, item := range list {
		if item == id {
			return true
		}
	}
	return false
}

// appxAppRole finds an app role by id or case-insensitive name.
func appxAppRole(g coreproc.Graph, nameOrID string) *coreproc.Obj {
	if o, ok := g[nameOrID]; ok && o.Type == coreproc.TypeAppRole {
		copy := o
		return &copy
	}
	for _, role := range g.AppRoles() {
		if strings.EqualFold(role.Name, nameOrID) {
			copy := role
			return &copy
		}
	}
	return nil
}

// appxLatest picks the newest (createdAt, then id) matching object, mirroring
// getAppUserGrantsByComposite's last-write-wins pick.
func appxLatest(objects []coreproc.Obj) *coreproc.Obj {
	var best *coreproc.Obj
	for i := range objects {
		if best == nil || objects[i].CreatedAt > best.CreatedAt ||
			(objects[i].CreatedAt == best.CreatedAt && objects[i].ID > best.ID) {
			copy := objects[i]
			best = &copy
		}
	}
	return best
}

// appxAppUserGrant is getAppUserGrantsByComposite[user|app], ignoring deleted
// grants.
func appxAppUserGrant(g coreproc.Graph, appID, userID string) *coreproc.Obj {
	var matches []coreproc.Obj
	for _, o := range g {
		if o.Type == coreproc.TypeAppUserGrant && o.AppID == appID &&
			o.UserID == userID && o.DeletedAt == 0 {
			matches = append(matches, o)
		}
	}
	return appxLatest(matches)
}

// appxAppUserGroup is getAppUserGroupsByComposite[app|group].
func appxAppUserGroup(g coreproc.Graph, appID, groupID string) *coreproc.Obj {
	var matches []coreproc.Obj
	for _, o := range g {
		if o.Type == coreproc.TypeAppUserGroup && o.AppID == appID &&
			o.GroupID == groupID && o.DeletedAt == 0 {
			matches = append(matches, o)
		}
	}
	return appxLatest(matches)
}

// appxAppRoleForUserOrInvitee mirrors graph.getAppRoleForUserOrInvitee for
// org users and CLI users.
func appxAppRoleForUserOrInvitee(g coreproc.Graph, appID, userID string) *coreproc.Obj {
	if g.OrgUser(userID) != nil {
		return g.AppRoleForUser(appID, userID)
	}
	cli := g.FindCliUser(userID)
	if cli == nil {
		return nil
	}
	if role, ok := g[cli.OrgRoleID]; ok && role.Type == coreproc.TypeOrgRole && role.AutoAppRoleID != "" {
		if appRole, ok := g[role.AutoAppRoleID]; ok && appRole.Type == coreproc.TypeAppRole {
			copy := appRole
			return &copy
		}
	}
	if grant := appxAppUserGrant(g, appID, userID); grant != nil && grant.AppRoleID != "" {
		if appRole, ok := g[grant.AppRoleID]; ok && appRole.Type == coreproc.TypeAppRole {
			copy := appRole
			return &copy
		}
	}
	return nil
}

// appxCanDeleteApp mirrors authz.canDeleteApp.
func appxCanDeleteApp(g coreproc.Graph, userID, appID string) bool {
	if app, ok := g[appID]; !ok || app.Type != coreproc.TypeApp {
		return false
	}
	return g.HasOrgPermission(userID, "apps_delete")
}

// appxDeletableApps mirrors authz.getDeletableApps.
func appxDeletableApps(g coreproc.Graph, userID string) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, app := range g.Apps() {
		if appxCanDeleteApp(g, userID, app.ID) {
			out = append(out, app)
		}
	}
	return out
}

// appxCanRemoveAppAccess mirrors authz.canRemoveAppAccess (app-level permission
// only; the core's cli-user variant is folded in).
func appxCanRemoveAppAccess(g coreproc.Graph, userID, appID string) bool {
	return g.HasAppPermission(userID, appID, "app_manage_users") ||
		g.HasAppPermission(userID, appID, "app_manage_cli_users")
}

// appxCanRemoveAppUserAccess mirrors authz.canRemoveAppUserAccess, including
// the inviter path.
func appxCanRemoveAppUserAccess(g coreproc.Graph, currentUserID, appID, userID string) bool {
	grant := appxAppUserGrant(g, appID, userID)
	if grant == nil || grant.AppRoleID == "" {
		return false
	}
	if !appxCanRemoveAppAccess(g, currentUserID, appID) {
		return false
	}
	currentRole := appxAppRoleForUserOrInvitee(g, appID, currentUserID)
	targetRole, ok := g[grant.AppRoleID]
	if currentRole == nil || !ok || targetRole.Type != coreproc.TypeAppRole {
		return false
	}
	targetUser := g.FindUser(userID)
	if targetUser == nil {
		return false
	}
	targetOrgRole := g[targetUser.OrgRoleID]
	if targetOrgRole.Type == coreproc.TypeOrgRole && targetOrgRole.AutoAppRoleID != "" {
		return false
	}
	_, currentOrgRole, perms := keysxAuthorizedUser(g, currentUserID)
	if currentOrgRole == nil {
		return false
	}
	isInviter := false
	if targetUser.Type == coreproc.TypeCliUser {
		isInviter = targetUser.CreatorID == currentUserID
	} else {
		isInviter = targetUser.InvitedByID == currentUserID
	}
	inviterCanManage := isInviter &&
		perms["org_invite_users_to_permitted_apps"] &&
		(currentOrgRole.CanInviteAllOrgRoles ||
			keysxContains(currentOrgRole.CanInviteOrgRoleIDs, targetUser.OrgRoleID)) &&
		g.HasAppPermission(currentUserID, appID, "app_manage_users") &&
		appxContains(currentRole.CanInviteAppRoleIDs, targetRole.ID)
	permission := "app_manage_users"
	if targetUser.Type == coreproc.TypeCliUser {
		permission = "app_manage_cli_users"
	}
	manage := appxContains(currentRole.CanManageAppRoleIDs, targetRole.ID) &&
		g.HasAppPermission(currentUserID, appID, permission)
	return inviterCanManage || manage
}

// appxCanRemoveAppUserGroupAccess mirrors authz.canRemoveAppUserGroupAccess.
func appxCanRemoveAppUserGroupAccess(g coreproc.Graph, currentUserID, appID, groupID string) bool {
	assoc := appxAppUserGroup(g, appID, groupID)
	if assoc == nil || assoc.AppRoleID == "" {
		return false
	}
	currentRole := appxAppRoleForUserOrInvitee(g, appID, currentUserID)
	targetRole, ok := g[assoc.AppRoleID]
	if currentRole == nil || !ok || targetRole.Type != coreproc.TypeAppRole {
		return false
	}
	return g.HasAppPermission(currentUserID, appID, "app_manage_users") &&
		appxContains(currentRole.CanManageAppRoleIDs, targetRole.ID)
}

// appxAccessRemoveableApps mirrors authz.getAccessRemoveableApps.
func appxAccessRemoveableApps(g coreproc.Graph, userID string) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, app := range g.Apps() {
		if appxCanRemoveAppAccess(g, userID, app.ID) {
			out = append(out, app)
		}
	}
	return out
}

// appxAccessRemoveableUsersForApp mirrors
// authz.getAccessRemoveableUsersForApp.
func appxAccessRemoveableUsersForApp(g coreproc.Graph, currentUserID, appID string) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, user := range append(g.OrgUsers(), g.CliUsers()...) {
		if appxCanRemoveAppUserAccess(g, currentUserID, appID, user.ID) {
			out = append(out, user)
		}
	}
	return out
}

// appxAccessRemoveableUserGroupsForApp mirrors
// authz.getAccessRemoveableUserGroupsForApp.
func appxAccessRemoveableUserGroupsForApp(g coreproc.Graph, currentUserID, appID string) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, group := range g.Groups() {
		if group.ObjectType != coreproc.TypeOrgUser {
			continue
		}
		if appxCanRemoveAppUserGroupAccess(g, currentUserID, appID, group.ID) {
			out = append(out, group)
		}
	}
	return out
}

// appxGrantableAppRolesForGroup mirrors
// authz.getAccessGrantableAppRolesForUserGroup.
func appxGrantableAppRolesForGroup(g coreproc.Graph, currentUserID, appID, groupID string) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, role := range g.AppRoles() {
		if g.CanGrantAppRoleToUserGroup(currentUserID, appID, groupID, role.ID) {
			out = append(out, role)
		}
	}
	return out
}

// appxAppRoleInviteChoices mirrors lib/args.ts getAppRoleInviteChoices.
func appxAppRoleInviteChoices(g coreproc.Graph, appID, fromUserID, targetID string) []prompt.Option {
	var roles []coreproc.Obj
	if target := g[targetID]; target.Type == coreproc.TypeOrgUser {
		roles = g.AccessGrantableAppRolesForUser(fromUserID, appID, targetID)
	} else {
		roles = appxGrantableAppRolesForGroup(g, fromUserID, appID, targetID)
	}
	sort.SliceStable(roles, func(i, j int) bool { return roles[i].Name < roles[j].Name })
	options := make([]prompt.Option, 0, len(roles))
	for _, role := range roles {
		label := role.Name
		if role.Description != "" {
			label += " - " + role.Description
		}
		options = append(options, prompt.Option{Value: role.ID, Label: label})
	}
	return options
}

// appxAppChoices lists every app by name (lib/args.ts getAppChoices).
func appxAppChoices(g coreproc.Graph) []prompt.Option {
	apps := g.Apps()
	options := make([]prompt.Option, 0, len(apps))
	for _, app := range apps {
		options = append(options, prompt.Option{Value: app.Name, Label: app.Name})
	}
	return options
}

// appxAppChoicesByID lists apps by id, as delete's autocomplete does.
func appxAppChoicesByID(apps []coreproc.Obj) []prompt.Option {
	sort.SliceStable(apps, func(i, j int) bool { return apps[i].Name < apps[j].Name })
	options := make([]prompt.Option, 0, len(apps))
	for _, app := range apps {
		options = append(options, prompt.Option{Value: app.ID, Label: app.Name})
	}
	return options
}

// appxStripNulls mirrors stripNullsRecursive: drop null object entries and
// null array items so UPDATE_ENTRY_VAL omits undefined fields.
func appxStripNulls(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			if item == nil {
				continue
			}
			out[key] = appxStripNulls(item)
		}
		return out
	case []any:
		out := make([]any, 0, len(typed))
		for _, item := range typed {
			if item == nil {
				continue
			}
			out = append(out, appxStripNulls(item))
		}
		return out
	default:
		return value
	}
}

// appxSelect prompts for one numbered choice.
func (a *app) appxSelect(label string, options []prompt.Option) (string, error) {
	p, err := a.prompter()
	if err != nil {
		return "", err
	}
	return p.Select(label, options, 0)
}

// appxCreateApp mirrors lib/apps.ts createApp. confirmName forces the name
// prompt (init attach flow); quiet suppresses the created-app table (duplicate).
func (a *app) appxCreateApp(s *session, nameArg, dirArg string, confirmName, quiet bool) (*coreproc.Obj, error) {
	if !s.state.Graph.CanCreateApp(s.auth.UserID) {
		return nil, fmt.Errorf("You don't have permission to create an app.")
	}

	name := nameArg
	if name == "" || confirmName {
		p, err := a.prompter()
		if err != nil {
			return nil, err
		}
		name, err = p.Text("App Name:", nameArg)
		if err != nil {
			return nil, err
		}
	}
	for _, app := range s.state.Graph.Apps() {
		if app.Name == name {
			return nil, fmt.Errorf("An app with that name already exists.")
		}
	}

	path := dirArg
	if path == "" && !a.auto() {
		// lib/apps.ts prompts for the directory but discards the answer (the
		// .envkey file is optional); keep the prompt for parity.
		p, err := a.prompter()
		if err != nil {
			return nil, err
		}
		if _, err := p.Text("App Directory (absolute path, optional--enter to skip):", ""); err != nil {
			return nil, err
		}
	}

	payload := map[string]any{
		"name":     name,
		"settings": map[string]any{},
	}
	if path != "" {
		payload["path"] = path
	}
	res, err := s.dispatch(coreproc.Action{Type: "envkey/client/CREATE_APP", Payload: payload})
	if err != nil {
		return nil, err
	}
	if !res.Success {
		return nil, actionFailure(res, fmt.Sprintf("Creating the app %s failed.", name))
	}

	newApp := s.state.Graph.App(name)
	if newApp == nil {
		return nil, fmt.Errorf("App not found after create")
	}
	role := appxAppRoleForUserOrInvitee(s.state.Graph, newApp.ID, s.auth.UserID)
	roleName := ""
	if role != nil {
		roleName = role.Name
	}

	if !quiet {
		a.line("App created.\n")
		table := &clitable.Table{ColWidths: []int{15, 40}}
		table.Rows = append(table.Rows,
			[]clitable.Cell{{Content: "App Name"}, {Content: newApp.Name}},
			[]clitable.Cell{{Content: "Your Role"}, {Content: roleName}},
			[]clitable.Cell{{Content: "Environments"}, {Content: environmentTree(s.state.Graph, newApp.ID)}},
		)
		a.line(table.String())
		a.line("")
		a.line("Use envkey set to set config values or envkey apps grant to give users access.")
	}
	return newApp, nil
}
