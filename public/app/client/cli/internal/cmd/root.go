// Package cmd wires the envk cobra command tree.
package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/state"
	"github.com/spf13/cobra"
)

// errCLIKeyUnsupported is the controller ruling for the `--cli-envkey` flag
// and CLI_ENVKEY environment variable: the TS CLI used them as access-key
// authentication, which this build does not port. They must fail loudly
// instead of being silently reduced to auto mode.
const errCLIKeyUnsupported = "CLI-key authentication is not supported in this build; use a user account"

// Options are the injectable seams for tests and embedding.
type Options struct {
	// ConfigDir overrides the TS CLI config directory (default: state.ConfigDir).
	ConfigDir string
	// Keyring overrides the OS credential-store lookup (nil: SystemKeyring).
	Keyring state.Keyring
	// Out/Err default to os.Stdout/os.Stderr.
	Out io.Writer
	Err io.Writer
	// CoreURL overrides the main core-process URL (tests); production uses
	// http://localhost:19047.
	CoreURL string
}

type app struct {
	opts Options
	out  io.Writer
	err  io.Writer
	root *cobra.Command

	// global flags, mirroring the TS CLI's yargs options
	jsonOut    bool
	jsonPretty bool
	jsonPath   string
	cliEnvkey  string
	account    string
	org        string

	// command-specific flags
	showVars []string

	mode *cliout.Mode
}

// Run executes the CLI with args and returns its exit code.
func Run(opts Options, args []string) int {
	a := newApp(opts)
	a.root.SetArgs(args)
	if err := a.root.Execute(); err != nil {
		if a.mode != nil && a.mode.IsAuto() {
			// TS yargs failFn (prompt rejections) and the blocks-list bundle
			// crash both exit 1 with empty stdout in auto mode.
			if !isSilentFailure(err) {
				a.mode.Fail(err.Error())
			}
		} else {
			fmt.Fprintln(a.err, err)
		}
		return 1
	}
	return 0
}

func newApp(opts Options) *app {
	a := &app{opts: opts, out: opts.Out, err: opts.Err}
	if a.out == nil {
		a.out = os.Stdout
	}
	if a.err == nil {
		a.err = os.Stderr
	}
	a.buildRoot()
	return a
}

func (a *app) buildRoot() {
	root := &cobra.Command{
		Use:           "envk",
		Short:         "EnvKey CLI (Go port)",
		Version:       coreproc.CLIVersion,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
		PersistentPreRunE: func(*cobra.Command, []string) error {
			// console_io.ts auto-mode detection: --json, --json-pretty,
			// --cli-envkey, or CLI_ENVKEY. A bare --json-path does not enable it.
			enabled := a.jsonOut || a.jsonPretty || a.cliEnvkey != "" ||
				os.Getenv("CLI_ENVKEY") != ""
			a.mode = cliout.New(a.out, enabled, a.jsonPretty, a.jsonPath)
			// CLI-key authentication is not ported: the flag/env used to be
			// silently reduced to auto mode, which lied about authentication.
			// Refuse before any command work.
			if a.cliEnvkey != "" || os.Getenv("CLI_ENVKEY") != "" {
				return errors.New(errCLIKeyUnsupported)
			}
			return nil
		},
	}

	// yargs' --version prints the bare version; the desktop shell parses that
	// line (src-tauri/src/core_proc.rs::bundled_version), so no "envk version"
	// prefix.
	root.SetVersionTemplate("{{.Version}}\n")

	root.PersistentFlags().BoolVar(&a.jsonOut, "json", false, "Output JSON data on success and disable interactive prompts")
	root.PersistentFlags().BoolVar(&a.jsonPretty, "json-pretty", false, "Same as --json but formatted for readability")
	root.PersistentFlags().StringVar(&a.jsonPath, "json-path", "", "Filter --json output with a path; example: 'apps[0].name'")
	root.PersistentFlags().StringVar(&a.cliEnvkey, "cli-envkey", "", "Not supported in this build: CLI-key authentication is not ported (errors if set)")
	root.PersistentFlags().StringVar(&a.account, "account", "", "Your EnvKey account's email")
	root.PersistentFlags().StringVar(&a.org, "org", "", "Name of organization (if you belong to more than one with the same email)")

	root.SetOut(a.out)
	root.SetErr(a.err)
	root.AddCommand(a.whoamiCommand())
	root.AddCommand(a.accountsCommand())
	root.AddCommand(a.appsCommand())
	root.AddCommand(a.blocksCommand())
	root.AddCommand(a.branchCommand())
	root.AddCommand(a.cliKeysCommand())
	root.AddCommand(a.completionCommand())
	root.AddCommand(a.coreCommand())
	root.AddCommand(a.envsCommand())
	root.AddCommand(a.hostsCommand())
	root.AddCommand(a.initCommand())
	root.AddCommand(a.localKeysCommand())
	root.AddCommand(a.serversCommand())
	root.AddCommand(a.showAliasCommand())
	// Remaining top-level aliases for already-ported env commands
	// (commands/aliases.ts). Their group subcommands are registered above.
	root.AddCommand(a.envsSetCommand())
	root.AddCommand(a.envsCommitCommand())
	root.AddCommand(a.envsExportCommand())
	root.AddCommand(a.envsImportCommand())
	root.AddCommand(a.teamsCommand())
	root.AddCommand(a.usersCommand())
	root.AddCommand(a.devicesCommand())
	root.AddCommand(a.rbacCommand())
	root.AddCommand(a.upgradeCommand())
	root.AddCommand(a.versionsCommand())
	root.AddCommand(a.logsCommand())
	root.AddCommand(a.archivesCommand())
	root.AddCommand(a.orgCommand())
	a.root = root
}
