package cmd

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/spf13/cobra"
)

func (a *app) accountsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "accounts",
		Aliases: []string{"account"},
		Short:   "List and manage the EnvKey accounts stored on this device",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runAccountsList()
		},
	}
	cmd.AddCommand(&cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List the EnvKey accounts stored on this device",
		Args:    cobra.NoArgs,
		RunE:    func(*cobra.Command, []string) error { return a.runAccountsList() },
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "device-settings",
		Short: "View your device's settings (passphrase, lockouts, default name, etc.)",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			s, err := a.initCore(false)
			if err != nil {
				return err
			}
			a.printDeviceSettings(s.state)
			return a.succeed()
		},
	})
	return cmd
}

func (a *app) runAccountsList() error {
	s, err := a.initCore(false)
	if err != nil {
		return err
	}
	a.printDeviceSettings(s.state)
	a.line("")

	numAccounts := len(s.state.OrgUserAccounts) + len(s.state.PendingSelfHosted)
	if numAccounts == 0 {
		a.printNoAccountsHelp()
		return a.succeed()
	}

	a.listAccounts(s.state)
	if err := a.writeOut(cliout.Object{{Key: "accounts", Value: accountsJSON(s.state)}}); err != nil {
		return err
	}
	if numAccounts > 1 {
		a.line("\nUse", "envkey accounts set-default", "to change the default account.\n")
	} else {
		a.line("")
	}
	return nil
}

func accountsJSON(st *coreproc.State) []cliout.Object {
	ids := make([]string, 0, len(st.OrgUserAccounts))
	for id := range st.OrgUserAccounts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]cliout.Object, 0, len(ids))
	for _, id := range ids {
		acct := st.OrgUserAccounts[id]
		out = append(out, cliout.Object{
			{Key: "userId", Value: acct.UserID},
			{Key: "orgId", Value: acct.OrgID},
			{Key: "orgName", Value: acct.OrgName},
			{Key: "hostUrl", Value: acct.HostURL},
		})
	}
	return out
}

func (a *app) printDeviceSettings(st *coreproc.State) {
	defaultAccount := "none"
	if acct, ok := st.OrgUserAccounts[st.DefaultAccountID]; ok && st.DefaultAccountID != "" {
		defaultAccount = acct.OrgName + " - " + acct.Email
	}
	lockout := "none"
	if st.LockoutMs != nil && *st.LockoutMs != 0 {
		lockout = fmt.Sprintf("%d minutes", *st.LockoutMs/1000/60)
	}
	passphrase := "no"
	if st.RequiresPassphrase {
		passphrase = "yes"
	}
	table := &clitable.Table{
		ColWidths: []int{22, 53},
		ColAligns: []clitable.Align{clitable.AlignLeft, clitable.AlignCenter},
		Rows: [][]clitable.Cell{
			{{Content: "Device Settings", ColSpan: 2}},
			{{Content: "Default Device Name"}, {Content: st.DefaultDeviceName}},
			{{Content: "Has Passphrase"}, {Content: passphrase}},
			{{Content: "Inactivity Lockout"}, {Content: lockout}},
			{{Content: "Default Account"}, {Content: defaultAccount}},
		},
	}
	a.line("")
	a.line(table.String())
}

func (a *app) printNoAccountsHelp() {
	a.line("No EnvKey accounts are stored on this device.\n")
	a.line("Try", "`envkey accept-invite`", "\n")
}

func (a *app) listAccounts(st *coreproc.State) {
	type pair struct {
		id   string
		auth coreproc.Auth
	}
	accounts := make([]pair, 0, len(st.OrgUserAccounts)+len(st.PendingSelfHosted))
	for id, auth := range st.OrgUserAccounts {
		accounts = append(accounts, pair{id, auth})
	}
	for i, raw := range st.PendingSelfHosted {
		var auth coreproc.Auth
		if json.Unmarshal(raw, &auth) != nil {
			continue
		}
		accounts = append(accounts, pair{fmt.Sprintf("pendingSelfHostedDeployment-%d", i), auth})
	}
	sort.SliceStable(accounts, func(i, j int) bool {
		return accounts[i].auth.OrgName < accounts[j].auth.OrgName
	})

	a.line(fmt.Sprintf("You have %d EnvKey account%s on this device:",
		len(accounts), plural(len(accounts))))
	for _, p := range accounts {
		if p.id == st.DefaultAccountID {
			continue
		}
		a.printAccount(st, p.id, p.auth, false)
	}
	if acct, ok := st.OrgUserAccounts[st.DefaultAccountID]; ok && st.DefaultAccountID != "" {
		a.printAccount(st, st.DefaultAccountID, acct, true)
	}
}

func (a *app) printAccount(st *coreproc.State, id string, acct coreproc.Auth, isDefault bool) {
	pending := acct.Type == "pendingSelfHostedDeployment"
	signedIn := acct.Token != ""
	authStatus := " Signed out"
	if pending {
		authStatus = "Pending"
	} else if signedIn {
		authStatus = "Signed in"
	}
	provider := acct.Provider
	if user := st.Graph.OrgUser(id); user != nil && user.Provider != "" {
		provider = user.Provider
	}

	header := []clitable.Cell{
		{Content: "🔑", HAlign: clitable.AlignCenter, SetHAlign: true},
		{Content: acct.OrgName},
	}
	if isDefault {
		header[1].ColSpan = 1
		header = append(header,
			clitable.Cell{Content: " Default ", HAlign: clitable.AlignCenter, SetHAlign: true},
		)
	} else {
		header[1].ColSpan = 2
	}
	signedCell := clitable.Cell{Content: authStatus, HAlign: clitable.AlignCenter, SetHAlign: true}
	if signedIn {
		signedCell.Content = " " + authStatus + " "
	}
	header = append(header, signedCell)

	security := "no passphrase or lockout required"
	if acct.RequiresPassphrase && acct.LockoutMs != 0 {
		if acct.RequiresLockout {
			security = fmt.Sprintf("passphrase and max %d minute lockout required", acct.LockoutMs/1000/60)
		} else {
			security = "passphrase required, no lockout required"
		}
	}

	table := &clitable.Table{
		ColWidths: []int{11, 36, 13, 13},
		Rows: [][]clitable.Cell{
			header,
			{{Content: "Host"}, {Content: acct.HostURL, ColSpan: 3}},
			{{Content: "Email"}, {Content: acct.Email, ColSpan: 3}},
			{{Content: "Auth"}, {Content: authProviderName(provider), ColSpan: 3}},
			{{Content: "Device"}, {Content: acct.DeviceName, ColSpan: 3}},
			{{Content: "Security"}, {Content: security, ColSpan: 3}},
		},
	}
	a.line("")
	a.line(table.String())
}

func plural(n int) string {
	if n > 1 {
		return "s"
	}
	return ""
}

func authProviderName(provider string) string {
	switch provider {
	case "email":
		return "Email"
	case "saml":
		return "SAML"
	case "github":
		return "GitHub"
	case "gitlab":
		return "GitLab"
	case "google":
		return "Google"
	case "github_hosted":
		return "GitHub Business"
	case "gitlab_hosted":
		return "GitLab Self-hosted"
	case "":
		return ""
	default:
		return strings.Title(provider)
	}
}
