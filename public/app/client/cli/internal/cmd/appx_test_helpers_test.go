package cmd

import (
	"bytes"
	"os"
	"testing"
)

// runWithPrompt runs the CLI non-interactively except for the injected
// prompter (no --json, so a.line output is visible).
func runWithPrompt(t *testing.T, coreURL, configDir string, prompter Prompter, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	t.Setenv("CLI_ENVKEY", "")
	var out, errBuf bytes.Buffer
	code = Run(Options{
		ConfigDir: configDir,
		CoreURL:   coreURL,
		Prompt:    prompter,
		Out:       &out,
		Err:       &errBuf,
	}, args)
	return out.String(), errBuf.String(), code
}

// appxChdir changes the process working directory for one test.
func appxChdir(t *testing.T, dir string) {
	t.Helper()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
}
