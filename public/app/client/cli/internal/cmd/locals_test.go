package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

func localsState() map[string]any {
	state := writeState()
	state["graph"].(map[string]any)["a1"].(map[string]any)["envsOrLocalsUpdatedAt"] = 50
	state["envsFetchedAt"] = map[string]any{"a1": 100}
	state["envs"] = map[string]any{
		"a1|u1||env":      map[string]any{"key": "k", "env": map[string]any{"A": map[string]any{"val": "local"}}},
		"a1|u1||meta":     map[string]any{"key": "k", "env": map[string]any{"variables": map[string]any{}}},
		"a1|u1||inherits": map[string]any{"key": "k", "env": map[string]any{"inherits": map[string]any{}}},
	}
	return state
}

func TestEnvsSetLocalOverrideDispatch(t *testing.T) {
	state := localsState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"envs", "set", "parity-app", "A=1", "--local-override", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d stderr %q stdout %q", code, stderr, stdout)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/UPDATE_ENTRY_VAL" {
		t.Fatalf("actions = %+v", *actions)
	}
	payload := (*actions)[0].Payload.(map[string]any)
	if payload["environmentId"] != "a1|u1" {
		t.Fatalf("environmentId = %v", payload["environmentId"])
	}
}

func TestEnvsCommitLocalOverride(t *testing.T) {
	state := localsState()
	state["pendingEnvUpdates"] = []any{map[string]any{
		"meta":    map[string]any{"envParentId": "a1", "environmentId": "a1|u1", "entryKeys": []string{"A"}},
		"payload": map[string]any{"diffs": []any{map[string]any{"op": "add", "path": "/variables/A/val", "value": "pending"}}},
	}}
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"envs", "commit", "parity-app", "--local-override", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d stderr %q stdout %q", code, stderr, stdout)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/COMMIT_ENVS" {
		t.Fatalf("actions = %+v", *actions)
	}
	payload := (*actions)[0].Payload.(map[string]any)
	ids, _ := payload["pendingEnvironmentIds"].([]any)
	if len(ids) != 1 || ids[0] != "a1|u1" {
		t.Fatalf("pendingEnvironmentIds = %v", payload["pendingEnvironmentIds"])
	}
}

func TestEnvsPendingAndReset(t *testing.T) {
	state := localsState()
	state["pendingEnvUpdates"] = []any{map[string]any{
		"meta":    map[string]any{"envParentId": "a1", "environmentId": "a1|u1", "entryKeys": []string{"A"}},
		"payload": map[string]any{"diffs": []any{map[string]any{"op": "add", "path": "/variables/A/val", "value": "pending"}}},
	}}
	srv, actions := writeFakeCore(t, state, nil, nil)

	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "envs", "pending", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("pending: exit %d stderr %q stdout %q", code, stderr, stdout)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil || got["pending"] == nil {
		t.Fatalf("pending output = %s", stdout)
	}

	stdout, stderr, code = runWithFakeCore(t, srv.URL, tempConfig(t),
		"envs", "reset", "parity-app", "--local-override", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("reset: exit %d stderr %q stdout %q", code, stderr, stdout)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/RESET_ENVS" {
		t.Fatalf("actions = %+v", *actions)
	}
	payload := (*actions)[0].Payload.(map[string]any)
	ids, _ := payload["pendingEnvironmentIds"].([]any)
	if len(ids) != 1 || ids[0] != "a1|u1" {
		t.Fatalf("reset pendingEnvironmentIds = %v", payload["pendingEnvironmentIds"])
	}
}

func TestEnvsOverrideUserNotFound(t *testing.T) {
	state := localsState()
	srv, _ := writeFakeCore(t, state, nil, nil)
	stdout, _, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"envs", "show", "parity-app", "--override-for-user", "nobody", "--json")
	if code != 1 || !strings.Contains(stdout, "User not found for override.") {
		t.Fatalf("exit %d stdout %q", code, stdout)
	}
}
