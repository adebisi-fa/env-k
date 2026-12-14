package cmd

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/spf13/cobra"
)

// versionTarget is the resolved app/block + environment (or locals) of a
// version command, mirroring lib/args.ts selectPrereqsForVersionCommands.
type versionTarget struct {
	envParent      *coreproc.Obj
	environmentID  string
	envDescription string
}

// resolveVersionTarget mirrors selectPrereqsForVersionCommands for an already
// resolved env parent. It picks the locals environment, the branch sub
// environment, or the named environment (with canReadEnv applied).
func (a *app) resolveVersionTarget(s *session, appOrBlockArg, environmentArg, branch string, localOverride bool, overrideUser string) (*versionTarget, error) {
	appOrBlockArg = s.defaultAppArg(appOrBlockArg)
	environmentArg = s.defaultEnvArg(environmentArg)
	graph := s.state.Graph

	envParent := lookupEnvParent(graph, appOrBlockArg)
	if envParent == nil {
		// TS prompts for an app/block when the argument does not resolve.
		var perr error
		if envParent, perr = a.envsSelectAppOrBlock(s, "Choose an app or block (type to search):"); perr != nil {
			return nil, perr
		}
		if envParent == nil {
			return nil, errMissingArguments
		}
	}
	target := &versionTarget{envParent: envParent}

	var appEnv *coreproc.Obj
	if localOverride || overrideUser != "" {
		localsUserID := s.auth.UserID
		if !localOverride {
			user := findOverrideUser(graph, overrideUser)
			if user == nil {
				return nil, fmt.Errorf("User not found for override.")
			}
			if !graph.CanReadLocals(s.auth.UserID, envParent.ID, user.ID) {
				return nil, fmt.Errorf("You don't have override permissions for that user.")
			}
			localsUserID = user.ID
		}
		target.environmentID = localsEnvID(envParent.ID, localsUserID)
		if localsUserID == s.auth.UserID {
			target.envDescription = "local overrides"
		} else {
			target.envDescription = "user overrides"
		}
		return target, nil
	}

	if environmentArg != "" && branch != "" {
		// lib/args.ts branch path: the environment argument must resolve to a
		// parent env of the app, the branch argument must resolve to some env,
		// and the chosen sub is the first sub under the matched parent. TS does
		// not compare the resolved branch to the chosen sub.
		parent := findEnvironment(graph, envParent.ID, environmentArg, false, nil)
		branchEnv := findEnvironment(graph, envParent.ID, branch, false, nil)
		if parent != nil && branchEnv != nil {
			for _, sub := range graph.EnvironmentsByEnvParentID()[envParent.ID] {
				if sub.IsSub && sub.ParentEnvironmentID == parent.ID {
					copy := sub
					appEnv = &copy
					break
				}
			}
		}
		if appEnv == nil {
			kind := "app"
			if envParent.Type == coreproc.TypeBlock {
				kind = "block"
			}
			return nil, fmt.Errorf("The branch does not exist, or it did not match the parent environment for the %s.", kind)
		}
	} else if environmentArg != "" {
		appEnv = findEnvironment(graph, envParent.ID, environmentArg, false, nil)
		if appEnv == nil {
			return nil, fmt.Errorf("Invalid environment")
		}
	} else {
		// TS prompts for an environment when no environment argument resolves.
		env, perr := a.envsSelectEnvironment(s, envParent.ID, "Choose an environment (type to search):", true)
		if perr != nil {
			return nil, perr
		}
		if env == nil {
			return nil, errMissingArguments
		}
		appEnv = env
	}

	if appEnv != nil {
		target.environmentID = appEnv.ID
		if !graph.CanReadEnv(s.auth.UserID, appEnv.ID) {
			return nil, fmt.Errorf("You lack permission to perform the action for that environment.")
		}
		target.envDescription = "- " + displayFullEnvName(graph, appEnv.ID)
	}
	if target.environmentID == "" {
		return nil, errMissingArguments
	}
	return target, nil
}

// fetchVersionChangesets mirrors lib/envs.ts fetchChangesetsIfNeeded; TS
// ignores dispatch failures here.
func (a *app) fetchVersionChangesets(s *session, envParentID string) error {
	if !s.state.ChangesetsNeedFetch(envParentID) {
		return nil
	}
	a.spinnerStart("Fetching and decrypting...")
	_, err := s.dispatch(coreproc.Action{
		Type: "envkey/client/FETCH_ENVS",
		Payload: map[string]any{
			"byEnvParentId": map[string]any{
				envParentID: map[string]any{"changesets": true},
			},
		},
	})
	return err
}

