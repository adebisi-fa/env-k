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

func (a *app) devicesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "devices",
		Aliases: []string{"device"},
		Short:   "Manage device access",
		Args:    cobra.MaximumNArgs(1),
		RunE:    func(*cobra.Command, []string) error { return a.runDevicesList("", false) },
	}
	var mine bool
	listCmd := &cobra.Command{
		Use:   "list [person]",
		Short: "List active devices",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			person := ""
			if len(args) > 0 {
				person = args[0]
			}
			return a.runDevicesList(person, mine)
		},
	}
	listCmd.Flags().BoolVar(&mine, "mine", false, "show only your own authorized devices")
	cmd.AddCommand(listCmd)
	cmd.AddCommand(&cobra.Command{
		Use:   "authorize [person]",
		Short: "Authorize a new device",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			person := ""
			if len(args) > 0 {
				person = args[0]
			}
			return a.runDevicesAuthorize(person)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "revoke-pending [device-grant-id]",
		Short: "Revoke a pending device authorization",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			id := ""
			if len(args) > 0 {
				id = args[0]
			}
			return a.runDevicesRevokePending(id)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "pending",
		Short: "List pending device authorizations",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.runDevicesPending() },
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "revoke [device]",
		Short: "Revoke a device",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			device := ""
			if len(args) > 0 {
				device = args[0]
			}
			return a.runDevicesRevoke(device)
		},
	})
	return cmd
}

// authorizeDeviceAliasCommand mirrors the top-level `authorize-device` alias
// in commands/aliases.ts. The root wiring lives in root.go, which belongs to
// the alias task; this builder keeps the handler shared.
func (a *app) authorizeDeviceAliasCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "authorize-device [person]",
		Short: "Authorize a new device",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			person := ""
			if len(args) > 0 {
				person = args[0]
			}
			return a.runDevicesAuthorize(person)
		},
	}
}

func (a *app) runDevicesList(person string, mine bool) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph

	userID := ""
	if person != "" {
		user := g.FindUser(person)
		if user == nil {
			return fmt.Errorf("Person not found")
		}
		userID = user.ID
	} else if mine {
		userID = s.auth.UserID
	}

	devices := g.OrgUserDevices()
	if userID != "" {
		filtered := devices[:0]
		for _, device := range devices {
			if device.UserID == userID {
				filtered = append(filtered, device)
			}
		}
		devices = filtered
	}
	if len(devices) == 0 {
		return fmt.Errorf("No authorized devices.")
	}
	sort.SliceStable(devices, func(i, j int) bool {
		aUser := g.OrgUser(devices[i].UserID)
		bUser := g.OrgUser(devices[j].UserID)
		return deviceSortKey(aUser) < deviceSortKey(bUser)
	})

	table := &clitable.Table{
		Head: []clitable.Cell{
			{Content: "Person"}, {Content: "Device"}, {Content: "Authorized At"},
		},
	}
	out := make([]cliout.Object, 0, len(devices))
	for _, device := range devices {
		user := g.OrgUser(device.UserID)
		if user == nil {
			continue
		}
		table.Rows = append(table.Rows, []clitable.Cell{
			{Content: user.FirstName + " " + user.LastName},
			{Content: device.Name},
			{Content: time.UnixMilli(device.CreatedAt).UTC().Format("2006-01-02T15:04:05.000Z")},
		})
		out = append(out, cliout.Object{
			{Key: "id", Value: device.ID},
			{Key: "userId", Value: device.UserID},
			{Key: "createdAt", Value: device.CreatedAt},
			{Key: "userEmail", Value: user.Email},
		})
	}

	a.line(table.String())
	return a.writeOut(cliout.Object{{Key: "devices", Value: out}})
}

func deviceSortKey(user *coreproc.Obj) string {
	if user == nil {
		return ", "
	}
	return user.LastName + ", " + user.FirstName
}

// --- devices authorize ----------------------------------------------------

