package cmd

import (
	"fmt"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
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
		return errMissingArguments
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
