package cmd

import (
	"fmt"
	"sort"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/spf13/cobra"
)

func (a *app) usersCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "users",
		Aliases: []string{"user", "people", "person"},
		Short:   "Manage people and invites",
		Args:    cobra.NoArgs,
		RunE:    func(*cobra.Command, []string) error { return a.runUsersList() },
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List people in the organization",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.runUsersList() },
	})
	return cmd
}

func (a *app) runUsersList() error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph

	table := &clitable.Table{
		Head: []clitable.Cell{
			{Content: "Name"}, {Content: "Email"},
			{Content: "Org Role"}, {Content: "Devices"},
		},
	}
	orgUsers := g.OrgUsers()
	sort.SliceStable(orgUsers, func(i, j int) bool { return orgUsers[i].Email < orgUsers[j].Email })

	devices := g.OrgUserDevices()
	out := make([]cliout.Object, 0, len(orgUsers))
	for _, user := range orgUsers {
		roleName := ""
		if role, ok := g[user.OrgRoleID]; ok {
			roleName = role.Name
		}
		count := 0
		for _, device := range devices {
			if device.UserID == user.ID {
				count++
			}
		}
		table.Rows = append(table.Rows, []clitable.Cell{
			{Content: user.FirstName + " " + user.LastName},
			{Content: user.Email},
			{Content: roleName},
			{Content: itoa(count)},
		})
		out = append(out, cliout.Object{
			{Key: "id", Value: user.ID},
			{Key: "email", Value: user.Email},
		})
	}

	a.line(table.String())
	return a.writeOut(cliout.Object{{Key: "orgUsers", Value: out}})
}

func (a *app) teamsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "teams",
		Aliases: []string{"team"},
		Short:   "Manage teams and team access",
		Args:    cobra.NoArgs,
		RunE:    func(*cobra.Command, []string) error { return a.runTeamsList() },
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List teams",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.runTeamsList() },
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "create [name]",
		Short: "Create a team",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name := ""
			if len(args) > 0 {
				name = args[0]
			}
			return a.runTeamsCreate(name)
		},
	})
	return cmd
}

// runTeamsCreate mirrors teams_cmd/create.ts. The community API has no
// CREATE_GROUP handler (task 1.2 genuine gap), so the dispatch is faithful but
// fails against the parity API; the failure path is unit-tested instead of
// fixture-captured.
func (a *app) runTeamsCreate(name string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	if !s.state.Graph.CanManageUserGroups(s.auth.UserID) {
		return fmt.Errorf("You don't have permission to create teams.")
	}
	if name == "" {
		return errMissingArguments
	}
	res, err := s.dispatch(coreproc.Action{
		Type: "envkey/api/CREATE_GROUP",
		Payload: map[string]any{
			"objectType": "orgUser",
			"name":       name,
		},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, fmt.Sprintf("Creating the team %s failed.", name))
	}
	newGroup := s.state.Graph.FindGroup(name)
	if newGroup == nil {
		return fmt.Errorf("Team not found after create")
	}
	a.line("Team created.\n")
	return a.writeOut(cliout.Object{
		{Key: "name", Value: newGroup.Name},
		{Key: "id", Value: newGroup.ID},
	})
}

func (a *app) runTeamsList() error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	if !g.CanManageUserGroups(s.auth.UserID) {
		return errNoTeamsPermission
	}
	teams := []coreproc.Obj{}
	for _, group := range g.Groups() {
		if group.ObjectType == coreproc.TypeOrgUser {
			teams = append(teams, group)
		}
	}
	if len(teams) == 0 {
		a.line("No teams.")
		return a.succeed()
	}

	table := &clitable.Table{
		Head: []clitable.Cell{{Content: "Name"}, {Content: "Members"}},
	}
	out := make([]cliout.Object, 0, len(teams))
	for _, team := range teams {
		members := 0
		for _, membership := range g.GroupMemberships() {
			if membership.GroupID == team.ID {
				members++
			}
		}
		table.Rows = append(table.Rows, []clitable.Cell{
			{Content: team.Name},
			{Content: itoa(members)},
		})
		out = append(out, cliout.Object{
			{Key: "id", Value: team.ID},
			{Key: "name", Value: team.Name},
			{Key: "members", Value: members},
		})
	}

	a.line(table.String())
	return a.writeOut(cliout.Object{{Key: "teams", Value: out}})
}
