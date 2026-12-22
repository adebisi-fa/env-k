package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func initState() map[string]any {
	state := writeState()
	state["defaultAccountId"] = "u1"
	return state
}

func TestInitExistingAttachesApp(t *testing.T) {
	dir := t.TempDir()
	cfg := tempConfig(t)
	appxChdir(t, dir)
	srv, actions := writeFakeCore(t, initState(), nil, nil)
	stdout, stderr, code := runWithPrompt(t, srv.URL, cfg, &scriptedPrompter{},
		"init", "parity-app", "--account", "parity-owner@parity.local")
	if code != 0 {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("actions = %+v", *actions)
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".envkey"))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"appId":"a1","orgId":"o1"}` {
		t.Fatalf(".envkey = %s", raw)
	}
	if !strings.Contains(stdout, "Wrote .envkey file to "+dir) {
		t.Fatalf("stdout %q", stdout)
	}
}

func TestInitCreatePromptPath(t *testing.T) {
	dir := t.TempDir()
	cfg := tempConfig(t)
	appxChdir(t, dir)
	state := initState()
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		if actionType == "envkey/client/CREATE_APP" {
			fields := payload.(map[string]any)
			state["graph"].(map[string]any)["a2"] = map[string]any{
				"type": "app", "id": "a2", "name": fields["name"], "createdAt": 50,
			}
		}
	}, nil)
	stdout, stderr, code := runWithPrompt(t, srv.URL, cfg,
		&scriptedPrompter{answers: []string{"create", "new-app"}},
		"init", "--account", "parity-owner@parity.local")
	if code != 0 {
		t.Fatalf("exit %d stderr %q stdout %q", code, stderr, stdout)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/CREATE_APP" {
		t.Fatalf("actions = %+v", *actions)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(payloadJSON(t, (*actions)[0].Payload)), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["name"] != "new-app" || payload["path"] != dir {
		t.Fatalf("payload = %v", payload)
	}
	if !strings.Contains(stdout, "App created.") {
		t.Fatalf("stdout %q, want the created-app table", stdout)
	}
}

func TestInitAutoModeWithoutAppNeedsArguments(t *testing.T) {
	srv, actions := writeFakeCore(t, initState(), nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "init", "--json", "--account", "parity-owner@parity.local")
	if code != 1 || len(*actions) != 0 || stdout != "" || stderr != "" {
		t.Fatalf("exit %d actions %+v stdout %q stderr %q", code, *actions, stdout, stderr)
	}
}

func TestInitCreatesAppWhenNoneExist(t *testing.T) {
	dir := t.TempDir()
	cfg := tempConfig(t)
	appxChdir(t, dir)
	state := initState()
	graph := state["graph"].(map[string]any)
	delete(graph, "a1")
	delete(graph, "e1")
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		if actionType == "envkey/client/CREATE_APP" {
			fields := payload.(map[string]any)
			graph["a3"] = map[string]any{
				"type": "app", "id": "a3", "name": fields["name"], "createdAt": 60,
			}
		}
	}, nil)
	stdout, stderr, code := runWithPrompt(t, srv.URL, cfg,
		&scriptedPrompter{answers: []string{"brand-new"}},
		"init", "--account", "parity-owner@parity.local")
	if code != 0 {
		t.Fatalf("exit %d stderr %q stdout %q", code, stderr, stdout)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/CREATE_APP" {
		t.Fatalf("actions = %+v", *actions)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(payloadJSON(t, (*actions)[0].Payload)), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["name"] != "brand-new" || payload["path"] != dir {
		t.Fatalf("payload = %v", payload)
	}
	if !strings.Contains(stdout, "App created.") {
		t.Fatalf("stdout %q", stdout)
	}
}
