package cmd

// `envk core install-service` / `uninstall-service` (port-cli-to-go task 3.6):
// install a per-user service that runs `envk core serve` at login without the
// desktop shell — a systemd user unit on Linux, a launchd LaunchAgent on macOS.
// Linux boot-without-login is optional and needs lingering
// (`loginctl enable-linger <user>`), which requires privilege we do not take.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/state"
)

const (
	coreServiceName  = "envk-core"
	coreServiceLabel = "dev.envk.core"
)

// serviceSpec is the platform's unit file plus the commands that register and
// remove it. Kept pure so both platforms are testable from Linux.
type serviceSpec struct {
	path      string
	content   string
	install   [][]string
	uninstall [][]string
}

func coreServiceSpecFor(goos, home, configHome, exe, authMode string) (serviceSpec, error) {
	logPath := path.Join(home, ".envkey", "logs", "core.log")
	// Resolve only for the host OS; tests generate specs for other targets.
	if goos == runtime.GOOS {
		abs, err := filepath.Abs(exe)
		if err != nil {
			return serviceSpec{}, err
		}
		exe = abs
	}
	switch goos {
	case "linux":
		if configHome == "" {
			configHome = path.Join(home, ".config")
		}
		unitPath := path.Join(configHome, "systemd", "user", coreServiceName+".service")
		if authMode == "" {
			authMode = "ua"
		}
		content := fmt.Sprintf(`[Unit]
Description=EnvKey core process
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s core serve --auth-mode %s
Restart=on-failure
RestartSec=2
StandardOutput=append:%s
StandardError=append:%s

[Install]
WantedBy=default.target
`, systemdArg(exe), authMode, logPath, logPath)
		return serviceSpec{
			path:    unitPath,
			content: content,
			install: [][]string{
				{"systemctl", "--user", "daemon-reload"},
				{"systemctl", "--user", "enable", "--now", coreServiceName + ".service"},
			},
			uninstall: [][]string{
				{"systemctl", "--user", "disable", "--now", coreServiceName + ".service"},
				{"systemctl", "--user", "daemon-reload"},
			},
		}, nil
	case "darwin":
		plistPath := path.Join(home, "Library", "LaunchAgents", coreServiceLabel+".plist")
		if authMode == "" {
			authMode = "ua"
		}
		content := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + coreServiceLabel + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + xmlEscape(exe) + `</string>
		<string>core</string>
		<string>serve</string>
		<string>--auth-mode</string>
		<string>` + authMode + `</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>StandardOutPath</key>
	<string>` + xmlEscape(logPath) + `</string>
	<key>StandardErrorPath</key>
	<string>` + xmlEscape(logPath) + `</string>
</dict>
</plist>
`
		return serviceSpec{
			path:    plistPath,
			content: content,
			install: [][]string{
				{"launchctl", "unload", plistPath}, // tolerate a stale registration
				{"launchctl", "load", "-w", plistPath},
			},
			uninstall: [][]string{
				{"launchctl", "unload", "-w", plistPath},
			},
		}, nil
	default:
		return serviceSpec{}, fmt.Errorf("core service installation is not supported on %s", goos)
	}
}

