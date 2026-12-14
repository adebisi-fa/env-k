package cmd

import (
	"strings"
	"testing"
)

// Regression tests for the ported selection prompts (F1 of
// docs/cli-go-port-command-review-2026-12-14.md): missing app/env arguments
// prompt interactively, and auto mode keeps the silent exit-1 contract.

func TestEnvsListPromptsForAppOrBlock(t *testing.T) {
	state := writeState()
	srv, _ := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithPrompt(t, srv.URL, tempConfig(t),
		&scriptedPrompter{answers: []string{"a1"}}, "envs", "list")
	if code != 0 {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "Development") {
		t.Fatalf("stdout %q", stdout)
	}
}

func TestEnvsListAutoModeStaysSilent(t *testing.T) {
	state := writeState()
	srv, _ := writeFakeCore(t, state, nil, nil)
	stdout, _, code := runWithFakeCore(t, srv.URL, tempConfig(t), "envs", "list", "--json")
	if code == 0 || strings.TrimSpace(stdout) != "" {
		t.Fatalf("auto mode must stay silent with exit 1: code %d stdout %q", code, stdout)
	}
}

func TestEnvsSetPromptsAppEnvAndKv(t *testing.T) {
	state := writeState()
	srv, _ := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithPrompt(t, srv.URL, tempConfig(t),
		&scriptedPrompter{answers: []string{"a1", "e1", "FOO=bar"}}, "envs", "set")
	if code != 0 {
		t.Fatalf("exit %d stderr %q stdout %q", code, stderr, stdout)
	}
}

func TestBranchListPromptsAppAndParentEnvironment(t *testing.T) {
	state := writeState()
	srv, _ := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithPrompt(t, srv.URL, tempConfig(t),
		&scriptedPrompter{answers: []string{"a1", "e1"}}, "branch", "list")
	if code != 0 {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "Development") {
		t.Fatalf("stdout %q", stdout)
	}
}

func TestLocalKeysListPromptsForApp(t *testing.T) {
	state := writeState()
	srv, _ := writeFakeCore(t, state, nil, nil)
	_, stderr, code := runWithPrompt(t, srv.URL, tempConfig(t),
		&scriptedPrompter{answers: []string{"a1"}}, "local-keys", "list")
	if code != 0 {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
}

func TestServersListPromptsForApp(t *testing.T) {
	state := writeState()
	srv, _ := writeFakeCore(t, state, nil, nil)
	_, stderr, code := runWithPrompt(t, srv.URL, tempConfig(t),
		&scriptedPrompter{answers: []string{"a1"}}, "servers", "list")
	if code != 0 {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
}
