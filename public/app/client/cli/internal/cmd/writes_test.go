package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
)

type recordedAction struct {
	Type    string
	Payload any
}

// writeFakeCore serves /state and records /action dispatches. onAction may
// mutate state to simulate a successful server change; failAction returns a
// failure result for a given action type.
func writeFakeCore(t *testing.T, state map[string]any, onAction func(actionType string, payload any), failAction func(actionType string) string) (*httptest.Server, *[]recordedAction) {
	t.Helper()
	actions := []recordedAction{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/alive":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"cliVersion":"2.5.0"}`))
		case "/state":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(state)
		case "/action":
			var req struct {
				Action struct {
					Type    string `json:"type"`
					Payload any    `json:"payload"`
				} `json:"action"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			actions = append(actions, recordedAction{Type: req.Action.Type, Payload: req.Action.Payload})
			if onAction != nil {
				onAction(req.Action.Type, req.Action.Payload)
			}
			w.Header().Set("Content-Type", "application/json")
			if failAction != nil {
				if reason := failAction(req.Action.Type); reason != "" {
					_ = json.NewEncoder(w).Encode(map[string]any{
						"success": false,
						"resultAction": map[string]any{
							"payload": map[string]any{"errorReason": reason},
						},
					})
					return
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success":      true,
				"resultAction": map[string]any{"id": "new-id"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &actions
}

func writeState() map[string]any {
	return map[string]any{
		"locked":           false,
		"defaultAccountId": "u1",
		"orgUserAccounts": map[string]any{
			"u1": map[string]any{
				"type": "clientUserAuth", "token": "session", "userId": "u1",
				"orgId": "o1", "orgName": "Parity Org", "email": "parity-owner@parity.local",
				"deviceName": "parity-device", "hostUrl": "localhost",
				"privkey": map[string]any{"keys": map[string]any{}},
			},
			"u2": map[string]any{
				"type": "clientUserAuth", "token": "session", "userId": "u2",
				"orgId": "o1", "orgName": "Parity Org", "email": "parity-basic@parity.local",
				"deviceName": "parity-device", "hostUrl": "localhost",
				"privkey": map[string]any{"keys": map[string]any{}},
			},
		},
		"graphUpdatedAt": 1,
		"graph": map[string]any{
			"o1": map[string]any{"type": "org", "id": "o1", "name": "Parity Org", "settings": map[string]any{}},
			"u1": map[string]any{"type": "orgUser", "id": "u1", "orgRoleId": "r1", "email": "parity-owner@parity.local", "firstName": "Parity", "lastName": "Owner"},
			"u2": map[string]any{"type": "orgUser", "id": "u2", "orgRoleId": "r2", "email": "parity-basic@parity.local", "firstName": "Parity", "lastName": "Basic"},
			"r1": map[string]any{
				"type": "orgRole", "id": "r1", "name": "Org Owner", "isDefault": true,
				"defaultName": "Org Owner", "autoAppRoleId": "ar1", "canHaveCliUsers": true,
			},
			"r2": map[string]any{
				"type": "orgRole", "id": "r2", "name": "Basic User", "isDefault": true,
				"defaultName": "Basic User", "canHaveCliUsers": true,
			},
			"ar1": map[string]any{
				"type": "appRole", "id": "ar1", "name": "Org Owner", "isDefault": true,
				"defaultName": "Org Owner", "hasFullEnvironmentPermissions": true,
				"defaultAllApps": true, "canManageAppRoleIds": []string{"arDev"},
			},
			"arDev": map[string]any{
				"type": "appRole", "id": "arDev", "name": "Developer", "isDefault": true,
				"defaultName": "Developer", "defaultAllApps": true,
				"description": "Can view or update development and staging environments.",
			},
			"a1":  map[string]any{"type": "app", "id": "a1", "name": "parity-app", "createdAt": 1},
			"b1":  map[string]any{"type": "block", "id": "b1", "name": "parity-block", "createdAt": 2},
			"er1": map[string]any{"type": "environmentRole", "id": "er1", "name": "Development", "isDefault": true, "defaultName": "Development", "orderIndex": 0, "defaultAllApps": true},
			"e1":  map[string]any{"type": "environment", "id": "e1", "envParentId": "a1", "environmentRoleId": "er1", "createdAt": 3},
		},
		"envs":          map[string]any{},
		"envsFetchedAt": map[string]any{},
	}
}

func graphAdd(state map[string]any, id, actionType string, payload any) {
	graph := state["graph"].(map[string]any)
	fields, _ := payload.(map[string]any)
	name, _ := fields["name"].(string)
	obj := map[string]any{"id": id, "createdAt": 100}
	switch actionType {
	case "envkey/client/CREATE_APP":
		obj["type"] = "app"
	case "envkey/client/CREATE_BLOCK":
		obj["type"] = "block"
	case "envkey/api/CREATE_GROUP":
		obj["type"] = "group"
		obj["objectType"] = "orgUser"
	case "envkey/api/CREATE_ENVIRONMENT":
		obj["type"] = "environment"
		obj["envParentId"] = fields["envParentId"]
		obj["environmentRoleId"] = fields["environmentRoleId"]
		obj["parentEnvironmentId"] = fields["parentEnvironmentId"]
		obj["isSub"] = true
		obj["subName"] = fields["subName"]
		name = ""
	}
	if name != "" {
		obj["name"] = name
	}
	graph[id] = obj
}

func payloadJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestWriteActionPayloads(t *testing.T) {
	dir := t.TempDir()
	importFile := filepath.Join(dir, "import.env")
	if err := os.WriteFile(importFile, []byte("IMPORTED_KEY=imported-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name       string
		args       []string
		wantAction string
		wantBody   string
		wantOut    string
	}{
		{
			name:       "apps create with dir",
			args:       []string{"apps", "create", "parity-app-two", "--dir", "/tmp/app-two"},
			wantAction: "envkey/client/CREATE_APP",
			wantBody:   `{"name":"parity-app-two","path":"/tmp/app-two","settings":{}}`,
			wantOut:    "App created.",
		},
		{
			name:       "blocks create",
			args:       []string{"blocks", "create", "parity-block-two"},
			wantAction: "envkey/client/CREATE_BLOCK",
			wantBody:   `{"name":"parity-block-two","settings":{}}`,
			wantOut:    "Block created.",
		},
		{
			name:       "branch create is an API action",
			args:       []string{"branch", "create", "parity-app", "development", "parity-branch"},
			wantAction: "envkey/api/CREATE_ENVIRONMENT",
			wantBody:   `{"envParentId":"a1","environmentRoleId":"er1","isSub":true,"parentEnvironmentId":"e1","subName":"parity-branch"}`,
			wantOut:    "Branch parity-branch was created!",
		},
		{
			name:       "envs set val",
			args:       []string{"envs", "set", "parity-app", "development", "PARITY_NEW_KEY=parity-new-value"},
			wantAction: "envkey/client/UPDATE_ENTRY_VAL",
			wantBody:   `{"entryKey":"PARITY_NEW_KEY","envParentId":"a1","environmentId":"e1","update":{"val":"parity-new-value"}}`,
			wantOut:    "Environment: Development",
		},
		{
			name:       "envs set empty",
			args:       []string{"envs", "set", "parity-app", "development", "--empty", "EMPTY_KEY"},
			wantAction: "envkey/client/UPDATE_ENTRY_VAL",
			wantBody:   `{"entryKey":"EMPTY_KEY","envParentId":"a1","environmentId":"e1","update":{"isEmpty":true,"val":""}}`,
			wantOut:    "Environment: Development",
		},
		{
			name:       "envs set remove",
			args:       []string{"envs", "set", "parity-app", "development", "--remove", "OLD_KEY"},
			wantAction: "envkey/client/UPDATE_ENTRY_VAL",
			wantBody:   `{"entryKey":"OLD_KEY","envParentId":"a1","environmentId":"e1","update":{"isUndefined":true}}`,
			wantOut:    "Environment: Development",
		},
		{
			name:       "envs import",
			args:       []string{"envs", "import", "parity-app", "development", importFile},
			wantAction: "envkey/client/IMPORT_ENVIRONMENT",
			wantBody:   `{"envParentId":"a1","environmentId":"e1","parsed":{"IMPORTED_KEY":"imported-value"}}`,
			wantOut:    "Successfully imported IMPORTED_KEY to parity-app (Development)",
		},
		{
			name:       "envs export",
			args:       []string{"envs", "export", "parity-app", "development", "/tmp/export.json"},
			wantAction: "envkey/client/EXPORT_ENVIRONMENT",
			wantBody:   `{"envParentId":"a1","environmentId":"e1","filePath":"/tmp/export.json","format":"json"}`,
			wantOut:    "Successfully wrote parity-app (Development) to /tmp/export.json",
		},
		{
			name:       "apps grant-access",
			args:       []string{"apps", "grant-access", "parity-app", "parity-basic@parity.local", "Developer", "--json"},
			wantAction: "envkey/client/GRANT_APPS_ACCESS",
			wantBody:   `[{"appId":"a1","appRoleId":"arDev","userId":"u2"}]`,
			wantOut:    `"appRoleName":"Developer"`,
		},
		{
			name:       "teams create",
			args:       []string{"teams", "create", "parity-team-two"},
			wantAction: "envkey/api/CREATE_GROUP",
			wantBody:   `{"name":"parity-team-two","objectType":"orgUser"}`,
			wantOut:    "Team created.",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := writeState()
			srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
				graphAdd(state, "new-id", actionType, payload)
			}, nil)
			stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), tc.args...)
			if code != 0 {
				t.Fatalf("exit = %d, want 0 (stdout %q stderr %q)", code, stdout, stderr)
			}
			if len(*actions) != 1 {
				t.Fatalf("dispatched %d actions, want 1: %+v", len(*actions), *actions)
			}
			got := (*actions)[0]
			if got.Type != tc.wantAction {
				t.Fatalf("action type = %q, want %q", got.Type, tc.wantAction)
			}
			if body := payloadJSON(t, got.Payload); body != tc.wantBody {
				t.Fatalf("payload = %s\nwant     %s", body, tc.wantBody)
			}
			if !strings.Contains(stdout, tc.wantOut) {
				t.Fatalf("stdout does not contain %q: %q", tc.wantOut, stdout)
			}
			if stderr != "" {
				t.Fatalf("unexpected stderr: %q", stderr)
			}
		})
	}
}

func TestEnvsCommitNoPending(t *testing.T) {
	state := writeState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "envs", "commit", "--json")
	if code != 0 {
		t.Fatalf("exit = %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if stdout != "{\"ok\":true,\"pending\":null}\n" {
		t.Fatalf("stdout = %q", stdout)
	}
	if len(*actions) != 0 {
		t.Fatalf("unexpected dispatch: %+v", *actions)
	}
}

func TestPendingDiffJSONShape(t *testing.T) {
	from := map[string]any{}
	to := map[string]any{"A": map[string]any{"val": "1"}}
	diffs := diffByKey(from, to, nil)
	raw, err := json.Marshal(diffs)
	if err != nil {
		t.Fatal(err)
	}
	// TS sets fromValue: undefined for an added key; JSON.stringify drops it.
	want := `{"A":{"toValue":{"val":"1"}}}`
	if string(raw) != want {
		t.Fatalf("add diff = %s, want %s", raw, want)
	}
	diffs = diffByKey(map[string]any{"B": map[string]any{"val": "2"}}, map[string]any{}, nil)
	raw, err = json.Marshal(diffs)
	if err != nil {
		t.Fatal(err)
	}
	want = `{"B":{"fromValue":{"val":"2"}}}`
	if string(raw) != want {
		t.Fatalf("remove diff = %s, want %s", raw, want)
	}
}

func TestEnvsSetInvalidKVDoesNotPrompt(t *testing.T) {
	state := writeState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "envs", "set", "parity-app", "development", "not-a-kv-pair")
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("invalid kv should dispatch nothing: %+v", *actions)
	}
	if !strings.Contains(stdout, "No values were updated.") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestWriteErrorPaths(t *testing.T) {
	missingFile := filepath.Join(t.TempDir(), "missing.env")
	cases := []struct {
		name       string
		args       []string
		failType   string
		failText   string
		wantError  string
		wantSilent bool
	}{
		{
			name:      "duplicate app name",
			args:      []string{"apps", "create", "parity-app", "--json"},
			wantError: "An app with that name already exists.",
		},
		{
			name:      "no env permission",
			args:      []string{"--account", "parity-basic@parity.local", "envs", "set", "parity-app", "development", "A=1", "--json"},
			wantError: "You don't have permission to modify Development.",
		},
		{
			// TS throws the disabled-prompt error, routed through yargs
			// failFn; its console.log is suppressed in auto mode, so exit 1
			// with empty stdout.
			name:       "unknown environment prompts",
			args:       []string{"envs", "set", "parity-app", "nope-env", "A=1", "--json"},
			wantSilent: true,
		},
		{
			name:       "missing kv prompts",
			args:       []string{"envs", "set", "parity-app", "development", "--json"},
			wantSilent: true,
		},
		{
			name:       "grant-access missing person prompts",
			args:       []string{"apps", "grant-access", "parity-app", "--json"},
			wantSilent: true,
		},
		{
			// A provided-but-invalid parent environment skips the prompt in
			// TS (parentEnvironmentArg ?? prompt) and exits with this message.
			name:      "branch invalid parent environment",
			args:      []string{"branch", "create", "parity-app", "nope-env", "new-branch", "--json"},
			wantError: "Environment nope-env does not exist, or you don't have access.",
		},
		{
			// TS skips the prompt when the app argument is present and exits
			// through the normal auto-mode error path.
			name:      "unknown export app",
			args:      []string{"envs", "export", "nope", "development", "/tmp/x", "--json"},
			wantError: "App not found.",
		},
		{
			name:      "unknown import app",
			args:      []string{"envs", "import", "nope", "development", "/tmp/x", "--json"},
			wantError: "App not found.",
		},
		{
			name:      "missing import file",
			args:      []string{"envs", "import", "parity-app", "development", missingFile, "--json"},
			wantError: "Failed reading environment file.",
		},
		{
			name:      "teams create community gap",
			args:      []string{"teams", "create", "parity-team", "--json"},
			failType:  "envkey/api/CREATE_GROUP",
			failText:  "No handler matched the API action type",
			wantError: "Creating the team parity-team failed.\nNo handler matched the API action type",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := writeState()
			var fail func(string) string
			if tc.failType != "" {
				fail = func(actionType string) string {
					if actionType == tc.failType {
						return tc.failText
					}
					return ""
				}
			}
			srv, _ := writeFakeCore(t, state, nil, fail)
			stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), tc.args...)
			if code != 1 {
				t.Fatalf("exit = %d, want 1 (stdout %q stderr %q)", code, stdout, stderr)
			}
			if tc.wantSilent {
				// yargs failFn in TS: auto mode writes nothing at all.
				if stdout != "" || stderr != "" {
					t.Fatalf("prompt failure must be silent, got stdout %q stderr %q", stdout, stderr)
				}
				return
			}
			var obj struct {
				OK    bool   `json:"ok"`
				Error string `json:"error"`
			}
			if err := json.Unmarshal([]byte(stdout), &obj); err != nil {
				t.Fatalf("auto error is not JSON: %v (%q)", err, stdout)
			}
			if obj.OK || !strings.Contains(obj.Error, tc.wantError) {
				t.Fatalf("error = %q, want contains %q", obj.Error, tc.wantError)
			}
			if stderr != "" {
				t.Fatalf("auto mode wrote stderr: %q", stderr)
			}
		})
	}
}

func TestBlocksListListsInsteadOfCrashing(t *testing.T) {
	// F3 deviation: the frozen 2.5.0 oracle crashed in blocks list; the fixed
	// oracle lists, and so does Go. writeState has one block (parity-block)
	// and no appBlock connection.
	state := writeState()
	srv, _ := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "blocks", "list", "--all", "--json")
	if code != 0 {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "parity-block") {
		t.Fatalf("stdout %q", stdout)
	}
	stdout, stderr, code = runWithFakeCore(t, srv.URL, tempConfig(t), "blocks", "list", "parity-app")
	if code != 0 {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "0 connected blocks.") {
		t.Fatalf("stdout %q", stdout)
	}
}

func TestEnvsOverrideFlagAliasesReachCore(t *testing.T) {
	// Dead core URL: the flags must reach initCore instead of failing as an
	// unported capability.
	const deadCore = "http://127.0.0.1:1"
	cases := [][]string{
		{"envs", "set", "parity-app", "development", "A=1", "--local-override"},
		{"envs", "set", "parity-app", "development", "A=1", "-l"},
		{"envs", "set", "parity-app", "development", "A=1", "--local-overrides"},
		{"envs", "set", "parity-app", "development", "A=1", "--override-user", "someone"},
		{"envs", "set", "parity-app", "development", "A=1", "-u", "someone"},
		{"envs", "set", "parity-app", "development", "A=1", "--override-for-user", "someone"},
		{"envs", "set", "parity-app", "development", "A=1", "--overrides-for-user", "someone"},
		{"envs", "commit", "--local-override"},
		{"envs", "commit", "-l"},
		{"envs", "commit", "--local-overrides"},
		{"envs", "commit", "--override-for-user", "someone"},
		{"envs", "commit", "-u", "someone"},
		{"envs", "commit", "--overrides-for-user", "someone"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			stdout, stderr, code := runWithFakeCore(t, deadCore, tempConfig(t), args...)
			if code != 1 {
				t.Fatalf("%v: exit = %d, want 1 (stdout %q stderr %q)", args, code, stdout, stderr)
			}
			if stdout != "" {
				t.Fatalf("%v: unexpected stdout %q", args, stdout)
			}
			if !strings.Contains(stderr, "core process is not running") {
				t.Fatalf("%v: stderr = %q, want the core-not-running error", args, stderr)
			}
		})
	}
}

func TestNormalizeFilePath(t *testing.T) {
	home, _ := os.UserHomeDir()
	if got := normalizeFilePathForTest("~/x"); got != home+"/x" {
		t.Fatalf("tilde expansion = %q", got)
	}
	if got := normalizeFilePathForTest("/tmp/x"); got != "/tmp/x" {
		t.Fatalf("absolute path changed: %q", got)
	}
}

func normalizeFilePathForTest(path string) string { return coreproc.NormalizeFilePath(path) }
