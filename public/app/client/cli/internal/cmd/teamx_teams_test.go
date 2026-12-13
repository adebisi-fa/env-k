package cmd

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// txTestState extends writeState with the teams, invites, device grants,
// license counters and graph flags the teams/users/devices/org commands read.
func txTestState() map[string]any {
	state := writeState()
	graph := state["graph"].(map[string]any)
	ownerRole := graph["r1"].(map[string]any)
	ownerRole["canInviteAllOrgRoles"] = true
	ownerRole["canManageAllOrgRoles"] = true
	ownerRole["canInviteOrgRoleIds"] = []string{"r2"}
	graph["u1"].(map[string]any)["isCreator"] = true
	graph["u2"].(map[string]any)["inviteAcceptedAt"] = 1
	org := graph["o1"].(map[string]any)
	org["deviceLikeCount"] = 0
	org["activeUserOrInviteCount"] = 2
	org["settings"] = map[string]any{
		"auth": map[string]any{
			"inviteExpirationMs": 1, "deviceGrantExpirationMs": 2,
			"tokenExpirationMs": 3,
		},
		"crypto": map[string]any{
			"requiresPassphrase": false, "requiresLockout": false,
		},
		"envs": map[string]any{"autoCommitLocals": false, "autoCaps": false},
	}
	graph["license"] = map[string]any{
		"type": "license", "id": "license-1", "expiresAt": -1,
		"maxDevices": -1, "maxUsers": -1, "maxServerEnvkeys": -1,
	}
	graph["u3"] = map[string]any{
		"type": "orgUser", "id": "u3", "orgRoleId": "r2",
		"email": "parity-new@parity.local", "firstName": "Parity", "lastName": "New",
	}
	graph["g1"] = map[string]any{
		"type": "group", "id": "g1", "name": "Platform",
		"objectType": "orgUser", "createdAt": 10,
	}
	graph["gm1"] = map[string]any{
		"type": "groupMembership", "id": "gm1", "groupId": "g1",
		"objectId": "u2", "createdAt": 11,
	}
	graph["aug1"] = map[string]any{
		"type": "appUserGroup", "id": "aug1", "appId": "a1",
		"userGroupId": "g1", "appRoleId": "arDev", "createdAt": 12,
	}
	graph["d1"] = map[string]any{
		"type": "orgUserDevice", "id": "d1", "userId": "u1",
		"name": "laptop-one", "createdAt": 100,
	}
	graph["d2"] = map[string]any{
		"type": "orgUserDevice", "id": "d2", "userId": "u1",
		"name": "laptop-two", "createdAt": 101,
	}
	graph["i1"] = map[string]any{
		"type": "invite", "id": "i1", "inviteeId": "u3",
		"invitedByUserId": "u1", "createdAt": 102,
		"expiresAt": 4102444800000,
	}
	graph["dg1"] = map[string]any{
		"type": "deviceGrant", "id": "dg1", "granteeId": "u2",
		"grantedByUserId": "u1", "createdAt": 103,
		"expiresAt": 4102444800000,
	}
	return state
}

func runWithFakeCorePrompt(t *testing.T, coreURL, configDir string, p Prompter, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	t.Setenv("CLI_ENVKEY", "")
	var out, errBuf bytes.Buffer
	code = Run(Options{
		ConfigDir: configDir,
		CoreURL:   coreURL,
		Out:       &out,
		Err:       &errBuf,
		Prompt:    p,
	}, args)
	return out.String(), errBuf.String(), code
}

// txWantError asserts a command failure in either auto mode (JSON on stdout)
// or interactive mode (text on stderr).
func txWantError(t *testing.T, stdout, stderr, want string) {
	t.Helper()
	if strings.Contains(stderr, want) {
		return
	}
	var obj struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout), &obj); err == nil && !obj.OK && strings.Contains(obj.Error, want) {
		return
	}
	t.Fatalf("error %q not found (stdout %q stderr %q)", want, stdout, stderr)
}

