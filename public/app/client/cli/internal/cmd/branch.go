package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/prompt"
	"github.com/spf13/cobra"
)

func (a *app) branchCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "branch",
		Aliases: []string{"branches"},
		Short:   "Manage environment branches",
		Args:    cobra.MaximumNArgs(2),
		RunE:    func(*cobra.Command, []string) error { return a.runBranchList("", "") },
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list [app-or-block] [parent-environment]",
		Short: "List branches for an app or block environment",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			appArg, parentArg := "", ""
			if len(args) > 0 {
				appArg = args[0]
			}
			if len(args) > 1 {
				parentArg = strings.ToLower(args[1])
			}
			return a.runBranchList(appArg, parentArg)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "create [app-or-block] [parent-environment] [name]",
		Short: "Create a branch for an app or block environment",
		Args:  cobra.MaximumNArgs(3),
		RunE: func(_ *cobra.Command, args []string) error {
			values := make([]string, 3)
			copy(values, args)
			if len(values) > 1 {
				values[1] = strings.ToLower(values[1])
			}
			return a.runBranchCreate(values[0], values[1], values[2])
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "checkout [branch]",
		Short: "Switch to a different local development branch",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			branch := ""
			if len(args) > 0 {
				branch = strings.ToLower(args[0])
			}
			return a.runBranchCheckout(branch)
		},
	})
	var force bool
	deleteCmd := &cobra.Command{
		Use:   "delete [app-or-block] [parent-environment] [branch]",
		Short: "Delete a branch for an app or block",
		Args:  cobra.MaximumNArgs(3),
		RunE: func(_ *cobra.Command, args []string) error {
			values := make([]string, 3)
			copy(values, args)
			return a.runBranchDelete(values[0], values[1], values[2], force)
		},
	}
	deleteCmd.Flags().BoolVar(&force, "force", false, "skip the confirmation prompt")
	cmd.AddCommand(deleteCmd)
	return cmd
}

