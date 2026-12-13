package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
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

	var removeLockout bool
	requireLockout := &cobra.Command{
		Use:   "require-lockout [minutes]",
		Short: "Require an inactivity lockout for all users (also requires a passphrase)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			var minutes *int
			if len(args) > 0 {
				value, err := strconv.Atoi(args[0])
				if err != nil {
					return fmt.Errorf("Invalid value for minutes: %s", args[0])
				}
				minutes = &value
			}
			if removeLockout && minutes != nil {
				return errors.New("Arguments minutes and remove are mutually exclusive")
			}
			return a.runOrgRequireLockout(minutes, removeLockout)
		},
	}
	requireLockout.Flags().BoolVar(&removeLockout, "remove", false, "remove lockout requirement")
	cmd.AddCommand(requireLockout)

	var removePassphrase bool
	requirePassphrase := &cobra.Command{
		Use:   "require-passphrase",
		Short: "Require all users to set a device passphrase",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.runOrgRequirePassphrase(removePassphrase) },
	}
	requirePassphrase.Flags().BoolVar(&removePassphrase, "remove", false, "remove passphrase requirement")
	cmd.AddCommand(requirePassphrase)

	cmd.AddCommand(&cobra.Command{
		Use:   "delete",
		Short: "Delete the current organization",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.runOrgDelete() },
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

// printOrgCrypto mirrors printOrgSettings with showKeys limited to the crypto
// rows the require-lockout/require-passphrase commands print.
func (a *app) printOrgCrypto(org *coreproc.Obj) {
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

// txOrgSettingsMap decodes org.settings into a mutable map so unknown keys
// survive the UPDATE_ORG_SETTINGS spread.
func txOrgSettingsMap(org *coreproc.Obj) map[string]any {
	settings := map[string]any{}
	if len(org.Settings) > 0 {
		_ = json.Unmarshal(org.Settings, &settings)
	}
	return settings
}

func txOrgCryptoMap(settings map[string]any) map[string]any {
	if crypto, ok := settings["crypto"].(map[string]any); ok {
		return crypto
	}
	return map[string]any{}
}

// txUpdatedOrg returns the org from the dispatch result state when available.
func txUpdatedOrg(s *session, res *coreproc.DispatchResult) *coreproc.Obj {
	if res != nil && res.State != nil {
		if org := res.State.Graph.Org(); org != nil {
			return org
		}
	}
	return s.state.Graph.Org()
}

func (a *app) runOrgDelete() error {
	s, err := a.initCoreForced(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	if !g.HasOrgPermission(s.auth.UserID, "org_delete") {
		return errors.New("You don't have permission to delete the organization.")
	}
	org := g.Org()
	if org == nil {
		return errors.New("organization not found in state")
	}

	p, err := a.prompter()
	if err != nil {
		return err
	}
	message := fmt.Sprintf(
		"This will delete %s, including all configuration, users, and keys. It cannot be undone!\nType the name of the organization to continue:",
		org.Name,
	)
	confirm, err := p.Text(message, "")
	if err != nil {
		return err
	}
	if confirm != org.Name {
		a.line("Aborted.")
		return a.succeed()
	}

	a.spinnerStart(fmt.Sprintf("Deleting entire organization %s now...", org.Name))
	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/api/DELETE_ORG",
		Payload: map[string]any{},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Deleting the organization failed.")
	}
	a.line("\nThe organization was deleted.\n")
	return a.succeed()
}

func (a *app) runOrgRequireLockout(minutes *int, remove bool) error {
	s, err := a.initCoreForced(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	org := g.Org()
	if org == nil {
		return errors.New("organization not found in state")
	}
	if !g.HasOrgPermission(s.auth.UserID, "org_manage_settings") {
		return fmt.Errorf("You don't have permission to update settings for %s.", org.Name)
	}
	settings := txOrgSettingsMap(org)
	crypto := txOrgCryptoMap(settings)

	if remove {
		if requiresLockout, _ := crypto["requiresLockout"].(bool); requiresLockout {
			crypto["requiresLockout"] = false
			delete(crypto, "lockoutMs")
			settings["crypto"] = crypto
			res, err := s.dispatch(coreproc.Action{
				Type:    "envkey/api/UPDATE_ORG_SETTINGS",
				Payload: settings,
			})
			if err != nil {
				return err
			}
			if !res.Success {
				return actionFailure(res, fmt.Sprintf("Failed to remove lockout requirement from %s", org.Name))
			}
			a.line(fmt.Sprintf("Successfully removed lockout requirement from %s.", org.Name))
			if updated := txUpdatedOrg(s, res); updated != nil {
				a.printOrgCrypto(updated)
			}
		} else {
			a.line(fmt.Sprintf("%s doesn't require a lockout.", org.Name))
		}
		return a.succeed()
	}

	if !s.state.RequiresPassphrase {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		passphrase, err := a.txPassphrase(p, "Set a passphrase for this device. Min 10 characters:")
		if err != nil {
			return err
		}
		if _, err := s.dispatch(coreproc.Action{
			Type:    "envkey/client/SET_DEVICE_PASSPHRASE",
			Payload: map[string]any{"passphrase": passphrase},
		}); err != nil {
			return err
		}
	}

	value := 0
	if minutes != nil {
		value = *minutes
	} else {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		for {
			answer, err := p.Text("Minutes of inactivity before lockout:", "")
			if err != nil {
				return err
			}
			parsed, err := strconv.Atoi(strings.TrimSpace(answer))
			if err != nil || parsed < 1 {
				a.errLine("Must be a positive whole number.")
				continue
			}
			value = parsed
			break
		}
	}
	lockoutMs := time.Duration(value) * time.Minute
	lockoutMsValue := int64(lockoutMs / time.Millisecond)

	crypto["requiresPassphrase"] = true
	crypto["requiresLockout"] = true
	crypto["lockoutMs"] = lockoutMsValue
	settings["crypto"] = crypto
	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/api/UPDATE_ORG_SETTINGS",
		Payload: settings,
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, fmt.Sprintf("Failed to set lockout requirement for %s", org.Name))
	}

	needsDeviceLockout := s.state.LockoutMs == nil || *s.state.LockoutMs == 0 || *s.state.LockoutMs > lockoutMsValue
	if needsDeviceLockout {
		if _, err := s.dispatch(coreproc.Action{
			Type:    "envkey/client/SET_DEVICE_LOCKOUT",
			Payload: map[string]any{"lockoutMs": lockoutMsValue},
		}); err != nil {
			return err
		}
	}

	a.line(fmt.Sprintf("Successfully added lockout requirement for users of %s.", org.Name))
	if needsDeviceLockout {
		a.line("Also set your device lockout, since it either wasn't set or was higher than the new requirement.")
	}
	if updated := txUpdatedOrg(s, res); updated != nil {
		a.printOrgCrypto(updated)
	}
	return a.succeed()
}

func (a *app) runOrgRequirePassphrase(remove bool) error {
	s, err := a.initCoreForced(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	org := g.Org()
	if org == nil {
		return errors.New("organization not found in state")
	}
	initialRequiresLockout := false
	{
		crypto := txOrgCryptoMap(txOrgSettingsMap(org))
		initialRequiresLockout, _ = crypto["requiresLockout"].(bool)
	}
	if !g.HasOrgPermission(s.auth.UserID, "org_manage_settings") {
		return fmt.Errorf("You don't have permission to update settings for %s.", org.Name)
	}
	settings := txOrgSettingsMap(org)
	crypto := txOrgCryptoMap(settings)
	requiresPassphrase, _ := crypto["requiresPassphrase"].(bool)

	if remove {
		if requiresPassphrase {
			crypto["requiresPassphrase"] = false
			crypto["requiresLockout"] = false
			delete(crypto, "lockoutMs")
			settings["crypto"] = crypto
			res, err := s.dispatch(coreproc.Action{
				Type:    "envkey/api/UPDATE_ORG_SETTINGS",
				Payload: settings,
			})
			if err != nil {
				return err
			}
			if !res.Success {
				return actionFailure(res, fmt.Sprintf("Failed to remove passphrase requirement from %s", org.Name))
			}
			what := "requirement"
			if initialRequiresLockout {
				what = "and lockout requirements"
			}
			a.line(fmt.Sprintf("Successfully removed passphrase %s from %s.", what, org.Name))
			if updated := txUpdatedOrg(s, res); updated != nil {
				a.printOrgCrypto(updated)
			}
		} else {
			a.line(fmt.Sprintf("%s doesn't require a passphrase.", org.Name))
		}
		return a.succeed()
	}

	if requiresPassphrase {
		a.line(fmt.Sprintf("%s already requires a passphrase.", org.Name))
		return a.succeed()
	}
	if !s.state.RequiresPassphrase {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		passphrase, err := a.txPassphrase(p, "Set a passphrase for this device. Min 10 characters:")
		if err != nil {
			return err
		}
		if _, err := s.dispatch(coreproc.Action{
			Type:    "envkey/client/SET_DEVICE_PASSPHRASE",
			Payload: map[string]any{"passphrase": passphrase},
		}); err != nil {
			return err
		}
	}
	crypto["requiresPassphrase"] = true
	settings["crypto"] = crypto
	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/api/UPDATE_ORG_SETTINGS",
		Payload: settings,
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, fmt.Sprintf("Failed to set passphrase requirement for %s", org.Name))
	}
	a.line(fmt.Sprintf("Successfully added passphrase requirement for users of %s.", org.Name))
	if updated := txUpdatedOrg(s, res); updated != nil {
		a.printOrgCrypto(updated)
	}
	return a.succeed()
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