// parseVersionNumber mirrors yargs' coercion of a numeric positional.
func parseVersionNumber(arg string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(arg))
	if err != nil {
		return 0, false
	}
	return n, true
}

func (a *app) promptVersionNumber() (int, bool, error) {
	p, err := a.prompter()
	if err != nil {
		return 0, false, err
	}
	text, err := p.Text("Enter a version number:", "")
	if err != nil {
		return 0, false, err
	}
	n, ok := parseVersionNumber(text)
	return n, ok, nil
}

func (a *app) promptCommitNumber() (int, bool, error) {
	p, err := a.prompter()
	if err != nil {
		return 0, false, err
	}
	text, err := p.Text("Enter a commit number:", "")
	if err != nil {
		return 0, false, err
	}
	n, ok := parseVersionNumber(text)
	return n, ok, nil
}

// overrideUserForcesVersionPrompt mirrors selectPrereqsForVersionCommands
// returning shiftedPositional 0 for the --override-user path: show/diffs and
// commit-diffs then prompt for the version/commit number even when a
// positional was supplied.
func overrideUserForcesVersionPrompt(localOverride bool, overrideUser string) bool {
	return !localOverride && overrideUser != ""
}

func invalidVersionError(n int, valid bool) error {
	if !valid {
		return fmt.Errorf("Invalid version number: %v", math.NaN())
	}
	return fmt.Errorf("Invalid version number: %d", n)
}

func invalidCommitError(n int, valid bool) error {
	if !valid {
		return fmt.Errorf("Invalid commit number: %v", math.NaN())
	}
	return fmt.Errorf("Invalid commit number: %d", n)
}

// versionCommandPositionals returns the two optional positionals plus the
// optional third (version/commit) argument.
func versionCommandPositionals(args []string) (appArg, envArg, third string) {
	if len(args) > 0 {
		appArg = args[0]
	}
	if len(args) > 1 {
		envArg = args[1]
	}
	if len(args) > 2 {
		third = args[2]
	}
	return appArg, envArg, third
}

// orderedVersionKeys returns the replay order, dropping keys the replayed
// document does not contain and appending any unexpected keys sorted.
func orderedVersionKeys(order []string, values map[string]any) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, key := range order {
		if _, ok := values[key]; !ok || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, key)
	}
	extras := make([]string, 0)
	for key := range values {
		if !seen[key] {
			extras = append(extras, key)
		}
	}
	sort.Strings(extras)
	return append(out, extras...)
}

// changesetSummaryIndex mirrors getChangesetCommitNumber's forward-mode lookup
// for printChangesetSummary.
func changesetSummaryIndex(changesets []coreproc.Changeset, target coreproc.Changeset) int {
	for i, c := range changesets {
		if c.ID != "" && target.ID != "" {
			if c.ID == target.ID {
				return i
			}
			continue
		}
		if c.CreatedAt == target.CreatedAt {
			return i
		}
	}
	return 0
}

func versionFlagVars(vars, keys []string) []string {
	out := append([]string{}, vars...)
	out = append(out, keys...)
	return out
}

func (a *app) versionsShowCommand() *cobra.Command {
	var (
		branch           string
		localOverride    bool
		localOverrides   bool
		overrideUser     string
		overrideForUser  string
		overridesForUser string
		vars             []string
		keys             []string
	)
	cmd := &cobra.Command{
		Use:   "show [app-or-block] [environment] [version-num]",
		Short: "Show an environment at a specific version",
		Args:  cobra.MaximumNArgs(3),
		RunE: func(_ *cobra.Command, args []string) error {
			appArg, envArg, third := versionCommandPositionals(args)
			forUser := overrideUser
			if forUser == "" {
				forUser = overrideForUser
			}
			if forUser == "" {
				forUser = overridesForUser
			}
			return a.runVersionsShow(appArg, envArg, third, branch, localOverride || localOverrides, forUser, versionFlagVars(vars, keys))
		},
	}
	f := cmd.Flags()
	f.StringVarP(&branch, "branch", "b", "", "branch when environment is a parent")
	f.BoolVarP(&localOverride, "local-override", "l", false, "View versions for the current user local overrides")
	f.BoolVar(&localOverrides, "local-overrides", false, "alias for --local-override")
	f.StringVarP(&overrideUser, "override-user", "u", "", "View versions for the local overrides of another user")
	f.StringVar(&overrideForUser, "override-for-user", "", "alias for --override-user")
	f.StringVar(&overridesForUser, "overrides-for-user", "", "alias for --override-user")
	f.StringSliceVarP(&vars, "vars", "k", nil, "Show version for a specific variable or set of variables")
	f.StringSliceVar(&keys, "keys", nil, "alias for --vars")
	return cmd
}