// environmentTreeCurrent mirrors lib/envs.ts getEnvironmentTree with the
// parent-environment and current-branch arguments branch list passes.
func environmentTreeCurrent(g coreproc.Graph, envParentID, parentEnvironmentID, currentBranchID string) string {
	byParent := g.SubEnvironmentsByParentID()
	lines := []string{}
	for _, env := range g.EnvironmentsByEnvParentID()[envParentID] {
		if env.IsSub {
			continue
		}
		if parentEnvironmentID != "" && env.ID != parentEnvironmentID {
			continue
		}
		name := g.EnvName(env.ID)
		if env.ID == currentBranchID {
			name += " (current branch)"
		}
		lines = append(lines, name)
		for _, sub := range byParent[env.ID] {
			line := "├──" + sub.SubName
			if sub.ID == currentBranchID {
				line += " (current branch)"
			}
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func (a *app) runBranchList(appArg, parentArg string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	appArg = s.defaultAppArg(appArg)
	if parentArg == "" {
		parentArg = strings.ToLower(s.defaultEnvArg(""))
	}
	g := s.state.Graph
	var envParent *coreproc.Obj
	if appArg != "" {
		envParent = g.App(appArg)
		if envParent == nil {
			envParent = g.FindBlock(appArg)
		}
	}
	if envParent == nil {
		// TS prompts for an app/block when the argument does not resolve.
		var perr error
		if envParent, perr = a.envsSelectAppOrBlock(s, "Select app or block:"); perr != nil {
			return perr
		}
		if envParent == nil {
			return errMissingArguments
		}
	}

	var developmentEnvironment *coreproc.Obj
	for _, role := range g.EnvironmentRoles() {
		if role.IsDefault && role.DefaultName == "Development" {
			for _, env := range g.EnvironmentsByEnvParentID()[envParent.ID] {
				if !env.IsSub && env.EnvironmentRoleID == role.ID {
					copy := env
					developmentEnvironment = &copy
					break
				}
			}
			break
		}
	}

	var parentEnvironment *coreproc.Obj
	if parentArg != "" {
		parentEnvironment = g.FindEnvironment(envParent.ID, parentArg)
		if parentEnvironment != nil && parentEnvironment.IsSub {
			parentEnvironment = g.FindEnvironment(envParent.ID, parentEnvironment.ParentEnvironmentID)
		}
	}
	if parentEnvironment == nil {
		// TS prompts for the parent environment when the argument does not resolve.
		env, perr := a.envsSelectEnvironment(s, envParent.ID, "Select parent environment:", false)
		if perr != nil {
			return perr
		}
		parentEnvironment = env
	}
	if parentEnvironment == nil {
		return errMissingArguments
	}

	currentBranchID := ""
	if developmentEnvironment != nil {
		currentBranchID = developmentEnvironment.ID
	}
	tree := environmentTreeCurrent(g, envParent.ID, parentEnvironment.ID, currentBranchID)
	a.line(tree, "\n")
	return a.writeOut(cliout.Object{
		{Key: "environments", Value: environmentTreeJSON(g, envParent.ID, parentEnvironment.ID, currentBranchID)},
	})
}

func (a *app) runBranchCreate(appArg, parentArg, name string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph

	// lib/commands/branch_cmd/create.ts positional shuffle: with only one or
	// two positionals, the tail is the branch name.
	var parentEnvironmentArg, nameArg string
	switch {
	case appArg != "" && parentArg != "" && name == "":
		parentEnvironmentArg = appArg
		nameArg = parentArg
	case appArg != "" && parentArg == "" && name == "":
		nameArg = appArg
	default:
		parentEnvironmentArg = parentArg
		nameArg = name
	}

	var envParent *coreproc.Obj
	if appArg != "" {
		envParent = g.App(appArg)
		if envParent == nil {
			envParent = g.FindBlock(appArg)
		}
	}
	if envParent == nil {
		choices := []coreproc.Obj{}
		for _, candidate := range append(g.Apps(), g.Blocks()...) {
			if g.CanCreateSubEnvironmentsForEnvParent(s.auth.UserID, candidate.ID) {
				choices = append(choices, candidate)
			}
		}
		if len(choices) == 0 {
			return fmt.Errorf("There are no apps or blocks for which you are allowed to create branches.")
		}
		return errMissingArguments
	}

	var parentEnvironment *coreproc.Obj
	if parentEnvironmentArg != "" {
		parentEnvironment = g.FindEnvironment(envParent.ID, parentEnvironmentArg)
		if parentEnvironment != nil && parentEnvironment.IsSub {
			parentEnvironment = g.FindEnvironment(envParent.ID, parentEnvironment.ParentEnvironmentID)
		}
	}
	if parentEnvironment == nil {
		available := 0
		for _, env := range g.EnvironmentsByEnvParentID()[envParent.ID] {
			if !env.IsSub && g.CanCreateSubEnvironment(s.auth.UserID, env.ID) {
				available++
			}
		}
		if available == 0 {
			return fmt.Errorf("You don't have permission to create branches for the %s %s!", envParent.Type, envParent.Name)
		}
		// TS: `parentEnvironmentArg ?? (await prompt(...))` — a provided but
		// invalid argument skips the prompt and renders this explicit error.
		if parentEnvironmentArg != "" {
			return fmt.Errorf("Environment %s does not exist, or you don't have access.", parentEnvironmentArg)
		}
		return errMissingArguments
	}
	if nameArg == "" {
		return errMissingArguments
	}

	res, err := s.dispatch(coreproc.Action{
		Type: "envkey/api/CREATE_ENVIRONMENT",
		Payload: map[string]any{
			"isSub":               true,
			"envParentId":         envParent.ID,
			"environmentRoleId":   parentEnvironment.EnvironmentRoleID,
			"parentEnvironmentId": parentEnvironment.ID,
			"subName":             nameArg,
		},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "The branch could not be created.")
	}

	a.line(fmt.Sprintf("Branch %s was created!", nameArg))
	fields := cliout.Object{}
	if id := resultID(res); id != nil {
		fields = append(fields, cliout.Field{Key: "id", Value: id})
	}
	fields = append(fields,
		cliout.Field{Key: "envParentId", Value: envParent.ID},
		cliout.Field{Key: "environmentRoleId", Value: parentEnvironment.EnvironmentRoleID},
		cliout.Field{Key: "parentEnvironmentId", Value: parentEnvironment.ID},
	)
	return a.writeOut(fields)
}

// branchxDetectedProject mirrors app_detection.ts dotEnvkeyFileToDetectedApp:
// after finding a .envkey file, the app's generated local key (if any) at
// $HOME/.envkey/apps/<appId>.env supplies the environment and local key.
func branchxDetectedProject(s *session) *detectedProject {
	d := s.detected
	if d == nil || d.DotenvkeyFile == "" || d.LocalKeyID != "" || d.EnvironmentID != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return d
	}
	raw, err := os.ReadFile(filepath.Join(home, ".envkey", "apps", d.AppID+".env"))
	if err != nil {
		return d
	}
	envkey := dotenvValue(string(raw), "ENVKEY")
	if envkey == "" {
		return d
	}
	detected := detectedFromEnvkey(s.state, envkey)
	if detected == nil {
		return d
	}
	detected.DotenvkeyFile = d.DotenvkeyFile
	detected.AccountID = d.AccountID
	return detected
}

func (a *app) runBranchCheckout(branchArg string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	detected := branchxDetectedProject(s)
	if detected == nil || detected.DotenvkeyFile == "" {
		return errors.New("This command can only be run in an envkey-enabled directory with a .envkey file (in the current directory or a parent directory). You can use `envkey init` to generate a .envkey file.")
	}
	g := s.state.Graph
	envParentEnvironments := g.EnvironmentsByEnvParentID()[detected.AppID]

	var developmentRole *coreproc.Obj
	for _, role := range g.EnvironmentRoles() {
		if role.IsDefault && role.DefaultName == "Development" {
			copy := role
			developmentRole = &copy
			break
		}
	}
	if developmentRole == nil {
		return errors.New("Development environment role not found.")
	}
	var developmentEnvironment *coreproc.Obj
	for _, env := range envParentEnvironments {
		if !env.IsSub && env.EnvironmentRoleID == developmentRole.ID {
			copy := env
			developmentEnvironment = &copy
			break
		}
	}
	if developmentEnvironment == nil {
		return errors.New("Development environment not found.")
	}

	var environment *coreproc.Obj
	if branchArg != "" {
		target := branchArg
		if target == "development" || target == "main" || target == "dev" ||
			target == strings.ToLower(g.EnvName(developmentEnvironment.ID)) {
			target = developmentEnvironment.ID
		}
		environment = g.FindEnvironment(detected.AppID, target)
	}
	if environment == nil {
		options := []prompt.Option{{
			Value: developmentEnvironment.ID,
			Label: g.EnvName(developmentEnvironment.ID),
		}}
		for _, env := range envParentEnvironments {
			if env.IsSub && env.ParentEnvironmentID == developmentEnvironment.ID {
				options = append(options, prompt.Option{Value: env.ID, Label: g.EnvName(env.ID)})
			}
		}
		selected, err := a.keysxSelect("Select a branch:", options, 0)
		if err != nil {
			return err
		}
		if env, ok := g[selected]; ok && env.Type == coreproc.TypeEnvironment {
			copy := env
			environment = &copy
		}
	}
	if environment == nil {
		return errMissingArguments
	}

	if detected.EnvironmentID == environment.ID {
		a.line(fmt.Sprintf("Branch %s is already checked out.", g.EnvName(environment.ID)))
		return a.succeed()
	}

	if detected.LocalKeyID != "" && !keysxCanDeleteLocalKey(g, s.auth.UserID, detected.LocalKeyID) {
		return errors.New("You don't have permission to delete the current local key, which is required to switch branches")
	}
	if !g.CanCreateLocalKey(s.auth.UserID, environment.ID) {
		return errors.New("You aren't allowed to create a local key for the app and environment. Can't switch branches.")
	}

	if detected.LocalKeyID != "" {
		res, err := s.dispatch(coreproc.Action{
			Type:    "envkey/api/DELETE_LOCAL_KEY",
			Payload: map[string]any{"id": detected.LocalKeyID},
		})
		if err != nil {
			return err
		}
		if !res.Success {
			return actionFailure(res, "Deleting the current local key failed. Can't switch branches.")
		}
	}

	hostname, err := os.Hostname()
	if err != nil {
		hostname = ""
	}
	res, err := s.dispatch(coreproc.Action{
		Type: "envkey/client/CREATE_LOCAL_KEY",
		Payload: map[string]any{
			"name":          hostname,
			"appId":         detected.AppID,
			"environmentId": environment.ID,
			"autoGenerated": true,
		},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Auto-generating a new local key failed. Can't switch branches.")
	}

	g = s.state.Graph
	var newGenerated *coreproc.Obj
	if s.state.GraphUpdatedAt != nil {
		for _, generated := range g.GeneratedEnvkeys() {
			if generated.CreatedAt == *s.state.GraphUpdatedAt {
				copy := generated
				newGenerated = &copy
				break
			}
		}
	}
	if newGenerated == nil {
		return errors.New("Error fetching new local key.")
	}
	parts, ok := s.state.GeneratedEnvkeys[newGenerated.KeyableParentID]
	if !ok {
		return errors.New("Error fetching new local key.")
	}
	fullKey := keyableFullKey(parts, s.auth)
	// dev mode host
	if os.Getenv("NODE_ENV") == "development" {
		fullKey += "-localdev-cloud.envkey.com:2999"
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("Error writing auto-generated local key to %s: %v", home, err)
	}
	appsDir := filepath.Join(home, ".envkey", "apps")
	appPath := filepath.Join(appsDir, detected.AppID+".env")
	writeErr := os.MkdirAll(appsDir, 0o700)
	if writeErr == nil {
		writeErr = os.WriteFile(appPath, []byte("ENVKEY="+fullKey), 0o600)
	}
	if writeErr != nil {
		return fmt.Errorf("Error writing auto-generated local key to %s: %v", appPath, writeErr)
	}

	a.line(fmt.Sprintf("Checked out branch %s.", s.state.Graph.EnvName(environment.ID)))
	return a.succeed()
}

func (a *app) runBranchDelete(appOrBlockArg, parentArg, branchArg string, force bool) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	detected := branchxDetectedProject(s)

	parentEnvironmentArg := parentArg
	if appOrBlockArg != "" && parentArg != "" && branchArg == "" {
		parentEnvironmentArg = appOrBlockArg
		branchArg = parentArg
	}

	var envParent *coreproc.Obj
	if appOrBlockArg != "" {
		envParent = g.App(appOrBlockArg)
		if envParent == nil {
			envParent = g.FindBlock(appOrBlockArg)
		}
	}
	if envParent == nil && detected != nil && detected.AppID != "" {
		envParent = g.App(detected.AppID)
	}
	if envParent == nil {
		parents := branchxEnvParentsWithDeletableSubEnvironments(g, s.auth.UserID)
		if len(parents) == 0 {
			return errors.New("There are no apps or blocks for which you are allowed to delete branches.")
		}
		options := make([]prompt.Option, 0, len(parents))
		for _, parent := range parents {
			options = append(options, prompt.Option{
				Value: parent.ID,
				Label: parent.Type + " - " + parent.Name,
			})
		}
		selected, err := a.keysxSelect("Select app or block:", options, 0)
		if err != nil {
			return err
		}
		envParent = g.App(selected)
		if envParent == nil {
			envParent = g.FindBlock(selected)
		}
	}
	if envParent == nil {
		return errors.New("App or block not found.")
	}

	parentEnvironmentID := ""
	parentEnvironmentName := parentEnvironmentArg
	if parentEnvironmentName == "" && detected != nil {
		parentEnvironmentName = detected.EnvironmentID
	}
	if parentEnvironmentName != "" {
		parentEnvironment := g.FindEnvironment(envParent.ID, parentEnvironmentName)
		if parentEnvironment != nil && parentEnvironment.IsSub {
			parentEnvironment = g.FindEnvironment(envParent.ID, parentEnvironment.ParentEnvironmentID)
		}
		if parentEnvironment != nil {
			parentEnvironmentID = parentEnvironment.ID
		}
	}

	subEnv, err := branchxSelectSubEnvironmentForDeletion(a, g, s.auth.UserID, envParent.ID, branchArg, parentEnvironmentID)
	if err != nil {
		return err
	}
	if !subEnv.IsSub || !branchxCanDeleteEnvironment(g, s.auth.UserID, subEnv.ID) {
		return errors.New("You don't have permission to delete this branch.")
	}

	if !force {
		ok, err := a.keysxConfirmAutoSkip(fmt.Sprintf("Delete branch %s for %s %s? This cannot be undone.",
			g.EnvName(subEnv.ID), envParent.Type, envParent.Name))
		if err != nil {
			return err
		}
		if !ok {
			a.line("App deletion aborted.")
			return nil
		}
	}

	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/api/DELETE_ENVIRONMENT",
		Payload: map[string]any{"id": subEnv.ID},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "The branch could not be deleted.")
	}

	a.line(fmt.Sprintf("Branch %s was deleted.", g.EnvName(subEnv.ID)))
	return a.writeOut(cliout.Object{})
}
