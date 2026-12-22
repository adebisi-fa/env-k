package cmd

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// appState extends writeState with a cli user, an app grant, a team grant and
// the app roles the revoke/update commands manage.
func appState() map[string]any {
	state := writeState()
	graph := state["graph"].(map[string]any)
	graph["cu1"] = map[string]any{
		"type": "cliUser", "id": "cu1", "name": "deploy-bot",
		"orgRoleId": "r2", "creatorId": "u1",
	}
	graph["t1"] = map[string]any{
		"type": "group", "id": "t1", "name": "Backend", "objectType": "orgUser",
	}
	graph["aug1"] = map[string]any{
		"type": "appUserGroup", "id": "aug1", "appId": "a1", "groupId": "t1",
		"appRoleId": "arDev", "createdAt": 1,
	}
	graph["aug_u1"] = map[string]any{
		"type": "appUserGrant", "id": "aug_u1", "appId": "a1", "userId": "u1",
		"appRoleId": "arDev", "createdAt": 1,
	}
	graph["aug_u2"] = map[string]any{
		"type": "appUserGrant", "id": "aug_u2", "appId": "a1", "userId": "u2",
		"appRoleId": "arDev", "createdAt": 2,
	}
	graph["aug_cu1"] = map[string]any{
		"type": "appUserGrant", "id": "aug_cu1", "appId": "a1", "userId": "cu1",
		"appRoleId": "arDev", "createdAt": 3,
	}
	return state
}

func TestAppsDeleteDispatch(t *testing.T) {
	state := appState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "apps", "delete", "parity-app", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stderr %q)", code, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/DELETE_APP" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"id":"a1"}` {
		t.Fatalf("payload = %s", got)
	}
	if stdout != "{\"ok\":true}\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestAppsDeletePermissionAndFailure(t *testing.T) {
	// u2 is a Basic User without apps_delete.
	state := appState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, _, code := runWithFakeCore(t, srv.URL, tempConfig(t), "apps", "delete", "parity-app", "--json", "--account", "parity-basic@parity.local")
	if code != 1 || len(*actions) != 0 {
		t.Fatalf("permission: exit %d actions %+v stdout %q", code, *actions, stdout)
	}
	if !strings.Contains(stdout, "You don't have permission to delete the app.") {
		t.Fatalf("stdout = %q", stdout)
	}

	state = appState()
	srv, _ = writeFakeCore(t, state, nil, func(actionType string) string {
		if actionType == "envkey/api/DELETE_APP" {
			return "boom"
		}
		return ""
	})
	// The default account must be an owner for the delete to reach the action.
	state["defaultAccountId"] = "u1"
	stdout, _, code = runWithFakeCore(t, srv.URL, tempConfig(t), "apps", "delete", "parity-app", "--json")
	if code != 1 || !strings.Contains(stdout, "Deleting the app failed.\\nboom") {
		t.Fatalf("failure: exit %d stdout %q", code, stdout)
	}
}

func TestAppsDeleteNoDeletableApps(t *testing.T) {
	state := appState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, _, code := runWithFakeCore(t, srv.URL, tempConfig(t), "apps", "delete", "--json", "--account", "parity-basic@parity.local")
	if code != 1 || len(*actions) != 0 {
		t.Fatalf("exit %d actions %+v stdout %q", code, *actions, stdout)
	}
	if !strings.Contains(stdout, "There are no apps available for you to delete.") {
		t.Fatalf("stdout %q", stdout)
	}
}

func TestAppsDeletePromptConfirmation(t *testing.T) {
	state := appState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	_, stderr, code := runWithPrompt(t, srv.URL, tempConfig(t),
		&scriptedPrompter{answers: []string{"y"}}, "apps", "delete", "parity-app")
	if code != 0 {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/DELETE_APP" {
		t.Fatalf("actions = %+v", *actions)
	}
}

func TestAppsCliKeys(t *testing.T) {
	srv, actions := writeFakeCore(t, appState(), nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "apps", "cli-keys", "parity-app", "--json")
	if code != 0 {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("actions = %+v", *actions)
	}
	var out struct {
		OK       bool `json:"ok"`
		CLIUsers []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			AppRoleID   string `json:"appRoleId"`
			AppRoleName string `json:"appRoleName"`
		} `json:"cliUsers"`
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || len(out.CLIUsers) != 1 {
		t.Fatalf("out = %+v (%q)", out, stdout)
	}
	user := out.CLIUsers[0]
	if user.ID != "cu1" || user.Name != "deploy-bot" || user.AppRoleID != "arDev" || user.AppRoleName != "Developer" {
		t.Fatalf("cli user = %+v", user)
	}
}

func TestAppsRevokeAccess(t *testing.T) {
	state := appState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, _, code := runWithFakeCore(t, srv.URL, tempConfig(t), "apps", "revoke-access", "parity-app", "parity-basic@parity.local", "--json")
	if code != 0 {
		t.Fatalf("exit %d stdout %q", code, stdout)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/REMOVE_APP_ACCESS" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"id":"aug_u2"}` {
		t.Fatalf("payload = %s", got)
	}

	state = appState()
	srv, actions = writeFakeCore(t, state, nil, nil)
	stdout, _, code = runWithFakeCore(t, srv.URL, tempConfig(t), "apps", "revoke-access", "parity-app", "Backend", "--json")
	if code != 0 {
		t.Fatalf("team exit %d stdout %q", code, stdout)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/DELETE_APP_USER_GROUP" {
		t.Fatalf("team actions = %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"id":"aug1"}` {
		t.Fatalf("team payload = %s", got)
	}
}

