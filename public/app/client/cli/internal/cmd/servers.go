package cmd

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/spf13/cobra"
)

func (a *app) serversCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "servers",
		Aliases: []string{"server"},
		Short:   "Commands to manage server ENVKEYs",
		Args:    cobra.MaximumNArgs(1),
		RunE:    func(*cobra.Command, []string) error { return a.runServersList("") },
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list [app]",
		Short: "List server ENVKEYs for an app",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			app := ""
			if len(args) > 0 {
				app = args[0]
			}
			return a.runServersList(app)
		},
	})
	var branch string
	create := &cobra.Command{
		Use:   "create [app] [environment] [server-name]",
		Short: "Create a new server ENVKEY",
		Args:  cobra.MaximumNArgs(3),
		RunE: func(_ *cobra.Command, args []string) error {
			app, environment, serverName := "", "", ""
			if len(args) > 0 {
				app = args[0]
			}
			if len(args) > 1 {
				environment = strings.ToLower(args[1])
			}
			if len(args) > 2 {
				serverName = args[2]
			}
			return a.runServersCreate(app, environment, strings.ToLower(branch), serverName)
		},
	}
	create.Flags().StringVarP(&branch, "branch", "b", "", "branch when environment is a parent")
	cmd.AddCommand(create)
	return cmd
}

func (a *app) runServersList(appArg string) error {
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
		return errMissingArguments
	}

	servers := []coreproc.Obj{}
	for _, k := range s.state.Graph.Servers() {
		if k.AppID == app.ID {
			servers = append(servers, k)
		}
	}
	sort.SliceStable(servers, func(i, j int) bool {
		if servers[i].Name != servers[j].Name {
			return servers[i].Name < servers[j].Name
		}
		return servers[i].ID < servers[j].ID
	})

	if len(servers) == 0 {
		a.line(fmt.Sprintf("There are no servers viewable for the app %s.", app.Name), "\n",
			"\nUse envkey servers create to add a new server ENVKEY.")
		return a.succeed()
	}

	plural := "s"
	if len(servers) == 1 {
		plural = ""
	}
	a.line(fmt.Sprintf("You have access to %d server%s for %s:", len(servers), plural, app.Name))
	if err := a.fetchEnvsIfNeeded(s, app.ID); err != nil {
		return err
	}
	a.line(writeEnvKeyTable(s.state.Graph, servers, app.ID))
	return a.writeOut(cliout.Object{{Key: "serverKeys", Value: pickServers(servers)}})
}

func pickServers(servers []coreproc.Obj) []cliout.Object {
	out := make([]cliout.Object, 0, len(servers))
	for _, k := range servers {
		out = append(out, cliout.Object{
			{Key: "id", Value: k.ID},
			{Key: "name", Value: k.Name},
			{Key: "environmentId", Value: k.EnvironmentID},
		})
	}
	return out
}

