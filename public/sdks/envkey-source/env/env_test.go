package env

import (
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
