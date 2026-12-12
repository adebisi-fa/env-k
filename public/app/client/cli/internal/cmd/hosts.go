package cmd

import (
	"errors"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/spf13/cobra"
)

func (a *app) hostsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "hosts",
		Aliases: []string{"host"},
		Short:   "Commands for EnvKey self-hosted hosts",
		RunE:    func(cmd *cobra.Command, _ []string) error { return a.demandSubcommand(cmd) },
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "resync-failover",
		Short: "Resync failover S3 buckets after a database backup restore",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.runHostsResyncFailover() },
	})
	return cmd
}

func (a *app) runHostsResyncFailover() error {
	s, err := a.initCoreForced(true)
	if err != nil {
		return err
	}
	if !(s.auth.HostType == "self-hosted" && s.auth.DeploymentTag != "") {
		return errors.New("This action is only available on EnvKey Business Self-Hosted hosts.")
	}
	a.line("Resyncing failover...")
	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/api/SELF_HOSTED_RESYNC_FAILOVER",
		Payload: map[string]any{},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Resync failed.")
	}
	a.line("Done.")
	return a.writeOut(cliout.Object{})
}
