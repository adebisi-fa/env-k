//go:build !darwin && !windows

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
