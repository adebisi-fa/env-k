package cmd

// Shared helpers for the CLI-key, local-key and server-key write commands.
// They mirror the subset of core/src/lib/graph authz scopes the TS commands
// use (authorizers/cli_users.ts, authorizers/keyable_parents.ts,
// scopes/keyable_parents.ts, lib/args.ts).

import (
	"errors"
	"sort"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/prompt"
)

// keysxAuthorizedUser mirrors authz.authorizeUser: an active org or CLI user
// whose org role exists.
func keysxAuthorizedUser(g coreproc.Graph, userID string) (*coreproc.Obj, *coreproc.Obj, map[string]bool) {
	user, ok := g[userID]
	if !ok || (user.Type != coreproc.TypeOrgUser && user.Type != coreproc.TypeCliUser) {
		return nil, nil, nil
	}
	if user.DeactivatedAt != 0 || user.DeletedAt != 0 {
		return nil, nil, nil
	}
	role, ok := g[user.OrgRoleID]
	if !ok || role.Type != coreproc.TypeOrgRole {
		return nil, nil, nil
	}
	return &user, &role, g.OrgPermissions(user.OrgRoleID)
}

// keysxCanManageCliUser mirrors authz.canManageCliUser, including the
// org_create_cli_users_for_permitted_apps creator branch.
func keysxCanManageCliUser(g coreproc.Graph, currentUserID, cliUserID string) bool {
	_, currentRole, perms := keysxAuthorizedUser(g, currentUserID)
	if currentRole == nil {
		return false
	}
	cliUser, ok := g[cliUserID]
	if !ok || cliUser.Type != coreproc.TypeCliUser ||
		cliUser.DeactivatedAt != 0 || cliUser.DeletedAt != 0 {
		return false
	}
	if perms["org_manage_cli_users"] &&
		(currentRole.CanInviteAllOrgRoles ||
			keysxContains(currentRole.CanInviteOrgRoleIDs, cliUser.OrgRoleID) ||
			currentRole.CanManageAllOrgRoles ||
			keysxContains(currentRole.CanManageOrgRoleIDs, cliUser.OrgRoleID)) {
		return true
	}
	if !perms["org_create_cli_users_for_permitted_apps"] ||
		cliUser.CreatorID != currentUserID ||
		!(currentRole.CanInviteAllOrgRoles ||
			keysxContains(currentRole.CanInviteOrgRoleIDs, cliUser.OrgRoleID)) {
		return false
	}
	for _, app := range g.Apps() {
		targetRole := g.AppRoleForUser(app.ID, cliUser.ID)
		if targetRole == nil {
			continue
		}
		currentAppRole := g.AppRoleForUser(app.ID, currentUserID)
		if currentAppRole == nil ||
			!g.HasAllAppPermissions(currentUserID, app.ID, "app_manage_cli_users") {
			return false
		}
		if keysxContains(currentAppRole.CanManageAppRoleIDs, targetRole.ID) {
			if !keysxContains(currentAppRole.CanInviteAppRoleIDs, targetRole.ID) {
				return false
			}
		}
	}
	return true
}

func keysxCanRenameCliUser(g coreproc.Graph, currentUserID, cliUserID string) bool {
	return keysxCanManageCliUser(g, currentUserID, cliUserID)
}

func keysxCanDeleteCliUser(g coreproc.Graph, currentUserID, cliUserID string) bool {
	return keysxCanManageCliUser(g, currentUserID, cliUserID)
}

// keysxFindCliUser mirrors lib/args.ts findCliUser: active cli users only,
// exact name or id.
func keysxFindCliUser(g coreproc.Graph, nameOrID string) *coreproc.Obj {
	for _, u := range g.CliUsers() {
		if u.DeactivatedAt != 0 {
			continue
		}
		if u.Name == nameOrID || u.ID == nameOrID {
			copy := u
			return &copy
		}
	}
	return nil
}

// keysxRenameableCliUsers mirrors authz.getRenameableCliUsers.
func keysxRenameableCliUsers(g coreproc.Graph, currentUserID string) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, u := range g.CliUsers() {
		if u.DeactivatedAt == 0 && keysxCanRenameCliUser(g, currentUserID, u.ID) {
			out = append(out, u)
		}
	}
	return out
}

// keysxDeletableCliUsers mirrors authz.getDeletableCliUsers.
func keysxDeletableCliUsers(g coreproc.Graph, currentUserID string) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, u := range g.CliUsers() {
		if u.DeactivatedAt == 0 && keysxCanDeleteCliUser(g, currentUserID, u.ID) {
			out = append(out, u)
		}
	}
	return out
}

