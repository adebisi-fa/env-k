package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// remainingState extends writeState with the license, environment-role flags
// and org counters the key/version commands read.
func remainingState() map[string]any {
	state := writeState()
	graph := state["graph"].(map[string]any)
	graph["er1"].(map[string]any)["hasLocalKeys"] = true
	graph["er1"].(map[string]any)["hasServers"] = true
	graph["o1"].(map[string]any)["deviceLikeCount"] = 4
	graph["o1"].(map[string]any)["serverEnvkeyCount"] = 0
	graph["r1"].(map[string]any)["canInviteAllOrgRoles"] = true
	graph["license"] = map[string]any{
		"type": "license", "id": "community-license", "expiresAt": -1,
		"maxDevices": -1, "maxServerEnvkeys": -1,
	}
	return state
}

func TestRemainingActionPayloads(t *testing.T) {
	state := remainingState()
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		graph := state["graph"].(map[string]any)
		switch actionType {
		case "envkey/client/CREATE_LOCAL_KEY":
			fields := payload.(map[string]any)
			graph["lk1"] = map[string]any{
				"type": "localKey", "id": "lk1", "name": fields["name"],
				"appId": fields["appId"], "environmentId": fields["environmentId"],
				"createdAt": 100,
			}
			graph["g1"] = map[string]any{
				"type": "generatedEnvkey", "id": "g1", "keyableParentId": "lk1",
				"envkeyShort": "abcd", "createdAt": 100,
			}
			state["generatedEnvkeys"] = map[string]any{
				"lk1": map[string]any{"envkeyIdPart": "idpart", "encryptionKey": "enckey"},
			}
		case "envkey/client/CREATE_SERVER":
			fields := payload.(map[string]any)
			graph["s1"] = map[string]any{
				"type": "server", "id": "s1", "name": fields["name"],
				"appId": fields["appId"], "environmentId": fields["environmentId"],
				"createdAt": 100,
			}
			state["generatedEnvkeys"] = map[string]any{
				"s1": map[string]any{"envkeyIdPart": "idpart", "encryptionKey": "enckey"},
			}
		}
	}, nil)

	cases := []struct {
		name       string
		args       []string
		wantAction string
		wantBody   string
		wantOut    string
	}{
		{
			name:       "local-keys create",
			args:       []string{"local-keys", "create", "parity-app", "development", "parity-local-key", "--json"},
			wantAction: "envkey/client/CREATE_LOCAL_KEY",
			wantBody:   `{"appId":"a1","environmentId":"e1","name":"parity-local-key"}`,
			wantOut:    `"localKey":"idpart-enckey","id":"lk1","appId":"a1"`,
		},
		{
			name:       "servers create",
			args:       []string{"servers", "create", "parity-app", "development", "parity-server", "--json"},
			wantAction: "envkey/client/CREATE_SERVER",
			wantBody:   `{"appId":"a1","environmentId":"e1","name":"parity-server"}`,
			wantOut:    `"serverKey":"idpart-enckey","id":"s1","appId":"a1"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			*actions = nil
			stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), tc.args...)
			if code != 0 {
				t.Fatalf("exit %d, stderr: %s", code, stderr)
			}
			if len(*actions) < 2 {
				t.Fatalf("want action + CLEAR_GENERATED_ENVKEY, got %+v", *actions)
			}
			if (*actions)[0].Type != tc.wantAction {
				t.Fatalf("action %q, want %q", (*actions)[0].Type, tc.wantAction)
			}
			if got := payloadJSON(t, (*actions)[0].Payload); got != tc.wantBody {
				t.Fatalf("payload %s, want %s", got, tc.wantBody)
			}
			if (*actions)[1].Type != "envkey/client/CLEAR_GENERATED_ENVKEY" {
				t.Fatalf("second action %q", (*actions)[1].Type)
			}
			if got := payloadJSON(t, (*actions)[1].Payload); !strings.Contains(got, `"keyableParentId":"`) {
				t.Fatalf("clear payload %s", got)
			}
			if !strings.Contains(stdout, tc.wantOut) {
				t.Fatalf("stdout %s, want substring %s", stdout, tc.wantOut)
			}
		})
	}
}