func (a *app) runVersionsShow(appArg, envArg, versionArg, branch string, localOverride bool, overrideUser string, vars []string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	version := -1
	if versionArg != "" {
		if n, ok := parseVersionNumber(versionArg); ok {
			version = n
		}
	}
	target, err := a.resolveVersionTarget(s, appArg, envArg, branch, localOverride, overrideUser)
	if err != nil {
		return err
	}
	if overrideUserForcesVersionPrompt(localOverride, overrideUser) {
		version = -1
	}
	if version < 1 {
		n, ok, err := a.promptVersionNumber()
		if err != nil {
			return err
		}
		if !ok || n < 1 {
			return invalidVersionError(n, ok)
		}
		version = n
	}

	if err := a.fetchVersionChangesets(s, target.envParent.ID); err != nil {
		return err
	}
	params := coreproc.VersionParams{
		EnvParentID:   target.envParent.ID,
		EnvironmentID: target.environmentID,
		EntryKeys:     vars,
	}
	changesets := s.state.VersionChangesets(params)
	if len(changesets) == 0 {
		return fmt.Errorf("There are no versions for %s %s", target.envParent.Name, target.envDescription)
	}
	versionParams := params
	versionParams.Version = version
	versionChangeset := s.state.ChangesetForVersion(versionParams)
	if versionChangeset == nil {
		return fmt.Errorf("Cannot find version with specified parameters.")
	}
	versionEnv, err := s.state.EnvWithMetaForVersion(versionParams)
	if err != nil {
		return err
	}
	currentVersion := s.state.LatestVersionNumber(params)

	header := fmt.Sprintf("Viewing environment at v%d", version)
	if version == currentVersion {
		header += " (current)"
	}
	header += fmt.Sprintf(" for %s %s", target.envParent.Name, target.envDescription)
	filter := ""
	if len(vars) > 0 {
		filter = "filtered by vars: " + strings.Join(vars, ", ")
	}
	a.line(header, filter, "\n")
	a.line(changesetSummary(s.state, changesets, changesetSummaryIndex(changesets, *versionChangeset), *versionChangeset))

	table := &clitable.Table{}
	table.Rows = append(table.Rows, []clitable.Cell{
		{Content: ""},
		{Content: "v" + itoa(version), HAlign: clitable.AlignCenter, SetHAlign: true},
	})
	variables := coreproc.DocVariables(versionEnv)
	variableOrder, err := s.state.VariableOrderForVersion(versionParams)
	if err != nil {
		return err
	}
	for _, key := range orderedVersionKeys(variableOrder, variables) {
		table.Rows = append(table.Rows, []clitable.Cell{
			{Content: key},
			{Content: cellDisplay(s.state.Graph, variables[key]), HAlign: clitable.AlignCenter, SetHAlign: true},
		})
	}
	a.line(table.String())

	return a.writeOut(cliout.Object{{Key: "env", Value: versionEnv}})
}

func (a *app) versionsDiffsCommand() *cobra.Command {
	var (
		branch           string
		localOverride    bool
		localOverrides   bool
		overrideUser     string
		overrideForUser  string
		overridesForUser string
		vars             []string
		keys             []string
	)
	cmd := &cobra.Command{
		Use:   "diffs [app-or-block] [environment] [version-num]",
		Short: "See the diffs for a specific version",
		Args:  cobra.MaximumNArgs(3),
		RunE: func(_ *cobra.Command, args []string) error {
			appArg, envArg, third := versionCommandPositionals(args)
			forUser := overrideUser
			if forUser == "" {
				forUser = overrideForUser
			}
			if forUser == "" {
				forUser = overridesForUser
			}
			return a.runVersionsDiffs(appArg, envArg, third, branch, localOverride || localOverrides, forUser, versionFlagVars(vars, keys))
		},
	}
	f := cmd.Flags()
	f.StringVarP(&branch, "branch", "b", "", "branch when environment is a parent")
	f.BoolVarP(&localOverride, "local-override", "l", false, "View versions for the current user local overrides")
	f.BoolVar(&localOverrides, "local-overrides", false, "alias for --local-override")
	f.StringVarP(&overrideUser, "override-user", "u", "", "View versions for the local overrides of another user")
	f.StringVar(&overrideForUser, "override-for-user", "", "alias for --override-user")
	f.StringVar(&overridesForUser, "overrides-for-user", "", "alias for --override-user")
	f.StringSliceVarP(&vars, "vars", "k", nil, "View diffs for a specific variable or set of variables only")
	f.StringSliceVar(&keys, "keys", nil, "alias for --vars")
	return cmd
}

