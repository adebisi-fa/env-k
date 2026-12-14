package cmd

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/spf13/cobra"
)

func (a *app) envsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "envs",
		Aliases: []string{"environments"},
		Short:   "View and manage environment variables",
		Args:    cobra.MaximumNArgs(1),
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
	var (
		branches        []string
		localOverride   bool
		overrideForUser string
	)
	var showCmd = &cobra.Command{
		Use:   "show [app-or-block] [environments...]",
		Short: "Show environment variables",
		Args:  cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			appArg := ""
			envArgs := []string{}
			if len(args) > 0 {
				appArg = args[0]
				envArgs = args[1:]
			}
			return a.runEnvsShow(appArg, envArgs, branches, localOverride, overrideForUser)
		},
	}
	showCmd.Flags().StringArrayVarP(&branches, "branches", "b", nil, "branches to show")
	showCmd.Flags().StringArrayVarP(&a.showVars, "vars", "k", nil, "which variables to show")
	showCmd.Flags().StringArrayVar(&a.showVars, "keys", nil, "alias for --vars")
	showCmd.Flags().BoolVarP(&localOverride, "local-override", "l", false, "show local overrides for the current user")
	showCmd.Flags().StringVarP(&overrideForUser, "override-for-user", "u", "", "show local overrides for another user")
	cmd.AddCommand(showCmd)

	cmd.AddCommand(a.envsSetCommand())
	cmd.AddCommand(a.envsCommitCommand())
	cmd.AddCommand(a.envsPendingCommand())
	cmd.AddCommand(a.envsResetCommand())
	cmd.AddCommand(a.envsExportCommand())
	cmd.AddCommand(a.envsImportCommand())
	return cmd
}

