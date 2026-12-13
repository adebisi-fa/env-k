package cmd

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/spf13/cobra"
)

func (a *app) appsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "apps",
		Aliases: []string{"app"},
		Short:   "List and manage apps",
		Args:    cobra.NoArgs,
		RunE:    func(*cobra.Command, []string) error { return a.runAppsList() },
	}
	cmd.AddCommand(&cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List permitted apps",
		Args:    cobra.NoArgs,
		RunE:    func(*cobra.Command, []string) error { return a.runAppsList() },
	})
	var collaboratorsCmd = &cobra.Command{
		Use:     "collaborators [app]",
		Aliases: []string{"people"},
		Short:   "List people with access to a specific app",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			appArg := ""
			if len(args) > 0 {
				appArg = args[0]
			}
			return a.runAppsCollaborators(appArg)
		},
	}
	cmd.AddCommand(collaboratorsCmd)

	var createDir string
	var createCmd = &cobra.Command{
		Use:   "create [name]",
		Short: "Create a new app",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name := ""
			if len(args) > 0 {
				name = args[0]
			}
			return a.runAppsCreate(name, createDir)
		},
	}
	createCmd.Flags().StringVar(&createDir, "dir", "", "root directory of app (to create .envkey file)")
	cmd.AddCommand(createCmd)

	cmd.AddCommand(&cobra.Command{
		Use:   "delete [app]",
		Short: "Delete an app and all its environments",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			appArg := ""
			if len(args) > 0 {
				appArg = args[0]
			}
			return a.runAppsDelete(appArg)
		},
	})

	var currentShort bool
	var currentCmd = &cobra.Command{
		Use:   "current",
		Short: "Show the app detected from an ENVKEY, .env file, or .envkey config file",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.runAppsCurrent(currentShort) },
	}
	currentCmd.Flags().BoolVar(&currentShort, "short", false, "print only org and app name")
	cmd.AddCommand(currentCmd)

	cmd.AddCommand(&cobra.Command{
		Use:   "cli-keys [app]",
		Short: "List CLI keys with access to a specific app",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			appArg := ""
			if len(args) > 0 {
				appArg = args[0]
			}
			return a.runAppsCliKeys(appArg)
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "revoke-access [app] [person-or-team]",
		Short: "Revoke app access",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			values := make([]string, 2)
			copy(values, args)
			return a.runAppsRevokeAccess(values[0], values[1])
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "update-access [app] [person-or-team] [app-role]",
		Short: "Update app access level",
		Args:  cobra.MaximumNArgs(3),
		RunE: func(_ *cobra.Command, args []string) error {
			values := make([]string, 3)
			copy(values, args)
			return a.runAppsUpdateAccess(values[0], values[1], values[2])
		},
	})

	var duplicateDir string
	var duplicateCmd = &cobra.Command{
		Use:   "duplicate <app>",
		Short: "Duplicate an app's environments and values to a new app",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return a.runAppsDuplicate(args[0], duplicateDir)
		},
	}
	duplicateCmd.Flags().StringVar(&duplicateDir, "dir", "", "root directory of app (to create .envkey file)")
	cmd.AddCommand(duplicateCmd)

	cmd.AddCommand(&cobra.Command{
		Use:   "grant-access [app] [person-or-team] [app-role]",
		Short: "Grant access to an app",
		Args:  cobra.MaximumNArgs(3),
		RunE: func(_ *cobra.Command, args []string) error {
			values := make([]string, 3)
			copy(values, args)
			return a.runAppsGrantAccess(values[0], values[1], values[2])
		},
	})
	return cmd
}

func (a *app) runAppsCreate(name, dir string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	newApp, err := a.appxCreateApp(s, name, dir, false, false)
	if err != nil {
		return err
	}
	return a.writeOut(cliout.Object{
		{Key: "name", Value: newApp.Name},
		{Key: "id", Value: newApp.ID},
	})
}

