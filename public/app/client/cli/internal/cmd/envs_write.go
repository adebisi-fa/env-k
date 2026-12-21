package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/spf13/cobra"
)

type envsCommitFlags struct {
	localOverride     bool
	overrideForUser   string
	message           string
	repairInheritance bool
	dryRun            bool
}

type inheritanceRepairReport struct {
	EnvironmentID    string                           `json:"environmentId"`
	EnvironmentName  string                           `json:"environmentName"`
	BaseEnvironments map[string]inheritanceBaseReport `json:"baseEnvironments"`
}

type inheritanceBaseReport struct {
	Name     string            `json:"name"`
	KeyState string            `json:"keyState"`
	Resolved []string          `json:"resolved"`
	Omitted  []string          `json:"omitted"`
	Kinds    map[string]string `json:"kinds"`
	Chained  bool              `json:"chained"`
}

type envsSetFlags struct {
	empty           string
	remove          string
	branch          string
	localOverride   bool
	overrideForUser string
	commit          bool
	message         string
}

func (a *app) envsSetCommand() *cobra.Command {
	flags := &envsSetFlags{}
	cmd := &cobra.Command{
		Use:   "set [app-or-block] [environment] [kv-pairs...]",
		Short: "Add, edit, or delete environment variables",
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("message") {
				flags.commit = true
			}
			return a.runEnvsSet(args, flags)
		},
	}
	cmd.Flags().StringVar(&flags.empty, "empty", "", "Set a variable to empty")
	cmd.Flags().StringVar(&flags.remove, "remove", "", "Delete a variable from the environment")
	cmd.Flags().StringVarP(&flags.branch, "branch", "b", "", "branch name")
	cmd.Flags().BoolVarP(&flags.localOverride, "local-override", "l", false, "Set this key as a local override for the current user")
	cmd.Flags().BoolVar(&flags.localOverride, "local-overrides", false, "alias for --local-override")
	cmd.Flags().StringVarP(&flags.overrideForUser, "override-user", "u", "", "Set this key as a local override for another user")
	cmd.Flags().StringVar(&flags.overrideForUser, "override-for-user", "", "alias for --override-user")
	cmd.Flags().StringVar(&flags.overrideForUser, "overrides-for-user", "", "alias for --override-user")
	cmd.Flags().BoolVarP(&flags.commit, "commit", "c", false, "Commit this change immediately")
	cmd.Flags().StringVarP(&flags.message, "message", "m", "", "Add a commit message")
	return cmd
}

func (a *app) envsCommitCommand() *cobra.Command {
	flags := &envsCommitFlags{}
	cmd := &cobra.Command{
		Use:   "commit [app-or-block] [environment]",
		Short: "Commit pending environment changes",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			appArg, envArg := "", ""
			if len(args) > 0 {
				appArg = strings.ToLower(args[0])
			}
			if len(args) > 1 {
				envArg = strings.ToLower(args[1])
			}
			return a.runEnvsCommit(appArg, envArg, *flags)
		},
	}
	cmd.Flags().BoolVarP(&flags.localOverride, "local-override", "l", false, "Commit local overrides for the current user")
	cmd.Flags().BoolVar(&flags.localOverride, "local-overrides", false, "alias for --local-override")
	cmd.Flags().StringVarP(&flags.overrideForUser, "override-for-user", "u", "", "Commit local overrides for another user")
	cmd.Flags().StringVar(&flags.overrideForUser, "overrides-for-user", "", "alias for --override-for-user")
	cmd.Flags().StringVarP(&flags.message, "message", "m", "", "Add a commit message")
	cmd.Flags().BoolVar(&flags.repairInheritance, "repair-inheritance", false, "Repair missing inheritance override snapshots and keys for one environment")
	cmd.Flags().BoolVar(&flags.dryRun, "dry-run", false, "With --repair-inheritance, report what would be repaired without writing")
	return cmd
}

var envsExportFormats = map[string]bool{
	"json": true, "yaml": true, "env": true, "json-pretty": true,
}

