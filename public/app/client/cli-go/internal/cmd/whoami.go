package cmd

import (
	"fmt"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli-go/internal/state"
	"github.com/spf13/cobra"
)

// whoamiCommand reports the identity registered by the TS CLI on this device.
// It reads only the local state files (no core process, no network), so it is
// a drop-in identity check after swapping binaries.
//
// whoami has no TS CLI counterpart: it is a plan-mandated fork addition
// (openspec/changes/port-cli-to-go, task 3.1). Its fixture is a state snapshot
// written by the TS CLI, not a differential stdout capture.
func (a *app) whoamiCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show the EnvKey identity registered on this device",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, err := state.Dir(a.opts.ConfigDir)
			if err != nil {
				return err
			}
			kr := a.opts.Keyring
			if kr == nil {
				kr = state.DefaultKeyring()
			}
			st, err := state.Load(dir, kr)
			if err != nil {
				return err
			}
			id, err := st.Identity(a.account, a.org)
			if err != nil {
				return err
			}

			if a.mode.IsAuto() {
				return a.mode.Out(cliout.Object{
					{Key: "userId", Value: id.UserID},
					{Key: "orgId", Value: id.OrgID},
					{Key: "orgName", Value: id.OrgName},
					{Key: "email", Value: id.Email},
					{Key: "deviceId", Value: id.DeviceID},
					{Key: "deviceName", Value: id.DeviceName},
					{Key: "hostUrl", Value: id.HostURL},
					{Key: "signedIn", Value: id.SignedIn},
				})
			}

			status := "signed out"
			if id.SignedIn {
				status = "signed in"
			}
			fmt.Fprintf(a.out, "Org: %s\nEmail: %s\nDevice: %s\nHost: %s\nStatus: %s\n",
				id.OrgName, id.Email, id.DeviceName, id.HostURL, status)
			return nil
		},
	}
}