func (a *app) coreServiceSpec(authMode string) (serviceSpec, error) {
	home, err := state.HomeDir()
	if err != nil {
		return serviceSpec{}, err
	}
	exe, err := os.Executable()
	if err != nil {
		return serviceSpec{}, fmt.Errorf("resolving the envk executable: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return coreServiceSpecFor(runtime.GOOS, home, os.Getenv("XDG_CONFIG_HOME"), exe, authMode)
}

func (a *app) runCoreInstallService(authMode string) error {
	mode, err := a.resolveAuthMode(authMode)
	if err != nil {
		return err
	}
	spec, err := a.coreServiceSpec(mode)
	if err != nil {
		return err
	}
	// A daemon started by `core start` (or the desktop shell) would hold the
	// ports; the service owns the core from now on.
	if _, alive := coreproc.IsAlive(); alive {
		if !a.stopCore() {
			return errors.New("Couldn't stop the running EnvKey core process before installing the service.")
		}
	}
	if err := installService(spec, runServiceCommand); err != nil {
		return err
	}
	a.line("Installed the EnvKey core process service.")
	if runtime.GOOS == "linux" {
		a.errLine("For start at boot without a login, enable lingering: sudo loginctl enable-linger $USER")
	}
	return a.succeed()
}

func (a *app) runCoreUninstallService() error {
	// The mode only affects the generated unit, not removal.
	spec, err := a.coreServiceSpec("")
	if err != nil {
		return err
	}
	if err := uninstallService(spec, runServiceCommand); err != nil {
		return err
	}
	a.line("Uninstalled the EnvKey core process service.")
	return a.succeed()
}

func installService(spec serviceSpec, run func(string, ...string) error) error {
	if err := os.MkdirAll(filepath.Dir(spec.path), 0o755); err != nil {
		return fmt.Errorf("creating the service directory: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(serviceLogPath(spec)), 0o755); err != nil {
		return fmt.Errorf("creating the core log directory: %w", err)
	}
	if err := os.WriteFile(spec.path, []byte(spec.content), 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", spec.path, err)
	}
	for _, argv := range spec.install {
		if err := run(argv[0], argv[1:]...); err != nil {
			// Unload/old-registration cleanup is best effort; only the enable
			// step is authoritative.
			if argv[0] == "launchctl" && len(argv) > 1 && argv[1] == "unload" {
				continue
			}
			return fmt.Errorf("%s failed: %w (service file: %s)", strings.Join(argv, " "), err, spec.path)
		}
	}
	return nil
}

func uninstallService(spec serviceSpec, run func(string, ...string) error) error {
	for _, argv := range spec.uninstall {
		// Uninstalling an absent/stale service must still remove the file.
		_ = run(argv[0], argv[1:]...)
	}
	if err := os.Remove(spec.path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("removing %s: %w", spec.path, err)
	}
	return nil
}

// serviceLogPath extracts the log path from the generated unit/plist so the
// installer can create its directory. Both generators place it under
// <home>/.envkey/logs/core.log.
func serviceLogPath(spec serviceSpec) string {
	for _, marker := range []string{"StandardOutput=append:", "<key>StandardOutPath</key>\n\t<string>"} {
		if i := strings.Index(spec.content, marker); i >= 0 {
			rest := spec.content[i+len(marker):]
			if end := strings.IndexByte(rest, '\n'); end >= 0 {
				rest = rest[:end]
			}
			rest = strings.TrimSuffix(strings.TrimSpace(rest), "</string>")
			return rest
		}
	}
	return ""
}

func systemdArg(value string) string {
	if !strings.ContainsAny(value, " \t\"'\\") {
		return value
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value) + `"`
}

var xmlEscape = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;",
).Replace

// runServiceCommand runs systemctl/launchctl. Over SSH or at boot the user
// manager may not have XDG_RUNTIME_DIR/DBUS_SESSION_BUS_ADDRESS in the
// environment; derive them when the runtime directory exists.
func runServiceCommand(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if runtime.GOOS == "linux" {
		env := os.Environ()
		if os.Getenv("XDG_RUNTIME_DIR") == "" {
			if u, err := user.Current(); err == nil {
				runtimeDir := filepath.Join("/run/user", u.Uid)
				if _, err := os.Stat(runtimeDir); err == nil {
					env = append(env, "XDG_RUNTIME_DIR="+runtimeDir)
					bus := filepath.Join(runtimeDir, "bus")
					if _, err := os.Stat(bus); err == nil && os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
						env = append(env, "DBUS_SESSION_BUS_ADDRESS=unix:path="+bus)
					}
				}
			}
		}
		cmd.Env = env
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		if len(out) > 0 {
			return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
		}
		return err
	}
	return nil
}
