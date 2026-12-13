package cmd

import (
	"encoding/json"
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
	var saml bool
	inviteCmd := &cobra.Command{
		Use:   "invite [email] [first-name] [last-name] [org-role]",
		Short: "Invite someone to the organization",
		Args:  cobra.MaximumNArgs(4),
		RunE: func(_ *cobra.Command, args []string) error {
			values := make([]string, 4)
			copy(values, args)
			return a.runUsersInvite(values[0], values[1], values[2], values[3], saml)
		},
	}
	inviteCmd.Flags().BoolVar(&saml, "saml", false, "set provider to saml")
	cmd.AddCommand(inviteCmd)
	cmd.AddCommand(&cobra.Command{
		Use:   "revoke-invite",
		Short: "Revoke a pending invite",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.runUsersRevokeInvite() },
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "delete [person]",
		Short: "Remove a person from the org",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			person := ""
			if len(args) > 0 {
				person = args[0]
			}
			return a.runUsersDelete(person)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "update-org-role [person] [org_role]",
		Short: "Change a person's org role",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			values := make([]string, 2)
			copy(values, args)
			return a.runUsersUpdateOrgRole(values[0], values[1])
		},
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

// --- users invite ---------------------------------------------------------

// txScimCandidate is Model.ScimUserCandidate (the subset the invite prompt uses).
type txScimCandidate struct {
	ID              string `json:"id"`
	Email           string `json:"email"`
	FirstName       string `json:"firstName"`
	LastName        string `json:"lastName"`
	ScimUserName    string `json:"scimUserName"`
	ScimExternalID  string `json:"scimExternalId"`
	ScimDisplayName string `json:"scimDisplayName"`
	Active          bool   `json:"active"`
}

func (a *app) runUsersInvite(email, firstName, lastName, orgRoleArg string, samlFlag bool) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	uid := s.auth.UserID

	if !txCanInviteAny(g, uid) {
		return errors.New("You don't have permission to invite a user.")
	}

	orgRoleID := ""
	if orgRoleArg != "" {
		lower := strings.ToLower(orgRoleArg)
		for _, role := range txInvitableOrgRoles(g, uid) {
			if strings.ToLower(role.ID) == lower ||
				(role.DefaultName != "" && strings.ToLower(role.DefaultName) == lower) ||
				strings.ToLower(role.Name) == lower {
				orgRoleID = role.ID
				break
			}
		}
	}

	x, err := s.txExtras()
	if err != nil {
		return err
	}
	if err := a.txInviteLimitError(g, x, uid); err != nil {
		return err
	}

	provider := ""
	externalAuthProviderID := ""
	samlProviders := []coreproc.Obj{}
	for _, p := range txObjectsOfType(g, "externalAuthProvider") {
		if p.Provider == "saml" {
			samlProviders = append(samlProviders, p)
		}
	}
	hasSaml := len(samlProviders) > 0
	if samlFlag && hasSaml {
		provider = "saml"
	}
	if hasSaml {
		if provider == "" {
			p, err := a.prompter()
			if err != nil {
				return err
			}
			choice, err := p.Select("Select auth method for the user", []prompt.Option{
				{Value: "saml", Label: "saml"},
				{Value: "email", Label: "email"},
			}, 0)
			if err != nil {
				return err
			}
			provider = choice
		}
		if provider == "saml" {
			if len(samlProviders) == 1 {
				externalAuthProviderID = samlProviders[0].ID
			} else {
				p, err := a.prompter()
				if err != nil {
					return err
				}
				options := make([]prompt.Option, 0, len(samlProviders))
				for _, saml := range samlProviders {
					options = append(options, prompt.Option{Value: saml.ID, Label: x[saml.ID].Nickname})
				}
				externalAuthProviderID, err = p.Select("Choose from your configured SAML providers", options, 0)
				if err != nil {
					return err
				}
			}
			for _, saml := range samlProviders {
				if saml.ID == externalAuthProviderID {
					a.line("Using SAML provider", x[saml.ID].Nickname)
				}
			}
		}
	} else {
		provider = "email"
	}

	scimProviders := txObjectsOfType(g, "scimProvisioningProvider")
	var scimProvider *coreproc.Obj
	if len(scimProviders) > 0 {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		choice, err := p.Select("How would you like to invite users?", []prompt.Option{
			{Value: "scim", Label: "From list of provisioned users (SCIM)"},
			{Value: "email", Label: "Using email"},
		}, 0)
		if err != nil {
			return err
		}
		if choice == "scim" {
			if len(scimProviders) == 1 {
				copy := scimProviders[0]
				scimProvider = &copy
			} else {
				options := make([]prompt.Option, 0, len(scimProviders))
				for _, candidate := range scimProviders {
					options = append(options, prompt.Option{Value: candidate.ID, Label: x[candidate.ID].Nickname})
				}
				scimProviderID, err := p.Select("Choose the SCIM provider", options, 0)
				if err != nil {
					return err
				}
				for _, candidate := range scimProviders {
					if candidate.ID == scimProviderID {
						copy := candidate
						scimProvider = &copy
					}
				}
			}
		}
	}

	candidateID := ""
	if scimProvider != nil {
		candidates, err := a.txFetchScimCandidates(s, scimProvider.ID)
		if err != nil {
			return err
		}
		if len(candidates) == 0 {
			return errors.New("Nobody available to invite from SCIM.")
		}
		p, err := a.prompter()
		if err != nil {
			return err
		}
		options := make([]prompt.Option, 0, len(candidates))
		for _, c := range candidates {
			options = append(options, prompt.Option{
				Value: c.ID,
				Label: fmt.Sprintf("%s (%s, %s) %s - %s %s",
					c.Email, c.ScimUserName, c.ScimExternalID, c.ScimDisplayName, c.FirstName, c.LastName),
			})
		}
		candidateID, err = p.Select("Choose somebody", options, 0)
		if err != nil {
			return err
		}
		var candidate *txScimCandidate
		for i := range candidates {
			if candidates[i].ID == candidateID {
				candidate = &candidates[i]
			}
		}
		if candidate == nil {
			return errors.New("Nobody available to invite from SCIM.")
		}
		firstName = candidate.FirstName
		lastName = candidate.LastName
		email = candidate.Email
		if orgRoleID == "" {
			orgRoleID, err = a.txSelectOrgRole(g, uid)
			if err != nil {
				return err
			}
		}
	} else if email == "" || firstName == "" || lastName == "" || orgRoleID == "" {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		if firstName, err = p.Text("First name:", firstName); err != nil {
			return err
		}
		if lastName, err = p.Text("Last name:", lastName); err != nil {
			return err
		}
		for {
			if email, err = p.Text("Email:", email); err != nil {
				return err
			}
			if txIsEmail(email) {
				break
			}
			a.errLine("Invalid email")
		}
		if orgRoleID == "" {
			if orgRoleID, err = a.txSelectOrgRole(g, uid); err != nil {
				return err
			}
		}
	}

	user := map[string]any{
		"provider":  provider,
		"email":     email,
		"uid":       email,
		"firstName": firstName,
		"lastName":  lastName,
		"orgRoleId": orgRoleID,
	}
	if externalAuthProviderID != "" {
		user["externalAuthProviderId"] = externalAuthProviderID
	}
	invite := map[string]any{"user": user}
	if scimProvider != nil && candidateID != "" {
		invite["scim"] = map[string]any{"candidateId": candidateID, "providerId": scimProvider.ID}
	}

	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/client/INVITE_USERS",
		Payload: []any{invite},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Invitation failed.")
	}

	var generated *struct {
		IdentityHash  string `json:"identityHash"`
		EncryptionKey string `json:"encryptionKey"`
		User          struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	if len(s.state.GeneratedInvites) > 0 {
		var inviteGenerated struct {
			IdentityHash  string `json:"identityHash"`
			EncryptionKey string `json:"encryptionKey"`
			User          struct {
				ID string `json:"id"`
			} `json:"user"`
		}
		if err := json.Unmarshal(s.state.GeneratedInvites[0], &inviteGenerated); err == nil {
			generated = &inviteGenerated
		}
	}
	if generated == nil || generated.IdentityHash == "" || generated.EncryptionKey == "" {
		raw, _ := json.Marshal(s.state.GeneratedInvites)
		return fmt.Errorf("Invitation failed. %s", raw)
	}
	encryptionToken := generated.IdentityHash + "_" + generated.EncryptionKey

	orgUserID := generated.User.ID
	if orgUserID == "" {
		// The community core stores the invite payload user (no id) in
		// generatedInvites; recover the created user from the refreshed graph.
		for _, candidate := range s.state.Graph.OrgUsers() {
			if candidate.Email == email {
				orgUserID = candidate.ID
				break
			}
		}
	}

	a.line(fmt.Sprintf("\nAn EnvKey invitation has been sent to %s by email.\nYou also need to send %s an Encryption Token by any reasonably private channel (like Slack, Twitter, Skype, or Facebook.", firstName, firstName))
	a.line("\n Encryption Token:\n")
	a.line(encryptionToken)

	if role, ok := s.state.Graph[orgRoleID]; ok && role.AutoAppRoleID == "" {
		a.line(fmt.Sprintf("%s doesn't have access to any apps yet. Use envkey apps grant-access to give them access.", firstName))
	}

	return a.writeOut(cliout.Object{
		{Key: "orgUserId", Value: orgUserID},
		{Key: "orgRoleId", Value: orgRoleID},
		{Key: "encryptionToken", Value: encryptionToken},
	})
}