func TestTeamsAddMemberDispatch(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		graph := state["graph"].(map[string]any)
		if actionType == "envkey/client/CREATE_GROUP_MEMBERSHIPS" {
			graph["gm2"] = map[string]any{
				"type": "groupMembership", "id": "gm2", "groupId": "g1",
				"objectId": "u3", "createdAt": 20,
			}
		}
	}, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"teams", "add-member", "Platform", "parity-new@parity.local", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/CREATE_GROUP_MEMBERSHIPS" {
		t.Fatalf("actions = %+v", *actions)
	}
	if body := payloadJSON(t, (*actions)[0].Payload); body != `[{"groupId":"g1","objectId":"u3"}]` {
		t.Fatalf("payload = %s", body)
	}
	if stdout != `{"ok":true,"team":"Platform","user":"parity-new@parity.local"}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestTeamsRemoveMemberDispatch(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"teams", "remove-member", "Platform", "parity-basic@parity.local", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/DELETE_GROUP_MEMBERSHIP" {
		t.Fatalf("actions = %+v", *actions)
	}
	if body := payloadJSON(t, (*actions)[0].Payload); body != `{"id":"gm1"}` {
		t.Fatalf("payload = %s", body)
	}
	if stdout != `{"ok":true,"team":"Platform","user":"u2"}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestTeamsDeleteAutoSkipsConfirmation(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"teams", "delete", "Platform", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/DELETE_GROUP" {
		t.Fatalf("actions = %+v", *actions)
	}
	if body := payloadJSON(t, (*actions)[0].Payload); body != `{"id":"g1"}` {
		t.Fatalf("payload = %s", body)
	}
	if stdout != `{"ok":true}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestTeamsDeleteConfirmAborts(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	p := &scriptedPrompter{answers: []string{"n"}}
	stdout, stderr, code := runWithFakeCorePrompt(t, srv.URL, tempConfig(t), p,
		"teams", "delete", "Platform")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("aborted delete dispatched: %+v", *actions)
	}
	if !strings.Contains(stdout, "Team deletion aborted.") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestTeamsMembersList(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"teams", "members", "Platform", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("list dispatched: %+v", *actions)
	}
	want := `{"ok":true,"members":[{"name":"Parity Basic","email":"parity-basic@parity.local"}]}` + "\n"
	if stdout != want {
		t.Fatalf("stdout = %q, want %q", stdout, want)
	}
}

func TestTeamsAppsList(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"teams", "apps", "Platform", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("list dispatched: %+v", *actions)
	}
	want := `{"ok":true,"apps":[{"id":"a1","name":"parity-app","appRole":{"id":"arDev"}}]}` + "\n"
	if stdout != want {
		t.Fatalf("stdout = %q, want %q", stdout, want)
	}
}

func TestTeamsAddMemberFailure(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, func(actionType string) string {
		if actionType == "envkey/client/CREATE_GROUP_MEMBERSHIPS" {
			return "Membership already exists"
		}
		return ""
	})
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"teams", "add-member", "Platform", "parity-new@parity.local", "--json")
	if code != 1 {
		t.Fatalf("exit %d, want 1 (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 1 {
		t.Fatalf("actions = %+v", *actions)
	}
	txWantError(t, stdout, stderr, "Adding parity-new@parity.local to the team Platform failed.\nMembership already exists")
}

func TestTeamsErrors(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		wantError  string
		wantSilent bool
	}{
		{
			name:      "no permission",
			args:      []string{"--account", "parity-basic@parity.local", "teams", "add-member", "Platform", "parity-new@parity.local", "--json"},
			wantError: "You don't have permission to manage teams.",
		},
		{
			name:      "unknown team",
			args:      []string{"teams", "members", "nope", "--json"},
			wantError: "Team not found",
		},
		{
			name:       "missing team prompts",
			args:       []string{"teams", "add-member", "--json"},
			wantSilent: true,
		},
		{
			name:       "missing member prompts",
			args:       []string{"teams", "add-member", "Platform", "--json"},
			wantSilent: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := txTestState()
			srv, actions := writeFakeCore(t, state, nil, nil)
			stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), tc.args...)
			if code != 1 {
				t.Fatalf("exit %d, want 1 (stdout %q stderr %q)", code, stdout, stderr)
			}
			if len(*actions) != 0 {
				t.Fatalf("error path dispatched: %+v", *actions)
			}
			if tc.wantSilent {
				if stdout != "" || stderr != "" {
					t.Fatalf("stdout %q stderr %q, want silent", stdout, stderr)
				}
				return
			}
			txWantError(t, stdout, stderr, tc.wantError)
		})
	}
}
