package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

// keysxState extends remainingState with the CLI user, local key and server
// the write commands resolve.
func keysxState() map[string]any {
	state := remainingState()
	graph := state["graph"].(map[string]any)
	graph["cu1"] = map[string]any{
		"type": "cliUser", "id": "cu1", "name": "parity-cli",
		"orgRoleId": "r1", "createdAt": 4,
	}
	graph["lk1"] = map[string]any{
		"type": "localKey", "id": "lk1", "name": "parity-local",
		"appId": "a1", "environmentId": "e1", "userId": "u1", "createdAt": 5,
	}
	graph["s1"] = map[string]any{
		"type": "server", "id": "s1", "name": "parity-server",
		"appId": "a1", "environmentId": "e1", "createdAt": 6,
	}
	return state
}

func keysxAutoError(t *testing.T, stdout string) string {
	t.Helper()
	var obj struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout), &obj); err != nil {
		t.Fatalf("auto error is not JSON: %v (%q)", err, stdout)
	}
	if obj.OK {
		t.Fatalf("expected an error object, got %q", stdout)
	}
	return obj.Error
}

func TestCliKeysRenameDispatch(t *testing.T) {
	state := keysxState()
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		if actionType == "envkey/api/RENAME_CLI_USER" {
			fields := payload.(map[string]any)
			state["graph"].(map[string]any)["cu1"].(map[string]any)["name"] = fields["name"]
		}
	}, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"cli-keys", "rename", "parity-cli", "parity-cli-renamed", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 1 {
		t.Fatalf("actions = %+v", *actions)
	}
	if (*actions)[0].Type != "envkey/api/RENAME_CLI_USER" {
		t.Fatalf("action type = %q", (*actions)[0].Type)
	}
	if got, want := payloadJSON(t, (*actions)[0].Payload), `{"id":"cu1","name":"parity-cli-renamed"}`; got != want {
		t.Fatalf("payload = %s, want %s", got, want)
	}
	if stdout != `{"ok":true,"id":"cu1","name":"parity-cli-renamed"}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestCliKeysDeleteDispatch(t *testing.T) {
	state := keysxState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"cli-keys", "delete", "parity-cli", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/DELETE_CLI_USER" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got, want := payloadJSON(t, (*actions)[0].Payload), `{"id":"cu1"}`; got != want {
		t.Fatalf("payload = %s, want %s", got, want)
	}
	if stdout != `{"ok":true}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestCliKeysWriteErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "rename not found",
			args: []string{"cli-keys", "rename", "nope", "new-name", "--json"},
			want: "CLI key not found",
		},
		{
			name: "delete not found",
			args: []string{"cli-keys", "delete", "nope", "--json"},
			want: "CLI key not found.",
		},
		{
			name: "rename permission",
			args: []string{"--account", "parity-basic@parity.local", "cli-keys", "rename", "parity-cli", "new-name", "--json"},
			want: "You don't have permission to delete the CLI key.",
		},
		{
			name: "delete permission",
			args: []string{"--account", "parity-basic@parity.local", "cli-keys", "delete", "parity-cli", "--json"},
			want: "You don't have permission to delete the CLI key.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := keysxState()
			srv, actions := writeFakeCore(t, state, nil, nil)
			stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), tc.args...)
			if code != 1 {
				t.Fatalf("exit = %d, want 1 (stdout %q stderr %q)", code, stdout, stderr)
			}
			if len(*actions) != 0 {
				t.Fatalf("unexpected dispatch: %+v", *actions)
			}
			if got := keysxAutoError(t, stdout); !strings.Contains(got, tc.want) {
				t.Fatalf("error = %q, want contains %q", got, tc.want)
			}
		})
	}
}

func TestCliKeysRenameDuplicateName(t *testing.T) {
	state := keysxState()
	graph := state["graph"].(map[string]any)
	graph["cu2"] = map[string]any{
		"type": "cliUser", "id": "cu2", "name": "taken",
		"orgRoleId": "r1", "createdAt": 5,
	}
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, _, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"cli-keys", "rename", "parity-cli", "taken", "--json")
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if len(*actions) != 0 {
		t.Fatalf("unexpected dispatch: %+v", *actions)
	}
	if got := keysxAutoError(t, stdout); !strings.Contains(got, "A CLI Key already exists with that name.") {
		t.Fatalf("error = %q", got)
	}
}