func TestHostsResyncFailoverErrorPath(t *testing.T) {
	state := remainingState()
	auth := state["orgUserAccounts"].(map[string]any)["u1"].(map[string]any)
	auth["hostType"] = "self-hosted"
	auth["deploymentTag"] = "fa1afe1"
	srv, actions := writeFakeCore(t, state, nil, func(actionType string) string {
		if actionType == "envkey/api/SELF_HOSTED_RESYNC_FAILOVER" {
			return "No handler matched the API action type"
		}
		return ""
	})
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "hosts", "resync-failover", "--account", "parity-owner@parity.local")
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if stdout != "Resyncing failover...\n" {
		t.Fatalf("stdout %q", stdout)
	}
	if !strings.Contains(stderr, "Resync failed.\nNo handler matched the API action type") {
		t.Fatalf("stderr %q", stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/SELF_HOSTED_RESYNC_FAILOVER" {
		t.Fatalf("actions %+v", *actions)
	}
}

func TestCliKeysCreateLicenseLimit(t *testing.T) {
	srv, actions := writeFakeCore(t, remainingState(), nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "cli-keys", "create", "parity-cli-key", "Basic User")
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if stdout != "" {
		t.Fatalf("stdout %q, want empty", stdout)
	}
	if !strings.Contains(stderr, "Your org has reached its limit of -1 devices.\nTo generate more CLI keys, upgrade your org's license.") {
		t.Fatalf("stderr %q", stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("license check must not dispatch: %+v", *actions)
	}
}

func TestInitAttachAppWritesArtifact(t *testing.T) {
	dir := t.TempDir()
	cfg := tempConfig(t)
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })

	srv, _ := writeFakeCore(t, remainingState(), nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, cfg, "init", "parity-app", "--json", "--account", "parity-owner@parity.local")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if stdout != `{"ok":true}`+"\n" {
		t.Fatalf("stdout %q", stdout)
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".envkey"))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"appId":"a1","orgId":"o1"}` {
		t.Fatalf(".envkey = %q", raw)
	}
}

func TestVersionsListJSONAndChangesetFetch(t *testing.T) {
	state := remainingState()
	state["changesetsFetchedAt"] = map[string]any{}
	state["changesets"] = map[string]any{
		"e1": map[string]any{
			"key": "k",
			"changesets": []any{
				map[string]any{
					"id": "c1", "createdAt": 10, "createdById": "u1",
					"message": "parity seed commit",
					"actions": []any{
						map[string]any{"type": "envkey/client/CREATE_ENTRY", "meta": map[string]any{
							"envParentId": "a1", "environmentId": "e1", "entryKeys": []string{"PARITY_KEY1", "PARITY_KEY2"},
						}},
						map[string]any{"type": "envkey/client/CREATE_ENTRY", "meta": map[string]any{
							"envParentId": "a1", "environmentId": "e1", "entryKeys": []string{"PARITY_KEY3"},
						}},
					},
				},
				map[string]any{
					"id": "c2", "createdAt": 20, "createdById": "u1",
					"actions": []any{
						map[string]any{"type": "envkey/client/CREATE_ENTRY", "meta": map[string]any{
							"envParentId": "a1", "environmentId": "e1", "entryKeys": []string{"PARITY_NEW_KEY"},
						}},
					},
				},
			},
		},
	}
	// envsOrLocalsUpdatedAt drives changesetsNeedFetch.
	graph := state["graph"].(map[string]any)
	graph["a1"].(map[string]any)["envsOrLocalsUpdatedAt"] = 5

	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "versions", "list", "parity-app", "development", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	want := `{"ok":true,"versions":[{"version":1,"entryKeys":["PARITY_KEY1","PARITY_KEY2","PARITY_KEY3"],"message":"parity seed commit"},{"version":2,"entryKeys":["PARITY_NEW_KEY"]}]}` + "\n"
	if stdout != want {
		t.Fatalf("stdout\n%s\nwant\n%s", stdout, want)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/FETCH_ENVS" {
		t.Fatalf("actions %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"byEnvParentId":{"a1":{"changesets":true}}}` {
		t.Fatalf("fetch payload %s", got)
	}
}