// txInviteLimitError ports the invite license limits from users_cmd/invite.ts.
func (a *app) txInviteLimitError(g coreproc.Graph, x map[string]txExtra, uid string) error {
	org := g.Org()
	license := g.License()
	if org == nil || license == nil {
		return nil
	}
	now := time.Now().UnixMilli()
	licenseExpired := license.ExpiresAt != -1 && now > license.ExpiresAt
	exceededDeviceLimit := license.MaxDevices != -1 && org.DeviceLikeCount >= license.MaxDevices
	maxUsers := x[license.ID].MaxUsers
	activeUsers := x[org.ID].ActiveUserOrInviteCount
	exceededActiveUserLimit := !txHasMonthlyPrice(g, x) &&
		maxUsers != 0 && maxUsers != -1 &&
		activeUsers != 0 && activeUsers >= maxUsers
	if !exceededDeviceLimit && !exceededActiveUserLimit && !licenseExpired {
		return nil
	}

	var message string
	switch {
	case licenseExpired:
		provisional := ""
		if license.Provisional {
			provisional = "provisional "
		}
		message = fmt.Sprintf("Your org's %slicense has expired.", provisional)
	case exceededDeviceLimit:
		plural := "s"
		if license.MaxDevices == 1 {
			plural = ""
		}
		message = fmt.Sprintf("Your org has reached its limit of %d device%s.", license.MaxDevices, plural)
	default:
		plural := "s"
		if maxUsers == 1 {
			plural = ""
		}
		message = fmt.Sprintf("Your org has reached its limit of %d user%s.", maxUsers, plural)
	}
	message += "\n"
	verb := "upgrade"
	if licenseExpired {
		verb = "renew"
	}
	if g.HasOrgPermission(uid, "org_manage_billing") {
		message += fmt.Sprintf("To invite more users, %s your org's license.", verb)
	} else {
		message += fmt.Sprintf("To invite more users, ask an admin to %s your org's license.", verb)
	}
	return errors.New(message)
}

