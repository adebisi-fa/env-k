package cmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/spf13/cobra"
)

func (a *app) versionsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "versions",
		Short: "Commands to view or revert to previous versions",
		Args:  cobra.MaximumNArgs(2),
		RunE:  func(*cobra.Command, []string) error { return a.runVersionsList("", "", "", false, "", nil) },
	}
	var (
		branch           string
		localOverride    bool
		overrideUser     string
		vars             []string
		localOverrides   bool
		overridesForUser string
	)
	list := &cobra.Command{
		Use:   "list [app-or-block] [environment]",
		Short: "List environment versions",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			appOrBlock, environment := "", ""
			if len(args) > 0 {
				appOrBlock = args[0]
			}
			if len(args) > 1 {
				environment = args[1]
			}
			forUser := overrideUser
			if forUser == "" {
				forUser = overridesForUser
			}
			return a.runVersionsList(appOrBlock, environment, branch, localOverride || localOverrides, forUser, vars)
		},
	}
	f := list.Flags()
	f.StringVarP(&branch, "branch", "b", "", "branch when environment is a parent")
	f.BoolVarP(&localOverride, "local-override", "l", false, "View versions for the current user local overrides")
	f.BoolVar(&localOverrides, "local-overrides", false, "View versions for the current user local overrides")
	f.StringVarP(&overrideUser, "override-user", "u", "", "View versions for the local overrides of another user")
	f.StringVar(&overridesForUser, "overrides-for-user", "", "View versions for the local overrides of another user")
	f.StringSliceVarP(&vars, "vars", "k", nil, "List versions for a specific variable or set of variables")
	f.StringSliceVar(&vars, "keys", nil, "List versions for a specific variable or set of variables")
	cmd.AddCommand(list)
	return cmd
}

func (a *app) runVersionsList(appOrBlockArg, environmentArg, branch string, localOverride bool, overrideUser string, vars []string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	appOrBlockArg = s.defaultAppArg(appOrBlockArg)
	environmentArg = s.defaultEnvArg(environmentArg)
	graph := s.state.Graph

	// envParentsByName/ById are keyed exactly as lib/args.ts builds them
	// (lowercased names/ids, looked up with the raw argument).
	envParent := lookupEnvParent(graph, appOrBlockArg)
	if envParent == nil {
		return errMissingArguments
	}
	if localOverride || overrideUser != "" {
		return fmt.Errorf("versions list --local-override/--override-user is not supported in this build (port pending)")
	}

	var appEnv *coreproc.Obj
	if environmentArg != "" && branch != "" {
		// lib/args.ts selectPrereqsForVersionCommands branch path: the branch
		// argument must resolve to some environment of the app, and a sub
		// environment under the matched parent must exist. (TS does not compare
		// the resolved branch to the chosen sub; it picks the first sub.)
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
			return fmt.Errorf("The branch does not exist, or it did not match the parent environment for the %s.", kind)
		}
	} else if environmentArg != "" {
		appEnv = findEnvironment(graph, envParent.ID, environmentArg, false, nil)
		if appEnv == nil {
			return fmt.Errorf("Invalid environment")
		}
	} else {
		return errMissingArguments
	}
	// envTest is applied after resolution for both the branch and the regular
	// environment path (lib/args.ts:806-811).
	if !graph.CanReadEnv(s.auth.UserID, appEnv.ID) {
		return fmt.Errorf("You lack permission to perform the action for that environment.")
	}
	envDescription := "- " + displayFullEnvName(graph, appEnv.ID)

	if s.state.ChangesetsNeedFetch(envParent.ID) {
		a.spinnerStart("Fetching and decrypting...")
		res, err := s.dispatch(coreproc.Action{
			Type: "envkey/client/FETCH_ENVS",
			Payload: map[string]any{
				"byEnvParentId": map[string]any{
					envParent.ID: map[string]any{"changesets": true},
				},
			},
		})
		if err != nil {
			return err
		}
		_ = res // TS ignores fetch errors here (TODO in fetchChangesetsIfNeeded)
	}

	changesets := s.state.EnvChangesets(envParent.ID, appEnv.ID, vars)
	if len(changesets) == 0 {
		a.line(fmt.Sprintf("There are no versions for %s %s", envParent.Name, envDescription))
		return a.succeed()
	}

	table := &clitable.Table{
		Head: []clitable.Cell{
			{Content: "Changeset"}, {Content: "Version Num"}, {Content: "Keys Affected"},
		},
	}
	versionCounter := 0
	for ci, c := range changesets {
		for ai, action := range c.Actions {
			versionCounter++
			row := []clitable.Cell{
				{Content: "v" + itoa(versionCounter)},
				{Content: strings.Join(action.Meta.EntryKeys, " ")},
			}
			if ai == 0 {
				row = append([]clitable.Cell{{
					Content: changesetSummary(s.state, changesets, ci, c),
					RowSpan: len(c.Actions),
				}}, row...)
			}
			table.Rows = append(table.Rows, row)
		}
	}

	filter := ""
	if len(vars) > 0 {
		filter = "filtered by config keys: " + strings.Join(vars, ", ")
	}
	a.line(fmt.Sprintf("Viewing versions for %s %s", envParent.Name, envDescription), filter)
	a.line(table.String(), "\nUse", "envkey versions inspect [app-or-block] [environment] [version]",
		"to view specific changes.\n")

	versions := make([]cliout.Object, 0, len(changesets))
	for i, c := range changesets {
		keys := []string{}
		seen := map[string]bool{}
		for _, action := range c.Actions {
			for _, k := range action.Meta.EntryKeys {
				if !seen[k] {
					seen[k] = true
					keys = append(keys, k)
				}
			}
		}
		entry := cliout.Object{
			{Key: "version", Value: i + 1},
			{Key: "entryKeys", Value: keys},
		}
		if c.Message != "" {
			entry = append(entry, cliout.Field{Key: "message", Value: c.Message})
		}
		versions = append(versions, entry)
	}
	return a.writeOut(cliout.Object{{Key: "versions", Value: versions}})
}