// keysxFindKeyableParent mirrors lib/args.ts findKeyableParent (local keys,
// case-insensitive name or id).
func keysxFindKeyableParent(g coreproc.Graph, appID, nameOrID string) *coreproc.Obj {
	for _, k := range g.LocalKeys() {
		if k.AppID != appID {
			continue
		}
		if strings.EqualFold(k.Name, nameOrID) || strings.EqualFold(k.ID, nameOrID) {
			copy := k
			return &copy
		}
	}
	return nil
}

// keysxFindServer mirrors lib/args.ts findServer (case-insensitive name or id,
// scoped to the app).
func keysxFindServer(g coreproc.Graph, appID, nameOrID string) *coreproc.Obj {
	for _, k := range g.Servers() {
		if k.AppID != appID {
			continue
		}
		if strings.EqualFold(k.Name, nameOrID) || strings.EqualFold(k.ID, nameOrID) {
			copy := k
			return &copy
		}
	}
	return nil
}

// keysxCanDeleteServer mirrors authz.canDeleteServer.
func keysxCanDeleteServer(g coreproc.Graph, currentUserID, serverID string) bool {
	server, ok := g[serverID]
	if !ok || server.Type != coreproc.TypeServer || server.AppID == "" {
		return false
	}
	if env, ok := g[server.EnvironmentID]; !ok || env.Type != coreproc.TypeEnvironment {
		return false
	}
	_, _, perms := keysxAuthorizedUser(g, currentUserID)
	if perms == nil {
		return false
	}
	return g.CanReadEnv(currentUserID, server.EnvironmentID) &&
		g.HasAllAppPermissions(currentUserID, server.AppID, "app_manage_servers")
}

// keysxCanDeleteLocalKey mirrors authz.canDeleteLocalKey.
func keysxCanDeleteLocalKey(g coreproc.Graph, currentUserID, localKeyID string) bool {
	localKey, ok := g[localKeyID]
	if !ok || localKey.Type != coreproc.TypeLocalKey {
		return false
	}
	if localKey.UserID != currentUserID {
		return false
	}
	if _, _, perms := keysxAuthorizedUser(g, currentUserID); perms == nil {
		return false
	}
	return g.HasAllAppPermissions(currentUserID, localKey.AppID, "app_manage_local_keys")
}

// keysxCanGenerateKey mirrors authz.canGenerateKey / canGenerateOrRevokeKey.
func keysxCanGenerateKey(g coreproc.Graph, currentUserID, keyableParentID string) bool {
	parent, ok := g[keyableParentID]
	if !ok || (parent.Type != coreproc.TypeServer && parent.Type != coreproc.TypeLocalKey) {
		return false
	}
	permission := "app_manage_local_keys"
	if parent.Type == coreproc.TypeServer {
		permission = "app_manage_servers"
	}
	if app, ok := g[parent.AppID]; !ok || app.Type != coreproc.TypeApp {
		return false
	}
	if env, ok := g[parent.EnvironmentID]; !ok || env.Type != coreproc.TypeEnvironment {
		return false
	}
	if _, _, perms := keysxAuthorizedUser(g, currentUserID); perms == nil {
		return false
	}
	return g.CanReadEnv(currentUserID, parent.EnvironmentID) &&
		g.HasAllAppPermissions(currentUserID, parent.AppID, permission)
}