func (a *app) txSelectOrgRole(g coreproc.Graph, uid string) (string, error) {
	p, err := a.prompter()
	if err != nil {
		return "", err
	}
	roles := txSortRolesPredefined(txInvitableOrgRoles(g, uid))
	options := make([]prompt.Option, 0, len(roles))
	for _, role := range roles {
		options = append(options, prompt.Option{Value: role.ID, Label: role.Name + " - " + role.Description})
	}
	return p.Select("Organization Role:", options, 0)
}

// txFetchScimCandidates mirrors lib/scim_client_helpers.ts.
func (a *app) txFetchScimCandidates(s *session, providerID string) ([]txScimCandidate, error) {
	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/api/LIST_INVITABLE_SCIM_USERS",
		Payload: map[string]any{"id": providerID},
	})
	if err != nil {
		return nil, err
	}
	if !res.Success {
		return nil, actionFailure(res, "Failed loading invitable SCIM users")
	}
	var result struct {
		Payload struct {
			ScimUserCandidates []txScimCandidate `json:"scimUserCandidates"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(res.ResultAction, &result); err != nil {
		return nil, err
	}
	candidates := []txScimCandidate{}
	for _, c := range result.Payload.ScimUserCandidates {
		if c.Active {
			candidates = append(candidates, c)
		}
	}
	return candidates, nil
}

// --- users revoke-invite --------------------------------------------------

func (a *app) runUsersRevokeInvite() error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	x, err := s.txExtras()
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	invites := txRevokableInvites(g, x, s.auth.UserID, now)
	if len(invites) == 0 {
		return errors.New("There are no revokable invites available.")
	}
	p, err := a.prompter()
	if err != nil {
		return err
	}
	options := make([]prompt.Option, 0, len(invites))
	for _, invite := range invites {
		user := g.OrgUser(invite.InviteeID)
		label := invite.ID
		if user != nil {
			label = fmt.Sprintf("%s - %s %s", user.Email, user.FirstName, user.LastName)
		}
		options = append(options, prompt.Option{Value: invite.ID, Label: label})
	}
	inviteID, err := p.Select("Select invited user:", options, 0)
	if err != nil {
		return err
	}

	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/api/REVOKE_INVITE",
		Payload: map[string]any{"id": inviteID},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Failed revoking the invite.")
	}
	a.line("The invite was revoked.")
	return a.succeed()
}

// --- users delete ---------------------------------------------------------

func (a *app) runUsersDelete(person string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	x, err := s.txExtras()
	if err != nil {
		return err
	}
	uid := s.auth.UserID

	removeable := []coreproc.Obj{}
	for _, user := range g.OrgUsers() {
		if txCanRemoveFromOrg(g, x, uid, user.ID) {
			removeable = append(removeable, user)
		}
	}
	sort.SliceStable(removeable, func(i, j int) bool {
		return removeable[i].Email+" - "+removeable[i].FirstName+" "+removeable[i].LastName <
			removeable[j].Email+" - "+removeable[j].FirstName+" "+removeable[j].LastName
	})
	if len(removeable) == 0 {
		return errors.New("There are no users for which you have permission to delete.")
	}

	userName := person
	if userName == "" {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		options := make([]prompt.Option, 0, len(removeable))
		for _, user := range removeable {
			options = append(options, prompt.Option{
				Value: user.ID,
				Label: fmt.Sprintf("%s - %s %s", user.Email, user.FirstName, user.LastName),
			})
		}
		userName, err = p.Select("User to remove:", options, 0)
		if err != nil {
			return err
		}
	}

	user := g.FindUser(userName)
	if user == nil {
		return errors.New("User not found")
	}
	if user.Type == coreproc.TypeCliUser {
		return errors.New("Cannot delete CLI key with this command")
	}
	if !txCanRemoveFromOrg(g, x, uid, user.ID) {
		return errors.New("You don't have permission to delete the user.")
	}

	if !a.auto() {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		confirm, err := p.Confirm(fmt.Sprintf("Delete %s? This action cannot be reversed.", user.Email), false)
		if err != nil {
			return err
		}
		if !confirm {
			a.line("User deletion aborted.")
			return a.succeed()
		}
	}

	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/api/REMOVE_FROM_ORG",
		Payload: map[string]any{"id": user.ID},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Deleting the user failed")
	}
	a.line("Deleting the user was successful.")
	return a.succeed()
}

// --- users update-org-role ------------------------------------------------

func (a *app) runUsersUpdateOrgRole(person, orgRoleArg string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	x, err := s.txExtras()
	if err != nil {
		return err
	}
	uid := s.auth.UserID

	orgRoleID := ""
	if orgRoleArg != "" {
		if role, ok := g[orgRoleArg]; ok && role.Type == coreproc.TypeOrgRole {
			orgRoleID = role.ID
		} else {
			lower := strings.ToLower(orgRoleArg)
			for _, role := range g.OrgRoles() {
				if strings.ToLower(role.Name) == lower {
					orgRoleID = role.ID
					break
				}
			}
		}
	}

	updateable := txRoleUpdateableUsers(g, x, uid)
	sort.SliceStable(updateable, func(i, j int) bool {
		label := func(user coreproc.Obj) string {
			roleName := ""
			if role, ok := g[user.OrgRoleID]; ok {
				roleName = role.Name
			}
			return user.Email + " - " + user.FirstName + " " + user.LastName + " - " + roleName
		}
		return label(updateable[i]) < label(updateable[j])
	})
	if len(updateable) == 0 {
		return errors.New("There are no users for which you have permission to modify the organization role.")
	}

	userName := person
	if userName == "" {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		options := make([]prompt.Option, 0, len(updateable))
		for _, user := range updateable {
			roleName := ""
			if role, ok := g[user.OrgRoleID]; ok {
				roleName = role.Name
			}
			options = append(options, prompt.Option{
				Value: user.ID,
				Label: fmt.Sprintf("%s - %s %s - %s", user.Email, user.FirstName, user.LastName, roleName),
			})
		}
		userName, err = p.Select("Select a user:", options, 0)
		if err != nil {
			return err
		}
	}

	user := g.FindUser(userName)
	if user == nil {
		return errors.New("User not found")
	}
	if user.Type == coreproc.TypeCliUser {
		return errors.New("Cannot modify CLI key role with this command")
	}
	currentRole, ok := g[user.OrgRoleID]
	if !ok {
		return errors.New("User not found")
	}
	a.line(fmt.Sprintf("\n%s has current role: %s\n", user.Email, currentRole.Name))

	if orgRoleID == "" {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		roles := txSortRolesPredefined(txOrgRolesAssignableToUser(g, x, uid, user.ID))
		options := make([]prompt.Option, 0, len(roles))
		for _, role := range roles {
			options = append(options, prompt.Option{Value: role.ID, Label: role.Name + " - " + role.Description})
		}
		orgRoleID, err = p.Select("Select a new role:", options, 0)
		if err != nil {
			return err
		}
	}
	if orgRoleID == currentRole.ID {
		a.line("The role is the same.")
		return a.succeed()
	}
	if !txCanUpdateUserRole(g, x, uid, user.ID, orgRoleID) {
		return errors.New("You are not allowed to assign that role to the user.")
	}

	res, err := s.dispatch(coreproc.Action{
		Type: "envkey/client/UPDATE_USER_ROLES",
		Payload: []any{
			map[string]any{"id": user.ID, "orgRoleId": orgRoleID},
		},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Changing the user organization role failed.")
	}
	a.line("The role for the user was updated.")
	return a.writeOut(cliout.Object{
		{Key: "id", Value: user.ID},
		{Key: "type", Value: user.Type},
		{Key: "orgRoleId", Value: orgRoleID},
	})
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
	cmd.AddCommand(&cobra.Command{
		Use:   "delete [team]",
		Short: "Delete a team",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			team := ""
			if len(args) > 0 {
				team = args[0]
			}
			return a.runTeamsDelete(team)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "members [team]",
		Short: "List team members",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			team := ""
			if len(args) > 0 {
				team = args[0]
			}
			return a.runTeamsMembers(team)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "add-member [team] [person]",
		Short: "Add a member to a team",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			values := make([]string, 2)
			copy(values, args)
			return a.runTeamsAddMember(values[0], values[1])
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "remove-member [team] [person]",
		Short: "Remove a member from a team",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			values := make([]string, 2)
			copy(values, args)
			return a.runTeamsRemoveMember(values[0], values[1])
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "apps [team]",
		Short: "List team apps",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			team := ""
			if len(args) > 0 {
				team = args[0]
			}
			return a.runTeamsApps(team)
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

// txTeams returns org-user teams sorted by name, matching the oracle's
// teamChoices.
func txTeams(g coreproc.Graph) []coreproc.Obj {
	teams := []coreproc.Obj{}
	for _, group := range g.Groups() {
		if group.ObjectType == coreproc.TypeOrgUser {
			teams = append(teams, group)
		}
	}
	sort.SliceStable(teams, func(i, j int) bool { return teams[i].Name < teams[j].Name })
	return teams
}

// txResolveTeam resolves a team argument (name or id) or prompts.
func (a *app) txResolveTeam(g coreproc.Graph, arg string, teams []coreproc.Obj) (*coreproc.Obj, error) {
	teamNameOrID := arg
	if teamNameOrID == "" {
		p, err := a.prompter()
		if err != nil {
			return nil, err
		}
		options := make([]prompt.Option, 0, len(teams))
		for _, team := range teams {
			options = append(options, prompt.Option{Value: team.ID, Label: team.Name})
		}
		teamNameOrID, err = p.Select("Team:", options, 0)
		if err != nil {
			return nil, err
		}
	}
	for _, team := range teams {
		if team.ID == teamNameOrID || strings.EqualFold(team.Name, teamNameOrID) {
			copy := team
			return &copy, nil
		}
	}
	return nil, errors.New("Team not found")
}

func (a *app) runTeamsDelete(teamArg string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	if !g.CanManageUserGroups(s.auth.UserID) {
		return errors.New("You don't have permission to manage teams.")
	}
	teams := txTeams(g)
	if len(teams) == 0 {
		return errors.New("There are no teams you can delete.")
	}
	team, err := a.txResolveTeam(g, teamArg, teams)
	if err != nil {
		return err
	}
	if !a.auto() {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		confirm, err := p.Confirm(fmt.Sprintf("Delete %s? This action cannot be reversed.", team.Name), false)
		if err != nil {
			return err
		}
		if !confirm {
			a.line("Team deletion aborted.")
			return a.succeed()
		}
	}

	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/api/DELETE_GROUP",
		Payload: map[string]any{"id": team.ID},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Deleting the group failed.")
	}
	a.line(fmt.Sprintf("Team %s (%s) was deleted.", team.Name, team.ID))
	return a.succeed()
}

func (a *app) runTeamsAddMember(teamArg, person string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	if !g.CanManageUserGroups(s.auth.UserID) {
		return errors.New("You don't have permission to manage teams.")
	}
	teams := txTeams(g)
	if len(teams) == 0 {
		return errors.New("There are no teams you can add members to.")
	}
	team, err := a.txResolveTeam(g, teamArg, teams)
	if err != nil {
		return err
	}

	memberIDs := map[string]bool{}
	for _, membership := range g.GroupMemberships() {
		if membership.GroupID == team.ID {
			memberIDs[membership.ObjectID] = true
		}
	}
	grantable := []coreproc.Obj{}
	for _, user := range g.OrgUsers() {
		if user.DeactivatedAt != 0 || memberIDs[user.ID] {
			continue
		}
		role, ok := g[user.OrgRoleID]
		if ok && role.AutoAppRoleID != "" {
			continue
		}
		grantable = append(grantable, user)
	}
	sort.SliceStable(grantable, func(i, j int) bool { return grantable[i].Email < grantable[j].Email })
	if len(grantable) == 0 {
		return errors.New("There are no users for which you may grant access.")
	}

	var user *coreproc.Obj
	if person != "" {
		for _, candidate := range g.OrgUsers() {
			if candidate.Email == person {
				copy := candidate
				user = &copy
				break
			}
		}
	}
	if user == nil {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		options := make([]prompt.Option, 0, len(grantable))
		for _, candidate := range grantable {
			options = append(options, prompt.Option{Value: candidate.ID, Label: candidate.Email})
		}
		userID, err := p.Select("Person:", options, 0)
		if err != nil {
			return err
		}
		for _, candidate := range g.OrgUsers() {
			if candidate.ID == userID {
				copy := candidate
				user = &copy
				break
			}
		}
	}
	if user == nil {
		return errors.New("User not found")
	}

	res, err := s.dispatch(coreproc.Action{
		Type: "envkey/client/CREATE_GROUP_MEMBERSHIPS",
		Payload: []any{
			map[string]any{"groupId": team.ID, "objectId": user.ID},
		},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, fmt.Sprintf("Adding %s to the team %s failed.", user.Email, team.Name))
	}
	a.line(fmt.Sprintf("%s added to %s", user.Email, team.Name))
	return a.writeOut(cliout.Object{
		{Key: "team", Value: team.Name},
		{Key: "user", Value: user.Email},
	})
}

func (a *app) runTeamsRemoveMember(teamArg, person string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	if !g.CanManageUserGroups(s.auth.UserID) {
		return errors.New("You don't have permission to manage teams.")
	}
	teams := txTeams(g)
	if len(teams) == 0 {
		return errors.New("There are no teams you can remove members for.")
	}
	team, err := a.txResolveTeam(g, teamArg, teams)
	if err != nil {
		return err
	}

	var membership *coreproc.Obj
	if person != "" {
		for _, candidate := range g.GroupMemberships() {
			if candidate.GroupID != team.ID {
				continue
			}
			user := g.OrgUser(candidate.ObjectID)
			if user != nil && (user.Email == person || user.ID == person) {
				copy := candidate
				membership = &copy
				break
			}
		}
	}
	if membership == nil {
		memberships := []coreproc.Obj{}
		for _, candidate := range g.GroupMemberships() {
			if candidate.GroupID == team.ID {
				memberships = append(memberships, candidate)
			}
		}
		if len(memberships) == 0 {
			return errors.New("No users found")
		}
		p, err := a.prompter()
		if err != nil {
			return err
		}
		options := make([]prompt.Option, 0, len(memberships))
		for _, candidate := range memberships {
			user := g.OrgUser(candidate.ObjectID)
			label := candidate.ObjectID
			if user != nil {
				label = user.Email
			}
			options = append(options, prompt.Option{Value: candidate.ID, Label: label})
		}
		membershipID, err := p.Select("Person:", options, 0)
		if err != nil {
			return err
		}
		for _, candidate := range memberships {
			if candidate.ID == membershipID {
				copy := candidate
				membership = &copy
				break
			}
		}
	}
	if membership == nil {
		return errors.New("User not found")
	}

	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/api/DELETE_GROUP_MEMBERSHIP",
		Payload: map[string]any{"id": membership.ID},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, fmt.Sprintf("Removing the user from the team %s failed.", team.Name))
	}
	email := ""
	if user := g.OrgUser(membership.ObjectID); user != nil {
		email = user.Email
	}
	a.line(fmt.Sprintf("%s removed from %s", email, team.Name))
	return a.writeOut(cliout.Object{
		{Key: "team", Value: team.Name},
		{Key: "user", Value: membership.ObjectID},
	})
}

func (a *app) runTeamsMembers(teamArg string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	if !g.CanManageUserGroups(s.auth.UserID) {
		return errors.New("You don't have permission to manage teams.")
	}
	teams := txTeams(g)
	if len(teams) == 0 {
		return errors.New("There are no teams you can list members for.")
	}
	team, err := a.txResolveTeam(g, teamArg, teams)
	if err != nil {
		return err
	}

	table := &clitable.Table{
		Head: []clitable.Cell{{Content: "Name"}, {Content: "Email"}},
	}
	out := []cliout.Object{}
	for _, membership := range g.GroupMemberships() {
		if membership.GroupID != team.ID {
			continue
		}
		user := g.OrgUser(membership.ObjectID)
		if user == nil {
			continue
		}
		name := user.FirstName + " " + user.LastName
		table.Rows = append(table.Rows, []clitable.Cell{
			{Content: name},
			{Content: user.Email},
		})
		out = append(out, cliout.Object{
			{Key: "name", Value: name},
			{Key: "email", Value: user.Email},
		})
	}
	a.line(table.String())
	return a.writeOut(cliout.Object{{Key: "members", Value: out}})
}

func (a *app) runTeamsApps(teamArg string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	if !g.CanManageUserGroups(s.auth.UserID) {
		return errors.New("You don't have permission to manage teams.")
	}
	teams := txTeams(g)
	if len(teams) == 0 {
		return errors.New("There are no teams you can list apps for.")
	}
	team, err := a.txResolveTeam(g, teamArg, teams)
	if err != nil {
		return err
	}

	type teamApp struct {
		app     coreproc.Obj
		appRole string
	}
	apps := []teamApp{}
	for _, assoc := range txObjectsOfType(g, coreproc.TypeAppUserGroup) {
		if assoc.UserGroupID != team.ID {
			continue
		}
		app, ok := g[assoc.AppID]
		if !ok || app.Type != coreproc.TypeApp {
			continue
		}
		apps = append(apps, teamApp{app: app, appRole: assoc.AppRoleID})
	}
	sort.SliceStable(apps, func(i, j int) bool { return apps[i].app.Name < apps[j].app.Name })
	if len(apps) == 0 {
		a.line("No apps")
		return a.succeed()
	}

	// Table groups by app role in first-encounter order, like R.groupBy.
	roleOrder := []string{}
	byRole := map[string][]coreproc.Obj{}
	for _, entry := range apps {
		if _, ok := byRole[entry.appRole]; !ok {
			roleOrder = append(roleOrder, entry.appRole)
		}
		byRole[entry.appRole] = append(byRole[entry.appRole], entry.app)
	}
	table := &clitable.Table{
		Head: []clitable.Cell{{Content: "Name"}, {Content: "Role"}},
	}
	for _, roleID := range roleOrder {
		roleName := ""
		if role, ok := g[roleID]; ok {
			roleName = role.Name
		}
		for _, app := range byRole[roleID] {
			table.Rows = append(table.Rows, []clitable.Cell{
				{Content: app.Name},
				{Content: roleName},
			})
		}
	}
	a.line(table.String())

	out := make([]cliout.Object, 0, len(apps))
	for _, entry := range apps {
		out = append(out, cliout.Object{
			{Key: "id", Value: entry.app.ID},
			{Key: "name", Value: entry.app.Name},
			{Key: "appRole", Value: cliout.Object{{Key: "id", Value: entry.appRole}}},
		})
	}
	return a.writeOut(cliout.Object{{Key: "apps", Value: out}})
}
