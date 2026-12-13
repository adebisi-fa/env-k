package cmd

import (
	"fmt"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/prompt"
	"github.com/spf13/cobra"
)

func (a *app) envsPendingCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "pending",
		Short: "List pending environment changes",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return a.runEnvsPending()
		},
	}
}

func (a *app) envsResetCommand() *cobra.Command {
	var (
		localOverride   bool
		overrideForUser string
		vars            []string
	)
	cmd := &cobra.Command{
		Use:   "reset [app-or-block] [environment]",
		Short: "Reset pending environment changes",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			appArg, envArg := "", ""
			if len(args) > 0 {
				appArg = strings.ToLower(args[0])
			}
			if len(args) > 1 {
				envArg = strings.ToLower(args[1])
			}
			return a.runEnvsReset(appArg, envArg, localOverride, overrideForUser, vars)
		},
	}
	cmd.Flags().BoolVarP(&localOverride, "local-override", "l", false, "Reset local overrides for the current user")
	cmd.Flags().BoolVar(&localOverride, "local-overrides", false, "alias for --local-override")
	cmd.Flags().StringVarP(&overrideForUser, "override-for-user", "u", "", "Reset local overrides for another user")
	cmd.Flags().StringVar(&overrideForUser, "overrides-for-user", "", "alias for --override-for-user")
	cmd.Flags().StringSliceVarP(&vars, "vars", "k", nil, "Which variables to reset")
	cmd.Flags().StringSliceVar(&vars, "keys", nil, "alias for --vars")
	return cmd
}

func (a *app) runEnvsPending() error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	envParentIDs := []string{}
	seen := map[string]bool{}
	for _, action := range s.state.PendingEnvActions() {
		if !seen[action.EnvParentID] {
			seen[action.EnvParentID] = true
			envParentIDs = append(envParentIDs, action.EnvParentID)
		}
	}
	for _, id := range envParentIDs {
		if err := a.fetchEnvsIfNeeded(s, id); err != nil {
			return err
		}
	}
	summary, table, diffs, pending := getPendingOutput(s.state, nil)
	if pending {
		a.line(summary, "\n")
		a.line(table)
		a.line("\nUse", "envkey commit", "or", "envkey reset", "to selectively commit or cancel your changes.\n")
	} else {
		a.line("\nNo changes pending.\n")
	}
	var pendingValue any
	if len(diffs) > 0 {
		pendingValue = diffs
	}
	return a.writeOut(cliout.Object{{Key: "pending", Value: pendingValue}})
}

func (a *app) runEnvsReset(appArg, envArg string, localOverride bool, overrideForUser string, vars []string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	shouldResetAll := appArg == ""
	var filter *pendingFilter
	var pendingEnvironmentIDs []string
	overrideUserID := ""
	if localOverride {
		overrideUserID = s.auth.UserID
	} else if overrideForUser != "" {
		overrideUserID = overrideForUser
	}

	if shouldResetAll {
		if len(vars) > 0 {
			filter = &pendingFilter{entryKeys: keySet(vars)}
		}
	} else {
		envParent := findEnvParent(g, appArg)
		if envParent == nil {
			return fmt.Errorf("Invalid app-or-block.")
		}
		if overrideUserID != "" {
			user := findOverrideUser(g, overrideUserID)
			if user == nil {
				return fmt.Errorf("User not found for override.")
			}
			localsID := localsEnvID(envParent.ID, user.ID)
			filter = &pendingFilter{
				envParentIDs:   map[string]bool{envParent.ID: true},
				environmentIDs: map[string]bool{localsID: true},
				entryKeys:      keySet(vars),
			}
			pendingEnvironmentIDs = []string{localsID}
		} else {
			environment, err := a.resolvePendingEnvironment(s, envParent, envArg)
			if err != nil {
				return err
			}
			filter = &pendingFilter{
				envParentIDs:   map[string]bool{envParent.ID: true},
				environmentIDs: map[string]bool{environment.ID: true},
				entryKeys:      keySet(vars),
			}
			pendingEnvironmentIDs = []string{environment.ID}
		}
	}

	summary, table, _, pending := getPendingOutput(s.state, filter)
	if !pending {
		a.line("There are no pending changes for these options.")
		return a.succeed()
	}
	a.line(summary, "\n"+table+"\nUse `envkey reset [app-or-block] [environment]` to selectively reset changes.\n")

	if !a.auto() {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		label := "Reset all pending changes?"
		if appArg != "" {
			label = fmt.Sprintf("Reset pending changes for %s?", appArg)
		}
		ok, err := p.Confirm(label, false)
		if err != nil {
			return err
		}
		if !ok {
			a.line("Reset aborted.")
			return nil
		}
	}

	payload := map[string]any{}
	if len(pendingEnvironmentIDs) > 0 {
		payload["pendingEnvironmentIds"] = pendingEnvironmentIDs
	}
	if len(vars) > 0 {
		payload["entryKeys"] = vars
	}
	res, err := s.dispatch(coreproc.Action{Type: "envkey/client/RESET_ENVS", Payload: payload})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Failed to reset pending environment changes.")
	}
	a.line("Pending changes were reset.")

	postSummary, postTable, diffs, postPending := getPendingOutput(s.state, nil)
	var pendingValue any
	if len(diffs) > 0 {
		pendingValue = diffs
	}
	if err := a.writeOut(cliout.Object{
		{Key: "entryKeys", Value: vars},
		{Key: "pending", Value: pendingValue},
	}); err != nil {
		return err
	}
	if postPending {
		a.line(postSummary, "\n", postTable)
		return nil
	}
	a.line("No more changes are pending.")
	return nil
}

func keySet(keys []string) map[string]bool {
	if len(keys) == 0 {
		return nil
	}
	out := make(map[string]bool, len(keys))
	for _, k := range keys {
		out[k] = true
	}
	return out
}

// resolvePendingEnvironment returns the named environment, or prompts for one
// of the environments with pending edits when the argument is missing.
func (a *app) resolvePendingEnvironment(s *session, envParent *coreproc.Obj, envArg string) (*coreproc.Obj, error) {
	if envArg != "" {
		environment := s.state.Graph.FindEnvironment(envParent.ID, envArg)
		if environment == nil {
			return nil, fmt.Errorf("Environment %s does not exist, or you don't have access.", envArg)
		}
		return environment, nil
	}
	choices := []coreproc.Obj{}
	for _, env := range s.state.Graph.EnvironmentsByEnvParentID()[envParent.ID] {
		if _, _, _, pending := getPendingOutput(s.state, &pendingFilter{
			envParentIDs:   map[string]bool{envParent.ID: true},
			environmentIDs: map[string]bool{env.ID: true},
		}); pending {
			choices = append(choices, env)
		}
	}
	if len(choices) == 0 {
		return nil, fmt.Errorf("No environments for %s have pending updates.", envParent.Name)
	}
	p, err := a.prompter()
	if err != nil {
		return nil, err
	}
	options := make([]prompt.Option, 0, len(choices))
	for _, env := range choices {
		options = append(options, prompt.Option{Value: env.ID, Label: s.state.Graph.EnvName(env.ID)})
	}
	id, err := p.Select("Choose an environment:", options, 0)
	if err != nil {
		return nil, err
	}
	for _, env := range choices {
		if env.ID == id {
			copy := env
			return &copy, nil
		}
	}
	return nil, errMissingArguments
}
