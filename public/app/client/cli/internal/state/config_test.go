package state

import (
	"path/filepath"
	"testing"
)

func TestConfigDirUsesXDG(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/tmp/xdg-test")
	dir, err := ConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join("/tmp/xdg-test", ProjectName); dir != want {
		t.Fatalf("ConfigDir() = %q, want %q", dir, want)
	}
}

// TestConfigDirFallsBackToPasswdHome pins the Tauri sidecar contract: the
// shell spawns the CLI with env_clear(), so $HOME and $XDG_CONFIG_HOME can be
// absent. Node's os.homedir() falls back to getpwuid; the Go port must too.
func TestConfigDirFallsBackToPasswdHome(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	dir, err := ConfigDir()
	if err != nil {
		t.Fatalf("ConfigDir() with cleared environment: %v", err)
	}
	if dir == "" || !filepath.IsAbs(dir) {
		t.Fatalf("ConfigDir() = %q, want an absolute fallback path", dir)
	}
}
