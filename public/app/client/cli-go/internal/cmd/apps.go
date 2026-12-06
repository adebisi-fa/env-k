package cmd

import (
	"fmt"
	"sort"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli-go/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli-go/internal/coreproc"
	"github.com/spf13/cobra"
)

func (a *app) appsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "apps",
		Aliases: []string{"app"},
		Short:   "List and manage apps",
		RunE:    func(*cobra.Command, []string) error { return a.runAppsList() },
	}
	cmd.AddCommand(&cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List permitted apps",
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
	return cmd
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
