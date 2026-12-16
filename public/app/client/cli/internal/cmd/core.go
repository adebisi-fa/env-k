package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc/server"
	"github.com/envkey/envkey/public/app/client/cli/internal/state"
	"github.com/spf13/cobra"
)

type coreOptions struct {
	inline         bool
	authMode       string
	allowedOrigins string
}

func (a *app) coreCommand() *cobra.Command {
	var opts coreOptions
	cmd := &cobra.Command{
		Use:   "core",
		Short: "Commands to manage the EnvKey core process",
		// TS registers status as ["status", "$0"]: bare `envkey core` is a
		// status check.
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error { return a.runCoreStatus() },
	}
	// Flag form of ENVK_CORE_AUTH_MODE (flag wins). Applies to the commands
	// that start a core: start, restart, serve and install-service.
	cmd.PersistentFlags().StringVar(&opts.authMode, "auth-mode", "",
		"core auth mode: token (default) or ua")

	start := &cobra.Command{
		Use:   "start",
		Short: "Start the EnvKey core process.",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return a.runCoreStart(opts.inline, opts.authMode, opts.allowedOrigins)
		},
	}
	start.Flags().BoolVar(&opts.inline, "inline", false, "start the EnvKey core process within the current process")
	restart := &cobra.Command{
		Use:   "restart",
		Short: "Restart the EnvKey core process.",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.runCoreRestart(opts.authMode, opts.allowedOrigins) },
	}
	serve := &cobra.Command{
		// Hidden implementation detail spawned by `core start` (the TS CLI
		// self-execs `core start --inline`; a named subcommand keeps the
		// yargs-parity surface clean).
		Use:    "serve",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			origins, err := resolveAllowedOrigins(opts.allowedOrigins)
			if err != nil {
				return err
			}
			return a.runCoreServe(opts.authMode, origins)
		},
	}
	// Flag form of ENVK_CORE_ALLOWED_ORIGINS on the commands that start a core.
	for _, c := range []*cobra.Command{start, restart, serve} {
		c.Flags().StringVar(&opts.allowedOrigins, "allowed-origins", "",
			"comma-separated browser origins allowed to reach the core (scheme optional, defaults to https; unset allows "+server.DefaultAllowedOrigin+")")
	}
	reportError := &cobra.Command{
		Use:   "report-error",
		Short: "Report an EnvKey error and upload recent logs.",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return errors.New("core report-error is not supported in this fork: the command uploads logs to the upstream error-reports.envkey.com service, which this fork does not operate")
		},
	}
	reportError.Flags().String("message", "", "Error message")
	reportError.Flags().String("user", "", "User ID")
	reportError.Flags().String("email", "", "User email")
	cmd.AddCommand(reportError)
	cmd.AddCommand(start, &cobra.Command{
		Use:   "stop",
		Short: "Stop the EnvKey local server process.",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.runCoreStop() },
	}, &cobra.Command{
		Use:   "status",
		Short: "Get EnvKey core process status",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.runCoreStatus() },
	}, restart, &cobra.Command{
		// Fork addition (no TS counterpart): the pairing token a token-mode
		// client presents as Authorization: Bearer. Derived from the device
		// key's auth field exactly like the UA token; the device key itself is
		// never printed.
		Use:   "token",
		Short: "Print the local core-process pairing token (token-mode clients)",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.runCoreToken() },
	}, &cobra.Command{
		// Fork addition (no TS counterpart): replace the pairing token with a
		// fresh one; tokens derived from the previous secret stop working
		// immediately (authenticators reload the secret per request).
		Use:   "rotate-token",
		Short: "Replace the core-process pairing token with a fresh one",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.runCoreRotateToken() },
	}, &cobra.Command{
		// Fork addition (no TS counterpart): per-user service so the core runs
		// without the desktop shell (systemd user unit / launchd LaunchAgent).
		Use:   "install-service",
		Short: "Install a per-user service that runs the core at boot/login",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.runCoreInstallService(opts.authMode) },
	}, &cobra.Command{
		Use:   "uninstall-service",
		Short: "Remove the per-user core service",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.runCoreUninstallService() },
	}, serve)
	return cmd
}

// runCoreToken prints the keyring-backed pairing token. Token mode accepts
// this value as Authorization: Bearer on HTTP and as ?token= on the WebSocket
// handshake.
//
// The token is derived from the effective pairing secret (a rotated secret
// when `core rotate-token` wrote one, else the device key's auth field). A
// fresh machine with neither — no account needed — mints a pairing secret, so
// `core token` bootstraps the web UI before the core has run.
func (a *app) runCoreToken() error {
	dir, err := state.Dir(a.opts.ConfigDir)
	if err != nil {
		return err
	}
	kr := a.opts.Keyring
	if kr == nil {
		kr = state.DefaultKeyring()
	}
	secret, err := state.PairingSecret(dir, kr)
	if err != nil {
		secret, err = state.RotatePairingSecret(dir, kr)
		if err != nil {
			return err
		}
	}
	token, err := coreproc.EncryptedAuthToken(secret)
	if err != nil {
		return err
	}
	if a.auto() {
		return a.writeOut(cliout.Object{{Key: "token", Value: token}})
	}
	a.line(token)
	return nil
}

