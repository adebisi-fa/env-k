package cmd

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"github.com/envkey/envkey/public/app/client/cli/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/spf13/cobra"
)

func (a *app) orgCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "org",
		Short: "View and manage organization settings",
		RunE:  func(cmd *cobra.Command, _ []string) error { return a.demandSubcommand(cmd) },
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "settings",
		Short: "View this organization's settings",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			s, err := a.initCore(true)
			if err != nil {
				return err
			}
			org := s.state.Graph.Org()
			if org == nil {
				return fmt.Errorf("organization not found in state")
			}
			if !s.state.Graph.HasOrgPermission(s.auth.UserID, "org_manage_settings") {
				return fmt.Errorf("You don't have permission to view or modify settings for %s.", org.Name)
			}
			a.printOrgSettings(org)
			return a.succeed()
		},
	})
	return cmd
}

type orgCrypto struct {
	RequiresPassphrase bool  `json:"requiresPassphrase"`
	RequiresLockout    bool  `json:"requiresLockout"`
	LockoutMs          int64 `json:"lockoutMs"`
}

func (a *app) printOrgSettings(org *coreproc.Obj) {
	var settings coreproc.OrgSettings
	_ = json.Unmarshal(org.Settings, &settings)
	var crypto struct {
		RequiresPassphrase bool   `json:"requiresPassphrase"`
		RequiresLockout    bool   `json:"requiresLockout"`
		LockoutMs          *int64 `json:"lockoutMs"`
	}
	_ = json.Unmarshal(org.Settings, &crypto)

	table := &clitable.Table{
		ColWidths: []int{40, 30},
		Rows: [][]clitable.Cell{
			{{Content: org.Name + " Settings", ColSpan: 2}},
			{{Content: "Auth", ColSpan: 2}},
			{{Content: "Invite Expiration Ms"}, {Content: fmt.Sprint(settings.Auth.InviteExpirationMs), HAlign: clitable.AlignCenter, SetHAlign: true}},
			{{Content: "Device Grant Expiration Ms"}, {Content: fmt.Sprint(settings.Auth.DeviceGrantExpirationMs), HAlign: clitable.AlignCenter, SetHAlign: true}},
			{{Content: "Token Expiration Ms"}, {Content: fmt.Sprint(settings.Auth.TokenExpirationMs), HAlign: clitable.AlignCenter, SetHAlign: true}},
			{{Content: "Crypto", ColSpan: 2}},
			{{Content: "Requires Passphrase"}, {Content: fmt.Sprint(crypto.RequiresPassphrase), HAlign: clitable.AlignCenter, SetHAlign: true}},
			{{Content: "Requires Lockout"}, {Content: fmt.Sprint(crypto.RequiresLockout), HAlign: clitable.AlignCenter, SetHAlign: true}},
		},
	}
	if crypto.LockoutMs != nil {
		table.Rows = append(table.Rows, []clitable.Cell{
			{Content: "Lockout Ms"},
			{Content: fmt.Sprint(*crypto.LockoutMs), HAlign: clitable.AlignCenter, SetHAlign: true},
		})
	}
	a.line("")
	a.line(table.String())
}

// decamelize mirrors humps.decamelize: "inviteExpirationMs" -> "invite_expiration_ms".
func decamelize(s string) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