func (a *app) runDevicesAuthorize(person string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	uid := s.auth.UserID

	grantee := g.OrgUser(uid)
	if grantee == nil {
		grantee = g.FindUser(uid)
	}
	if person != "" {
		grantee = g.FindUser(strings.ToLower(person))
		if grantee == nil || grantee.Type == coreproc.TypeCliUser {
			return errors.New("The org user was not found.")
		}
	}
	if grantee == nil {
		return errors.New("The org user was not found.")
	}

	x, err := s.txExtras()
	if err != nil {
		return err
	}
	if !txCanCreateDeviceGrant(g, x, uid, grantee.ID) {
		if uid == grantee.ID {
			return errors.New("You don't have permission to add another device.")
		}
		return fmt.Errorf("You don't have permission to invite another device for %s.", grantee.ID)
	}

	license := g.License()
	org := g.Org()
	if license != nil && org != nil {
		now := time.Now().UnixMilli()
		licenseExpired := license.ExpiresAt != -1 && now > license.ExpiresAt
		if (license.MaxDevices != -1 && org.DeviceLikeCount >= license.MaxDevices) || licenseExpired {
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
				message = fmt.Sprintf("Your org has reached its limit of %d device%s.\n", license.MaxDevices, plural)
			}
			verb := "upgrade"
			if licenseExpired {
				verb = "renew"
			}
			if g.HasOrgPermission(uid, "org_manage_billing") {
				message += fmt.Sprintf("To authorize more devices, %s your org's license.", verb)
			} else {
				message += fmt.Sprintf("To authorize more devices, ask an admin to %s your org's license.", verb)
			}
			return errors.New(message)
		}
	}

	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/client/APPROVE_DEVICES",
		Payload: []any{map[string]any{"granteeId": grantee.ID}},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Failed creating device grant.")
	}

	encryptionToken, err := txGeneratedDeviceGrantToken(s)
	if err != nil {
		return err
	}

	if uid == grantee.ID {
		a.line(fmt.Sprintf("\nSuccess!\nTwo tokens are required to confirm the new device.\n 1. Check your email for an invitation token.\n 2. Use the following encryption token:"))
	} else {
		a.line(fmt.Sprintf("\nSuccess!\nTwo tokens are required for %s %s to confirm the new device.\n 1. %s must check their email for an invitation token.\n 2. Give them the following encryption token:",
			grantee.FirstName, grantee.LastName, grantee.Email))
	}
	a.line(fmt.Sprintf("\n    %s\n", encryptionToken))
	if err := a.writeOut(cliout.Object{{Key: "encryptionToken", Value: encryptionToken}}); err != nil {
		return err
	}
	if uid == grantee.ID {
		a.line("\nUse envkey accept-invite with both tokens to authenticate the new device.\n")
	} else {
		a.line(fmt.Sprintf("\n%s %s can use envkey accept-invite with both tokens to authenticate the new device.\n",
			grantee.FirstName, grantee.LastName))
	}
	return nil
}

func txGeneratedDeviceGrantToken(s *session) (string, error) {
	if len(s.state.GeneratedDeviceGrants) == 0 {
		return "", errors.New("Failed creating device grant.")
	}
	var generated struct {
		IdentityHash  string `json:"identityHash"`
		EncryptionKey string `json:"encryptionKey"`
	}
	if err := json.Unmarshal(s.state.GeneratedDeviceGrants[0], &generated); err != nil {
		return "", err
	}
	if generated.IdentityHash == "" || generated.EncryptionKey == "" {
		return "", errors.New("Failed creating device grant.")
	}
	return generated.IdentityHash + "_" + generated.EncryptionKey, nil
}

// --- devices pending ------------------------------------------------------

func (a *app) runDevicesPending() error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	x, err := s.txExtras()
	if err != nil {
		return err
	}
	grants := txObjectsOfType(g, coreproc.TypeDeviceGrant)
	a.line(fmt.Sprintf("There are %d device grants pending:", len(grants)))

	table := &clitable.Table{
		Head: []clitable.Cell{{Content: "Created By"}, {Content: "For"}, {Content: "At"}},
	}
	for _, grant := range grants {
		createdBy := g.OrgUser(x[grant.ID].GrantedByUserID)
		createdFor := g.OrgUser(grant.GranteeID)
		byLabel, forLabel := "", ""
		if createdBy != nil {
			byLabel = fmt.Sprintf("%s - %s %s", createdBy.Email, createdBy.FirstName, createdBy.LastName)
		}
		if createdFor != nil {
			forLabel = fmt.Sprintf("%s - %s %s", createdFor.Email, createdFor.FirstName, createdFor.LastName)
		}
		table.Rows = append(table.Rows, []clitable.Cell{
			{Content: byLabel},
			{Content: forLabel},
			{Content: time.UnixMilli(grant.CreatedAt).UTC().Format("Mon, 02 Jan 2006 15:04:05 GMT") + " UTC"},
		})
	}
	a.line(table.String(), "\n")

	out := make([]cliout.Object, 0, len(grants))
	for _, grant := range grants {
		out = append(out, cliout.Object{
			{Key: "id", Value: grant.ID},
			{Key: "granteeId", Value: grant.GranteeID},
			{Key: "grantedByUserId", Value: x[grant.ID].GrantedByUserID},
			{Key: "createdAt", Value: grant.CreatedAt},
		})
	}
	return a.writeOut(cliout.Object{{Key: "grants", Value: out}})
}

