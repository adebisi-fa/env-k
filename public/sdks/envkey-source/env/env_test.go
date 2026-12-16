package env

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The envkey-source auto-key path must fail loudly when the CLI is not on
// PATH. It used to return ("", nil), surfacing as a misleading
// "ENVKEY missing" even though the .envkey config had been found.
func TestGenLocalKeyWithoutCLIReportsClearError(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := genLocalKey("org", "app", false, false, 0); err == nil ||
		!strings.Contains(err.Error(), "envkey CLI") {
		t.Fatalf("genLocalKey err = %v, want missing-CLI error", err)
	}
}

// A zero-exit CLI response that lacks localKey must not become an empty ENVKEY
// (the old "ENVKEY missing with .envkey present" dead end).
func TestGenLocalKeyRequiresLocalKeyInResponse(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "envkey")
	body := "#!/bin/sh\nprintf '%s' '{\"ok\":true}'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if _, err := genLocalKey("org", "app", false, false, 0); err == nil ||
		!strings.Contains(err.Error(), "no localKey") {
		t.Fatalf("genLocalKey err = %v, want missing-localKey error", err)
	}
}