func TestCompletionCheck(t *testing.T) {
	dir := t.TempDir()
	profile := filepath.Join(dir, "profile")
	if err := os.WriteFile(profile, []byte("# empty\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv, _ := writeFakeCore(t, remainingState(), nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "completion", "check", "--profile", profile)
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if !strings.HasSuffix(stdout, "Using "+profile+"\nEnvKey CLI completion does NOT appear to be installed\n") {
		t.Fatalf("stdout %q", stdout)
	}
}

func TestRemainingErrorPaths(t *testing.T) {
	state := remainingState()
	graph := state["graph"].(map[string]any)
	graph["s1"] = map[string]any{
		"type": "server", "id": "s1", "name": "existing-server",
		"appId": "a1", "environmentId": "e1", "createdAt": 1,
	}
	srv, _ := writeFakeCore(t, state, nil, nil)

	cases := []struct {
		name       string
		args       []string
		wantCode   int
		wantOut    string
		wantPrefix string
		wantErr    string
	}{
		{
			name:     "local-keys unknown environment",
			args:     []string{"local-keys", "create", "parity-app", "nope-env", "key"},
			wantCode: 1,
			wantErr:  "Environment not found",
		},
		{
			name:     "local-keys missing key name in auto",
			args:     []string{"local-keys", "create", "parity-app", "development", "--json"},
			wantCode: 1,
			wantOut:  `{"ok":false,"error":"Must provide a key name in auto mode as the third positional argument after the app and environment."}` + "\n",
		},
		{
			name:     "servers duplicate name",
			args:     []string{"servers", "create", "parity-app", "development", "existing-server"},
			wantCode: 1,
			wantErr:  "A server already exists with that name for the app.",
		},
		{
			name:     "local-keys unknown app is a silent prompt failure in auto",
			args:     []string{"local-keys", "list", "nope", "--json"},
			wantCode: 1,
			wantOut:  "",
		},
		{
			name:     "servers unknown app is a silent prompt failure in auto",
			args:     []string{"servers", "list", "nope", "--json"},
			wantCode: 1,
			wantOut:  "",
		},
		{
			name:     "versions invalid environment",
			args:     []string{"versions", "list", "parity-app", "nope", "--json"},
			wantCode: 1,
			wantOut:  `{"ok":false,"error":"Invalid environment"}` + "\n",
		},
		{
			name:     "show alias unknown app is a silent prompt failure in auto",
			args:     []string{"show", "nope", "development", "--json"},
			wantCode: 1,
			wantOut:  "",
		},
		{
			name:     "envs show unknown app is a silent prompt failure in auto",
			args:     []string{"envs", "show", "nope", "development", "--json"},
			wantCode: 1,
			wantOut:  "",
		},
		{
			name:     "envs list unknown app is a silent prompt failure in auto",
			args:     []string{"envs", "list", "nope", "--json"},
			wantCode: 1,
			wantOut:  "",
		},
		{
			name:       "completion unsupported action",
			args:       []string{"completion", "install"},
			wantCode:   1,
			wantPrefix: "Using ",
			wantErr:    "completion install is not supported in this build (port pending)",
		},
		{
			name:     "init unknown app is a silent prompt failure in auto",
			args:     []string{"init", "nope", "--json", "--account", "parity-owner@parity.local"},
			wantCode: 1,
			wantOut:  "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), tc.args...)
			if code != tc.wantCode {
				t.Fatalf("exit %d, want %d (stderr %q)", code, tc.wantCode, stderr)
			}
			if tc.wantPrefix != "" {
				if !strings.HasPrefix(stdout, "Warning! Installing bash completion") || !strings.Contains(stdout, tc.wantPrefix) {
					t.Fatalf("stdout %q, want prefix %q", stdout, tc.wantPrefix)
				}
			} else if stdout != tc.wantOut {
				t.Fatalf("stdout %q, want %q", stdout, tc.wantOut)
			}
			if tc.wantErr != "" && !strings.Contains(stderr, tc.wantErr) {
				t.Fatalf("stderr %q, want substring %q", stderr, tc.wantErr)
			}
		})
	}
}

// TestVersionsBranchResolutionAndPermission pins the lib/args.ts
// selectPrereqsForVersionCommands branch path: --branch must resolve, the
// chosen sub is the first sub under the matched parent, and envTest
// (canReadEnv) is applied in both the branch and the regular path.
func TestVersionsBranchResolutionAndPermission(t *testing.T) {
	state := remainingState()
	graph := state["graph"].(map[string]any)
	graph["e2"] = map[string]any{
		"type": "environment", "id": "e2", "envParentId": "a1",
		"environmentRoleId": "er1", "isSub": true,
		"parentEnvironmentId": "e1", "subName": "parity-branch", "createdAt": 4,
	}
	srv, _ := writeFakeCore(t, state, nil, nil)

	cases := []struct {
		name     string
		args     []string
		wantCode int
		wantOut  string
	}{
		{
			name:     "nonexistent branch",
			args:     []string{"versions", "list", "parity-app", "development", "--branch", "nope", "--json"},
			wantCode: 1,
			wantOut:  `{"ok":false,"error":"The branch does not exist, or it did not match the parent environment for the app."}` + "\n",
		},
		{
			name:     "branch resolves",
			args:     []string{"versions", "list", "parity-app", "development", "--branch", "parity-branch", "--json"},
			wantCode: 0,
			wantOut:  `{"ok":true}` + "\n",
		},
		{
			name:     "branch read permission denied",
			args:     []string{"versions", "list", "parity-app", "development", "--branch", "parity-branch", "--json", "--account", "parity-basic@parity.local"},
			wantCode: 1,
			wantOut:  `{"ok":false,"error":"You lack permission to perform the action for that environment."}` + "\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), tc.args...)
			if code != tc.wantCode {
				t.Fatalf("exit %d, want %d (stderr %q)", code, tc.wantCode, stderr)
			}
			if stdout != tc.wantOut {
				t.Fatalf("stdout %q, want %q", stdout, tc.wantOut)
			}
		})
	}
}