// keysxAppsPassingKeyableTest mirrors authz.getAppsPassingKeyableTest.
func keysxAppsPassingKeyableTest(g coreproc.Graph, currentUserID string, test func(string) bool) []coreproc.Obj {
	keys := append(g.LocalKeys(), g.Servers()...)
	out := []coreproc.Obj{}
	for _, app := range g.Apps() {
		for _, k := range keys {
			if k.AppID == app.ID && test(k.ID) {
				out = append(out, app)
				break
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// keysxDisplayFullEnvName mirrors lib/args.ts displayFullEnvName.
func keysxDisplayFullEnvName(g coreproc.Graph, environmentID string) string {
	env, ok := g[environmentID]
	if !ok || env.Type != coreproc.TypeEnvironment {
		return g.EnvName(environmentID)
	}
	if env.IsSub && env.ParentEnvironmentID != "" {
		return g.EnvName(env.ParentEnvironmentID) + " - " + g.EnvName(environmentID)
	}
	return g.EnvName(environmentID)
}

// keysxKeyableChoices mirrors lib/args.ts formatKeyableChoices.
func keysxKeyableChoices(g coreproc.Graph, keys []coreproc.Obj, appID string) []prompt.Option {
	options := []prompt.Option{}
	for _, k := range keys {
		if k.AppID != appID {
			continue
		}
		options = append(options, prompt.Option{
			Value: k.ID,
			Label: keysxDisplayFullEnvName(g, k.EnvironmentID) + " - " + k.Name,
		})
	}
	sort.SliceStable(options, func(i, j int) bool { return options[i].Label < options[j].Label })
	return options
}

// keysxAppChoices mirrors lib/args.ts getAppChoices: every app, sorted by name.
func keysxAppChoices(g coreproc.Graph) []prompt.Option {
	apps := g.Apps()
	sort.SliceStable(apps, func(i, j int) bool { return apps[i].Name < apps[j].Name })
	options := make([]prompt.Option, 0, len(apps))
	for _, a := range apps {
		options = append(options, prompt.Option{Value: a.ID, Label: a.Name})
	}
	return options
}

// keysxAppOptions maps apps to prompt choices sorted by name (the
// getAppsPassingKeyableTest call sites).
func keysxAppOptions(apps []coreproc.Obj) []prompt.Option {
	sorted := append([]coreproc.Obj{}, apps...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	options := make([]prompt.Option, 0, len(sorted))
	for _, a := range sorted {
		options = append(options, prompt.Option{Value: a.ID, Label: a.Name})
	}
	return options
}

// keysxActiveGeneratedEnvkey returns the generated envkey for a keyable
// parent, mirroring graphTypes' plain find used for the old-key display.
func keysxActiveGeneratedEnvkey(g coreproc.Graph, keyableParentID string) *coreproc.Obj {
	for _, k := range g.GeneratedEnvkeys() {
		if k.KeyableParentID == keyableParentID {
			copy := k
			return &copy
		}
	}
	return nil
}

// keysxGeneratedEnvkeyDisplay mirrors the `<short>****` / `<revoked>` label.
func keysxGeneratedEnvkeyDisplay(key *coreproc.Obj) string {
	if key != nil {
		return key.EnvkeyShort + "****"
	}
	return "<revoked>"
}

func keysxContains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// keysxApplyDetectedApp mirrors the app_detection block shared by the
// local-keys and servers commands: when the app argument did not resolve, use
// the detected app. A first positional that names a key of that app moves to
// the key-name argument. Callers pass a namesKey predicate.
func (a *app) keysxApplyDetectedApp(s *session, arg string, namesKey func(string) bool) (*coreproc.Obj, string) {
	if s.detected == nil || s.detected.AppID == "" {
		return nil, ""
	}
	firstKeyName := arg != "" && namesKey(arg)
	if arg != "" && !firstKeyName {
		return nil, ""
	}
	detected := s.state.Graph.App(s.detected.AppID)
	if detected == nil {
		return nil, ""
	}
	a.line("Detected app", detected.Name, "\n")
	if firstKeyName {
		return detected, arg
	}
	return detected, ""
}

// keysxResolveKeyApp mirrors the shared app resolution of the local-keys and
// servers commands: explicit argument, then ENVKEY detection (moving a
// key-name first positional), then the prompt. passing nil means every app is
// a prompt choice (servers); otherwise only apps with a passing key
// (getAppsPassingKeyableTest). noAppsMsg "" disables the empty-choice error.
func (a *app) keysxResolveKeyApp(s *session, appArg string, namesKey func(string) bool, passing func(string) bool, noAppsMsg string) (*coreproc.Obj, string, error) {
	g := s.state.Graph
	var app *coreproc.Obj
	if appArg != "" {
		app = g.App(appArg)
	}
	keyName := ""
	if app == nil {
		if detected, shifted := a.keysxApplyDetectedApp(s, appArg, namesKey); detected != nil {
			app, keyName = detected, shifted
		}
	}
	if app != nil {
		return app, keyName, nil
	}

	apps := g.Apps()
	if passing != nil {
		apps = keysxAppsPassingKeyableTest(g, s.auth.UserID, passing)
	}
	if len(apps) == 0 {
		if noAppsMsg != "" {
			return nil, "", errors.New(noAppsMsg)
		}
		return nil, "", errors.New("App not found, or you don't have access.")
	}
	appName := appArg
	if appName == "" {
		selected, err := a.keysxSelect("App name:", keysxAppOptions(apps), 0)
		if err != nil {
			return nil, "", err
		}
		appName = selected
	}
	app = g.App(appName)
	if app == nil {
		return nil, "", errors.New("App not found, or you don't have access.")
	}
	return app, keyName, nil
}

// keysxSelect runs one autocomplete prompt.
func (a *app) keysxSelect(label string, options []prompt.Option, initial int) (string, error) {
	p, err := a.prompter()
	if err != nil {
		return "", err
	}
	return p.Select(label, options, initial)
}

// keysxConfirmAutoSkip mirrors `if (!isAutoMode()) { confirm }`.
func (a *app) keysxConfirmAutoSkip(label string) (bool, error) {
	if a.auto() {
		return true, nil
	}
	p, err := a.prompter()
	if err != nil {
		return false, err
	}
	return p.Confirm(label, false)
}
