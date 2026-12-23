package cmd

// Ports of cli-ts/src/commands/apps_cmd/{delete,current,list_cli_keys,
// access_revoke,access_update,duplicate}.ts.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/prompt"
)

// runAppsDelete mirrors apps_cmd/delete.ts.
func (a *app) runAppsDelete(appArg string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	appArg = s.defaultAppArg(appArg)
	var app *coreproc.Obj
	if appArg != "" {
		app = s.state.Graph.App(appArg)
	}
	if app == nil {
		deletable := appxDeletableApps(s.state.Graph, s.auth.UserID)
		if len(deletable) == 0 {
			return fmt.Errorf("There are no apps available for you to delete.")
		}
		appID, err := a.appxSelect("App:", appxAppChoicesByID(deletable))
		if err != nil {
			return err
		}
		app = s.state.Graph.App(appID)
	}
	if app == nil {
		return fmt.Errorf("App not found.")
	}
	if !appxCanDeleteApp(s.state.Graph, s.auth.UserID, app.ID) {
		return fmt.Errorf("You don't have permission to delete the app.")
	}

	if !a.auto() {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		confirm, err := p.Confirm(
			fmt.Sprintf("Delete %s and all config? This action cannot be reversed.", app.Name), false)
		if err != nil {
			return err
		}
		if !confirm {
			a.line("App deletion aborted.")
			return a.succeed()
		}
	}

	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/api/DELETE_APP",
		Payload: map[string]any{"id": app.ID},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Deleting the app failed.")
	}
	a.line(fmt.Sprintf("App %s (%s) was deleted.", app.Name, app.ID))
	return a.writeOut(cliout.Object{})
}

// appxDetectedApp is detectApp's DetectedApp with the .env path the human
// message needs. project_detect.go's detectedProject omits it.
type appxDetectedApp struct {
	*detectedProject
	DotenvFile  string
	FoundEnvkey string
}

func appxDetect(st *coreproc.State, cwd string) *appxDetectedApp {
	return appxDetectVerbose(st, cwd, nil)
}

func appxDetectVerbose(st *coreproc.State, cwd string, logf func(string, ...any)) *appxDetectedApp {
	detected := detectProjectVerbose(st, cwd, logf)
	if detected == nil {
		return nil
	}
	out := &appxDetectedApp{detectedProject: detected}
	if detected.EnvkeyFromEnv {
		out.FoundEnvkey = os.Getenv("ENVKEY")
	} else if detected.DotenvkeyFile == "" && detected.AppID != "" {
		out.DotenvFile = appxFindDotenvFile(cwd)
		if out.DotenvFile != "" {
			if raw, err := os.ReadFile(out.DotenvFile); err == nil {
				out.FoundEnvkey = dotenvValue(string(raw), "ENVKEY")
			}
		}
	}
	// detectProject iterates the accounts map for a matching org; pick the
	// default/sorted account so the output is deterministic like TS's
	// insertion-order find.
	if detected.AccountID != "" {
		if acct, ok := st.OrgUserAccounts[detected.AccountID]; ok {
			if id := appxAccountForOrg(st, acct.OrgID); id != "" {
				detected.AccountID = id
			}
		}
	}
	return out
}