func (a *app) envsExportCommand() *cobra.Command {
	var format string
	cmd := &cobra.Command{
		Use:   "export [app] [environment] [filepath]",
		Short: "Export environment variables to a file",
		Args:  cobra.MaximumNArgs(3),
		RunE: func(_ *cobra.Command, args []string) error {
			if !envsExportFormats[format] {
				return fmt.Errorf("invalid export format %q (want json, yaml, env, or json-pretty)", format)
			}
			values := make([]string, 3)
			copy(values, args)
			return a.runEnvsExport(values[0], values[1], values[2], format)
		},
	}
	cmd.Flags().StringVar(&format, "format", "json", "export file format")
	return cmd
}

func (a *app) envsImportCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "import [app] [environment] [filepath]",
		Short: "Import environment variables from a file",
		Args:  cobra.MaximumNArgs(3),
		RunE: func(_ *cobra.Command, args []string) error {
			values := make([]string, 3)
			copy(values, args)
			return a.runEnvsImport(values[0], values[1], values[2])
		},
	}
}

func (a *app) envsSet(args []string, flags *envsSetFlags) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph

	envParents := append(g.Apps(), g.Blocks()...)
	if len(envParents) == 0 {
		return fmt.Errorf("Create an app before setting config values.")
	}

	if len(args) == 0 {
		if detected := s.defaultAppArg(""); detected != "" {
			args = []string{detected}
			if envID := s.defaultEnvArg(""); envID != "" {
				args = append(args, envID)
			}
		}
	}
	appArg, envArg := "", ""
	if len(args) > 0 {
		appArg = args[0]
	}
	if len(args) > 1 {
		envArg = args[1]
	}

	envParent := findEnvParent(g, appArg)
	arg1Type := ""
	if envParent != nil {
		arg1Type = "envParent"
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
		arg1Type = "envParent"
	}
	localsUserID := ""
	if flags.localOverride {
		localsUserID = s.auth.UserID
		if !g.CanUpdateLocals(s.auth.UserID, envParent.ID, localsUserID) {
			return fmt.Errorf("You don't have permission to modify %s.", envOrLocalsName(g, localsEnvID(envParent.ID, localsUserID)))
		}
	} else if flags.overrideForUser != "" {
		user := findOverrideUser(g, flags.overrideForUser)
		if user == nil {
			return fmt.Errorf("User not found for override.")
		}
		localsUserID = user.ID
		if !g.CanUpdateLocals(s.auth.UserID, envParent.ID, localsUserID) {
			return fmt.Errorf("You don't have permission to modify %s.", envOrLocalsName(g, localsEnvID(envParent.ID, localsUserID)))
		}
	}
	environmentsByName := map[string][]coreproc.Obj{}
	for _, env := range g.EnvironmentsByEnvParentID()[envParent.ID] {
		name := strings.ToLower(g.EnvName(env.ID))
		environmentsByName[name] = append(environmentsByName[name], env)
		environmentsByName[strings.ToLower(env.ID)] = append(environmentsByName[strings.ToLower(env.ID)], env)
	}

	var environment *coreproc.Obj
	arg2Type := ""
	if envArg != "" {
		if envs := environmentsByName[strings.ToLower(envArg)]; len(envs) == 1 {
			copy := envs[0]
			environment = &copy
			arg2Type = "environment"
		} else if len(envs) > 1 {
			return errMissingArguments
		}
	}
	if environment == nil && appArg != "" && arg1Type == "" {
		if envs := environmentsByName[strings.ToLower(appArg)]; len(envs) == 1 {
			copy := envs[0]
			environment = &copy
			arg1Type = "environment"
		} else if len(envs) > 1 {
			return errMissingArguments
		}
	}

	if flags.branch != "" {
		branchName := strings.ToLower(flags.branch)
		if environment != nil {
			found := false
			for _, sub := range g.SubEnvironmentsByParentID()[environment.ID] {
				if strings.ToLower(sub.SubName) == branchName {
					copy := sub
					environment = &copy
					found = true
					break
				}
			}
			if !found {
				environment = nil
			}
		} else if envs := environmentsByName[branchName]; len(envs) == 1 {
			copy := envs[0]
			environment = &copy
		} else {
			return errMissingArguments
		}
	}

	if localsUserID == "" {
		if environment == nil {
			// TS prompts for an environment within the resolved env parent.
			env, perr := a.envsSelectEnvironment(s, envParent.ID, "Choose an environment (type to search):", true)
			if perr != nil {
				return perr
			}
			environment = env
		}
		if environment == nil {
			return errMissingArguments
		}
		if !g.CanUpdateEnv(s.auth.UserID, environment.ID) {
			return fmt.Errorf("You don't have permission to modify %s.", g.EnvName(environment.ID))
		}
	}

	kvArgs := []string{}
	if len(args) > 2 {
		kvArgs = append(kvArgs, args[2:]...)
	}
	if appArg != "" && arg1Type != "envParent" {
		kvArgs = append(kvArgs, appArg)
	}
	if envArg != "" && arg2Type != "environment" {
		kvArgs = append(kvArgs, envArg)
	}

	nonEmptyArgs := kvArgs[:0]
	for _, arg := range kvArgs {
		if arg != "" {
			nonEmptyArgs = append(nonEmptyArgs, arg)
		}
	}
	if len(nonEmptyArgs) == 0 && flags.empty == "" && flags.remove == "" {
		// TS prompts for the KEY=val string when no pair was given.
		p, perr := a.prompter()
		if perr != nil {
			return perr
		}
		kvString, perr := p.Text("Set variables in KEY=val format", "")
		if perr != nil {
			return perr
		}
		if strings.TrimSpace(kvString) == "" {
			return errMissingArguments
		}
		nonEmptyArgs = append(nonEmptyArgs, kvString)
	}
	kv := newKVPairs()
	for _, arg := range nonEmptyArgs {
		parsed, ok := parseMultiFormat(arg, "env", "json")
		if !ok {
			// parseMultiFormat returns null; TS's mergeAll turns that into {}.
			continue
		}
		for _, key := range parsed.Keys {
			kv.Set(key, parsed.Vals[key])
		}
	}
	if flags.empty != "" {
		kv.Set(flags.empty, "")
	}
	removed := flags.remove
	if removed != "" {
		kv.Set(removed, "")
	}

	if err := a.fetchEnvsIfNeeded(s, envParent.ID); err != nil {
		return err
	}

	envID := ""
	if localsUserID != "" {
		envID = localsEnvID(envParent.ID, localsUserID)
	} else {
		envID = environment.ID
	}
	for _, key := range kv.Keys {
		value := kv.Vals[key]
		update := map[string]any{}
		inheritsEnvironmentID := ""
		if strings.HasPrefix(strings.ToLower(value), "inherits:") {
			inheritsName := strings.ToLower(strings.SplitN(value, ":", 2)[1])
			if candidates := environmentsByName[inheritsName]; len(candidates) > 0 {
				inherited := candidates[0]
				if !inherited.IsSub {
					inheritsEnvironmentID = inherited.ID
				}
			}
		}
		switch {
		case inheritsEnvironmentID != "":
			update["inheritsEnvironmentId"] = inheritsEnvironmentID
		case key == removed:
			update["isUndefined"] = true
		case value == "":
			update["val"] = ""
			update["isEmpty"] = true
		default:
			update["val"] = value
		}
		// lib/envs.ts set.ts awaits each dispatch without checking success;
		// only transport failures abort. A local override removal deletes the
		// entry instead of storing an isUndefined tombstone, so the base value
		// reappears and the row does not stay in the locals table.
		action := coreproc.Action{
			Type: "envkey/client/UPDATE_ENTRY_VAL",
			Payload: map[string]any{
				"envParentId":   envParent.ID,
				"environmentId": envID,
				"entryKey":      key,
				"update":        update,
			},
		}
		if key == removed && localsUserID != "" {
			action = coreproc.Action{
				Type: "envkey/client/REMOVE_ENTRY",
				Payload: map[string]any{
					"envParentId":   envParent.ID,
					"environmentId": envID,
					"entryKey":      key,
				},
			}
		}
		if _, err := s.dispatch(action); err != nil {
			return err
		}
	}

	if localsUserID != "" {
		a.line("Environment:", envOrLocalsName(g, envID))
	} else {
		a.line("Environment:", g.EnvName(environment.ID))
	}

	if flags.commit {
		summary, table, _, hasPending := getPendingOutput(s.state, nil)
		if hasPending {
			a.line(summary)
			a.line("")
			a.line(table)
			a.line("")
			if !a.auto() {
				p, err := a.prompter()
				if err != nil {
					return err
				}
				ok, err := p.Confirm("Commit all changes?", false)
				if err != nil {
					return err
				}
				if !ok {
					return nil
				}
			}
		}
		a.spinnerStart("Encrypting and syncing...")
		res, err := s.dispatch(coreproc.Action{
			Type: "envkey/client/COMMIT_ENVS",
			Payload: map[string]any{
				"message": flags.message,
			},
		})
		if err != nil {
			return err
		}
		if !res.Success {
			return actionFailure(res, "Your changes failed to commit.")
		}
		a.line("The changes have been committed.")
		output, _ := showEnvs(s.state, envParent, []string{envID}, nil)
		a.line(output, "\n")
	} else {
		filter := &pendingFilter{
			envParentIDs:   map[string]bool{envParent.ID: true},
			environmentIDs: map[string]bool{envID: true},
			entryKeys:      map[string]bool{},
		}
		for _, key := range kv.Keys {
			filter.entryKeys[key] = true
		}
		filteredSummary, filteredTable, _, filteredPending := getPendingOutput(s.state, filter)
		allSummary, allTable, _, _ := getPendingOutput(s.state, nil)

		if filteredPending {
			a.line("Your changes are pending:", "\n"+filteredSummary, "\n"+filteredTable)
		} else {
			a.line("No values were updated.", "\n"+allSummary)
		}

		if filteredTable != allTable {
			a.line("\nAdditional changes are pending.", "Use", "envkey pending", "to see them all, and", "envkey commit", "or", "envkey reset", "to selectively commit or cancel.\n")
		} else {
			a.line("\nUse", "envkey commit", "or", "envkey reset", "to selectively commit or cancel.\n")
		}
	}

	_, _, diffs, hasPending := getPendingOutput(s.state, nil)
	var pendingEnvs any
	if hasPending {
		pendingEnvs = diffs
	}
	return a.writeOut(cliout.Object{
		{Key: "envParentId", Value: envParent.ID},
		{Key: "pendingEnvs", Value: pendingEnvs},
	})
}