func (a *app) runServersCreate(appArg, environmentArg, branch, serverName string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	appArg, environmentArg = s.defaultAppArg(appArg), s.defaultEnvArg(environmentArg)
	userID := s.auth.UserID
	graph := s.state.Graph

	// license check
	if org := graph.Org(); org != nil {
		if license := graph.License(); license != nil {
			now := time.Now().UnixMilli()
			numActive := org.ServerEnvkeyCount
			licenseExpired := license.ExpiresAt != -1 && now > license.ExpiresAt
			if (license.MaxServerEnvkeys != -1 && numActive >= license.MaxServerEnvkeys) || licenseExpired {
				var message string
				if licenseExpired {
					provisional := ""
					if license.Provisional {
						provisional = "provisional "
					}
					message = fmt.Sprintf("Your org's %slicense has expired.", provisional)
				} else {
					plural := "s"
					if license.MaxServerEnvkeys == 1 {
						plural = ""
					}
					message = fmt.Sprintf("Your org has reached its limit of %d ENVKEY%s.", license.MaxServerEnvkeys, plural)
				}
				action := "upgrade"
				if licenseExpired {
					action = "renew"
				}
				if graph.HasOrgPermission(userID, "org_manage_billing") {
					message += fmt.Sprintf("\nTo create more servers, %s your org's license.", action)
				} else {
					message += fmt.Sprintf("\nTo create more servers, ask an admin to %s your org's license.", action)
				}
				return errors.New(message)
			}
		}
	}

	var app *coreproc.Obj
	if appArg != "" {
		app = graph.App(appArg)
	}
	if app == nil {
		return errMissingArguments
	}

	var environmentID string
	if environmentArg != "" {
		environmentID, err = findEnvironmentWithSub(graph, app.ID, environmentArg, branch, false, nil)
		if err != nil {
			return err
		}
	}
	environmentName := environmentID
	if environmentName == "" {
		return errMissingArguments
	}
	appEnv := findAppEnvironment(graph, app.ID, environmentName)
	if appEnv == nil {
		return fmt.Errorf("Environment %s does not exist, or you don't have access.", environmentName)
	}
	envRole, ok := graph[appEnv.EnvironmentRoleID]
	if !ok || !envRole.HasServers {
		return fmt.Errorf("Environment role %s does not allow server keys.", envRole.Name)
	}
	if !graph.CanCreateServer(userID, appEnv.ID) {
		return fmt.Errorf("You don't have permission to create a server for this environment.")
	}
	if serverName == "" {
		return errMissingArguments
	}
	for _, server := range graph.Servers() {
		if server.AppID == app.ID && server.Name == serverName {
			return fmt.Errorf("A server already exists with that name for the app.")
		}
	}

	res, err := s.dispatch(coreproc.Action{
		Type: "envkey/client/CREATE_SERVER",
		Payload: map[string]any{
			"name":          serverName,
			"appId":         app.ID,
			"environmentId": appEnv.ID,
		},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Creating the server envkey failed.")
	}

	graph = s.state.Graph
	candidates := []coreproc.Obj{}
	for _, server := range graph.Servers() {
		if server.AppID == app.ID && server.EnvironmentID == appEnv.ID && server.Name == serverName {
			candidates = append(candidates, server)
		}
	}
	if len(candidates) == 0 {
		return fmt.Errorf("Error fetching newly created server to display key.")
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].CreatedAt < candidates[j].CreatedAt })
	newServer := candidates[len(candidates)-1]
	parts, ok := s.state.GeneratedEnvkeys[newServer.ID]
	if !ok {
		return fmt.Errorf("Error fetching newly created server to display key.")
	}
	fullKey := keyableFullKey(parts, s.auth)

	table := &clitable.Table{}
	envDisplay := graph.EnvName(appEnv.ID)
	if appEnv.IsSub && appEnv.ParentEnvironmentID != "" {
		envDisplay = graph.EnvName(appEnv.ParentEnvironmentID) + " > " + envDisplay
	}
	table.Rows = [][]clitable.Cell{
		{{Content: "Name:"}, {Content: newServer.Name}},
		{{Content: "App:"}, {Content: app.Name}},
		{{Content: "Environment:"}, {Content: envDisplay}},
	}
	a.line(table.String())
	a.line("Server Key:", "\nENVKEY="+fullKey)
	if err := a.writeOut(cliout.Object{
		{Key: "serverKey", Value: fullKey},
		{Key: "id", Value: newServer.ID},
		{Key: "appId", Value: app.ID},
	}); err != nil {
		return err
	}

	a.line("")
	a.line("Set it as an environment variable on your server.")
	a.line("")
	a.line("Or put it in a file at:", "$HOME/.env")
	a.line("")
	a.line("To enable multiple ENVKEYs on one server, instead put it in a file at:",
		"$HOME/.envkey/apps/"+app.ID+".env")

	_, err = s.dispatch(coreproc.Action{
		Type:    "envkey/client/CLEAR_GENERATED_ENVKEY",
		Payload: map[string]any{"keyableParentId": newServer.ID},
	})
	return err
}
