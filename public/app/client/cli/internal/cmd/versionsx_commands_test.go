package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

func fixtureAction(diffs, reverse string, envParentID, environmentID string, keys ...string) map[string]any {
	var diffsValue, reverseValue any
	_ = json.Unmarshal([]byte(diffs), &diffsValue)
	_ = json.Unmarshal([]byte(reverse), &reverseValue)
	return map[string]any{
		"type": "envkey/client/UPDATE_ENTRY_VAL",
		"payload": map[string]any{
			"diffs":   diffsValue,
			"reverse": reverseValue,
		},
		"meta": map[string]any{
			"envParentId":   envParentID,
			"environmentId": environmentID,
			"entryKeys":     keys,
		},
	}
}

func fixtureChangesets(envParentID, environmentID string) map[string]any {
	return map[string]any{
		environmentID: map[string]any{
			"key": "k",
			"changesets": []any{
				map[string]any{
					"id": "c1", "createdAt": 10, "createdById": "u1", "message": "first",
					"actions": []any{
						fixtureAction(
							`[{"op":"add","path":"/variables/A","value":{"val":"1"}}]`,
							`[{"op":"remove","path":"/variables/A"}]`,
							envParentID, environmentID, "A"),
						fixtureAction(
							`[{"op":"add","path":"/variables/B","value":{"val":"2"}},{"op":"add","path":"/inherits/e2","value":["B"]}]`,
							`[{"op":"remove","path":"/variables/B"},{"op":"remove","path":"/inherits/e2"}]`,
							envParentID, environmentID, "B"),
					},
				},
				map[string]any{
					"id": "c2", "createdAt": 20, "createdById": "u1",
					"actions": []any{
						fixtureAction(
							`[{"op":"replace","path":"/variables/B","value":{"val":"3"}}]`,
							`[{"op":"replace","path":"/variables/B","value":{"val":"2"}}]`,
							envParentID, environmentID, "B"),
					},
				},
				map[string]any{
					"id": "c3", "createdAt": 30, "createdById": "u1",
					"actions": []any{
						fixtureAction(
							`[{"op":"remove","path":"/variables/A"}]`,
							`[{"op":"add","path":"/variables/A","value":{"val":"1"}}]`,
							envParentID, environmentID, "A"),
						fixtureAction(
							`[{"op":"add","path":"/variables/C","value":{"val":"4"}}]`,
							`[{"op":"remove","path":"/variables/C"}]`,
							envParentID, environmentID, "C"),
					},
				},
			},
		},
	}
}

func fixtureEnvs() map[string]any {
	return map[string]any{
		"e1||env": map[string]any{"key": "k", "env": map[string]any{
			"A": map[string]any{"val": "1"},
			"B": map[string]any{"val": "3"},
			"C": map[string]any{"val": "4"},
		}},
		"e1||inherits": map[string]any{"key": "k", "env": map[string]any{
			"inherits": map[string]any{"e2": []any{"A"}},
		}},
	}
}

func versionsFakeState() map[string]any {
	state := remainingState()
	state["changesets"] = fixtureChangesets("a1", "e1")
	state["changesetsFetchedAt"] = map[string]any{"a1": 1000}
	state["envs"] = fixtureEnvs()
	state["pendingEnvUpdates"] = []any{}
	return state
}

func TestVersionsShowJSON(t *testing.T) {
	srv, _ := writeFakeCore(t, versionsFakeState(), nil, nil)

	cases := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "version 1",
			args: []string{"versions", "show", "parity-app", "development", "1", "--json"},
			want: `{"ok":true,"env":{"inherits":{},"variables":{"A":{"val":"1"}}}}` + "\n",
		},
		{
			name: "version 2",
			args: []string{"versions", "show", "parity-app", "development", "2", "--json"},
			want: `{"ok":true,"env":{"inherits":{"e2":["B"]},"variables":{"A":{"val":"1"},"B":{"val":"2"}}}}` + "\n",
		},
		{
			name: "version 5 drops deleted key",
			args: []string{"versions", "show", "parity-app", "development", "5", "--json"},
			want: `{"ok":true,"env":{"inherits":{"e2":["B"]},"variables":{"B":{"val":"3"},"C":{"val":"4"}}}}` + "\n",
		},
		{
			name: "entry key scoping merges pending env",
			args: []string{"versions", "show", "parity-app", "development", "1", "--vars", "C", "--json"},
			want: `{"ok":true,"env":{"inherits":{"e2":["A"]},"variables":{"A":{"val":"1"},"B":{"val":"3"},"C":{"val":"4"}}}}` + "\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), tc.args...)
			if code != 0 {
				t.Fatalf("exit %d, stderr: %s", code, stderr)
			}
			if stdout != tc.want {
				t.Fatalf("stdout\n%s\nwant\n%s", stdout, tc.want)
			}
		})
	}
}