// --- devices revoke-pending -----------------------------------------------

func (a *app) runDevicesRevokePending(grantArg string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	x, err := s.txExtras()
	if err != nil {
		return err
	}
	revokable := txRevokableDeviceGrants(g, x, s.auth.UserID)
	if len(revokable) == 0 {
		a.line("There are no pending device grants.")
		return a.succeed()
	}

	grantID := grantArg
	if grantID == "" {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		options := make([]prompt.Option, 0, len(revokable))
		for _, grant := range revokable {
			createdBy := g.OrgUser(x[grant.ID].GrantedByUserID)
			createdFor := g.OrgUser(grant.GranteeID)
			byEmail, forEmail := "", ""
			if createdBy != nil {
				byEmail = createdBy.Email
			}
			if createdFor != nil {
				forEmail = createdFor.Email
			}
			options = append(options, prompt.Option{
				Value: grant.ID,
				Label: fmt.Sprintf("%s - created by %s for %s at %s UTC",
					grant.ID, byEmail, forEmail,
					time.UnixMilli(grant.CreatedAt).UTC().Format("Mon, 02 Jan 2006 15:04:05 GMT")),
			})
		}
		grantID, err = p.Select("Select a device grant to revoke:", options, 0)
		if err != nil {
			return err
		}
	}
	if !txCanRevokeDeviceGrant(g, x, s.auth.UserID, grantID) {
		return errors.New("You aren't permitted to revoke this device grant.")
	}

	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/api/REVOKE_DEVICE_GRANT",
		Payload: map[string]any{"id": grantID},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Failed revoking the device grant.")
	}
	a.line("The device grant was revoked.")
	return a.succeed()
}

// --- devices revoke -------------------------------------------------------

func (a *app) runDevicesRevoke(deviceArg string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	x, err := s.txExtras()
	if err != nil {
		return err
	}
	revokable := txRevokableDevices(g, x, s.auth.UserID)
	if len(revokable) == 0 {
		return errors.New("There are no revokable devices, or you lack permission to revoke them.")
	}

	deviceID := deviceArg
	if deviceID == "" {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		options := make([]prompt.Option, 0, len(revokable))
		for _, device := range revokable {
			user := g.OrgUser(device.UserID)
			label := device.Name
			if user != nil {
				label = fmt.Sprintf("%s (%s - %s %s)", device.Name, user.Email, user.FirstName, user.LastName)
			}
			options = append(options, prompt.Option{Value: device.ID, Label: label})
		}
		deviceID, err = p.Select("Select device:", options, 0)
		if err != nil {
			return err
		}
	}

	var device *coreproc.Obj
	if candidate, ok := g[deviceID]; ok && candidate.Type == coreproc.TypeOrgUserDevice {
		copy := candidate
		device = &copy
	} else {
		for _, candidate := range revokable {
			if candidate.UserID == s.auth.UserID && candidate.Name == deviceID {
				copy := candidate
				device = &copy
				break
			}
		}
	}
	if device == nil {
		return errors.New("Device not found.")
	}
	if !txCanRevokeDevice(g, x, s.auth.UserID, device.ID) {
		return errors.New("You aren't permitted to revoke this device.")
	}

	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/api/REVOKE_DEVICE",
		Payload: map[string]any{"id": device.ID},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Device revocation failed.")
	}
	a.line("The device was revoked.")
	return a.succeed()
}
