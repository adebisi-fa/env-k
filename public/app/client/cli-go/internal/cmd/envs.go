package cmd

import (
	"fmt"
	"sort"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli-go/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli-go/internal/coreproc"
	"github.com/spf13/cobra"
)

func (a *app) envsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "envs",
		Aliases: []string{"environments"},
		Short:   "View and manage environment variables",
		RunE:    func(*cobra.Command, []string) error { return a.runEnvsList("") },
	}
	cmd.AddCommand(&cobra.Command{
		Use:     "list [app-or-block]",
		Aliases: []string{"ls"},
		Short:   "List environments for an app or block",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			arg := ""
			if len(args) > 0 {
				arg = args[0]
			}
			return a.runEnvsList(arg)
		},
	})
	var showCmd = &cobra.Command{
		Use:   "show [app-or-block] [environments...]",
		Short: "Show environment variables",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			appArg := args[0]
			envArgs := args[1:]
			return a.runEnvsShow(appArg, envArgs)
		},
	}
	showCmd.Flags().StringArrayP("branches", "b", nil, "branches to show")
	showCmd.Flags().StringArrayVarP(&a.showVars, "vars", "k", nil, "which variables to show")
	showCmd.Flags().BoolP("local-override", "l", false, "show local overrides for the current user")
	showCmd.Flags().StringP("override-for-user", "u", "", "show local overrides for another user")
	cmd.AddCommand(showCmd)
	return cmd
}

func (a *app) runEnvsList(arg string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	var envParent *coreproc.Obj
	if arg != "" {
		envParent = s.state.Graph.App(arg)
		if envParent == nil {
			envParent = s.state.Graph.Block(arg)
		}
	}
	if envParent == nil {
		return fmt.Errorf("App or block not found.")
	}

	tree := environmentTree(s.state.Graph, envParent.ID)
	a.line(tree, "\n")
	if err := a.writeOut(cliout.Object{{Key: "environments", Value: environmentTreeJSON(s.state.Graph, envParent.ID)}}); err != nil {
		return err
	}
	return nil
}

func environmentTree(g coreproc.Graph, envParentID string) string {
	byParent := g.SubEnvironmentsByParentID()
	lines := []string{}
	for _, env := range g.EnvironmentsByEnvParentID()[envParentID] {
		if env.IsSub {
			continue
		}
		lines = append(lines, g.EnvName(env.ID))
		for _, sub := range byParent[env.ID] {
			lines = append(lines, "├──"+sub.SubName)
		}
	}
	return strings.Join(lines, "\n")
}

func environmentTreeJSON(g coreproc.Graph, envParentID string) []cliout.Object {
	byParent := g.SubEnvironmentsByParentID()
	out := make([]cliout.Object, 0)
	for _, env := range g.EnvironmentsByEnvParentID()[envParentID] {
		if env.IsSub {
			continue
		}
		branches := make([]cliout.Object, 0, len(byParent[env.ID]))
		for _, sub := range byParent[env.ID] {
			branches = append(branches, cliout.Object{
				{Key: "id", Value: sub.ID},
				{Key: "name", Value: sub.SubName},
			})
		}
		out = append(out, cliout.Object{
			{Key: "id", Value: env.ID},
			{Key: "name", Value: g.EnvName(env.ID)},
			{Key: "branches", Value: branches},
		})
	}
	return out
}

func (a *app) runEnvsShow(appArg string, envArgs []string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	envParent := s.state.Graph.App(appArg)
	if envParent == nil {
		envParent = s.state.Graph.Block(appArg)
	}
	if envParent == nil {
		return fmt.Errorf("App or block not found.")
	}

	environments := s.state.Graph.EnvironmentsByEnvParentID()[envParent.ID]
	if len(envArgs) > 0 {
		names := make(map[string]bool, len(envArgs))
		for _, name := range envArgs {
			names[strings.ToLower(name)] = true
		}
		filtered := environments[:0]
		for _, env := range environments {
			if names[strings.ToLower(s.state.Graph.EnvName(env.ID))] {
				filtered = append(filtered, env)
			}
		}
		environments = filtered
	}

	if err := a.fetchEnvsIfNeeded(s, envParent.ID); err != nil {
		return err
	}

	var entryKeys map[string]bool
	if len(a.showVars) > 0 {
		entryKeys = make(map[string]bool, len(a.showVars))
		for _, k := range a.showVars {
			entryKeys[k] = true
		}
	}

	envIDs := make([]string, 0, len(environments))
	for _, env := range environments {
		envIDs = append(envIDs, env.ID)
	}
	output, envsJSON := showEnvs(s.state, envParent, envIDs, entryKeys)
	a.line(output, "\n")
	if err := a.writeOut(cliout.Object{
		{Key: "envs", Value: envsJSON},
		{Key: "pending", Value: nil},
	}); err != nil {
		return err
	}
	return nil
}

