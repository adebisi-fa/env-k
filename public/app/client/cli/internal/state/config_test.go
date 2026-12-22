package state

import (
	"path/filepath"
	"testing"
)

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
