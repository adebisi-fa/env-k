package cmd

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/spf13/cobra"
)

func (a *app) rbacCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rbac",
		Short: "Manage role-based access control",
		RunE:  func(cmd *cobra.Command, _ []string) error { return a.demandSubcommand(cmd) },
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "org-roles",
		Short: "List organization user roles",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.runRbacOrgRoles() },
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "app-roles",
		Short: "List app roles",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.runRbacAppRoles() },
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "environment-roles",
		Short: "List environment roles",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.runRbacEnvironmentRoles() },
	})
	return cmd
}

func (a *app) runRbacOrgRoles() error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	orgRoles := g.OrgRoles()
	sort.SliceStable(orgRoles, func(i, j int) bool { return orgRoles[i].Name < orgRoles[j].Name })

	table := &clitable.Table{
		ColWidths: []int{0, 50, 10, 10, 10, 10},
		WordWrap:  true,
		Head: []clitable.Cell{
			{Content: "Name"}, {Content: "Description"}, {Content: "Built-In"},
			{Content: "Allows CLI Keys"}, {Content: "Person Count"},
			{Content: "CLI Key Count"},
		},
	}
	out := make([]cliout.Object, 0, len(orgRoles))
	for _, role := range orgRoles {
		userCount := 0
		for _, user := range g.OrgUsers() {
			if user.OrgRoleID == role.ID {
				userCount++
			}
		}
		cliKeyCount := 0
		for _, user := range g.CliUsers() {
			if user.OrgRoleID == role.ID {
				cliKeyCount++
			}
		}
		table.Rows = append(table.Rows, []clitable.Cell{
			{Content: role.Name, VAlign: clitable.VAlignCenter, SetVAlign: true},
			{Content: role.Description},
			{Content: yesNo(role.IsDefault), HAlign: clitable.AlignCenter, SetHAlign: true, VAlign: clitable.VAlignCenter, SetVAlign: true},
			{Content: yesNo(role.CanHaveCliUsers), HAlign: clitable.AlignCenter, SetHAlign: true, VAlign: clitable.VAlignCenter, SetVAlign: true},
			{Content: itoa(userCount), HAlign: clitable.AlignCenter, SetHAlign: true, VAlign: clitable.VAlignCenter, SetVAlign: true},
			{Content: itoa(cliKeyCount), HAlign: clitable.AlignCenter, SetHAlign: true, VAlign: clitable.VAlignCenter, SetVAlign: true},
		})
		out = append(out, cliout.Object{
			{Key: "id", Value: role.ID},
			{Key: "name", Value: role.Name},
			{Key: "description", Value: role.Description},
			{Key: "canHaveCliUsers", Value: role.CanHaveCliUsers},
			{Key: "isDefault", Value: role.IsDefault},
		})
	}

	a.line(table.String())
	return a.writeOut(cliout.Object{{Key: "orgRoles", Value: out}})
}

func (a *app) runRbacAppRoles() error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	appRoles := []coreproc.Obj{}
	for _, role := range s.state.Graph.AppRoles() {
		if role.DefaultName != "" && (role.DefaultName == "Org Owner" || role.DefaultName == "Org Admin") {
			continue
		}
		appRoles = append(appRoles, role)
	}

	table := &clitable.Table{
		ColWidths: []int{0, 50, 18},
		WordWrap:  true,
		Head: []clitable.Cell{
			{Content: "Name"}, {Content: "Description"}, {Content: "Default All Apps"},
		},
	}
	// rbac_cmd/app_roles.ts passes the array straight to autoModeOut, which
	// spreads it into an object: {"ok":true,"0":{...},"1":{...}}.
	out := cliout.Object{}
	for i, role := range appRoles {
		table.Rows = append(table.Rows, []clitable.Cell{
			{Content: role.Name, VAlign: clitable.VAlignCenter, SetVAlign: true},
			{Content: role.Description},
			{Content: yesNo(role.DefaultAllApps), HAlign: clitable.AlignCenter, SetHAlign: true, VAlign: clitable.VAlignCenter, SetVAlign: true},
		})
		out = append(out, cliout.Field{Key: itoa(i), Value: cliout.Object{
			{Key: "id", Value: role.ID},
			{Key: "name", Value: role.Name},
			{Key: "description", Value: role.Description},
			{Key: "isDefault", Value: role.IsDefault},
			{Key: "defaultAllApps", Value: role.DefaultAllApps},
		}})
	}

	a.line(table.String())
	return a.writeOut(out)
}

func (a *app) runRbacEnvironmentRoles() error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	roles := s.state.Graph.EnvironmentRoles()

	table := &clitable.Table{
		ColWidths: []int{0, 50, 20},
		WordWrap:  true,
		Head: []clitable.Cell{
			{Content: "Name"}, {Content: "Description"}, {Content: "Default All"},
		},
	}
	out := make([]cliout.Object, 0, len(roles))
	for _, role := range roles {
		defaultAll := []string{}
		if role.DefaultAllApps {
			defaultAll = append(defaultAll, "Apps")
		}
		if role.DefaultAllBlocks {
			defaultAll = append(defaultAll, "Blocks")
		}
		table.Rows = append(table.Rows, []clitable.Cell{
			{Content: role.Name, VAlign: clitable.VAlignCenter, SetVAlign: true},
			{Content: role.Description},
			{Content: strings.Join(defaultAll, ", "), VAlign: clitable.VAlignCenter, SetVAlign: true},
		})
		settings := role.Settings
		if len(settings) == 0 || string(settings) == "null" {
			settings = json.RawMessage("{}")
		}
		out = append(out, cliout.Object{
			{Key: "id", Value: role.ID},
			{Key: "name", Value: role.Name},
			{Key: "description", Value: role.Description},
			{Key: "isDefault", Value: role.IsDefault},
			{Key: "hasLocalKeys", Value: role.HasLocalKeys},
			{Key: "hasServers", Value: role.HasServers},
			{Key: "defaultAllApps", Value: role.DefaultAllApps},
			{Key: "defaultAllBlocks", Value: role.DefaultAllBlocks},
			{Key: "settings", Value: settings},
		})
	}

	a.line(table.String())
	return a.writeOut(cliout.Object{{Key: "environmentRoles", Value: out}})
}

func yesNo(value bool) string {
	if value {
		return "Yes"
	}
	return "No"
}