func lookupEnvParent(g coreproc.Graph, arg string) *coreproc.Obj {
	if arg == "" {
		return nil
	}
	byName := map[string]*coreproc.Obj{}
	byID := map[string]*coreproc.Obj{}
	for _, o := range append(g.Apps(), g.Blocks()...) {
		copy := o
		byName[strings.ToLower(o.Name)] = &copy
		byID[strings.ToLower(o.ID)] = &copy
	}
	if o, ok := byName[arg]; ok {
		return o
	}
	return byID[arg]
}

func displayFullEnvName(g coreproc.Graph, environmentID string) string {
	env, ok := g[environmentID]
	if !ok {
		return ""
	}
	parentName := ""
	if env.IsSub {
		parentName = g.EnvName(env.ParentEnvironmentID) + " - "
	}
	return parentName + g.EnvName(environmentID)
}

func changesetSummary(st *coreproc.State, changesets []coreproc.Changeset, index int, c coreproc.Changeset) string {
	user := findUserWithDeleted(st.Graph, st.DeletedGraph, c.CreatedByID)
	userInfo := "unknown user"
	if user != nil {
		userInfo = fmt.Sprintf("Commit: #%d\nAuthor: ", index+1)
		if user.Type == coreproc.TypeOrgUser {
			userInfo += fmt.Sprintf("%s %s <%s>", user.FirstName, user.LastName, user.Email)
		} else {
			userInfo += "CLI Key - " + user.Name
		}
	}
	date := time.UnixMilli(c.CreatedAt).UTC().Format("2006-01-02T15:04:05.000Z")
	message := ""
	if c.Message != "" {
		message = "\n\n" + c.Message
	}
	return userInfo + "\nDate:   " + date + " " + message
}

func findUserWithDeleted(graph, deleted coreproc.Graph, userID string) *coreproc.Obj {
	if user := graph.FindUser(userID); user != nil {
		return user
	}
	if user := deleted.FindUser(userID); user != nil {
		return user
	}
	return nil
}