func (a *app) runEnvsList(arg string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	arg = s.defaultAppArg(arg)
	var envParent *coreproc.Obj
	if arg != "" {
		envParent = s.state.Graph.App(arg)
		if envParent == nil {
			envParent = s.state.Graph.Block(arg)
		}
	}
	if envParent == nil {
		// TS prompts for an app/block when the argument does not resolve.
		var perr error
		if envParent, perr = a.envsSelectAppOrBlock(s, "Choose an app or block (type to search):"); perr != nil {
			return perr
		}
		if envParent == nil {
			return errMissingArguments
		}
	}

	tree := environmentTree(s.state.Graph, envParent.ID)
	a.line(tree, "\n")
	if err := a.writeOut(cliout.Object{{Key: "environments", Value: environmentTreeJSON(s.state.Graph, envParent.ID, "", "")}}); err != nil {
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

// environmentTreeJSON mirrors getEnvironmentTreeJson. currentBranchID is only
// set when the caller knows the current branch; `envs list` (like TS) does not
// pass one, so the field is omitted there. parentEnvironmentID restricts the
// result to one base environment (branch list).
func environmentTreeJSON(g coreproc.Graph, envParentID, parentEnvironmentID, currentBranchID string) []cliout.Object {
	byParent := g.SubEnvironmentsByParentID()
	out := make([]cliout.Object, 0)
	for _, env := range g.EnvironmentsByEnvParentID()[envParentID] {
		if env.IsSub {
			continue
		}
		if parentEnvironmentID != "" && env.ID != parentEnvironmentID {
			continue
		}
		branches := make([]cliout.Object, 0, len(byParent[env.ID]))
		var currentBranch *cliout.Object
		for _, sub := range byParent[env.ID] {
			branch := cliout.Object{
				{Key: "id", Value: sub.ID},
				{Key: "name", Value: sub.SubName},
			}
			branches = append(branches, branch)
			if sub.ID == currentBranchID {
				copy := branch
				currentBranch = &copy
			}
		}
		entry := cliout.Object{
			{Key: "id", Value: env.ID},
			{Key: "name", Value: g.EnvName(env.ID)},
			{Key: "branches", Value: branches},
		}
		if currentBranch != nil {
			entry = append(entry, cliout.Field{Key: "currentBranch", Value: *currentBranch})
		}
		out = append(out, entry)
	}
	return out
}

func (a *app) runEnvsShow(appArg string, envArgs, branchArgs []string, localOverride bool, overrideForUser string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	appArg = s.defaultAppArg(appArg)
	envParent := s.state.Graph.App(appArg)
	if envParent == nil {
		envParent = s.state.Graph.Block(appArg)
	}
	if envParent == nil {
		// TS prompts for an app/block when the argument does not resolve.
		var perr error
		if envParent, perr = a.envsSelectAppOrBlock(s, "Choose an app or block (type to search):"); perr != nil {
			return perr
		}
		if envParent == nil {
			return errMissingArguments
		}
	}
	localsUserID := ""
	if localOverride {
		localsUserID = s.auth.UserID
	} else if overrideForUser != "" {
		user := findOverrideUser(s.state.Graph, overrideForUser)
		if user == nil {
			return fmt.Errorf("User not found for override.")
		}
		localsUserID = user.ID
		if !s.state.Graph.CanReadLocals(s.auth.UserID, envParent.ID, localsUserID) {
			return fmt.Errorf("You don't have permission to read the environment for that user.")
		}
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

	if len(branchArgs) > 0 {
		names := make(map[string]bool, len(branchArgs))
		for _, name := range branchArgs {
			names[strings.ToLower(name)] = true
		}
		byParent := s.state.Graph.SubEnvironmentsByParentID()
		var branches []coreproc.Obj
		for _, env := range environments {
			if env.IsSub {
				continue
			}
			for _, sub := range byParent[env.ID] {
				if len(names) == 0 || names[strings.ToLower(sub.SubName)] {
					branches = append(branches, sub)
				}
			}
		}
		environments = branches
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
	pendingEnvIDs := envIDs
	if localsUserID != "" {
		a.line("Fetching user overrides...")
		envIDs = []string{localsEnvID(envParent.ID, localsUserID)}
	}
	output, envsJSON := showEnvs(s.state, envParent, envIDs, entryKeys)
	a.line(output, "\n")

	pending, hasPending := pendingDiffs(s.state, envParent.ID, pendingEnvIDs, entryKeys)
	if hasPending {
		a.line("You have", "changes pending", "for some of these variables. Use", "envkey pending", "for details.\n")
	}
	var pendingValue any
	if hasPending {
		pendingValue = pending
	}
	if err := a.writeOut(cliout.Object{
		{Key: "envs", Value: envsJSON},
		{Key: "pending", Value: pendingValue},
	}); err != nil {
		return err
	}
	return nil
}

// pendingDiffs mirrors lib/envs.ts getPending's diffsByEnvironmentId for the
// displayed environments: apply the queued RFC-6902 diffs to the current
// EnvWithMeta and report per-key from/to cells. Empty => pending is null.
func pendingDiffs(st *coreproc.State, envParentID string, envIDs []string, entryKeys map[string]bool) (cliout.Object, bool) {
	pending := cliout.Object{}
	for _, envID := range envIDs {
		actions := st.PendingUpdates(envParentID, envID)
		if len(actions) == 0 || autoCommitEnabled(st, envID) {
			continue
		}
		variables, inherits := st.EnvVariables(envID)
		current, err := coreproc.EnvDoc(variables, inherits)
		if err != nil {
			continue
		}
		next, err := coreproc.EnvDoc(variables, inherits)
		if err != nil {
			continue
		}
		failed := false
		for _, action := range actions {
			patched, err := coreproc.ApplyPatch(next, action.Diffs)
			if err != nil {
				failed = true
				break
			}
			asMap, ok := patched.(map[string]any)
			if !ok {
				failed = true
				break
			}
			next = asMap
		}
		if failed {
			continue
		}

		from := coreproc.DocVariables(current)
		to := coreproc.DocVariables(next)
		_, ordered, _ := st.EnvCells(envID)
		keys := make([]string, 0, len(from)+len(to))
		seen := map[string]bool{}
		for _, k := range ordered {
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
		var extras []string
		for k := range to {
			if !seen[k] {
				seen[k] = true
				extras = append(extras, k)
			}
		}
		sort.Strings(extras)
		keys = append(keys, extras...)

		diffs := cliout.Object{}
		for _, k := range keys {
			if entryKeys != nil && !entryKeys[k] {
				continue
			}
			fromVal, hasFrom := from[k]
			toVal, hasTo := to[k]
			diff := cliout.Object{}
			switch {
			case hasFrom && !hasTo:
				diff = append(diff, cliout.Field{Key: "fromValue", Value: fromVal})
			case hasTo && !hasFrom:
				diff = append(diff, cliout.Field{Key: "toValue", Value: toVal})
			case hasFrom && hasTo && !reflect.DeepEqual(fromVal, toVal):
				diff = append(diff,
					cliout.Field{Key: "fromValue", Value: fromVal},
					cliout.Field{Key: "toValue", Value: toVal},
				)
			default:
				continue
			}
			diffs = append(diffs, cliout.Field{Key: k, Value: diff})
		}
		if len(diffs) > 0 {
			pending = append(pending, cliout.Field{Key: envID, Value: diffs})
		}
	}
	return pending, len(pending) > 0
}

// autoCommitEnabled mirrors graph.getEnvironmentOrLocalsAutoCommitEnabled for
// real environments: env settings, then the parent for branches, then the
// environment role, then the org's autoCommitLocals.
func autoCommitEnabled(st *coreproc.State, envID string) bool {
	env, ok := st.Graph[envID]
	if !ok {
		// Locals composite id: envParentId|userId.
		parts := strings.SplitN(envID, "|", 2)
		if len(parts) != 2 {
			return false
		}
		if parent, ok := st.Graph[parts[0]]; ok {
			var settings struct {
				AutoCommitLocals *bool `json:"autoCommitLocals"`
			}
			if json.Unmarshal(parent.Settings, &settings) == nil && settings.AutoCommitLocals != nil {
				return *settings.AutoCommitLocals
			}
		}
		if org := st.Graph.Org(); org != nil {
			var settings coreproc.OrgSettings
			if json.Unmarshal(org.Settings, &settings) == nil {
				return settings.Envs.AutoCommitLocals
			}
		}
		return false
	}
	if value, present := settingAutoCommit(env.Settings); present {
		return value
	}
	if env.IsSub {
		if parent, ok := st.Graph[env.ParentEnvironmentID]; ok {
			if value, present := settingAutoCommit(parent.Settings); present && value {
				return true
			}
		}
	}
	if role, ok := st.Graph[env.EnvironmentRoleID]; ok {
		if value, present := settingAutoCommit(role.Settings); present {
			return value
		}
	}
	if org := st.Graph.Org(); org != nil {
		var settings coreproc.OrgSettings
		if json.Unmarshal(org.Settings, &settings) == nil {
			return settings.Envs.AutoCommitLocals
		}
	}
	return false
}

func settingAutoCommit(raw json.RawMessage) (bool, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return false, false
	}
	var settings struct {
		AutoCommit *bool `json:"autoCommit"`
	}
	if json.Unmarshal(raw, &settings) != nil || settings.AutoCommit == nil {
		return false, false
	}
	return *settings.AutoCommit, true
}

func (a *app) fetchEnvsIfNeeded(s *session, envParentID string) error {
	envParent, ok := s.state.Graph[envParentID]
	if !ok || envParent.EnvsOrLocalsUpdatedAt == 0 {
		return nil
	}
	if fetched := s.state.EnvsFetchedAt[envParentID]; fetched >= envParent.EnvsOrLocalsUpdatedAt {
		return nil
	}
	a.spinnerStart("Fetching and decrypting...")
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
		name := ""
		if strings.Contains(envID, "|") {
			// Override environments: the column is the user's full name
			// (lib/envs.ts getShowEnvsTable).
			name = overrideEnvDisplayName(st.Graph, envID)
		} else {
			name = strings.ToLower(st.Graph.EnvName(envID))
			if env, ok := st.Graph[envID]; ok && env.IsSub {
				name = strings.ToLower(st.Graph.EnvName(env.ParentEnvironmentID)) + " > " + name
			}
		}
		title = append(title, clitable.Cell{Content: name, HAlign: clitable.AlignCenter, SetHAlign: true})

		_, keys, inherits := st.EnvCells(envID)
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
	}

	table := &clitable.Table{}
	if len(envIDs) > 1 {
		widths := []int{30}
		for range envIDs {
			widths = append(widths, 34)
		}
		table.ColWidths = widths
	}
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