// TestCliKeysCreateSuccess covers the CREATE_CLI_USER dispatch and the
// success output shape (the community license blocks this path in the corpus,
// so it is unit-pinned here with a permissive synthetic license).
func TestCliKeysCreateSuccess(t *testing.T) {
	state := remainingState()
	graph := state["graph"].(map[string]any)
	graph["license"].(map[string]any)["maxDevices"] = 10
	state["graphUpdatedAt"] = 100
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		if actionType != "envkey/client/CREATE_CLI_USER" {
			return
		}
		graph["cli1"] = map[string]any{
			"type": "cliUser", "id": "cli1", "name": "parity-cli-key",
			"orgRoleId": "r2", "createdAt": 100,
		}
		state["generatedCliUsers"] = []any{map[string]any{"cliKey": "abcd1234"}}
	}, nil)

	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"cli-keys", "create", "parity-cli-key", "Basic User", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/CREATE_CLI_USER" {
		t.Fatalf("actions %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"name":"parity-cli-key","orgRoleId":"r2"}` {
		t.Fatalf("payload %s", got)
	}
	want := `{"ok":true,"cliKey":"abcd1234","id":"cli1","roleId":"r2"}` + "\n"
	if stdout != want {
		t.Fatalf("stdout %q, want %q", stdout, want)
	}
}