func (a *app) runEnvsSet(args []string, flags *envsSetFlags) error {
	return a.envsSet(args, flags)
}

func (a *app) runEnvsCommit(appArg, envArg string, opts envsCommitFlags) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph

	if opts.dryRun && !opts.repairInheritance {
		return fmt.Errorf("--dry-run requires --repair-inheritance")
	}
	if opts.repairInheritance {
		if opts.localOverride || opts.overrideForUser != "" {
			return fmt.Errorf("--repair-inheritance cannot be combined with local override flags")
		}
		return a.repairInheritance(s, g, appArg, envArg, opts.message, opts.dryRun)
	}
	localOverride, overrideForUser, message := opts.localOverride, opts.overrideForUser, opts.message

	shouldCommitAll := appArg == ""
	var envParent, environment *coreproc.Obj
	var filter *pendingFilter
	var pendingEnvironmentIDs []string
	overrideUser := ""
	if localOverride {
		overrideUser = s.auth.UserID
	} else if overrideForUser != "" {
		overrideUser = overrideForUser
	}
	if !shouldCommitAll {
		envParent = findEnvParent(g, appArg)
		if envParent == nil {
			return fmt.Errorf("Invalid app-or-block.")
		}
		if overrideUser != "" {
			user := findOverrideUser(g, overrideUser)
			if user == nil {
				return fmt.Errorf("User not found.")
			}
			localsID := localsEnvID(envParent.ID, user.ID)
			filter = &pendingFilter{
				envParentIDs:   map[string]bool{envParent.ID: true},
				environmentIDs: map[string]bool{localsID: true},
			}
			pendingEnvironmentIDs = []string{localsID}
		} else {
			pendingChoices := []coreproc.Obj{}
			for _, env := range g.EnvironmentsByEnvParentID()[envParent.ID] {
				if _, _, _, pending := getPendingOutput(s.state, &pendingFilter{
					envParentIDs:   map[string]bool{envParent.ID: true},
					environmentIDs: map[string]bool{env.ID: true},
				}); pending {
					pendingChoices = append(pendingChoices, env)
				}
			}
			if len(pendingChoices) == 0 {
				message := fmt.Sprintf("No environments for %s have pending updates.", envParent.Name)
				if _, otherTable, _, otherPending := getPendingOutput(s.state, nil); otherPending {
					message += "Other environments do have pending updates:\n" + otherTable
				}
				return fmt.Errorf("%s", message)
			}
			if environment, err = a.resolvePendingEnvironment(s, envParent, envArg); err != nil {
				return err
			}
			filter = &pendingFilter{
				envParentIDs:   map[string]bool{envParent.ID: true},
				environmentIDs: map[string]bool{environment.ID: true},
			}
			pendingEnvironmentIDs = []string{environment.ID}
		}
	}

	envParentIDs := []string{}
	if envParent != nil {
		envParentIDs = []string{envParent.ID}
	} else if shouldCommitAll {
		seen := map[string]bool{}
		for _, action := range s.state.PendingEnvActions() {
			if !seen[action.EnvParentID] {
				seen[action.EnvParentID] = true
				envParentIDs = append(envParentIDs, action.EnvParentID)
			}
		}
	}
	for _, id := range envParentIDs {
		if err := a.fetchEnvsIfNeeded(s, id); err != nil {
			return err
		}
	}

	summary, table, _, pending := getPendingOutput(s.state, filter)
	if !pending {
		a.line("No pending changes for the parameters.")
		return a.writeOut(cliout.Object{{Key: "pending", Value: nil}})
	}
	a.line(summary, "\n"+table)
	if !a.auto() {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		label := "Commit all changes?"
		if envParent != nil && environment != nil {
			label = fmt.Sprintf("Commit %s %s changes?", envParent.Name, g.EnvName(environment.ID))
		} else if envParent != nil && overrideUser != "" {
			label = fmt.Sprintf("Commit %s local override changes?", envParent.Name)
		}
		ok, err := p.Confirm(label, false)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("Commit aborted.")
		}
	}

	payload := map[string]any{"message": message}
	if len(pendingEnvironmentIDs) > 0 {
		payload["pendingEnvironmentIds"] = pendingEnvironmentIDs
	}
	res, err := s.dispatch(coreproc.Action{Type: "envkey/client/COMMIT_ENVS", Payload: payload})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Pending environment changes failed to commit.")
	}

	if envParent != nil && environment != nil {
		output, _ := showEnvs(s.state, envParent, []string{environment.ID}, nil)
		a.line(output, "\n")
	} else {
		a.line("Changes committed. Use envkey show to view the latest config.")
	}

	_, _, diffs, hasPending := getPendingOutput(s.state, nil)
	var pendingValue any
	if hasPending {
		pendingValue = diffs
	}
	return a.writeOut(cliout.Object{{Key: "pending", Value: pendingValue}})
}

