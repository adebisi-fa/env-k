package cmd

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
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

func (a *app) runInit(appArg string) error {
	s, err := a.initCoreForced(true)
	if err != nil {
		return err
	}
	var app *coreproc.Obj
	if appArg != "" {
		app = s.state.Graph.App(appArg)
	}
	if app == nil {
		// The create/select flow is interactive; this build does not prompt.
		return errMissingArguments
	}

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