func (a *app) runVersionsDiffs(appArg, envArg, versionArg, branch string, localOverride bool, overrideUser string, vars []string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	version := -1
	if versionArg != "" {
		if n, ok := parseVersionNumber(versionArg); ok {
			version = n
		}
	}
	target, err := a.resolveVersionTarget(s, appArg, envArg, branch, localOverride, overrideUser)
	if err != nil {
		return err
	}
	if overrideUserForcesVersionPrompt(localOverride, overrideUser) {
		version = -1
	}
	if version < 1 {
		n, ok, err := a.promptVersionNumber()
		if err != nil {
			return err
		}
		if !ok || n < 1 {
			return invalidVersionError(n, ok)
		}
		version = n
	}

	if err := a.fetchVersionChangesets(s, target.envParent.ID); err != nil {
		return err
	}
	params := coreproc.VersionParams{
		EnvParentID:   target.envParent.ID,
		EnvironmentID: target.environmentID,
		EntryKeys:     vars,
	}
	changesets := s.state.VersionChangesets(params)
	if len(changesets) == 0 {
		return fmt.Errorf("There are no versions for %s %s", target.envParent.Name, target.envDescription)
	}
	versionParams := params
	versionParams.Version = version
	versionChangeset := s.state.ChangesetForVersion(versionParams)
	if versionChangeset == nil {
		return fmt.Errorf("Cannot find version with specified parameters.")
	}

	prevVersion := version - 1
	prevParams := params
	prevParams.Version = prevVersion
	var prevVersionEnv map[string]any
	if prevVersion > 0 {
		prevVersionEnv, err = s.state.EnvWithMetaForVersion(prevParams)
		if err != nil {
			return err
		}
	}
	versionEnv, err := s.state.EnvWithMetaForVersion(versionParams)
	if err != nil {
		return err
	}
	currentVersion := s.state.LatestVersionNumber(params)
	currentParams := params
	currentParams.Version = currentVersion
	var currentVersionEnv map[string]any
	if version != currentVersion {
		currentVersionEnv, err = s.state.EnvWithMetaForVersion(currentParams)
		if err != nil {
			return err
		}
	}

	header := fmt.Sprintf("Viewing changes in v%d", version)
	if version == currentVersion {
		header += " (current)"
	}
	header += fmt.Sprintf(" for %s %s", target.envParent.Name, target.envDescription)
	filter := ""
	if len(vars) > 0 {
		plural := "s"
		if len(vars) == 1 {
			plural = ""
		}
		filter = fmt.Sprintf("for variable%s: %s", plural, strings.Join(vars, ", "))
	}
	a.line(header, filter, "\n")
	a.line(changesetSummary(s.state, changesets, changesetSummaryIndex(changesets, *versionChangeset), *versionChangeset))

	entryKeysSet := keySet(vars)
	table := &clitable.Table{}
	previousVersionDiffs := cliout.Object{}
	currentVersionDiffs := cliout.Object{}

	if prevVersionEnv != nil {
		table.Rows = append(table.Rows,
			[]clitable.Cell{{Content: "Compared to previous version", ColSpan: 3}},
			[]clitable.Cell{
				{Content: ""},
				{Content: fmt.Sprintf("v%d (previous)", prevVersion)},
				{Content: "v" + itoa(version)},
			},
		)
		diffs := diffByKey(coreproc.DocVariables(prevVersionEnv), coreproc.DocVariables(versionEnv), entryKeysSet)
		if len(diffs) == 0 {
			table.Rows = append(table.Rows, []clitable.Cell{{Content: "No changes", ColSpan: 3}})
		} else {
			pushDiffRows(s.state, table, diffs)
		}
		previousVersionDiffs = diffs
	}
	if prevVersionEnv != nil && currentVersionEnv != nil {
		table.Rows = append(table.Rows, []clitable.Cell{{Content: "", ColSpan: 3}})
	}
	if currentVersionEnv != nil {
		table.Rows = append(table.Rows,
			[]clitable.Cell{{Content: "Compared to current version", ColSpan: 3}},
			[]clitable.Cell{
				{Content: ""},
				{Content: "v" + itoa(version)},
				{Content: fmt.Sprintf("v%d (current)", currentVersion)},
			},
		)
		diffs := diffByKey(coreproc.DocVariables(versionEnv), coreproc.DocVariables(currentVersionEnv), entryKeysSet)
		if len(diffs) == 0 {
			table.Rows = append(table.Rows, []clitable.Cell{{Content: "No changes", ColSpan: 3}})
		} else {
			pushDiffRows(s.state, table, diffs)
		}
		currentVersionDiffs = diffs
	}
	a.line(table.String())

	return a.writeOut(cliout.Object{
		{Key: "previousVersionDiffs", Value: previousVersionDiffs},
		{Key: "currentVersionDiffs", Value: currentVersionDiffs},
	})
}