func TestLocalKeysDeleteDispatch(t *testing.T) {
	state := keysxState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"local-keys", "delete", "parity-app", "parity-local", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/DELETE_LOCAL_KEY" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got, want := payloadJSON(t, (*actions)[0].Payload), `{"id":"lk1"}`; got != want {
		t.Fatalf("payload = %s, want %s", got, want)
	}
	if stdout != `{"ok":true}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestLocalKeysRegenDispatch(t *testing.T) {
	state := keysxState()
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		if actionType == "envkey/client/GENERATE_KEY" {
			state["generatedEnvkeys"] = map[string]any{
				"lk1": map[string]any{"envkeyIdPart": "idpart", "encryptionKey": "enckey"},
			}
		}
	}, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"local-keys", "regen", "parity-app", "parity-local", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 2 {
		t.Fatalf("actions = %+v", *actions)
	}
	if (*actions)[0].Type != "envkey/client/GENERATE_KEY" {
		t.Fatalf("first action = %q", (*actions)[0].Type)
	}
	if got, want := payloadJSON(t, (*actions)[0].Payload),
		`{"appId":"a1","keyableParentId":"lk1","keyableParentType":"localKey"}`; got != want {
		t.Fatalf("payload = %s, want %s", got, want)
	}
	if (*actions)[1].Type != "envkey/client/CLEAR_GENERATED_ENVKEY" {
		t.Fatalf("second action = %q", (*actions)[1].Type)
	}
	if got, want := payloadJSON(t, (*actions)[1].Payload), `{"keyableParentId":"lk1"}`; got != want {
		t.Fatalf("clear payload = %s, want %s", got, want)
	}
	if stdout != `{"ok":true,"localKey":"idpart-enckey","id":"lk1","appId":"a1"}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestLocalKeysWriteErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "delete permission",
			args: []string{"--account", "parity-basic@parity.local", "local-keys", "delete", "parity-app", "parity-local", "--json"},
			want: "You don't have permission to delete the local key.",
		},
		{
			name: "delete no apps",
			args: []string{"--account", "parity-basic@parity.local", "local-keys", "delete", "--json"},
			want: "There are no apps for which you have permission to delete a local key.",
		},
		{
			name: "delete key not found",
			args: []string{"local-keys", "delete", "parity-app", "nope", "--json"},
			want: "Local key nope not found for app parity-app",
		},
		{
			name: "regen permission",
			args: []string{"--account", "parity-basic@parity.local", "local-keys", "regen", "parity-app", "parity-local", "--json"},
			want: "You don't have permission to renew the local key.",
		},
		{
			name: "regen key not found",
			args: []string{"local-keys", "regen", "parity-app", "nope", "--json"},
			want: "Local key nope not found for app parity-app",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := keysxState()
			srv, actions := writeFakeCore(t, state, nil, nil)
			stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), tc.args...)
			if code != 1 {
				t.Fatalf("exit = %d, want 1 (stdout %q stderr %q)", code, stdout, stderr)
			}
			if len(*actions) != 0 {
				t.Fatalf("unexpected dispatch: %+v", *actions)
			}
			if got := keysxAutoError(t, stdout); !strings.Contains(got, tc.want) {
				t.Fatalf("error = %q, want contains %q", got, tc.want)
			}
		})
	}
}

func TestServersDeleteDispatch(t *testing.T) {
	state := keysxState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"servers", "delete", "parity-app", "parity-server", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/DELETE_SERVER" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got, want := payloadJSON(t, (*actions)[0].Payload), `{"id":"s1"}`; got != want {
		t.Fatalf("payload = %s, want %s", got, want)
	}
	if stdout != `{"ok":true}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestServersRegenDispatch(t *testing.T) {
	state := keysxState()
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		if actionType == "envkey/client/GENERATE_KEY" {
			state["generatedEnvkeys"] = map[string]any{
				"s1": map[string]any{"envkeyIdPart": "idpart", "encryptionKey": "enckey"},
			}
		}
	}, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"servers", "regen", "parity-app", "parity-server", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 2 {
		t.Fatalf("actions = %+v", *actions)
	}
	if (*actions)[0].Type != "envkey/client/GENERATE_KEY" {
		t.Fatalf("first action = %q", (*actions)[0].Type)
	}
	if got, want := payloadJSON(t, (*actions)[0].Payload),
		`{"appId":"a1","keyableParentId":"s1","keyableParentType":"server"}`; got != want {
		t.Fatalf("payload = %s, want %s", got, want)
	}
	if (*actions)[1].Type != "envkey/client/CLEAR_GENERATED_ENVKEY" {
		t.Fatalf("second action = %q", (*actions)[1].Type)
	}
	if stdout != `{"ok":true,"serverKey":"idpart-enckey","id":"s1","appId":"a1"}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestServersRenewLicenseLimit(t *testing.T) {
	state := keysxState()
	graph := state["graph"].(map[string]any)
	graph["license"].(map[string]any)["maxServerEnvkeys"] = 1
	graph["o1"].(map[string]any)["serverEnvkeyCount"] = 1
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"servers", "regen", "parity-app", "parity-server", "--json")
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("unexpected dispatch: %+v", *actions)
	}
	if got := keysxAutoError(t, stdout); !strings.Contains(got, "Your org has reached its limit of 1 ENVKEY.") {
		t.Fatalf("error = %q", got)
	}
}

func TestServersWriteErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "delete server not found",
			args: []string{"servers", "delete", "parity-app", "nope", "--json"},
			want: "Server nope not found for app parity-app, or you don't have access.",
		},
		{
			name: "delete permission",
			args: []string{"--account", "parity-basic@parity.local", "servers", "delete", "parity-app", "parity-server", "--json"},
			want: "You don't have permission to delete the server.",
		},
		{
			name: "regen server not found",
			args: []string{"servers", "regen", "parity-app", "nope", "--json"},
			want: "Server nope not found for app parity-app, or you don't have access.",
		},
		{
			name: "regen permission",
			args: []string{"--account", "parity-basic@parity.local", "servers", "regen", "parity-app", "parity-server", "--json"},
			want: "You don't have permission to renew the server key.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := keysxState()
			srv, actions := writeFakeCore(t, state, nil, nil)
			stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), tc.args...)
			if code != 1 {
				t.Fatalf("exit = %d, want 1 (stdout %q stderr %q)", code, stdout, stderr)
			}
			if len(*actions) != 0 {
				t.Fatalf("unexpected dispatch: %+v", *actions)
			}
			if got := keysxAutoError(t, stdout); !strings.Contains(got, tc.want) {
				t.Fatalf("error = %q, want contains %q", got, tc.want)
			}
		})
	}
}