func TestAppsUpdateAccess(t *testing.T) {
	srv, actions := writeFakeCore(t, appState(), nil, nil)
	stdout, _, code := runWithFakeCore(t, srv.URL, tempConfig(t), "apps", "update-access", "parity-app", "parity-basic@parity.local", "Developer", "--json")
	if code != 0 {
		t.Fatalf("exit %d stdout %q", code, stdout)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/GRANT_APPS_ACCESS" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `[{"appId":"a1","appRoleId":"arDev","userId":"u2"}]` {
		t.Fatalf("payload = %s", got)
	}
	for _, want := range []string{`"id":"new-id"`, `"appId":"a1"`, `"appRoleId":"arDev"`, `"appRoleName":"Developer"`, `"userId":"u2"`} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("stdout %q missing %s", stdout, want)
		}
	}
}

func duplicateState() map[string]any {
	state := appState()
	graph := state["graph"].(map[string]any)
	graph["er2"] = map[string]any{
		"type": "environmentRole", "id": "er2", "name": "Staging",
		"isDefault": true, "defaultName": "Staging", "orderIndex": 1, "defaultAllApps": true,
	}
	graph["e2"] = map[string]any{
		"type": "environment", "id": "e2", "envParentId": "a1",
		"environmentRoleId": "er2", "createdAt": 4,
	}
	graph["e3"] = map[string]any{
		"type": "environment", "id": "e3", "envParentId": "a1",
		"environmentRoleId": "er1", "isSub": true, "subName": "feature",
		"parentEnvironmentId": "e1", "createdAt": 5,
	}
	graph["a1"].(map[string]any)["envsOrLocalsUpdatedAt"] = 1
	state["envsFetchedAt"] = map[string]any{"a1": 1}
	state["envs"] = map[string]any{
		"e1||env": map[string]any{"key": "k", "env": map[string]any{
			"FOO": map[string]any{"val": "bar"},
		}},
		"e1||meta":     map[string]any{"key": "k", "env": map[string]any{"variables": map[string]any{}}},
		"e1||inherits": map[string]any{"key": "k", "env": map[string]any{"inherits": map[string]any{}}},
	}
	return state
}

func TestAppsDuplicateFlow(t *testing.T) {
	state := duplicateState()
	var copiedVars []string
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		graph := state["graph"].(map[string]any)
		switch actionType {
		case "envkey/client/CREATE_APP":
			fields := payload.(map[string]any)
			graph["a2"] = map[string]any{
				"type": "app", "id": "a2", "name": fields["name"], "createdAt": 10,
			}
			graph["e4"] = map[string]any{
				"type": "environment", "id": "e4", "envParentId": "a2",
				"environmentRoleId": "er1", "createdAt": 11,
			}
			graph["e5"] = map[string]any{
				"type": "environment", "id": "e5", "envParentId": "a2",
				"environmentRoleId": "er2", "createdAt": 12,
			}
		case "envkey/api/CREATE_ENVIRONMENT":
			fields := payload.(map[string]any)
			graph["e6"] = map[string]any{
				"type": "environment", "id": "e6", "envParentId": fields["envParentId"],
				"environmentRoleId": fields["environmentRoleId"], "isSub": fields["isSub"],
				"subName": fields["subName"], "parentEnvironmentId": fields["parentEnvironmentId"],
				"createdAt": 13,
			}
		case "envkey/client/UPDATE_ENTRY_VAL":
			fields := payload.(map[string]any)
			copiedVars = append(copiedVars, fields["environmentId"].(string)+":"+fields["entryKey"].(string))
		}
	}, nil)

	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "apps", "duplicate", "parity-app", "--json")
	if code != 0 {
		t.Fatalf("exit %d stderr %q stdout %q", code, stderr, stdout)
	}
	var types []string
	for _, action := range *actions {
		types = append(types, action.Type)
	}
	joined := strings.Join(types, ",")
	if !strings.HasPrefix(joined, "envkey/client/CREATE_APP,envkey/api/CREATE_ENVIRONMENT,envkey/client/COMMIT_ENVS") {
		t.Fatalf("action order = %s", joined)
	}
	if !strings.HasSuffix(joined, "envkey/client/COMMIT_ENVS") {
		t.Fatalf("action order = %s", joined)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); !strings.Contains(got, `"name":"parity-app (copy)"`) {
		t.Fatalf("create payload = %s", got)
	}
	if got := payloadJSON(t, (*actions)[1].Payload); got != `{"envParentId":"a2","environmentRoleId":"er1","isSub":true,"parentEnvironmentId":"e4","subName":"feature"}` {
		t.Fatalf("branch payload = %s", got)
	}
	if got := payloadJSON(t, (*actions)[2].Payload); got != `{"initEnvs":true,"pendingEnvironmentIds":["e6"]}` {
		t.Fatalf("init payload = %s", got)
	}
	if len(copiedVars) != 1 || copiedVars[0] != "e4:FOO" {
		t.Fatalf("copied vars = %+v", copiedVars)
	}
	if got := payloadJSON(t, (*actions)[3].Payload); !strings.Contains(got, `"update":{"val":"bar"}`) {
		t.Fatalf("update payload = %s", got)
	}
	if stdout != "{\"ok\":true,\"appId\":\"a2\"}\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestAppsCreateAutoModeNeedsName(t *testing.T) {
	srv, actions := writeFakeCore(t, appState(), nil, nil)
	stdout, _, code := runWithFakeCore(t, srv.URL, tempConfig(t), "apps", "create", "--json")
	if code != 1 || len(*actions) != 0 || stdout != "" {
		t.Fatalf("exit %d actions %+v stdout %q", code, *actions, stdout)
	}
}

