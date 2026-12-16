package cmd

import (
	"context"
	"os"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/sdks/envkey-source/selfupdate"
	"github.com/spf13/cobra"
)

func (a *app) upgradeCommand() *cobra.Command {
	var check, yes bool
	cmd := &cobra.Command{
		Use:   "upgrade",
		Short: "Upgrade envk to the latest CLI release",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return selfupdate.Run(context.Background(), selfupdate.Options{
				Component:       "envk CLI",
				TagPrefix:       "cli-v",
				CurrentVersion:  coreproc.CLIVersion,
				VersionURLEnv:   "ENVKEY_CLI_VERSION_URL",
				VersionURL:      "https://env-k.dev/cli/version.txt",
				VersionEnv:      "ENVKEY_CLI_VERSION",
				InstallDirEnv:   "ENVKEY_CLI_INSTALL_DIR",
				BinaryName:      "envk",
				AliasName:       "envkey",
				InstallerURL:    "https://env-k.dev/cli/install.sh",
				InstallerURLEnv: "ENVKEY_CLI_INSTALL_URL",
				Check:           check,
				Yes:             yes,
				Auto:            a.auto(),
				In:              os.Stdin,
				Out:             a.out,
				Err:             a.err,
				DoneMessage:     "Installed the latest envk. Restart the local core with `envk core restart` to use it.",
			})
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "report the latest release without upgrading")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "upgrade without asking for confirmation")
	return cmd
}
