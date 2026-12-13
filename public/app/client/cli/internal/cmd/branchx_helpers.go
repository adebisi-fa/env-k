package cmd

// Branch deletion authorization and selection helpers. They mirror
// core/src/lib/graph/authz/authorizers/envs.ts (canDeleteEnvironment,
// canReadAllEnvInherits, canCreateOrDeleteBaseEnvironments),
// scopes/envs.ts (getEnvParentsWithDeletableSubEnvironments) and
// lib/args.ts mustSelectSubEnvironmentForDeletion.

import (
	"errors"
	"sort"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/prompt"
)

// branchxCanReadAllEnvInherits mirrors authz.canReadAllEnvInherits.
func branchxCanReadAllEnvInherits(g coreproc.Graph, userID, envParentID string) bool {
	for _, env := range g.EnvironmentsByEnvParentID()[envParentID] {
		if !g.EnvPermissions(userID, env.ID)["read_inherits"] {
			return false
		}
	}
	return true
}

// branchxCanCreateOrDeleteBaseEnvironments mirrors the private helper.
func branchxCanCreateOrDeleteBaseEnvironments(g coreproc.Graph, userID, envParentID string) bool {
	if _, _, perms := keysxAuthorizedUser(g, userID); perms == nil {
		return false
	}
	parent, ok := g[envParentID]
	if !ok || (parent.Type != coreproc.TypeApp && parent.Type != coreproc.TypeBlock) {
		return false
	}
	if parent.Type == coreproc.TypeBlock {
		return g.HasOrgPermission(userID, "blocks_manage_environments")
	}
	return g.HasAllAppPermissions(userID, envParentID, "app_manage_environments")
}

// branchxCanDeleteEnvironment mirrors authz.canDeleteEnvironment.
func branchxCanDeleteEnvironment(g coreproc.Graph, userID, environmentID string) bool {
	env, ok := g[environmentID]
	if !ok || env.Type != coreproc.TypeEnvironment {
		return false
	}
	if !branchxCanReadAllEnvInherits(g, userID, env.EnvParentID) {
		return false
	}
	if env.IsSub {
		return g.EnvPermissions(userID, env.ParentEnvironmentID)["write_branches"]
	}
	return branchxCanCreateOrDeleteBaseEnvironments(g, userID, env.EnvParentID)
}

// branchxDeletableSubEnvironmentsForEnvParent mirrors
// getDeletableSubEnvironmentsForEnvParent.
func branchxDeletableSubEnvironmentsForEnvParent(g coreproc.Graph, userID, envParentID string) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, env := range g.EnvironmentsByEnvParentID()[envParentID] {
		if env.IsSub && branchxCanDeleteEnvironment(g, userID, env.ID) {
			out = append(out, env)
		}
	}
	return out
}

// branchxEnvParentsWithDeletableSubEnvironments mirrors
// getEnvParentsWithDeletableSubEnvironments ([...apps, ...blocks] order).
func branchxEnvParentsWithDeletableSubEnvironments(g coreproc.Graph, userID string) []coreproc.Obj {
	out := []coreproc.Obj{}
	parents := append(g.Apps(), g.Blocks()...)
	for _, parent := range parents {
		if len(branchxDeletableSubEnvironmentsForEnvParent(g, userID, parent.ID)) > 0 {
			out = append(out, parent)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		mi := out[i].Type + " - " + out[i].Name
		mj := out[j].Type + " - " + out[j].Name
		return mi < mj
	})
	return out
}

// branchxSelectSubEnvironmentForDeletion mirrors
// lib/args.ts mustSelectSubEnvironmentForDeletion.
func branchxSelectSubEnvironmentForDeletion(a *app, g coreproc.Graph, userID, envParentID, initialSubName, parentEnvNameOrID string) (*coreproc.Obj, error) {
	envParent := g[envParentID]
	allEnvs := branchxDeletableSubEnvironmentsForEnvParent(g, userID, envParentID)

	var allSubEnvs []coreproc.Obj
	if parentEnvNameOrID != "" {
		parent := g.FindEnvironment(envParentID, parentEnvNameOrID)
		if parent == nil || parent.IsSub {
			return nil, errors.New("Parent environment is not valid.")
		}
		for _, env := range allEnvs {
			if !env.IsSub {
				continue
			}
			if env.ParentEnvironmentID == parentEnvNameOrID ||
				strings.EqualFold(g.EnvName(env.ParentEnvironmentID), parentEnvNameOrID) {
				allSubEnvs = append(allSubEnvs, env)
			}
		}
	} else {
		for _, env := range allEnvs {
			if env.IsSub {
				allSubEnvs = append(allSubEnvs, env)
			}
		}
	}

	if len(allSubEnvs) == 0 {
		message := "No branches exist for the " + envParent.Type
		if parentEnvNameOrID != "" {
			message += " and parent"
		}
		return nil, errors.New(message + "!")
	}

	promptEnvironment := func() (string, error) {
		options := make([]prompt.Option, 0, len(allSubEnvs))
		for _, env := range allSubEnvs {
			options = append(options, prompt.Option{
				Value: env.ID,
				Label: g.EnvName(env.ParentEnvironmentID) + " - " + g.EnvName(env.ID),
			})
		}
		sort.SliceStable(options, func(i, j int) bool { return options[i].Label < options[j].Label })
		return a.keysxSelect("Select branch:", options, 0)
	}

	subEnvNameOrID := initialSubName
	if subEnvNameOrID == "" {
		selected, err := promptEnvironment()
		if err != nil {
			return nil, err
		}
		subEnvNameOrID = selected
	}

	chosen := []coreproc.Obj{}
	for _, env := range allSubEnvs {
		if env.IsSub && (env.ID == subEnvNameOrID ||
			strings.EqualFold(env.SubName, subEnvNameOrID)) {
			chosen = append(chosen, env)
		}
	}
	if len(chosen) == 0 {
		message := "Branch " + subEnvNameOrID + " does not exist"
		if parentEnvNameOrID != "" {
			message += " for parent " + parentEnvNameOrID
		}
		return nil, errors.New(message + ", or you don't have access.")
	}

	subEnv := chosen[0]
	if len(chosen) > 1 {
		a.line("There is more than one environment with that name.")
		selected, err := promptEnvironment()
		if err != nil {
			return nil, err
		}
		env, ok := g[selected]
		if ok && env.Type == coreproc.TypeEnvironment {
			subEnv = env
		} else {
			subEnv = coreproc.Obj{}
		}
	}
	if subEnv.ID == "" {
		return nil, errors.New("Branch not found!")
	}
	return &subEnv, nil
}