// runCoreRotateToken writes a fresh pairing secret and prints the new token.
// The previous token is rejected from then on; UA mode (desktop) is unaffected
// because it keeps verifying against the device key itself.
func (a *app) runCoreRotateToken() error {
	dir, err := state.Dir(a.opts.ConfigDir)
	if err != nil {
		return err
	}
	kr := a.opts.Keyring
	if kr == nil {
		kr = state.DefaultKeyring()
	}
	secret, err := state.RotatePairingSecret(dir, kr)
	if err != nil {
		return err
	}
	token, err := coreproc.EncryptedAuthToken(secret)
	if err != nil {
		return err
	}
	if a.auto() {
		return a.writeOut(cliout.Object{{Key: "token", Value: token}})
	}
	a.line(token)
	return nil
}

// resolveAuthMode applies flag > ENVK_CORE_AUTH_MODE > token and validates.
// Token is the default because the Web UI route is the encouraged one; the
// desktop passes --auth-mode ua explicitly.
func resolveAuthMode(flagValue, envValue string) (string, error) {
	mode := flagValue
	if mode == "" {
		mode = envValue
	}
	switch mode {
	case "":
		return server.AuthModeToken, nil
	case server.AuthModeUA, server.AuthModeToken:
		return mode, nil
	default:
		return "", fmt.Errorf("invalid auth mode %q (want %q or %q)", mode, server.AuthModeUA, server.AuthModeToken)
	}
}

func (a *app) resolveAuthMode(flagValue string) (string, error) {
	return resolveAuthMode(flagValue, os.Getenv(server.AuthModeEnv))
}

// resolveAllowedOrigins parses --allowed-origins. Empty leaves the
// environment (ENVK_CORE_ALLOWED_ORIGINS) to the server.
func resolveAllowedOrigins(flagValue string) ([]string, error) {
	if flagValue == "" {
		return nil, nil
	}
	return server.ParseAllowedOrigins(flagValue)
}

// coreServeArgs is the argv for the detached core serve child.
func coreServeArgs(authMode string, allowedOrigins []string) []string {
	args := []string{"core", "serve"}
	if authMode != "" {
		args = append(args, "--auth-mode", authMode)
	}
	if len(allowedOrigins) > 0 {
		args = append(args, "--allowed-origins", strings.Join(allowedOrigins, ","))
	}
	return args
}

// runCoreStart mirrors lib/core.ts startCore: adopt a compatible running core
// process, replace one that reports an older version, otherwise spawn a
// detached `core serve` and poll /alive every 200 ms.
func (a *app) runCoreStart(inline bool, authMode, allowedOrigins string) error {
	mode, err := a.resolveAuthMode(authMode)
	if err != nil {
		return err
	}
	origins, err := resolveAllowedOrigins(allowedOrigins)
	if err != nil {
		return err
	}
	if inline {
		// TS startCore(inline) still adopts a compatible running core first.
		if version, alive := coreproc.IsAlive(); alive {
			if !coreproc.VersionIsOlder(version, coreproc.CLIVersion) {
				a.line("EnvKey core process is already running.")
				return a.succeed()
			}
			if !a.stopCore() {
				return errors.New("Couldn't stop EnvKey core process that is running an outdated version.")
			}
		}
		return a.runCoreServe(mode, origins)
	}
	started, err := a.ensureCoreStarted(mode, origins)
	if err != nil {
		return err
	}
	if started {
		a.line("Started EnvKey core process.")
	} else {
		a.line("EnvKey core process is already running.")
	}
	return a.succeed()
}

// ensureCoreStarted is lib/core.ts startCore for command initialization: adopt
// a compatible running core, replace one that reports an older version, or
// spawn `core serve`. It stays silent when it adopts (startCore returns false)
// and logs "Starting EnvKey core process..." only when it spawns, mirroring the
// TS console.log in the spawn branch. The bool reports whether it spawned.
func (a *app) ensureCoreStarted(authMode string, allowedOrigins []string) (bool, error) {
	if version, alive := coreproc.IsAlive(); alive {
		if !coreproc.VersionIsOlder(version, coreproc.CLIVersion) {
			return false, nil
		}
		if !a.stopCore() {
			return false, errors.New("Couldn't stop EnvKey core process that is running an outdated version.")
		}
	}

	a.line("Starting EnvKey core process...")
	if err := a.spawnCoreServe(authMode, allowedOrigins); err != nil {
		return false, err
	}
	if _, ok := coreproc.WaitForAlive(coreproc.StartTimeout); !ok {
		return false, errors.New("Starting EnvKey core process timed out.")
	}
	return true, nil
}