// appxFindDotenvFile walks up from cwd for the first .env that defines
// ENVKEY, mirroring detectProject's search order.
func appxFindDotenvFile(cwd string) string {
	dir := cwd
	for {
		dotenv := filepath.Join(dir, ".env")
		if raw, err := os.ReadFile(dotenv); err == nil {
			if dotenvValue(string(raw), "ENVKEY") != "" {
				return dotenv
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// appxAccountForOrg picks the default account first, then the lowest id.
func appxAccountForOrg(st *coreproc.State, orgID string) string {
	if acct, ok := st.OrgUserAccounts[st.DefaultAccountID]; ok && acct.OrgID == orgID {
		return st.DefaultAccountID
	}
	ids := make([]string, 0, len(st.OrgUserAccounts))
	for id := range st.OrgUserAccounts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if st.OrgUserAccounts[id].OrgID == orgID {
			return id
		}
	}
	return ""
}

// runAppsCurrent mirrors apps_cmd/current.ts.
func (a *app) runAppsCurrent(short bool) error {
	s, err := a.initCore(false)
	if err != nil {
		a.verbosef("apps current: %v", err)
		return err
	}
	cwd, _ := os.Getwd()
	detected := appxDetectVerbose(s.state, cwd, a.verbosef)
	if detected == nil {
		if !short {
			a.line("No valid ENVKEY, .env file, or .envkey config file was found")
		}
		return a.succeed()
	}

	account, ok := s.state.OrgUserAccounts[detected.AccountID]
	orgName := ""
	if ok {
		orgName = account.OrgName
	}
	appName := ""
	if app := s.state.Graph.App(detected.AppID); app != nil {
		appName = app.Name
	}

	if short {
		a.line(orgName, "-", appName)
	} else {
		msg := "The current app is " + appName + " in organization " + orgName + ".\n\n"
		if detected.DotenvkeyFile != "" {
			msg += "Detected from .envkey file at " + detected.DotenvkeyFile
		} else {
			msg += "Detected from ENVKEY found"
			if detected.EnvkeyFromEnv || detected.DotenvFile == "" {
				msg += "in environment variable."
			} else {
				msg += "in .env file at " + detected.DotenvFile
			}
		}
		a.line(msg)
	}

	fields := cliout.Object{{Key: "accountId", Value: detected.AccountID}}
	fields = append(fields,
		cliout.Field{Key: "appId", Value: detected.AppID},
		cliout.Field{Key: "appName", Value: appName},
		cliout.Field{Key: "orgName", Value: orgName},
	)
	if detected.DotenvFile != "" {
		fields = append(fields, cliout.Field{Key: "dotenvFile", Value: detected.DotenvFile})
	}
	if detected.FoundEnvkey != "" {
		fields = append(fields, cliout.Field{Key: "foundEnvkey", Value: detected.FoundEnvkey})
	}
	fields = append(fields, cliout.Field{Key: "envkeyFromEnvironment", Value: detected.EnvkeyFromEnv})
	if detected.DotenvkeyFile != "" {
		fields = append(fields, cliout.Field{Key: "dotenvkeyFile", Value: detected.DotenvkeyFile})
	}
	if detected.EnvironmentID != "" {
		fields = append(fields, cliout.Field{Key: "environmentId", Value: detected.EnvironmentID})
	}
	if detected.LocalKeyID != "" {
		fields = append(fields, cliout.Field{Key: "localKeyId", Value: detected.LocalKeyID})
	}
	return a.writeOut(fields)
}

// runAppsCliKeys mirrors apps_cmd/list_cli_keys.ts.
func (a *app) runAppsCliKeys(appArg string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	appArg = s.defaultAppArg(appArg)
	var app *coreproc.Obj
	if appArg != "" {
		app = s.state.Graph.App(appArg)
	}
	if app == nil {
		options := appxAppChoices(s.state.Graph)
		if len(options) == 0 {
			a.line("Create an app before listing app CLI keys.")
			return a.succeed()
		}
		appName, err := a.appxSelect("App:", options)
		if err != nil {
			return err
		}
		app = s.state.Graph.App(appName)
	}
	if app == nil {
		return fmt.Errorf("App not found")
	}

	cliUsers := s.state.Graph.CliUsersSortedByName()
	if len(cliUsers) == 0 {
		a.line("No CLI keys have access to " + app.Name + ".")
		return a.succeed()
	}
	a.line("CLI keys with access to " + app.Name + ":")

	table := &clitable.Table{
		Head: []clitable.Cell{{Content: "Name"}, {Content: "App Role"}},
	}
	cliUsersJSON := make([]cliout.Object, 0, len(cliUsers))
	for _, cliUser := range cliUsers {
		appRole := appxAppRoleForUserOrInvitee(s.state.Graph, app.ID, cliUser.ID)
		if appRole == nil {
			continue
		}
		table.Rows = append(table.Rows, []clitable.Cell{
			{Content: cliUser.Name},
			{Content: appRole.Name},
		})
		cliUsersJSON = append(cliUsersJSON, cliout.Object{
			{Key: "id", Value: cliUser.ID},
			{Key: "name", Value: cliUser.Name},
			{Key: "appRoleId", Value: appRole.ID},
			{Key: "appRoleName", Value: appRole.Name},
		})
	}
	a.line(table.String())
	return a.writeOut(cliout.Object{{Key: "cliUsers", Value: cliUsersJSON}})
}

// appxPersonChoices lists removable users then teams, sorted by label.
func appxPersonChoices(users, teams []coreproc.Obj) []prompt.Option {
	type choice struct {
		value   string
		label   string
		message string
	}
	choices := make([]choice, 0, len(users)+len(teams))
	for _, team := range teams {
		choices = append(choices, choice{
			value: team.ID, label: "Team - " + team.Name,
			message: "Team - " + team.Name,
		})
	}
	for _, user := range users {
		label := user.Email + " - " + user.FirstName + " " + user.LastName
		if user.Type == coreproc.TypeCliUser {
			label = "CLI - " + user.Name
		}
		choices = append(choices, choice{value: user.ID, label: label, message: label})
	}
	sort.SliceStable(choices, func(i, j int) bool { return choices[i].message < choices[j].message })
	options := make([]prompt.Option, 0, len(choices))
	for _, c := range choices {
		options = append(options, prompt.Option{Value: c.value, Label: c.label})
	}
	return options
}

// runAppsRevokeAccess mirrors apps_cmd/access_revoke.ts.
func (a *app) runAppsRevokeAccess(appArg, personArg string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph

	// Detection shuffle: when the first positional is really the person (an
	// email, user, cli user, group, or team) the detected app supplies the app.
	emailOrTeam := personArg
	appArg = s.defaultAppArg(appArg)
	if appArg == "" {
		appArg = s.detectedAppArgForPerson(g, personArg)
	}
	var app *coreproc.Obj
	if appArg != "" {
		app = g.App(appArg)
	}
	if app == nil {
		if detectedAppID := s.detectedAppArgForPerson(g, appArg); detectedAppID != "" {
			if emailOrTeam == "" {
				emailOrTeam = appArg
			}
			appArg = detectedAppID
			app = g.App(detectedAppID)
		}
	}
	if app == nil && s.detected != nil {
		app = g.App(s.detected.AppID)
	}
	if app == nil {
		removable := appxAccessRemoveableApps(g, s.auth.UserID)
		if len(removable) == 0 {
			a.line("There are no apps for which you may revoke user access.")
			return a.succeed()
		}
		options := make([]prompt.Option, 0, len(removable))
		for _, candidate := range removable {
			options = append(options, prompt.Option{Value: candidate.Name, Label: candidate.Name})
		}
		appName, err := a.appxSelect("App:", options)
		if err != nil {
			return err
		}
		app = g.App(appName)
	}
	if app == nil {
		return fmt.Errorf("App not found")
	}

	if emailOrTeam == "" {
		users := appxAccessRemoveableUsersForApp(g, s.auth.UserID, app.ID)
		teams := appxAccessRemoveableUserGroupsForApp(g, s.auth.UserID, app.ID)
		if len(users)+len(teams) == 0 {
			return fmt.Errorf("No users, CLI keys, or teams are available to remove access for.")
		}
		emailOrTeam, err = a.appxSelect("User, CLI key, or team:", appxPersonChoices(users, teams))
		if err != nil {
			return err
		}
	}

	user := g.FindUser(emailOrTeam)
	var team *coreproc.Obj
	if user == nil {
		team = g.FindGroup(emailOrTeam)
		if team == nil {
			return fmt.Errorf("User or team not found")
		}
		if !g.CanManageUserGroups(s.auth.UserID) {
			return fmt.Errorf("You don't have permission to manage teams.")
		}
	}

	if user != nil {
		if appxAppRoleForUserOrInvitee(g, app.ID, user.ID) == nil {
			return fmt.Errorf("%s does not have access to the app %s.", user.Email, app.Name)
		}
		grant := appxAppUserGrant(g, app.ID, user.ID)
		if grant == nil {
			a.line(user.Email, "has access to", app.Name, "implied via their org role.")
			return a.succeed()
		}
		res, err := s.dispatch(coreproc.Action{
			Type:    "envkey/api/REMOVE_APP_ACCESS",
			Payload: map[string]any{"id": grant.ID},
		})
		if err != nil {
			return err
		}
		if !res.Success {
			return actionFailure(res, "Failed removing user's app access.")
		}
	} else {
		assoc := appxAppUserGroup(g, app.ID, team.ID)
		if assoc == nil {
			return fmt.Errorf("Team does not have access to this app.")
		}
		res, err := s.dispatch(coreproc.Action{
			Type:    "envkey/api/DELETE_APP_USER_GROUP",
			Payload: map[string]any{"id": assoc.ID},
		})
		if err != nil {
			return err
		}
		if !res.Success {
			return actionFailure(res, "Failed removing team's app access.")
		}
	}

	a.line("Access was removed.")
	return a.writeOut(cliout.Object{})
}

// appxDetectedPersonArg reports the detected app id when the given argument is
// a person/team rather than an app.
func (s *session) detectedAppArgForPerson(g coreproc.Graph, arg string) string {
	if s.detected == nil || arg == "" {
		return ""
	}
	if strings.Contains(arg, "@") {
		return s.detected.AppID
	}
	if o, ok := g[arg]; ok {
		switch o.Type {
		case coreproc.TypeOrgUser, coreproc.TypeCliUser, coreproc.TypeGroup:
			return s.detected.AppID
		}
	}
	for _, group := range g.Groups() {
		if group.ObjectType == coreproc.TypeOrgUser && strings.EqualFold(group.Name, arg) {
			return s.detected.AppID
		}
	}
	return ""
}

// runAppsUpdateAccess mirrors apps_cmd/access_update.ts.
func (a *app) runAppsUpdateAccess(appArg, personArg, appRoleArg string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph

	appRole := appxAppRole(g, appRoleArg)
	emailOrTeam := personArg
	appArg = s.defaultAppArg(appArg)
	if appArg == "" {
		appArg = s.detectedAppArgForPerson(g, personArg)
	}
	var app *coreproc.Obj
	if appArg != "" {
		app = g.App(appArg)
	}
	if app == nil {
		if detectedAppID := s.detectedAppArgForPerson(g, appArg); detectedAppID != "" {
			person := appArg
			if emailOrTeam == "" {
				emailOrTeam = person
			} else {
				appRole = appxAppRole(g, emailOrTeam)
				emailOrTeam = person
			}
			appArg = detectedAppID
			app = g.App(detectedAppID)
		}
	}
	if app == nil && s.detected != nil {
		app = g.App(s.detected.AppID)
	}
	if app == nil {
		removable := appxAccessRemoveableApps(g, s.auth.UserID)
		if len(removable) == 0 {
			return fmt.Errorf("Create an app before adding user access.")
		}
		options := make([]prompt.Option, 0, len(removable))
		for _, candidate := range removable {
			options = append(options, prompt.Option{Value: candidate.Name, Label: candidate.Name})
		}
		appName, err := a.appxSelect("App:", options)
		if err != nil {
			return err
		}
		app = g.App(appName)
	}
	if app == nil {
		return fmt.Errorf("App not found")
	}

	users := appxAccessRemoveableUsersForApp(g, s.auth.UserID, app.ID)
	teams := appxAccessRemoveableUserGroupsForApp(g, s.auth.UserID, app.ID)
	if len(users)+len(teams) == 0 {
		return fmt.Errorf("You can't update any person, CLI key, or team's access level for this app.")
	}
	if emailOrTeam == "" {
		emailOrTeam, err = a.appxSelect("User or team:", appxPersonChoices(users, teams))
		if err != nil {
			return err
		}
	}

	user := g.FindUser(emailOrTeam)
	var team *coreproc.Obj
	if user == nil {
		team = g.FindGroup(emailOrTeam)
		if team == nil {
			return fmt.Errorf("User or team not found")
		}
		if !g.CanManageUserGroups(s.auth.UserID) {
			return fmt.Errorf("You don't have permission to manage teams.")
		}
	}

	if user != nil {
		if appxAppRoleForUserOrInvitee(g, app.ID, user.ID) == nil {
			return fmt.Errorf("%s does not have access to the app %s.", user.Email, app.Name)
		}
		if appxAppUserGrant(g, app.ID, user.ID) == nil {
			a.line(user.Email, "has access to", app.Name, "implied via their org role.")
			return a.succeed()
		}
	} else if appxAppUserGroup(g, app.ID, team.ID) == nil {
		return fmt.Errorf("Team does not have access to this app.")
	}

	if appRole == nil {
		targetID := team.ID
		if user != nil {
			targetID = user.ID
		}
		roleID, err := a.appxSelect("App Role:", appxAppRoleInviteChoices(g, app.ID, s.auth.UserID, targetID))
		if err != nil {
			return err
		}
		appRole = appxAppRole(g, roleID)
	}
	if appRole == nil {
		return fmt.Errorf("App role not found")
	}

	grant := map[string]any{"appId": app.ID, "appRoleId": appRole.ID}
	kind := "team"
	if user != nil {
		grant["userId"] = user.ID
		kind = "user"
	} else {
		grant["userGroupId"] = team.ID
	}
	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/client/GRANT_APPS_ACCESS",
		Payload: []any{grant},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, fmt.Sprintf("Failed changing the %s access to the app role.", kind))
	}

	a.line("App access was updated.")
	fields := cliout.Object{}
	if id := resultID(res); id != nil {
		fields = append(fields, cliout.Field{Key: "id", Value: id})
	}
	fields = append(fields,
		cliout.Field{Key: "appId", Value: app.ID},
		cliout.Field{Key: "appRoleId", Value: appRole.ID},
		cliout.Field{Key: "appRoleName", Value: appRole.Name},
	)
	if user != nil {
		fields = append(fields, cliout.Field{Key: "userId", Value: user.ID})
	} else {
		fields = append(fields, cliout.Field{Key: "userGroupId", Value: team.ID})
	}
	return a.writeOut(fields)
}

// runAppsDuplicate mirrors apps_cmd/duplicate.ts. CREATE_APP initializes the
// new app's base environments in the core; branch environments and their keys
// are created here, and COMMIT_ENVS {initEnvs:true} initializes any env whose
// key is still missing before the values are committed.
func (a *app) runAppsDuplicate(appArg, dir string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	appArg = s.defaultAppArg(appArg)
	var sourceApp *coreproc.Obj
	if appArg != "" {
		sourceApp = s.state.Graph.App(appArg)
	}
	if sourceApp == nil {
		apps := s.state.Graph.Apps()
		if len(apps) == 0 {
			a.line("There are no apps to duplicate.")
			return a.succeed()
		}
		options := make([]prompt.Option, 0, len(apps))
		for _, candidate := range apps {
			options = append(options, prompt.Option{Value: candidate.Name, Label: candidate.Name})
		}
		appName, err := a.appxSelect("App:", options)
		if err != nil {
			return err
		}
		sourceApp = s.state.Graph.App(appName)
	}
	if sourceApp == nil {
		return fmt.Errorf("App not found")
	}

	sourceEnvironments := s.state.Graph.EnvironmentsByEnvParentID()[sourceApp.ID]

	newApp, err := a.appxCreateApp(s, sourceApp.Name+" (copy)", dir, false, true)
	if err != nil {
		return err
	}

	newEnvironments := s.state.Graph.EnvironmentsByEnvParentID()[newApp.ID]
	newEnvToSourceEnvID := map[string]string{}
	sourceEnvToNewEnvID := map[string]string{}
	for _, newEnvironment := range newEnvironments {
		var sourceEnvironment *coreproc.Obj
		for i := range sourceEnvironments {
			if sourceEnvironments[i].EnvironmentRoleID == newEnvironment.EnvironmentRoleID &&
				sourceEnvironments[i].IsSub == newEnvironment.IsSub {
				sourceEnvironment = &sourceEnvironments[i]
				break
			}
		}
		if sourceEnvironment == nil {
			continue
		}
		newEnvToSourceEnvID[newEnvironment.ID] = sourceEnvironment.ID
		sourceEnvToNewEnvID[sourceEnvironment.ID] = newEnvironment.ID
	}

	// Create the source app's branches under the new app.
	for _, sourceBranch := range sourceEnvironments {
		if !sourceBranch.IsSub {
			continue
		}
		parentID := sourceEnvToNewEnvID[sourceBranch.ParentEnvironmentID]
		beforeIDs := map[string]bool{}
		for _, env := range s.state.Graph.EnvironmentsByEnvParentID()[newApp.ID] {
			beforeIDs[env.ID] = true
		}
		res, err := s.dispatch(coreproc.Action{
			Type: "envkey/api/CREATE_ENVIRONMENT",
			Payload: map[string]any{
				"envParentId":         newApp.ID,
				"environmentRoleId":   sourceBranch.EnvironmentRoleID,
				"isSub":               true,
				"subName":             sourceBranch.SubName,
				"parentEnvironmentId": parentID,
			},
		})
		if err != nil {
			return err
		}
		if !res.Success {
			return actionFailure(res, "Failed to create branch.")
		}
		var newBranch *coreproc.Obj
		for _, env := range s.state.Graph.EnvironmentsByEnvParentID()[newApp.ID] {
			if !beforeIDs[env.ID] {
				copy := env
				newBranch = &copy
				break
			}
		}
		if newBranch == nil {
			return fmt.Errorf("Failed to create branch.")
		}
		newEnvToSourceEnvID[newBranch.ID] = sourceBranch.ID
		sourceEnvToNewEnvID[sourceBranch.ID] = newBranch.ID

		// The api CREATE_ENVIRONMENT proxy does not generate env keys; init
		// the new branch's key before writing its values.
		initRes, err := s.dispatch(coreproc.Action{
			Type: "envkey/client/COMMIT_ENVS",
			Payload: map[string]any{
				"pendingEnvironmentIds": []any{newBranch.ID},
				"initEnvs":              true,
			},
		})
		if err != nil {
			return err
		}
		if !initRes.Success {
			return actionFailure(initRes, "Failed to commit envs.")
		}
	}

	if err := a.fetchEnvsIfNeeded(s, sourceApp.ID); err != nil {
		return err
	}

	// Import variables, remapping inheritsEnvironmentId to the new envs.
	for _, newEnvironment := range s.state.Graph.EnvironmentsByEnvParentID()[newApp.ID] {
		sourceEnvironmentID := newEnvToSourceEnvID[newEnvironment.ID]
		variables, _ := s.state.EnvVariables(sourceEnvironmentID)
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(variables, &raw); err != nil {
			continue
		}
		for entryKey, rawValue := range raw {
			var update map[string]any
			if err := json.Unmarshal(rawValue, &update); err != nil {
				continue
			}
			stripped, _ := appxStripNulls(update).(map[string]any)
			if stripped == nil {
				stripped = map[string]any{}
			}
			update = stripped
			if inherited, ok := update["inheritsEnvironmentId"].(string); ok && inherited != "" {
				if mapped := sourceEnvToNewEnvID[inherited]; mapped != "" {
					update["inheritsEnvironmentId"] = mapped
				} else {
					delete(update, "inheritsEnvironmentId")
				}
			}
			res, err := s.dispatch(coreproc.Action{
				Type: "envkey/client/UPDATE_ENTRY_VAL",
				Payload: map[string]any{
					"envParentId":   newApp.ID,
					"environmentId": newEnvironment.ID,
					"entryKey":      entryKey,
					"update":        update,
				},
			})
			if err != nil {
				return err
			}
			if !res.Success {
				return actionFailure(res, fmt.Sprintf(
					"Failed to set environment: %s, key: %s",
					s.state.Graph.EnvName(newEnvironment.ID), entryKey))
			}
		}
	}

	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/client/COMMIT_ENVS",
		Payload: map[string]any{"initEnvs": true},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Failed to commit envs.")
	}

	a.line("App was duplicated.")
	return a.writeOut(cliout.Object{{Key: "appId", Value: newApp.ID}})
}
