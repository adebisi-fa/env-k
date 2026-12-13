package cmd

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/prompt"
	"github.com/spf13/cobra"
)

func (a *app) initCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "init [app]",
		Short: "Initialize the current directory to a new or existing EnvKey app",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			appArg := ""
			if len(args) > 0 {
				appArg = args[0]
			}
			return a.runInit(appArg)
		},
	}
}

// runInit mirrors cli-ts/src/commands/init.ts: attach an existing app, or
// prompt existing-vs-create and create a new one through the shared create
// path (which writes .envkey via CREATE_APP's path).
func (a *app) runInit(appArg string) error {
	s, err := a.initCoreForced(true)
	if err != nil {
		return err
	}
	g := s.state.Graph

	initType := ""
	var app *coreproc.Obj
	if appArg != "" {
		app = g.App(appArg)
		initType = "existing"
	}

	if app == nil {
		apps := g.Apps()
		switch {
		case !g.CanCreateApp(s.auth.UserID):
			initType = "existing"
		case len(apps) > 0:
			initType, err = a.appxSelect("Do you want to:", []prompt.Option{
				{Value: "existing", Label: "Attach an existing EnvKey app"},
				{Value: "create", Label: "Create a new EnvKey app and attach it"},
			})
			if err != nil {
				return err
			}
		default:
			initType = "create"
		}

		if initType == "existing" {
			if len(apps) == 0 {
				a.line("There are no apps to attach.")
				return a.succeed()
			}
			appName, err := a.appxSelect("App:", appxAppChoices(g))
			if err != nil {
				return err
			}
			app = g.App(appName)
		} else if initType == "create" {
			cwd, err := os.Getwd()
			if err != nil {
				return err
			}
			app, err = a.appxCreateApp(s, appArg, cwd, true, false)
			if err != nil {
				return err
			}
		}
	}

	if app == nil {
		return errors.New("No apps can be attached.")
	}

	if initType == "existing" {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		payload := struct {
			AppID string `json:"appId"`
			OrgID string `json:"orgId"`
		}{AppID: app.ID, OrgID: s.auth.OrgID}
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(cwd, ".envkey"), raw, 0666); err != nil {
			return errors.New("Couldn't create new app .envkey config file")
		}
		a.line("Wrote .envkey file to " + cwd)
		a.line("It should be checked in to version control.")
		return a.writeOut(cliout.Object{})
	}

	return a.writeOut(cliout.Object{
		{Key: "name", Value: app.Name},
		{Key: "id", Value: app.ID},
	})
}