func (a *app) runEnvsExport(appArg, envArg, filePath, format string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	appArg, envArg = s.defaultAppArg(appArg), s.defaultEnvArg(envArg)
	g := s.state.Graph
	if len(g.Apps()) == 0 {
		a.line("You don't have access to any apps. Apps can be created with envkey apps create.")
		return a.succeed()
	}
	var app *coreproc.Obj
	if appArg != "" {
		app = g.App(appArg)
	}
	if app == nil {
		// TS prompts for the app when the argument is missing; an argument
		// that does not resolve renders "App not found." without prompting.
		if appArg != "" {
			return fmt.Errorf("App not found.")
		}
		var perr error
		if app, perr = a.envsSelectApp(s, "App:"); perr != nil {
			return perr
		}
		if app == nil {
			return errMissingArguments
		}
	}
	var appEnv *coreproc.Obj
	if envArg == "" {
		// TS prompts for the environment when the argument is missing.
		var perr error
		if appEnv, perr = a.envsSelectEnvironment(s, app.ID, "Select app environment:", true); perr != nil {
			return perr
		}
	} else {
		appEnv = g.FindEnvironment(app.ID, envArg)
	}
	if appEnv == nil || !g.CanReadEnv(s.auth.UserID, appEnv.ID) {
		return fmt.Errorf("Environment %s for %s is not available for export.", envArg, app.Name)
	}
	if filePath == "" {
		// TS prompts for the output path when the argument is missing.
		p, perr := a.prompter()
		if perr != nil {
			return perr
		}
		if filePath, perr = p.Text(fmt.Sprintf("Output file path (%s):", format), ""); perr != nil {
			return perr
		}
		if filePath == "" {
			return errMissingArguments
		}
	}
	filePath = coreproc.NormalizeFilePath(filePath)

	if err := a.fetchEnvsIfNeeded(s, app.ID); err != nil {
		return err
	}
	res, err := s.dispatch(coreproc.Action{
		Type: "envkey/client/EXPORT_ENVIRONMENT",
		Payload: map[string]any{
			"format":        format,
			"filePath":      filePath,
			"envParentId":   app.ID,
			"environmentId": appEnv.ID,
		},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Failed exporting environment.")
	}
	a.line(fmt.Sprintf("Successfully wrote %s (%s) to %s", app.Name, g.EnvName(appEnv.ID), filePath))
	return a.succeed()
}

func (a *app) runEnvsImport(appArg, envArg, filePath string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	appArg, envArg = s.defaultAppArg(appArg), s.defaultEnvArg(envArg)
	g := s.state.Graph
	if len(g.AppsPassingEnvTest(s.auth.UserID)) == 0 {
		a.line("You don't have access to any apps for which environments can be updated.")
		return a.succeed()
	}
	var app *coreproc.Obj
	if appArg != "" {
		app = g.App(appArg)
	}
	if app == nil {
		// TS prompts for the app when the argument is missing.
		if appArg != "" {
			return fmt.Errorf("App not found.")
		}
		var perr error
		if app, perr = a.envsSelectApp(s, "App:"); perr != nil {
			return perr
		}
		if app == nil {
			return errMissingArguments
		}
	}

	var appEnv *coreproc.Obj
	if envArg == "" {
		// TS prompts for the environment when the argument is missing.
		var perr error
		if appEnv, perr = a.envsSelectEnvironment(s, app.ID, "Select app environment:", true); perr != nil {
			return perr
		}
	} else {
		appEnv = g.FindEnvironment(app.ID, envArg)
	}
	if appEnv == nil || !g.CanReadEnv(s.auth.UserID, appEnv.ID) {
		return fmt.Errorf("Environment %s for %s is not available for import.", envArg, app.Name)
	}
	if filePath == "" {
		// TS prompts for the import path when the argument is missing.
		p, perr := a.prompter()
		if perr != nil {
			return perr
		}
		if filePath, perr = p.Text("Import file path:", ""); perr != nil {
			return perr
		}
		if filePath == "" {
			return errMissingArguments
		}
	}
	filePath = coreproc.NormalizeFilePath(filePath)

	text, readErr := os.ReadFile(filePath)
	if readErr != nil {
		return fmt.Errorf("Failed reading environment file.%v", readErr)
	}
	if len(strings.TrimSpace(string(text))) == 0 {
		return fmt.Errorf("Failed parsing the environment file: %s is empty", filePath)
	}
	parsed, ok := parseMultiFormat(string(text), "json", "yaml", "env")
	if !ok {
		// Never echo the file: it holds secret values, and this error reaches
		// the terminal, CI logs and any agent transcript driving the CLI.
		return fmt.Errorf(
			"Failed parsing the environment file: %s (%d bytes) is not a JSON object, a flat YAML map, or dotenv. Contents are not shown because environment files hold secrets.",
			filePath, len(text),
		)
	}
	a.line("Successfully parsed environment...")

	payload := map[string]any{}
	for _, key := range parsed.Keys {
		payload[key] = parsed.Vals[key]
	}
	res, err := s.dispatch(coreproc.Action{
		Type: "envkey/client/IMPORT_ENVIRONMENT",
		Payload: map[string]any{
			"envParentId":   app.ID,
			"environmentId": appEnv.ID,
			"parsed":        payload,
		},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Failed importing environment.")
	}

	roleName := ""
	if role, ok := g[appEnv.EnvironmentRoleID]; ok {
		roleName = role.Name
	}
	a.line(fmt.Sprintf(
		"Successfully imported %s to %s (%s) from  %s.\n Changes are pending. Use envkey commit to finish importing.",
		strings.Join(parsed.Keys, ", "), app.Name, roleName, filePath,
	))
	entryKeys := make([]any, 0, len(parsed.Keys))
	for _, key := range parsed.Keys {
		entryKeys = append(entryKeys, key)
	}
	return a.writeOut(cliout.Object{
		{Key: "appId", Value: app.ID},
		{Key: "environmentId", Value: appEnv.ID},
		{Key: "entryKeys", Value: entryKeys},
	})
}

func findEnvParent(g coreproc.Graph, arg string) *coreproc.Obj {
	if arg == "" {
		return nil
	}
	if app := g.App(arg); app != nil {
		return app
	}
	return g.FindBlock(arg)
}

// repairInheritance runs `envk commit --repair-inheritance [app] [environment]`.
// It resolves the committed environment, previews or commits missing override
// snapshots and their keys, and never applies pending edits.
func (a *app) repairInheritance(s *session, g coreproc.Graph, appArg, envArg, message string, dryRun bool) error {
	if appArg == "" || envArg == "" {
		return fmt.Errorf("--repair-inheritance requires an app and an environment")
	}
	envParent := findEnvParent(g, appArg)
	if envParent == nil {
		return fmt.Errorf("Invalid app-or-block.")
	}
	environment := g.FindEnvironment(envParent.ID, envArg)
	if environment == nil {
		return fmt.Errorf("Environment %s does not exist, or you don't have access.", envArg)
	}
	if err := a.fetchEnvsIfNeeded(s, envParent.ID); err != nil {
		return err
	}

	payload := map[string]any{
		"repairInheritance":     true,
		"pendingEnvironmentIds": []string{environment.ID},
	}
	if message != "" {
		payload["message"] = message
	}
	if dryRun {
		payload["dryRun"] = true
	}

	res, err := s.dispatch(coreproc.Action{Type: "envkey/client/COMMIT_ENVS", Payload: payload})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Inheritance repair failed.")
	}

	if dryRun {
		var result struct {
			Payload struct {
				Report inheritanceRepairReport `json:"report"`
			} `json:"payload"`
		}
		if err := json.Unmarshal(res.ResultAction, &result); err != nil {
			return fmt.Errorf("parsing repair report: %w", err)
		}
		if result.Payload.Report.EnvironmentID == "" {
			return fmt.Errorf("core returned no inheritance repair report")
		}
		a.line(formatInheritanceReport(result.Payload.Report))
		return a.writeOut(cliout.Object{{Key: "report", Value: result.Payload.Report}})
	}

	a.line(fmt.Sprintf("Repaired inheritance overrides for %s %s.\n", envParent.Name, g.EnvName(environment.ID)))
	output, _ := showEnvs(s.state, envParent, []string{environment.ID}, nil)
	a.line(output, "\n")
	return a.writeOut(cliout.Object{{Key: "environmentId", Value: environment.ID}})
}

// formatInheritanceReport renders the dry-run report for humans.
func formatInheritanceReport(report inheritanceRepairReport) string {
	lines := []string{fmt.Sprintf("%v / %v", report.EnvironmentName, report.EnvironmentID)}
	ids := make([]string, 0, len(report.BaseEnvironments))
	for id := range report.BaseEnvironments {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		base := report.BaseEnvironments[id]
		lines = append(lines, fmt.Sprintf("  %s (%s) key: %s", base.Name, id, base.KeyState))
		for _, key := range base.Resolved {
			lines = append(lines, fmt.Sprintf("    resolved: %s (%s)", key, base.Kinds[key]))
		}
		for _, key := range base.Omitted {
			lines = append(lines, fmt.Sprintf("    omitted:  %s", key))
		}
		if base.Chained {
			lines = append(lines, "    chained inheritance: yes")
		}
	}
	return strings.Join(lines, "\n")
}
