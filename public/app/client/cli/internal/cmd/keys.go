package cmd

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/prompt"
	"github.com/spf13/cobra"
)

func (a *app) cliKeysCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "cli-keys",
		Aliases: []string{"cli-key"},
		Short:   "Commands to manage CLI keys for automation",
		Args:    cobra.NoArgs,
		RunE:    func(*cobra.Command, []string) error { return a.runCliKeysList() },
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List CLI keys",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.runCliKeysList() },
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "create [name] [role]",
		Short: "Create a CLI key for automating the EnvKey CLI",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			name, role := "", ""
			if len(args) > 0 {
				name = args[0]
			}
			if len(args) > 1 {
				role = args[1]
			}
			return a.runCliKeysCreate(name, role)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "rename [cli-key] [new-name]",
		Short: "Rename a CLI key",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			key, name := "", ""
			if len(args) > 0 {
				key = args[0]
			}
			if len(args) > 1 {
				name = args[1]
			}
			return a.runCliKeysRename(key, name)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "delete [cli-key]",
		Short: "Remove a CLI key",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			key := ""
			if len(args) > 0 {
				key = args[0]
			}
			return a.runCliKeysDelete(key)
		},
	})
	return cmd
}

func (a *app) runCliKeysRename(keyArg, newName string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph

	keyName := keyArg
	if keyName == "" {
		options := []prompt.Option{}
		for _, u := range keysxRenameableCliUsers(g, s.auth.UserID) {
			options = append(options, prompt.Option{Value: u.ID, Label: u.Name})
		}
		keyName, err = a.keysxSelect("CLI key to rename:", options, 0)
		if err != nil {
			return err
		}
	}

	cliUser := keysxFindCliUser(g, keyName)
	if cliUser == nil {
		return errors.New("CLI key not found")
	}

	name := newName
	if name == "" {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		name, err = p.Text("New CLI key name:", "")
		if err != nil {
			return err
		}
	}
	for _, u := range g.CliUsers() {
		if u.DeactivatedAt == 0 && u.Name == name {
			return errors.New("A CLI Key already exists with that name.")
		}
	}
	if !keysxCanRenameCliUser(g, s.auth.UserID, cliUser.ID) {
		return errors.New("You don't have permission to delete the CLI key.")
	}

	res, err := s.dispatch(coreproc.Action{
		Type: "envkey/api/RENAME_CLI_USER",
		Payload: map[string]any{
			"id":   cliUser.ID,
			"name": name,
		},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, fmt.Sprintf("Renaming the CLI key %s failed", cliUser.Name))
	}

	a.line(fmt.Sprintf("The CLI key was renamed to %s.", name))
	return a.writeOut(cliout.Object{
		{Key: "id", Value: cliUser.ID},
		{Key: "name", Value: name},
	})
}

func (a *app) runCliKeysDelete(keyArg string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph

	keyName := keyArg
	if keyName == "" {
		options := []prompt.Option{}
		for _, u := range keysxDeletableCliUsers(g, s.auth.UserID) {
			options = append(options, prompt.Option{Value: u.ID, Label: u.Name})
		}
		keyName, err = a.keysxSelect("CLI key to remove:", options, 0)
		if err != nil {
			return err
		}
	}

	cliUser := keysxFindCliUser(g, keyName)
	if cliUser == nil {
		return errors.New("CLI key not found.")
	}
	if !keysxCanDeleteCliUser(g, s.auth.UserID, cliUser.ID) {
		return errors.New("You don't have permission to delete the CLI key.")
	}
	ok, err := a.keysxConfirmAutoSkip(fmt.Sprintf("Delete CLI key %s? This action cannot be reversed.", cliUser.Name))
	if err != nil {
		return err
	}
	if !ok {
		a.line("CLI key deletion aborted.")
		return nil
	}

	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/api/DELETE_CLI_USER",
		Payload: map[string]any{"id": cliUser.ID},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, fmt.Sprintf("Deleting the CLI key %s failed.", cliUser.Name))
	}

	a.line(fmt.Sprintf("Deleting the CLI key %s was successful.", cliUser.Name))
	return a.writeOut(cliout.Object{})
}

func (a *app) runCliKeysList() error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	table := &clitable.Table{
		Head: []clitable.Cell{{Content: "Name"}, {Content: "Org Role"}},
	}
	cliUsers := []coreproc.Obj{}
	for _, u := range s.state.Graph.CliUsersSortedByName() {
		if u.DeactivatedAt != 0 || u.DeletedAt != 0 {
			continue
		}
		cliUsers = append(cliUsers, u)
		roleName := ""
		if role, ok := s.state.Graph[u.OrgRoleID]; ok {
			roleName = role.Name
		}
		table.Rows = append(table.Rows, []clitable.Cell{{Content: u.Name}, {Content: roleName}})
	}
	a.line(table.String())
	return a.writeOut(cliout.Object{{Key: "cliKeys", Value: cliKeysJSON(cliUsers)}})
}