func TestVersionsShowPromptsForMissingVersion(t *testing.T) {
	srv, _ := writeFakeCore(t, versionsFakeState(), nil, nil)
	stdout, _, code := runWithFakeCore(t, srv.URL, tempConfig(t), "versions", "show", "parity-app", "development", "--json")
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if stdout != "" {
		t.Fatalf("stdout %q, want empty", stdout)
	}
}

func TestVersionsDiffsJSON(t *testing.T) {
	srv, _ := writeFakeCore(t, versionsFakeState(), nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"versions", "diffs", "parity-app", "development", "2", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	want := `{"ok":true,"previousVersionDiffs":{"B":{"toValue":{"val":"2"}}},"currentVersionDiffs":{"A":{"fromValue":{"val":"1"}},"B":{"fromValue":{"val":"2"},"toValue":{"val":"3"}},"C":{"toValue":{"val":"4"}}}}` + "\n"
	if stdout != want {
		t.Fatalf("stdout\n%s\nwant\n%s", stdout, want)
	}
}

func TestVersionsCommitDiffsJSON(t *testing.T) {
	srv, _ := writeFakeCore(t, versionsFakeState(), nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"versions", "commit-diffs", "parity-app", "development", "2", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	// getVersionForChangeset follows the TS formula (changeset 1 => version 3),
	// so commit 2 compares v3 with v4; the diff against the current version
	// (v5) adds C.
	want := `{"ok":true,"previousVersionDiffs":{"A":{"fromValue":{"val":"1"}}},"currentVersionDiffs":{"C":{"toValue":{"val":"4"}}}}` + "\n"
	if stdout != want {
		t.Fatalf("stdout\n%s\nwant\n%s", stdout, want)
	}
}

func TestVersionsCommitDiffsEmpty(t *testing.T) {
	state := remainingState()
	state["changesetsFetchedAt"] = map[string]any{"a1": 1000}
	state["changesets"] = map[string]any{}
	srv, _ := writeFakeCore(t, state, nil, nil)
	stdout, _, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"versions", "commit-diffs", "parity-app", "development", "1", "--json")
	if code != 0 || stdout != `{"ok":true}`+"\n" {
		t.Fatalf("exit %d stdout %q", code, stdout)
	}
}

func pendingFixture(envParentID, environmentID, diffs string, keys ...string) map[string]any {
	var diffsValue any
	_ = json.Unmarshal([]byte(diffs), &diffsValue)
	return map[string]any{
		"type":    "envkey/client/UPDATE_ENTRY_VAL",
		"payload": map[string]any{"diffs": diffsValue},
		"meta": map[string]any{
			"envParentId":   envParentID,
			"environmentId": environmentID,
			"entryKeys":     keys,
		},
	}
}

func TestVersionsRevertDispatchAndPendingOutput(t *testing.T) {
	state := versionsFakeState()
	state["pendingEnvUpdates"] = []any{
		pendingFixture("a1", "e1", `[{"op":"replace","path":"/variables/B","value":{"val":"2"}}]`, "B"),
	}
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"versions", "revert", "parity-app", "development", "2", "--ignore-pending", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/REVERT_ENVIRONMENT" {
		t.Fatalf("actions %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"envParentId":"a1","environmentId":"e1","version":2}` {
		t.Fatalf("revert payload %s", got)
	}
	want := `{"ok":true,"pending":{"e1":{"B":{"fromValue":{"val":"3"},"toValue":{"val":"2"}}}}}` + "\n"
	if stdout != want {
		t.Fatalf("stdout\n%s\nwant\n%s", stdout, want)
	}
}

func TestVersionsRevertCommitPayload(t *testing.T) {
	state := versionsFakeState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	_, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"versions", "revert", "parity-app", "development", "--commit", "2", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/REVERT_ENVIRONMENT" {
		t.Fatalf("actions %+v", *actions)
	}
	// getVersionForChangeset: changeset 1 => version 3, changeset 2 => version 4.
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"envParentId":"a1","environmentId":"e1","version":4}` {
		t.Fatalf("revert payload %s", got)
	}
}

func TestVersionsRevertEntryKeysPayload(t *testing.T) {
	srv, actions := writeFakeCore(t, versionsFakeState(), nil, nil)
	_, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"versions", "revert", "parity-app", "development", "2", "--vars", "B", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/REVERT_ENVIRONMENT" {
		t.Fatalf("actions %+v", *actions)
	}
	want := `{"entryKeys":["B"],"envParentId":"a1","environmentId":"e1","version":2}`
	if got := payloadJSON(t, (*actions)[0].Payload); got != want {
		t.Fatalf("revert payload %s, want %s", got, want)
	}
}

func TestVersionsRevertPendingGuard(t *testing.T) {
	state := versionsFakeState()
	state["pendingEnvUpdates"] = []any{
		pendingFixture("a1", "e1", `[{"op":"add","path":"/variables/D","value":{"val":"5"}}]`, "D"),
	}
	srv, actions := writeFakeCore(t, state, nil, nil)

	stdout, _, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"versions", "revert", "parity-app", "development", "2", "--json")
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	want := `{"ok":false,"error":"There are already pending changes, so ` + "`envkey revert`" +
		` is disabled.\nEither reset pending changes, or use flag --ignore-pending to continue. Use ` +
		"`envkey pending`" + ` to see the pending changes."}` + "\n"
	if stdout != want {
		t.Fatalf("stdout\n%s\nwant\n%s", stdout, want)
	}
	if len(*actions) != 0 {
		t.Fatalf("guard must not dispatch: %+v", *actions)
	}

	// --ignore-pending proceeds with the dispatch.
	_, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"versions", "revert", "parity-app", "development", "2", "--ignore-pending", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/REVERT_ENVIRONMENT" {
		t.Fatalf("actions %+v", *actions)
	}
}

