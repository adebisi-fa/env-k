package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCoreServiceSpecLinux(t *testing.T) {
	spec, err := coreServiceSpecFor("linux", "/home/u", "/home/u/.config", "/opt/env k/envk", "token")
	if err != nil {
		t.Fatal(err)
	}
	if want := "/home/u/.config/systemd/user/envk-core.service"; spec.path != want {
		t.Fatalf("path = %q, want %q", spec.path, want)
	}
	for _, want := range []string{
		`ExecStart="/opt/env k/envk" core serve --auth-mode token`,
		"WantedBy=default.target",
		"StandardOutput=append:/home/u/.envkey/logs/core.log",
		"Restart=on-failure",
	} {
		if !strings.Contains(spec.content, want) {
			t.Fatalf("unit missing %q:\n%s", want, spec.content)
		}
	}
	if len(spec.install) == 0 || spec.install[len(spec.install)-1][0] != "systemctl" {
		t.Fatalf("install commands = %v", spec.install)
	}
}

func TestCoreServiceSpecDarwin(t *testing.T) {
	spec, err := coreServiceSpecFor("darwin", "/Users/u", "", "/Applications/Env&Key/envk", "token")
	if err != nil {
		t.Fatal(err)
	}
	if want := "/Users/u/Library/LaunchAgents/dev.envk.core.plist"; spec.path != want {
		t.Fatalf("path = %q, want %q", spec.path, want)
	}
	for _, want := range []string{
		"<string>/Applications/Env&amp;Key/envk</string>",
		"<string>core</string>",
		"<string>serve</string>",
		"<string>--auth-mode</string>",
		"<string>token</string>",
		"<key>RunAtLoad</key>",
		"<key>KeepAlive</key>",
		"<string>/Users/u/.envkey/logs/core.log</string>",
	} {
		if !strings.Contains(spec.content, want) {
			t.Fatalf("plist missing %q:\n%s", want, spec.content)
		}
	}
}

func TestCoreServiceSpecDefaultAuthMode(t *testing.T) {
	spec, err := coreServiceSpecFor("linux", "/home/u", "/home/u/.config", "/usr/bin/envk", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(spec.content, "core serve --auth-mode ua") {
		t.Fatalf("default unit must pin ua:\n%s", spec.content)
	}
}

func TestResolveAuthMode(t *testing.T) {
	for _, tc := range []struct {
		flag, env, want string
		wantErr         bool
	}{
		{"", "", "ua", false},
		{"", "token", "token", false},
		{"token", "ua", "token", false},
		{"ua", "token", "ua", false},
		{"nope", "", "", true},
		{"", "nope", "", true},
	} {
		got, err := resolveAuthMode(tc.flag, tc.env)
		if (err != nil) != tc.wantErr {
			t.Fatalf("resolveAuthMode(%q,%q) err = %v", tc.flag, tc.env, err)
		}
		if !tc.wantErr && got != tc.want {
			t.Fatalf("resolveAuthMode(%q,%q) = %q, want %q", tc.flag, tc.env, got, tc.want)
		}
	}
}

func TestCoreServiceSpecUnsupported(t *testing.T) {
	if _, err := coreServiceSpecFor("windows", "C:/Users/u", "", "envk.exe", "ua"); err == nil {
		t.Fatal("expected unsupported-OS error")
	}
}

func TestInstallUninstallService(t *testing.T) {
	dir := t.TempDir()
	spec, err := coreServiceSpecFor("linux", dir, filepath.Join(dir, "config"), "/usr/local/bin/envk", "ua")
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	run := func(name string, args ...string) error {
		calls = append(calls, strings.Join(append([]string{name}, args...), " "))
		return nil
	}

	if err := installService(spec, run); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(spec.path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != spec.content {
		t.Fatalf("written unit differs:\n%s", raw)
	}
	if _, err := os.Stat(filepath.Join(dir, ".envkey/logs")); err != nil {
		t.Fatalf("log dir not created: %v", err)
	}
	if len(calls) != 2 || !strings.Contains(calls[0], "daemon-reload") || !strings.Contains(calls[1], "enable --now") {
		t.Fatalf("install calls = %v", calls)
	}

	if err := uninstallService(spec, run); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(spec.path); !os.IsNotExist(err) {
		t.Fatalf("unit still present after uninstall: %v", err)
	}
	if len(calls) != 4 || !strings.Contains(calls[2], "disable --now") {
		t.Fatalf("uninstall calls = %v", calls)
	}
	// Idempotent: removing an absent service succeeds.
	if err := uninstallService(spec, run); err != nil {
		t.Fatal(err)
	}
}

func TestServiceLogPath(t *testing.T) {
	linux, _ := coreServiceSpecFor("linux", "/home/u", "/home/u/.config", "/usr/bin/envk", "ua")
	if got := serviceLogPath(linux); got != "/home/u/.envkey/logs/core.log" {
		t.Fatalf("linux log path = %q", got)
	}
	darwin, _ := coreServiceSpecFor("darwin", "/Users/u", "", "/usr/bin/envk", "ua")
	if got := serviceLogPath(darwin); got != "/Users/u/.envkey/logs/core.log" {
		t.Fatalf("darwin log path = %q", got)
	}
}