// stopCore resolves the config dir and keyring, then stops the core with the
// CLI UA credential token-mode cores accept.
func (a *app) stopCore() bool {
	dir, err := state.Dir(a.opts.ConfigDir)
	if err != nil {
		return false
	}
	kr := a.opts.Keyring
	if kr == nil {
		kr = state.DefaultKeyring()
	}
	return coreproc.StopCore(dir, kr)
}

func (a *app) runCoreStop() error {
	if _, alive := coreproc.IsAlive(); !alive {
		a.line("EnvKey core process isn't running.")
		return a.succeed()
	}
	a.spinnerStart("Stopping EnvKey core process...")
	if !a.stopCore() {
		return errors.New("Couldn't stop EnvKey core process. If it is in token mode, update the CLI and core, or stop it with the pairing token and an allowlisted Origin.")
	}
	a.errLine("Core process stopped.\n")
	return a.succeed()
}

func (a *app) runCoreRestart(authMode, allowedOrigins string) error {
	mode, err := a.resolveAuthMode(authMode)
	if err != nil {
		return err
	}
	origins, err := resolveAllowedOrigins(allowedOrigins)
	if err != nil {
		return err
	}
	if _, alive := coreproc.IsAlive(); !alive {
		a.errLine("EnvKey core process isn't running.")
		return a.succeed()
	}
	a.spinnerStart("Stopping EnvKey core process...")
	if !a.stopCore() {
		return errors.New("Couldn't stop EnvKey core process. If it is in token mode, update the CLI and core, or stop it with the pairing token and an allowlisted Origin.")
	}
	a.errLine("Core process stopped.\n")

	a.line("Starting EnvKey core process...")
	if err := a.spawnCoreServe(mode, origins); err != nil {
		return err
	}
	if _, ok := coreproc.WaitForAlive(coreproc.StartTimeout); !ok {
		return errors.New("Starting EnvKey core process timed out.")
	}
	a.errLine("Restarted EnvKey core process.")
	return a.succeed()
}

func (a *app) runCoreStatus() error {
	if version, alive := coreproc.IsAlive(); alive {
		a.line("EnvKey core process is running.")
		if version != "" {
			a.line("Core version:", version)
			if version != coreproc.CLIVersion {
				a.line("This core is from a different release than the CLI (" + coreproc.CLIVersion + ").")
				a.line("Run", "`envk core restart`", "to load this CLI's core (stale cores miss fixes such as stale-graph retry).")
			}
		}
	} else {
		a.line("EnvKey core process is not running.")
	}
	return a.succeed()
}

// runCoreServe is the process that owns the listeners: main HTTP, status HTTP
// and the local WebSocket. It blocks until /stop or a termination signal.
func (a *app) runCoreServe(authMode string, origins []string) error {
	mode, err := a.resolveAuthMode(authMode)
	if err != nil {
		return err
	}
	dir, err := state.Dir(a.opts.ConfigDir)
	if err != nil {
		return err
	}
	kr := a.opts.Keyring
	if kr == nil {
		kr = state.DefaultKeyring()
	}

	cfg := server.DefaultConfig()
	cfg.AuthMode = mode
	if origins != nil {
		cfg.AllowedOrigins = origins
	}
	cfg.ConfigDir = dir
	cfg.Keyring = kr
	cfg.Version = coreproc.CLIVersion
	srv, err := server.New(cfg)
	if err != nil {
		return err
	}
	if err := srv.Start(); err != nil {
		return err
	}
	a.line("Started EnvKey core process.")
	srv.Wait(context.Background())
	return nil
}

// spawnCoreServe starts a detached copy of this binary as `core serve`,
// logging to ~/.envkey/logs/core.log (the TS logger's directory).
func (a *app) spawnCoreServe(authMode string, allowedOrigins []string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolving the envk executable: %w", err)
	}
	home, err := state.HomeDir()
	if err != nil {
		return err
	}
	logDir := filepath.Join(home, ".envkey", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", logDir, err)
	}
	logFile, err := os.OpenFile(filepath.Join(logDir, "core.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("opening core process log: %w", err)
	}
	defer logFile.Close()

	cmd := exec.Command(exe, coreServeArgs(authMode, allowedOrigins)...)
	cmd.Stdin = nil
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	detachProcess(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting the EnvKey core process: %w", err)
	}
	return nil
}