func (a *app) versionsCommitDiffsCommand() *cobra.Command {
	var (
		branch           string
		localOverride    bool
		localOverrides   bool
		overrideUser     string
		overrideForUser  string
		overridesForUser string
	)
	cmd := &cobra.Command{
		Use:   "commit-diffs [app-or-block] [environment] [commit-number]",
		Short: "See the diffs for a specific commit",
		Args:  cobra.MaximumNArgs(3),
		RunE: func(_ *cobra.Command, args []string) error {
			appArg, envArg, third := versionCommandPositionals(args)
			forUser := overrideUser
			if forUser == "" {
				forUser = overrideForUser
			}
			if forUser == "" {
				forUser = overridesForUser
			}
			return a.runVersionsCommitDiffs(appArg, envArg, third, branch, localOverride || localOverrides, forUser)
		},
	}
	f := cmd.Flags()
	f.StringVarP(&branch, "branch", "b", "", "branch when environment is a parent")
	f.BoolVarP(&localOverride, "local-override", "l", false, "View changes for the current user local overrides")
	f.BoolVar(&localOverrides, "local-overrides", false, "alias for --local-override")
	f.StringVarP(&overrideUser, "override-user", "u", "", "View changes for the local overrides of another user")
	f.StringVar(&overrideForUser, "override-for-user", "", "alias for --override-user")
	f.StringVar(&overridesForUser, "overrides-for-user", "", "alias for --override-user")
	return cmd
}

