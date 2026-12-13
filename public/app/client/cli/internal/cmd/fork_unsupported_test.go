package cmd

import (
	"strings"
	"testing"
)

func TestForkUnsupportedCommandsFailExplicitly(t *testing.T) {
	cases := [][]string{
		{"hosts", "destroy"},
		{"core", "report-error"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			stdout, stderr, code := runCLI(t, Options{ConfigDir: tempConfig(t)}, args...)
			if code != 1 || stdout != "" {
				t.Fatalf("exit %d stdout %q", code, stdout)
			}
			if !strings.Contains(stderr, "not supported in this fork") {
				t.Fatalf("stderr = %q", stderr)
			}
		})
	}
}
