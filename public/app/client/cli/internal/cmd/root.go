// Package cmd wires the envk cobra command tree.
package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/state"
	"github.com/spf13/cobra"
)

// cliKey is the CLI access key from --cli-envkey or CLI_ENVKEY (flag wins).
func (a *app) cliKey() string {
	if a.cliEnvkey != "" {
		return a.cliEnvkey
	}
	return os.Getenv("CLI_ENVKEY")
}

// Options are the injectable seams for tests and embedding.
type Options struct {
	// ConfigDir overrides the TS CLI config directory (default: state.ConfigDir).
	ConfigDir string
	// Keyring overrides the OS credential-store lookup (nil: SystemKeyring).
	Keyring state.Keyring
	// In/Out/Err default to os.Stdin/os.Stdout/os.Stderr.
	In  io.Reader
	Out io.Writer
	Err io.Writer
	// Prompt overrides the terminal prompter (tests); nil uses the terminal.
	Prompt Prompter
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
	verbose    bool

	// command-specific flags
	showVars []string

	detected       *detectedProject
	mode           *cliout.Mode
	commandStarted bool
}

// Run executes the CLI with args and returns its exit code.
func Run(opts Options, args []string) int {
	a := newApp(opts)
	a.initAutoMode(args)
	a.root.SetArgs(args)
	if err := a.root.Execute(); err != nil {
		if a.mode != nil && a.mode.IsAuto() {
			// TS yargs failFn (prompt rejections) and the blocks-list bundle
			// crash both exit 1 with empty stdout in auto mode.
			if !isSilentFailure(err) {
				// Parser/validation failures use yargs' "message" shape;
				// command failures keep the "error" shape.
				if !a.commandStarted || isParserFailure(err) {
					a.mode.FailMessage(err.Error())
				} else {
					a.mode.Fail(err.Error())
				}
			}
		} else {
			fmt.Fprintln(a.err, err)
		}
		return 1
	}
	return 0
}

// initAutoMode sets console mode before Cobra parses, so unknown-flag errors
// are emitted as JSON in --json/--json-pretty/CLI-key mode like yargs failFn.
func (a *app) initAutoMode(args []string) {
	pretty := false
	path := ""
	for i, arg := range args {
		switch {
		case arg == "--json":
			a.jsonOut = true
		case arg == "--json-pretty":
			pretty = true
		case arg == "--json-path" && i+1 < len(args):
			path = args[i+1]
		case strings.HasPrefix(arg, "--json-path="):
			path = strings.TrimPrefix(arg, "--json-path=")
		}
	}
	enabled := a.jsonOut || pretty || os.Getenv("CLI_ENVKEY") != ""
	a.mode = cliout.New(a.out, enabled, pretty, path)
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
			return a.demandSubcommand(cmd)
		},
		PersistentPreRunE: func(*cobra.Command, []string) error {
			// console_io.ts auto-mode detection: --json, --json-pretty,
			// --cli-envkey, or CLI_ENVKEY. A bare --json-path does not enable it.
			enabled := a.jsonOut || a.jsonPretty || a.cliEnvkey != "" ||
				os.Getenv("CLI_ENVKEY") != ""
			a.mode = cliout.New(a.out, enabled, a.jsonPretty, a.jsonPath)
			// yargs conflicts: --cli-envkey conflicts with --account and --org.
			if a.cliKey() != "" {
				if a.account != "" {
					return errors.New("Arguments cli-envkey and account are mutually exclusive")
				}
				if a.org != "" {
					return errors.New("Arguments cli-envkey and org are mutually exclusive")
				}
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
	root.PersistentFlags().StringVar(&a.cliEnvkey, "cli-envkey", "", "Access key for automating the CLI (can also use CLI_ENVKEY environment variable)")
	root.PersistentFlags().StringVar(&a.account, "account", "", "Your EnvKey account's email")
	root.PersistentFlags().StringVar(&a.org, "org", "", "Name of organization (if you belong to more than one with the same email)")
	root.PersistentFlags().BoolVar(&a.verbose, "verbose", false, "Some commands show additional output")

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
	// Top-level aliases (commands/aliases.ts). Each reuses the group
	// subcommand's handler and flags.
	addTopLevelAlias(root, a.accountsCommand(), "sign-in", "login", "authenticate", "auth")
	addTopLevelAlias(root, a.accountsCommand(), "sign-out", "logout")
	addTopLevelAlias(root, a.accountsCommand(), "accept-invite")
	addTopLevelAlias(root, a.accountsCommand(), "lock")
	addTopLevelAlias(root, a.accountsCommand(), "unlock")
	addTopLevelAlias(root, a.envsCommand(), "pending")
	addTopLevelAlias(root, a.envsCommand(), "reset")
	addTopLevelAlias(root, a.branchCommand(), "checkout")
	addTopLevelAlias(root, a.usersCommand(), "invite")
	root.AddCommand(a.authorizeDeviceAliasCommand())
	a.instrumentCommandTree(root)
	a.root = root
}

// parserFailure marks an error as a parser/validation failure, which yargs
// reports with a "message" field instead of "error".
type parserFailure struct{ err error }

func (e parserFailure) Error() string { return e.err.Error() }
func (e parserFailure) Unwrap() error { return e.err }

func isParserFailure(err error) bool {
	var marker parserFailure
	return errors.As(err, &marker)
}

// instrumentCommandTree marks parser failures and records whether a command
// handler started. Cobra does not distinguish parse/arg failures from RunE
// failures, so Run uses these markers to pick the yargs-compatible shape.
func (a *app) instrumentCommandTree(cmd *cobra.Command) {
	if cmd.Args != nil {
		orig := cmd.Args
		cmd.Args = func(c *cobra.Command, args []string) error {
			if err := orig(c, args); err != nil {
				return parserFailure{err}
			}
			return nil
		}
	}
	if cmd.RunE != nil {
		orig := cmd.RunE
		cmd.RunE = func(c *cobra.Command, args []string) error {
			a.commandStarted = true
			return orig(c, args)
		}
	}
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return parserFailure{err}
	})
	for _, child := range cmd.Commands() {
		a.instrumentCommandTree(child)
	}
}

// demandSubcommand mirrors yargs demandCommand: a bare group prints help (or
// a JSON error in auto mode) and exits non-zero.
func (a *app) demandSubcommand(cmd *cobra.Command) error {
	if !a.auto() {
		_ = cmd.Help()
	}
	return parserFailure{errors.New("Not enough non-option arguments: got 0, need at least 1")}
}