func (a *app) runVersionsCommitDiffs(appArg, envArg, commitArg, branch string, localOverride bool, overrideUser string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	commit := 0
	hasCommit := false
	if commitArg != "" {
		if n, ok := parseVersionNumber(commitArg); ok {
			commit, hasCommit = n, true
		}
	}
	target, err := a.resolveVersionTarget(s, appArg, envArg, branch, localOverride, overrideUser)
	if err != nil {
		return err
	}
	if overrideUserForcesVersionPrompt(localOverride, overrideUser) {
		commit, hasCommit = 0, false
	}
	if !hasCommit {
		n, ok, err := a.promptCommitNumber()
		if err != nil {
			return err
		}
		if !ok {
			return invalidCommitError(n, ok)
		}
		commit = n
	}

	if err := a.fetchVersionChangesets(s, target.envParent.ID); err != nil {
		return err
	}
	params := coreproc.VersionParams{
		EnvParentID:   target.envParent.ID,
		EnvironmentID: target.environmentID,
	}
	changesets := s.state.VersionChangesets(params)
	if len(changesets) == 0 {
		a.line(fmt.Sprintf("There are no changesets for %s %s", target.envParent.Name, target.envDescription))
		return a.succeed()
	}
	if commit < 1 || commit > len(changesets) {
		return fmt.Errorf("Cannot find commit changeset with specified parameters.")
	}
	changeset := changesets[commit-1]

	prevCommitNum := commit - 1
	prevVersion := 0
	if prevCommitNum > 0 {
		prevVersion, err = s.state.VersionForChangeset(params, prevCommitNum)
		if err != nil {
			return err
		}
	}
	prevParams := params
	prevParams.Version = prevVersion
	var prevVersionEnv map[string]any
	if prevVersion > 0 {
		prevVersionEnv, err = s.state.EnvWithMetaForVersion(prevParams)
		if err != nil {
			return err
		}
	}
	version, err := s.state.VersionForChangeset(params, commit)
	if err != nil {
		return err
	}
	versionParams := params
	versionParams.Version = version
	versionEnv, err := s.state.EnvWithMetaForVersion(versionParams)
	if err != nil {
		return err
	}

	currentVersion := s.state.LatestVersionNumber(params)
	currentParams := params
	currentParams.Version = currentVersion
	var currentVersionEnv map[string]any
	if version != currentVersion {
		currentVersionEnv, err = s.state.EnvWithMetaForVersion(currentParams)
		if err != nil {
			return err
		}
	}
	currentChangeset := s.state.ChangesetForVersion(currentParams)
	currentCommitNum := "undefined"
	if currentChangeset != nil {
		if n, err := s.state.ChangesetCommitNumber(currentParams, *currentChangeset); err == nil {
			currentCommitNum = itoa(n)
		}
	}

	header := fmt.Sprintf("Viewing changes in changeset commit #%d", commit)
	if version == currentVersion {
		header += " (current)"
	}
	header += fmt.Sprintf(" for %s %s", target.envParent.Name, target.envDescription)
	a.line(header, "\n")
	a.line(changesetSummary(s.state, changesets, changesetSummaryIndex(changesets, changeset), changeset))

	table := &clitable.Table{}
	previousVersionDiffs := cliout.Object{}
	currentVersionDiffs := cliout.Object{}

	if prevVersionEnv != nil {
		table.Rows = append(table.Rows,
			[]clitable.Cell{{Content: "Compared to previous commit", ColSpan: 3}},
			[]clitable.Cell{
				{Content: ""},
				{Content: fmt.Sprintf("commit #%d (previous)", prevCommitNum)},
				{Content: fmt.Sprintf("commit #%d", commit)},
			},
		)
		diffs := diffByKey(coreproc.DocVariables(prevVersionEnv), coreproc.DocVariables(versionEnv), nil)
		if len(diffs) == 0 {
			table.Rows = append(table.Rows, []clitable.Cell{{Content: "No changes", ColSpan: 3}})
		} else {
			pushDiffRows(s.state, table, diffs)
		}
		previousVersionDiffs = diffs
	}
	if prevVersionEnv != nil && currentVersionEnv != nil {
		table.Rows = append(table.Rows, []clitable.Cell{{Content: "", ColSpan: 3}})
	}
	if currentVersionEnv != nil {
		table.Rows = append(table.Rows,
			[]clitable.Cell{{Content: "Compared to current commit", ColSpan: 3}},
			[]clitable.Cell{
				{Content: ""},
				{Content: fmt.Sprintf("commit #%d", commit)},
				{Content: fmt.Sprintf("commit #%s (current)", currentCommitNum)},
			},
		)
		diffs := diffByKey(coreproc.DocVariables(versionEnv), coreproc.DocVariables(currentVersionEnv), nil)
		if len(diffs) == 0 {
			table.Rows = append(table.Rows, []clitable.Cell{{Content: "No changes", ColSpan: 3}})
		} else {
			pushDiffRows(s.state, table, diffs)
		}
		currentVersionDiffs = diffs
	}
	a.line(table.String())

	return a.writeOut(cliout.Object{
		{Key: "previousVersionDiffs", Value: previousVersionDiffs},
		{Key: "currentVersionDiffs", Value: currentVersionDiffs},
	})
}