func TestVersionsShowFetchesChangesets(t *testing.T) {
	state := versionsFakeState()
	state["changesetsFetchedAt"] = map[string]any{}
	state["graph"].(map[string]any)["a1"].(map[string]any)["envsOrLocalsUpdatedAt"] = 5
	srv, actions := writeFakeCore(t, state, nil, nil)
	_, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"versions", "show", "parity-app", "development", "1", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if len(*actions) == 0 || (*actions)[0].Type != "envkey/client/FETCH_ENVS" {
		t.Fatalf("actions %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"byEnvParentId":{"a1":{"changesets":true}}}` {
		t.Fatalf("fetch payload %s", got)
	}
}

func TestVersionsLocalOverrideShowAndList(t *testing.T) {
	state := versionsFakeState()
	state["changesets"].(map[string]any)["a1|u1"] = map[string]any{
		"key": "k",
		"changesets": []any{
			map[string]any{
				"id": "l1", "createdAt": 10, "createdById": "u1",
				"actions": []any{
					fixtureAction(
						`[{"op":"add","path":"/variables/L","value":{"val":"1"}}]`,
						`[{"op":"remove","path":"/variables/L"}]`,
						"a1", "a1|u1", "L"),
				},
			},
		},
	}
	state["envs"].(map[string]any)["a1|u1||env"] = map[string]any{"key": "k", "env": map[string]any{
		"L": map[string]any{"val": "1"},
	}}
	srv, _ := writeFakeCore(t, state, nil, nil)

	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"versions", "show", "parity-app", "ignored", "1", "--local-override", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	want := `{"ok":true,"env":{"inherits":{},"variables":{"L":{"val":"1"}}}}` + "\n"
	if stdout != want {
		t.Fatalf("stdout\n%s\nwant\n%s", stdout, want)
	}

	stdout, stderr, code = runWithFakeCore(t, srv.URL, tempConfig(t),
		"versions", "list", "parity-app", "--local-override", "--json")
	if code != 0 {
		t.Fatalf("list exit %d, stderr: %s", code, stderr)
	}
	if !strings.Contains(stdout, `"versions"`) {
		t.Fatalf("list stdout %q", stdout)
	}
}
