package cmd

import (
	"strings"
	"testing"
)

func TestOrgDeleteTypedNameDispatch(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	p := &scriptedPrompter{answers: []string{"Parity Org"}}
	stdout, stderr, code := runWithFakeCorePrompt(t, srv.URL, tempConfig(t), p,
		"org", "delete", "--account", "parity-owner@parity.local")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/DELETE_ORG" {
		t.Fatalf("actions = %+v", *actions)
	}
	if body := payloadJSON(t, (*actions)[0].Payload); body != `{}` {
		t.Fatalf("payload = %s", body)
	}
	if !strings.Contains(stdout, "The organization was deleted.") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestOrgDeleteAbortsOnWrongName(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	p := &scriptedPrompter{answers: []string{"Not The Org"}}
	stdout, stderr, code := runWithFakeCorePrompt(t, srv.URL, tempConfig(t), p,
		"org", "delete", "--account", "parity-owner@parity.local")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("aborted delete dispatched: %+v", *actions)
	}
	if !strings.Contains(stdout, "Aborted.") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestOrgDeleteAutoRefusesPrompt(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"org", "delete", "--account", "parity-owner@parity.local", "--json")
	if code != 1 {
		t.Fatalf("exit %d, want 1 (stdout %q stderr %q)", code, stdout, stderr)
	}
	if stdout != "" || stderr != "" {
		t.Fatalf("stdout %q stderr %q, want silent", stdout, stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("dispatched: %+v", *actions)
	}
}

func TestOrgRequireLockoutDispatch(t *testing.T) {
	state := txTestState()
	state["requiresPassphrase"] = true
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"org", "require-lockout", "5", "--account", "parity-owner@parity.local", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 2 {
		t.Fatalf("actions = %+v", *actions)
	}
	if (*actions)[0].Type != "envkey/api/UPDATE_ORG_SETTINGS" {
		t.Fatalf("first action = %q", (*actions)[0].Type)
	}
	body := payloadJSON(t, (*actions)[0].Payload)
	for _, want := range []string{`"crypto":{"lockoutMs":300000,"requiresLockout":true,"requiresPassphrase":true}`, `"auth":`, `"envs":`} {
		if !strings.Contains(body, want) {
			t.Fatalf("payload %s missing %s", body, want)
		}
	}
	if (*actions)[1].Type != "envkey/client/SET_DEVICE_LOCKOUT" {
		t.Fatalf("second action = %q", (*actions)[1].Type)
	}
	if body := payloadJSON(t, (*actions)[1].Payload); body != `{"lockoutMs":300000}` {
		t.Fatalf("device lockout payload = %s", body)
	}
	if stdout != `{"ok":true}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestOrgRequireLockoutRemoveDispatch(t *testing.T) {
	state := txTestState()
	graph := state["graph"].(map[string]any)
	org := graph["o1"].(map[string]any)
	org["settings"].(map[string]any)["crypto"] = map[string]any{
		"requiresPassphrase": true, "requiresLockout": true, "lockoutMs": 60000,
	}
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"org", "require-lockout", "--remove", "--account", "parity-owner@parity.local", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/UPDATE_ORG_SETTINGS" {
		t.Fatalf("actions = %+v", *actions)
	}
	body := payloadJSON(t, (*actions)[0].Payload)
	if !strings.Contains(body, `"crypto":{"requiresLockout":false,"requiresPassphrase":true}`) {
		t.Fatalf("payload = %s", body)
	}
	if strings.Contains(body, "lockoutMs") {
		t.Fatalf("removed lockoutMs still present: %s", body)
	}
}

func TestOrgRequireLockoutMissingMinutesPrompts(t *testing.T) {
	state := txTestState()
	state["requiresPassphrase"] = true
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"org", "require-lockout", "--account", "parity-owner@parity.local", "--json")
	if code != 1 {
		t.Fatalf("exit %d, want 1 (stdout %q stderr %q)", code, stdout, stderr)
	}
	if stdout != "" || stderr != "" {
		t.Fatalf("stdout %q stderr %q, want silent", stdout, stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("prompt path dispatched: %+v", *actions)
	}
}

func TestOrgRequireLockoutConflictingFlags(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"org", "require-lockout", "5", "--remove", "--json")
	if code != 1 {
		t.Fatalf("exit %d, want 1 (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("conflict dispatched: %+v", *actions)
	}
	if !strings.Contains(stdout, "mutually exclusive") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestOrgRequirePassphraseSetDispatch(t *testing.T) {
	state := txTestState()
	state["requiresPassphrase"] = true
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"org", "require-passphrase", "--account", "parity-owner@parity.local", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/UPDATE_ORG_SETTINGS" {
		t.Fatalf("actions = %+v", *actions)
	}
	body := payloadJSON(t, (*actions)[0].Payload)
	if !strings.Contains(body, `"crypto":{"requiresLockout":false,"requiresPassphrase":true}`) {
		t.Fatalf("payload = %s", body)
	}
	if stdout != `{"ok":true}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestOrgRequirePassphraseRemoveDispatch(t *testing.T) {
	state := txTestState()
	graph := state["graph"].(map[string]any)
	org := graph["o1"].(map[string]any)
	org["settings"].(map[string]any)["crypto"] = map[string]any{
		"requiresPassphrase": true, "requiresLockout": true, "lockoutMs": 60000,
	}
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"org", "require-passphrase", "--remove", "--account", "parity-owner@parity.local", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/UPDATE_ORG_SETTINGS" {
		t.Fatalf("actions = %+v", *actions)
	}
	body := payloadJSON(t, (*actions)[0].Payload)
	if !strings.Contains(body, `"crypto":{"requiresLockout":false,"requiresPassphrase":false}`) {
		t.Fatalf("payload = %s", body)
	}
	if strings.Contains(body, "lockoutMs") {
		t.Fatalf("removed lockoutMs still present: %s", body)
	}
}

func TestOrgSettingsPermissionErrors(t *testing.T) {
	for _, args := range [][]string{
		{"--account", "parity-basic@parity.local", "org", "require-lockout", "5", "--json"},
		{"--account", "parity-basic@parity.local", "org", "require-passphrase", "--json"},
		{"--account", "parity-basic@parity.local", "org", "delete", "--json"},
	} {
		state := txTestState()
		srv, actions := writeFakeCore(t, state, nil, nil)
		stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), args...)
		if code != 1 {
			t.Fatalf("%v exit %d, want 1 (stdout %q stderr %q)", args, code, stdout, stderr)
		}
		if len(*actions) != 0 {
			t.Fatalf("%v dispatched: %+v", args, *actions)
		}
		txWantError(t, stdout, stderr, "permission")
	}
}
