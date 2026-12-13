package cmd

import (
	"strings"

	"github.com/spf13/cobra"
)

// topLevelAlias mirrors commands/aliases.ts: the same subcommand handler and
// flags registered at the top level under another name.
func topLevelAlias(group *cobra.Command, name string, aliases ...string) *cobra.Command {
	for _, sub := range group.Commands() {
		if sub.Name() != name {
			continue
		}
		alias := *sub
		alias.Use = strings.Replace(sub.Use, sub.Name(), name, 1)
		alias.Aliases = aliases
		return &alias
	}
	return nil
}

// addTopLevelAlias registers the alias when the source subcommand exists.
func addTopLevelAlias(root, group *cobra.Command, name string, aliases ...string) {
	if alias := topLevelAlias(group, name, aliases...); alias != nil {
		root.AddCommand(alias)
	}
}

// showAliasCommand mirrors the top-level `show` registration in
// commands/aliases.ts: the same handler as `envs show`.
func (a *app) showAliasCommand() *cobra.Command {
	var (
		branches         []string
		localOverride    bool
		localOverrides   bool
		overrideForUser  string
		overridesForUser string
	)
	cmd := &cobra.Command{
		Use:   "show [app-or-block] [environments...]",
		Short: "Show environment variables",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			forUser := overrideForUser
			if forUser == "" {
				forUser = overridesForUser
			}
			return a.runEnvsShow(args[0], args[1:], branches, localOverride || localOverrides, forUser)
		},
	}
	f := cmd.Flags()
	f.StringArrayVarP(&branches, "branches", "b", nil, "branches to show")
	f.StringArrayVarP(&a.showVars, "vars", "k", nil, "which variables to show")
	f.StringArrayVar(&a.showVars, "keys", nil, "alias for --vars")
	f.BoolVarP(&localOverride, "local-override", "l", false, "show local overrides for the current user")
	f.BoolVar(&localOverrides, "local-overrides", false, "show local overrides for the current user")
	f.StringVarP(&overrideForUser, "override-for-user", "u", "", "show local overrides for another user")
	f.StringVar(&overridesForUser, "overrides-for-user", "", "show local overrides for another user")
	return cmd
}
