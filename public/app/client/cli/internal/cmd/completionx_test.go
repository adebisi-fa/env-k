package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runCompletionCLI(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	t.Setenv("CLI_ENVKEY", "")
	var out, errBuf bytes.Buffer
	code = Run(Options{Out: &out, Err: &errBuf}, append([]string{"completion"}, args...))
	return out.String(), errBuf.String(), code
}

func TestCompletionInstallUninstallRoundTrip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SHELL", "/bin/bash")
	rc := filepath.Join(home, ".bashrc")
	if err := os.WriteFile(rc, []byte("# my bashrc\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, code := runCompletionCLI(t, "install")
	if code != 0 {
		t.Fatalf("install exit %d stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "Using "+rc) || !strings.Contains(stdout, "completion was installed") {
		t.Fatalf("install stdout %q", stdout)
	}
	contents, err := os.ReadFile(rc)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(contents), completionBlockStart) != 1 ||
		strings.Count(string(contents), completionBlockEnd) != 1 {
		t.Fatalf("expected exactly one managed block:\n%s", contents)
	}
	if !strings.Contains(string(contents), "# my bashrc") {
		t.Fatal("existing rc content must be preserved")
	}

	// Idempotent: a second install replaces, never duplicates.
	if _, stderr, code = runCompletionCLI(t, "install"); code != 0 {
		t.Fatalf("second install exit %d stderr %q", code, stderr)
	}
	contents, err = os.ReadFile(rc)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(contents), completionBlockStart) != 1 {
		t.Fatalf("second install duplicated the block:\n%s", contents)
	}

	if stdout, stderr, code = runCompletionCLI(t, "check"); code != 0 ||
		!strings.Contains(stdout, "appears to be installed") {
		t.Fatalf("check exit %d stdout %q stderr %q", code, stdout, stderr)
	}

	if stdout, stderr, code = runCompletionCLI(t, "uninstall"); code != 0 {
		t.Fatalf("uninstall exit %d stderr %q", code, stderr)
	}
	contents, err = os.ReadFile(rc)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(contents), completionBlockStart) ||
		strings.Contains(string(contents), completionBlockEnd) {
		t.Fatalf("uninstall left the block:\n%s", contents)
	}
	if !strings.Contains(string(contents), "# my bashrc") {
		t.Fatal("uninstall removed unrelated content")
	}
	if stdout, _, code = runCompletionCLI(t, "uninstall"); code != 0 ||
		!strings.Contains(stdout, "does not appear to be installed") {
		t.Fatalf("second uninstall exit %d stdout %q", code, stdout)
	}
}

func TestCompletionFishCreatesRcFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SHELL", "/usr/bin/fish")
	config := filepath.Join(home, ".config", "fish", "config.fish")

	if _, stderr, code := runCompletionCLI(t, "install"); code != 0 {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	contents, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(contents), completionBlockStart) {
		t.Fatalf("config.fish missing block:\n%s", contents)
	}
}

func TestCompletionUnsupportedShell(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	_, stderr, code := runCompletionCLI(t, "install", "--shell", "tcsh")
	if code != 1 || !strings.Contains(stderr, "Unsupported shell: tcsh") {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
}