func (a *app) runAppsGrantAccess(appArg, person, appRoleArg string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	appArg = s.defaultAppArg(appArg)
	g := s.state.Graph

	var appRole *coreproc.Obj
	if appRoleArg != "" {
		if role, ok := g[appRoleArg]; ok && role.Type == coreproc.TypeAppRole {
			appRole = &role
		} else {
			for _, role := range g.AppRoles() {
				if strings.EqualFold(role.Name, appRoleArg) {
					copy := role
					appRole = &copy
					break
				}
			}
		}
	}

	teamsByName := map[string]coreproc.Obj{}
	for _, group := range g.Groups() {
		if group.ObjectType == coreproc.TypeOrgUser {
			teamsByName[group.Name] = group
		}
	}

	var app *coreproc.Obj
	if appArg != "" {
		app = g.App(appArg)
	}
	if app == nil {
		return errMissingArguments
	}

	grantableUsers := g.AccessGrantableUsersForApp(s.auth.UserID, app.ID)
	grantableTeams := g.AccessGrantableUserGroupsForApp(s.auth.UserID, app.ID)
	if len(grantableUsers)+len(grantableTeams) == 0 {
		return fmt.Errorf("No users, CLI keys, or teams are available to grant access to.")
	}
	if person == "" {
		return errMissingArguments
	}

	user := g.FindUser(person)
	var team *coreproc.Obj
	if user == nil {
		if candidate, ok := teamsByName[person]; ok {
			copy := candidate
			team = &copy
		} else if candidate := g.FindGroup(person); candidate != nil {
			team = candidate
		}
		if team == nil {
			return fmt.Errorf("User or team not found")
		}
		if !g.CanManageUserGroups(s.auth.UserID) {
			return fmt.Errorf("You don't have permission to manage teams.")
		}
	}

	var existing *coreproc.Obj
	if user != nil {
		existing = g.AppRoleForUser(app.ID, user.ID)
	} else {
		existing = g.AppRoleForGroup(app.ID, team.ID)
	}
	if existing != nil {
		kind := "User"
		if user == nil {
			kind = "Team"
		}
		return fmt.Errorf("%s already has access to this app with the app role %s", kind, existing.Name)
	}

	if appRole == nil {
		return errMissingArguments
	}

	var grant map[string]any
	if user != nil {
		grant = map[string]any{"appId": app.ID, "appRoleId": appRole.ID, "userId": user.ID}
	} else {
		grant = map[string]any{"appId": app.ID, "appRoleId": appRole.ID, "userGroupId": team.ID}
	}
	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/client/GRANT_APPS_ACCESS",
		Payload: []any{grant},
	})
	if err != nil {
		return err
	}
	kind := "user"
	if user == nil {
		kind = "team"
	}
	if !res.Success {
		return actionFailure(res, fmt.Sprintf("Failed giving the %s access to the app role.", kind))
	}

	a.line("App access granted.")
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

// resultID extracts the optional top-level id from a dispatch result action.
func resultID(res *coreproc.DispatchResult) any {
	var action struct {
		ID *string `json:"id"`
	}
	if len(res.ResultAction) > 0 {
		_ = json.Unmarshal(res.ResultAction, &action)
	}
	if action.ID == nil {
		return nil
	}
	return *action.ID
}

func (a *app) runAppsList() error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	apps := s.state.Graph.Apps()
	if len(apps) == 0 {
		a.line("You don't have access to any apps.")
		return a.succeed()
	}
	a.line(fmt.Sprintf("You have access to %d app%s:\n", len(apps), plural(len(apps))))

	table := &clitable.Table{
		Head:      []clitable.Cell{{Content: "App Name"}, {Content: "Your Role"}},
		ColWidths: []int{35, 25},
	}
	appJSON := make([]cliout.Object, 0, len(apps))
	for _, app := range apps {
		role := s.state.Graph.AppRoleForUser(app.ID, s.auth.UserID)
		roleName := ""
		roleID := ""
		if role != nil {
			roleID = role.ID
			roleName = role.Name
		}
		table.Rows = append(table.Rows, []clitable.Cell{
			{Content: app.Name},
			{Content: roleName},
		})
		appJSON = append(appJSON, cliout.Object{
			{Key: "id", Value: app.ID},
			{Key: "name", Value: app.Name},
			{Key: "appRole", Value: cliout.Object{
				{Key: "id", Value: roleID},
				{Key: "name", Value: roleName},
			}},
		})
	}
	a.line(table.String())
	if err := a.writeOut(cliout.Object{{Key: "apps", Value: appJSON}}); err != nil {
		return err
	}
	return nil
}

func (a *app) runAppsCollaborators(appArg string) error {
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
		if a.auto() {
			return fmt.Errorf("App not found")
		}
		return fmt.Errorf("App not found")
	}

	a.line("People with access to " + app.Name + ":")
	users := s.state.Graph.OrgUsers()
	sort.SliceStable(users, func(i, j int) bool {
		return users[i].LastName+" "+users[i].FirstName < users[j].LastName+" "+users[j].FirstName
	})

	table := &clitable.Table{
		Head: []clitable.Cell{{Content: "Name"}, {Content: "Email"}, {Content: "App Role"}},
	}
	orgUsers := make([]cliout.Object, 0, len(users))
	for _, user := range users {
		role := s.state.Graph.AppRoleForUser(app.ID, user.ID)
		if role == nil {
			continue
		}
		table.Rows = append(table.Rows, []clitable.Cell{
			{Content: user.FirstName + " " + user.LastName},
			{Content: user.Email},
			{Content: role.Name},
		})
		orgUsers = append(orgUsers, cliout.Object{
			{Key: "id", Value: user.ID},
			{Key: "email", Value: user.Email},
			{Key: "appRoleId", Value: role.ID},
			{Key: "appRoleName", Value: role.Name},
		})
	}
	a.line(table.String())
	if err := a.writeOut(cliout.Object{{Key: "orgUsers", Value: orgUsers}}); err != nil {
		return err
	}
	return nil
}
