package cmd

import (
	"context"
	"os"

	"github.com/envkey/envkey/public/sdks/envkey-source/selfupdate"
	"github.com/envkey/envkey/public/sdks/envkey-source/version"
	"github.com/spf13/cobra"
)

func upgradeCommand() *cobra.Command {
	var check, yes bool
	cmd := &cobra.Command{
		Use:          "upgrade",
		Short:        "Upgrade envk-source to the latest release",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(*cobra.Command, []string) error {
			return selfupdate.Run(context.Background(), selfupdate.Options{
				Component:       "envk-source",
				TagPrefix:       "source-v",
				CurrentVersion:  version.Version,
				VersionURLEnv:   "ENVK_SOURCE_VERSION_URL",
				VersionURL:      "https://env-k.dev/source/version.txt",
				VersionEnv:      "ENVK_SOURCE_VERSION",
				InstallDirEnv:   "ENVK_SOURCE_INSTALL_DIR",
				BinaryName:      "envk-source",
				AliasName:       "envkey-source",
				InstallerURL:    "https://env-k.dev/source/install.sh",
				InstallerURLEnv: "ENVK_SOURCE_INSTALL_URL",
				Check:           check,
				Yes:             yes,
				In:              os.Stdin,
				Out:             os.Stdout,
				Err:             os.Stderr,
				DoneMessage:     "Installed the latest envk-source. Running apps use it on their next start or fetch.",
			})
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "report the latest release without upgrading")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "upgrade without asking for confirmation")
	return cmd
}

func init() {
	RootCmd.AddCommand(upgradeCommand())
}