func TestAppsCreatePromptPath(t *testing.T) {
	state := appState()
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		if actionType == "envkey/client/CREATE_APP" {
			fields := payload.(map[string]any)
			state["graph"].(map[string]any)["a2"] = map[string]any{
				"type": "app", "id": "a2", "name": fields["name"], "createdAt": 20,
			}
		}
	}, nil)
	stdout, stderr, code := runWithPrompt(t, srv.URL, tempConfig(t),
		&scriptedPrompter{answers: []string{"new-app", ""}}, "apps", "create")
	if code != 0 {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/CREATE_APP" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"name":"new-app","settings":{}}` {
		t.Fatalf("payload = %s", got)
	}
	if !strings.Contains(stdout, "App created.") {
		t.Fatalf("stdout %q", stdout)
	}
}

func TestAppsCurrentDetectsDotenvkey(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".envkey"), []byte(`{"orgId":"o1","appId":"a1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := tempConfig(t)
	appxChdir(t, dir)
	srv, _ := writeFakeCore(t, appState(), nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, cfg, "apps", "current", "--json")
	if code != 0 {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	dotenvPath, err := json.Marshal(filepath.Join(dir, ".envkey"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"accountId":"u1"`, `"appId":"a1"`, `"appName":"parity-app"`,
		`"orgName":"Parity Org"`, `"dotenvkeyFile":` + string(dotenvPath),
		`"envkeyFromEnvironment":false`,
	} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("stdout %q missing %s", stdout, want)
		}
	}
}

func TestAppsCurrentShortFromEnvironment(t *testing.T) {
	hash := sha256.Sum256([]byte("idpart"))
	state := map[string]any{
		"locked": false, "defaultAccountId": "u1",
		"orgUserAccounts": map[string]any{
			"u1": map[string]any{
				"type": "clientUserAuth", "token": "session", "userId": "u1",
				"orgId": "o1", "orgName": "Parity Org", "email": "a@b.c",
				"privkey": map[string]any{"keys": map[string]any{}},
			},
		},
		"graph": map[string]any{
			"a1": map[string]any{"type": "app", "id": "a1", "name": "parity-app"},
			"g1": map[string]any{
				"type": "generatedEnvkey", "id": "g1", "appId": "a1",
				"environmentId": "e1", "envkeyIdPartHash": hex.EncodeToString(hash[:]),
			},
		},
	}
	t.Setenv("ENVKEY", "idpart-encryption-key")
	srv, _ := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "apps", "current", "--short", "--json")
	if code != 0 {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	for _, want := range []string{
		`"appId":"a1"`, `"appName":"parity-app"`, `"foundEnvkey":"idpart-encryption-key"`,
		`"envkeyFromEnvironment":true`, `"environmentId":"e1"`,
	} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("stdout %q missing %s", stdout, want)
		}
	}
}

func TestAppsAccessCommandsUseDetectedAppShuffle(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".envkey"), []byte(`{"orgId":"o1","appId":"a1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := tempConfig(t)
	appxChdir(t, dir)

	state := appState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, _, code := runWithFakeCore(t, srv.URL, cfg, "apps", "revoke-access", "parity-basic@parity.local", "--json")
	if code != 0 {
		t.Fatalf("revoke exit %d stdout %q", code, stdout)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/REMOVE_APP_ACCESS" {
		t.Fatalf("revoke actions = %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"id":"aug_u2"}` {
		t.Fatalf("revoke payload = %s", got)
	}

	state = appState()
	srv, actions = writeFakeCore(t, state, nil, nil)
	stdout, _, code = runWithFakeCore(t, srv.URL, cfg, "apps", "update-access", "parity-basic@parity.local", "Developer", "--json")
	if code != 0 {
		t.Fatalf("update exit %d stdout %q", code, stdout)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `[{"appId":"a1","appRoleId":"arDev","userId":"u2"}]` {
		t.Fatalf("update payload = %s", got)
	}
}