func (a *app) versionsRevertCommand() *cobra.Command {
	var (
		commit           int
		branch           string
		localOverride    bool
		localOverrides   bool
		overrideUser     string
		overrideForUser  string
		overridesForUser string
		vars             []string
		keys             []string
		ignorePending    bool
	)
	cmd := &cobra.Command{
		Use:   "revert [app-or-block] [environment] [version-num]",
		Short: "Revert an environment, and optionally specific variables, to a previous commit or version number",
		Args:  cobra.MaximumNArgs(3),
		RunE: func(_ *cobra.Command, args []string) error {
			appArg, envArg, third := versionCommandPositionals(args)
			forUser := overrideUser
			if forUser == "" {
				forUser = overrideForUser
			}
			if forUser == "" {
				forUser = overridesForUser
			}
			return a.runVersionsRevert(appArg, envArg, third, branch, localOverride || localOverrides, forUser, versionFlagVars(vars, keys), commit, ignorePending)
		},
	}
	f := cmd.Flags()
	f.IntVar(&commit, "commit", 0, "commit number to revert the environment to")
	f.StringVarP(&branch, "branch", "b", "", "branch when environment is a parent")
	f.BoolVarP(&localOverride, "local-override", "l", false, "View versions for the current user local overrides")
	f.BoolVar(&localOverrides, "local-overrides", false, "alias for --local-override")
	f.StringVarP(&overrideUser, "override-user", "u", "", "View versions for the local overrides of another user")
	f.StringVar(&overrideForUser, "override-for-user", "", "alias for --override-user")
	f.StringVar(&overridesForUser, "overrides-for-user", "", "alias for --override-user")
	f.StringSliceVarP(&vars, "vars", "k", nil, "Revert a specific variable or set of variables only (other variables aren't modified)")
	f.StringSliceVar(&keys, "keys", nil, "alias for --vars")
	f.BoolVar(&ignorePending, "ignore-pending", false, "Revert even when changes are already pending")
	return cmd
}

func (a *app) runVersionsRevert(appArg, envArg, versionArg, branch string, localOverride bool, overrideUser string, vars []string, commit int, ignorePending bool) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	if _, _, _, pending := getPendingOutput(s.state, nil); pending && !ignorePending {
		return fmt.Errorf("There are already pending changes, so `envkey revert` is disabled.\nEither reset pending changes, or use flag --ignore-pending to continue. Use `envkey pending` to see the pending changes.")
	}

	versionArgNum := 0
	versionValid := false
	if versionArg != "" {
		versionArgNum, versionValid = parseVersionNumber(versionArg)
	}
	target, err := a.resolveVersionTarget(s, appArg, envArg, branch, localOverride, overrideUser)
	if err != nil {
		return err
	}

	if commit == 0 {
		if !versionValid {
			n, ok, err := a.promptVersionNumber()
			if err != nil {
				return err
			}
			if !ok {
				return invalidVersionError(n, ok)
			}
			versionArgNum, versionValid = n, true
		}
	}
	if versionArgNum == 0 && commit == 0 {
		return fmt.Errorf("Either --version-num or --commit is required")
	}

	if err := a.fetchVersionChangesets(s, target.envParent.ID); err != nil {
		return err
	}
	params := coreproc.VersionParams{
		EnvParentID:   target.envParent.ID,
		EnvironmentID: target.environmentID,
		EntryKeys:     vars,
	}
	versionFromCommit := 0
	if commit != 0 {
		versionFromCommit, err = s.state.VersionForChangeset(params, commit)
		if err != nil {
			return err
		}
	}
	version := versionFromCommit
	if version == 0 {
		version = versionArgNum
	}
	if version == 0 {
		n, ok, err := a.promptVersionNumber()
		if err != nil {
			return err
		}
		if !ok {
			return invalidVersionError(n, ok)
		}
		version = n
	}
	if version < 1 {
		return invalidVersionError(version, true)
	}

	changesets := s.state.VersionChangesets(params)
	if len(changesets) == 0 {
		return fmt.Errorf("There are no versions for %s %s", target.envParent.Name, target.envDescription)
	}

	payload := map[string]any{
		"envParentId":   target.envParent.ID,
		"environmentId": target.environmentID,
	}
	if len(vars) > 0 {
		payload["entryKeys"] = vars
	}
	payload["version"] = version
	res, err := s.dispatch(coreproc.Action{Type: "envkey/client/REVERT_ENVIRONMENT", Payload: payload})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Revert failed.")
	}

	if commit != 0 {
		a.line(fmt.Sprintf("Revert to commit #%d is pending.", commit))
	} else {
		a.line(fmt.Sprintf("Revert to v%d is pending.", version))
	}

	summary, table, diffs, _ := getPendingOutput(s.state, nil)
	a.line(summary)
	a.line("")
	a.line(table)
	a.line("Use", "envkey commit", "to finalize the revert, or", "envkey reset", "to undo.")

	var pendingValue any
	if len(diffs) > 0 {
		pendingValue = diffs
	}
	return a.writeOut(cliout.Object{{Key: "pending", Value: pendingValue}})
}