func (a *app) fetchEnvsIfNeeded(s *session, envParentID string) error {
	envParent, ok := s.state.Graph[envParentID]
	if !ok || envParent.EnvsOrLocalsUpdatedAt == 0 {
		return nil
	}
	if fetched := s.state.EnvsFetchedAt[envParentID]; fetched >= envParent.EnvsOrLocalsUpdatedAt {
		return nil
	}
	res, err := s.dispatch(coreproc.Action{
		Type: "envkey/client/FETCH_ENVS",
		Payload: map[string]any{
			"byEnvParentId": map[string]any{
				envParentID: map[string]any{"envs": true},
			},
		},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Fetching environments failed.")
	}
	return nil
}

// showEnvs mirrors lib/envs.ts getShowEnvs: at most 3 environments per table.
func showEnvs(st *coreproc.State, envParent *coreproc.Obj, envIDs []string, entryKeys map[string]bool) (string, cliout.Object) {
	outputs := []string{}
	envs := cliout.Object{}
	for i := 0; i < len(envIDs); i += 3 {
		end := i + 3
		if end > len(envIDs) {
			end = len(envIDs)
		}
		text, tableEnvs := showEnvsTable(st, envParent, envIDs[i:end], entryKeys)
		outputs = append(outputs, text)
		envs = append(envs, tableEnvs...)
	}
	return strings.Join(outputs, "\n\n"), envs
}

func showEnvsTable(st *coreproc.State, envParent *coreproc.Obj, envIDs []string, entryKeys map[string]bool) (string, cliout.Object) {
	title := []clitable.Cell{{Content: envParent.Name}}
	keySet := map[string]bool{}
	envs := cliout.Object{}
	for _, envID := range envIDs {
		name := strings.ToLower(st.Graph.EnvName(envID))
		title = append(title, clitable.Cell{Content: name, HAlign: clitable.AlignCenter, SetHAlign: true})

		cells, keys, inherits := st.EnvCells(envID)
		for _, k := range keys {
			if entryKeys != nil && !entryKeys[k] {
				continue
			}
			keySet[k] = true
		}
		variables, _ := st.EnvVariables(envID)
		envs = append(envs, cliout.Field{Key: envID, Value: cliout.Object{
			{Key: "variables", Value: variables},
			{Key: "inherits", Value: inherits},
		}})
		_ = cells
	}

	table := &clitable.Table{}
	table.Rows = append(table.Rows, title)
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		row := []clitable.Cell{{Content: k}}
		for _, envID := range envIDs {
			cells, _, _ := st.EnvCells(envID)
			row = append(row, clitable.Cell{
				Content:   envCellDisplay(st.Graph, cells[k]),
				HAlign:    clitable.AlignCenter,
				SetHAlign: true,
			})
		}
		table.Rows = append(table.Rows, row)
	}
	if len(keys) == 0 {
		table.Rows = append(table.Rows, []clitable.Cell{{Content: "No config yet", ColSpan: len(envIDs) + 1}})
	}
	return table.String(), envs
}

func envCellDisplay(g coreproc.Graph, cell coreproc.EnvCell) string {
	if cell.InheritsEnvironmentID != "" {
		return "inherits:" + strings.ToLower(g.EnvName(cell.InheritsEnvironmentID))
	}
	if cell.IsEmpty {
		return "empty string"
	}
	if cell.Val != nil {
		return *cell.Val
	}
	return "undefined"
}