func cliKeysJSON(cliUsers []coreproc.Obj) []cliout.Object {
	out := make([]cliout.Object, 0, len(cliUsers))
	for _, u := range cliUsers {
		out = append(out, cliout.Object{
			{Key: "id", Value: u.ID},
			{Key: "name", Value: u.Name},
			{Key: "orgRoleId", Value: u.OrgRoleID},
		})
	}
	return out
}

func (a *app) runCliKeysCreate(name, roleArg string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	userID := s.auth.UserID
	graph := s.state.Graph

	var orgRoleID string
	if roleArg != "" {
		lower := strings.ToLower(roleArg)
		for _, role := range graph.CliUserCreatableOrgRoles(userID) {
			if strings.ToLower(role.ID) == lower ||
				strings.ToLower(role.Name) == lower ||
				(role.DefaultName != "" && strings.ToLower(role.DefaultName) == lower) {
				orgRoleID = role.ID
				break
			}
		}
	}

	if name == "" {
		return errMissingArguments
	}
	for _, u := range graph.CliUsers() {
		if u.DeactivatedAt == 0 && u.Name == name {
			return fmt.Errorf("A CLI Key already exists with that name.")
		}
	}

	if orgRoleID == "" {
		return errMissingArguments
	}
	var role *coreproc.Obj
	for _, candidate := range graph.OrgRoles() {
		c := candidate
		if c.ID == orgRoleID ||
			strings.ToLower(c.Name) == strings.ToLower(orgRoleID) ||
			(c.DefaultName != "" && strings.ToLower(c.DefaultName) == strings.ToLower(orgRoleID)) {
			role = &c
			break
		}
	}
	if role == nil {
		return fmt.Errorf("Role is invalid.")
	}
	if !graph.CanCreateCliUserOrgRole(userID, role.ID) {
		return fmt.Errorf("You don't have permission to create a CLI key with that role.")
	}

	org := graph.Org()
	license := graph.License()
	if org != nil && license != nil {
		now := time.Now().UnixMilli()
		licenseExpired := license.ExpiresAt != -1 && now > license.ExpiresAt
		if org.DeviceLikeCount >= license.MaxDevices || licenseExpired {
			var message string
			if licenseExpired {
				provisional := ""
				if license.Provisional {
					provisional = "provisional "
				}
				message = fmt.Sprintf("Your org's %slicense has expired.", provisional)
			} else {
				plural := "s"
				if license.MaxDevices == 1 {
					plural = ""
				}
				message = fmt.Sprintf("Your org has reached its limit of %d device%s.", license.MaxDevices, plural)
			}
			action := "upgrade"
			if licenseExpired {
				action = "renew"
			}
			if graph.HasOrgPermission(userID, "org_manage_billing") {
				message += fmt.Sprintf("\nTo generate more CLI keys, %s your org's license.", action)
			} else {
				message += fmt.Sprintf("\nTo generate more CLI keys, ask an admin to %s your org's license.", action)
			}
			return errors.New(message)
		}
	}

	res, err := s.dispatch(coreproc.Action{
		Type: "envkey/client/CREATE_CLI_USER",
		Payload: map[string]any{
			"name":      name,
			"orgRoleId": orgRoleID,
		},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Creating the CLI key failed.")
	}

	a.line("CLI key created.\n")

	graph = s.state.Graph
	var newUser *coreproc.Obj
	if s.state.GraphUpdatedAt != nil {
		for _, u := range graph.CliUsers() {
			if u.CreatedAt == *s.state.GraphUpdatedAt {
				copy := u
				newUser = &copy
				break
			}
		}
	}
	if newUser == nil {
		users := graph.CliUsers()
		sort.SliceStable(users, func(i, j int) bool { return users[i].CreatedAt < users[j].CreatedAt })
		if len(users) > 0 {
			newUser = &users[len(users)-1]
		}
	}
	if newUser == nil {
		return errMissingArguments
	}

	orgName := ""
	if org := graph.Org(); org != nil {
		orgName = org.Name
	}
	table := &clitable.Table{ColWidths: []int{20, 40}}
	table.Rows = [][]clitable.Cell{
		{{Content: "CLI Key Name"}, {Content: newUser.Name}},
		{{Content: "CLI Key Org Role"}, {Content: role.Name}},
		{{Content: "Org"}, {Content: orgName}},
	}
	a.line(table.String(), "\n")

	cliKey := ""
	if len(s.state.GeneratedCliUsers) > 0 {
		cliKey = s.state.GeneratedCliUsers[0].CliKey
	}
	a.line("Save this user's CLI key. It won't be shown again.\n",
		"\nThe new key can be used with the CLI:\n  CLI flag: --cli-envkey="+cliKey,
		"\n  Environment variable: CLI_ENVKEY="+cliKey,
		"\n")
	return a.writeOut(cliout.Object{
		{Key: "cliKey", Value: cliKey},
		{Key: "id", Value: newUser.ID},
		{Key: "roleId", Value: role.ID},
	})
}
