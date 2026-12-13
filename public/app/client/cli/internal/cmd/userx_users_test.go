package cmd

import (
	"strings"
	"testing"
)

func TestUsersInviteDispatch(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		if actionType == "envkey/client/INVITE_USERS" {
			state["generatedInvites"] = []any{map[string]any{
				"identityHash": "identity-hash", "encryptionKey": "encryption-key",
				"user": map[string]any{"id": "u4"},
			}}
		}
	}, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"users", "invite", "new@example.com", "New", "Person", "Basic User", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/INVITE_USERS" {
		t.Fatalf("actions = %+v", *actions)
	}
	wantBody := `[{"user":{"email":"new@example.com","firstName":"New","lastName":"Person","orgRoleId":"r2","provider":"email","uid":"new@example.com"}}]`
	if body := payloadJSON(t, (*actions)[0].Payload); body != wantBody {
		t.Fatalf("payload = %s\nwant     %s", body, wantBody)
	}
	want := `{"ok":true,"orgUserId":"u4","orgRoleId":"r2","encryptionToken":"identity-hash_encryption-key"}` + "\n"
	if stdout != want {
		t.Fatalf("stdout = %q, want %q", stdout, want)
	}
}

func TestUsersInviteSamlProvider(t *testing.T) {
	state := txTestState()
	graph := state["graph"].(map[string]any)
	graph["saml1"] = map[string]any{
		"type": "externalAuthProvider", "id": "saml1", "provider": "saml",
		"nickname": "Okta", "createdAt": 50,
	}
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		if actionType == "envkey/client/INVITE_USERS" {
			state["generatedInvites"] = []any{map[string]any{
				"identityHash": "ih", "encryptionKey": "ek",
				"user": map[string]any{"id": "u4"},
			}}
		}
	}, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"users", "invite", "new@example.com", "New", "Person", "Basic User", "--saml", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	body := payloadJSON(t, (*actions)[0].Payload)
	for _, want := range []string{`"provider":"saml"`, `"externalAuthProviderId":"saml1"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("payload %s missing %s", body, want)
		}
	}
}

func TestUsersInviteMissingRolePrompts(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"users", "invite", "new@example.com", "New", "Person", "--json")
	if code != 1 {
		t.Fatalf("exit %d, want 1 (stdout %q stderr %q)", code, stdout, stderr)
	}
	if stdout != "" || stderr != "" {
		t.Fatalf("stdout %q stderr %q, want silent prompt failure", stdout, stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("prompt path dispatched: %+v", *actions)
	}
}

func TestUsersInvitePromptsForRoleAndNames(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		if actionType == "envkey/client/INVITE_USERS" {
			state["generatedInvites"] = []any{map[string]any{
				"identityHash": "ih", "encryptionKey": "ek",
				"user": map[string]any{"id": "u4"},
			}}
		}
	}, nil)
	p := &scriptedPrompter{answers: []string{"Prompted", "User", "p@example.com", "r2"}}
	stdout, stderr, code := runWithFakeCorePrompt(t, srv.URL, tempConfig(t), p,
		"users", "invite")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 1 {
		t.Fatalf("actions = %+v", *actions)
	}
	body := payloadJSON(t, (*actions)[0].Payload)
	for _, want := range []string{`"firstName":"Prompted"`, `"lastName":"User"`, `"email":"p@example.com"`, `"orgRoleId":"r2"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("payload %s missing %s", body, want)
		}
	}
	if !strings.Contains(stdout, "ih_ek") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestUsersInviteLicenseLimit(t *testing.T) {
	state := txTestState()
	graph := state["graph"].(map[string]any)
	graph["license"].(map[string]any)["maxUsers"] = 2
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"users", "invite", "new@example.com", "New", "Person", "Basic User", "--json")
	if code != 1 {
		t.Fatalf("exit %d, want 1 (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("license failure dispatched: %+v", *actions)
	}
	txWantError(t, stdout, stderr, "Your org has reached its limit of 2 users.\nTo invite more users, upgrade your org's license.")
}

func TestUsersRevokeInvitePromptsAndDispatches(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	p := &scriptedPrompter{answers: []string{"i1"}}
	stdout, stderr, code := runWithFakeCorePrompt(t, srv.URL, tempConfig(t), p,
		"users", "revoke-invite")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/REVOKE_INVITE" {
		t.Fatalf("actions = %+v", *actions)
	}
	if body := payloadJSON(t, (*actions)[0].Payload); body != `{"id":"i1"}` {
		t.Fatalf("payload = %s", body)
	}
	if !strings.Contains(stdout, "The invite was revoked.") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestUsersRevokeInviteAutoRefusesPrompt(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "users", "revoke-invite", "--json")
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

func TestUsersDeleteDispatchAutoSkipsConfirm(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"users", "delete", "parity-basic@parity.local", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/REMOVE_FROM_ORG" {
		t.Fatalf("actions = %+v", *actions)
	}
	if body := payloadJSON(t, (*actions)[0].Payload); body != `{"id":"u2"}` {
		t.Fatalf("payload = %s", body)
	}
	if stdout != `{"ok":true}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestUsersDeleteConfirmAborts(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	p := &scriptedPrompter{answers: []string{"n"}}
	stdout, stderr, code := runWithFakeCorePrompt(t, srv.URL, tempConfig(t), p,
		"users", "delete", "parity-basic@parity.local")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("aborted delete dispatched: %+v", *actions)
	}
	if !strings.Contains(stdout, "User deletion aborted.") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestUsersUpdateOrgRoleDispatch(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"users", "update-org-role", "parity-basic@parity.local", "Org Owner", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/UPDATE_USER_ROLES" {
		t.Fatalf("actions = %+v", *actions)
	}
	if body := payloadJSON(t, (*actions)[0].Payload); body != `[{"id":"u2","orgRoleId":"r1"}]` {
		t.Fatalf("payload = %s", body)
	}
	if stdout != `{"ok":true,"id":"u2","type":"orgUser","orgRoleId":"r1"}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestUsersUpdateOrgRoleErrors(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		wantError  string
		wantSilent bool
	}{
		{
			name:      "unknown user",
			args:      []string{"users", "update-org-role", "nobody@parity.local", "Basic User", "--json"},
			wantError: "User not found",
		},
		{
			name:      "cli user rejected",
			args:      []string{"users", "delete", "parity-owner@parity.local", "--account", "parity-basic@parity.local", "--json"},
			wantError: "You don't have permission to delete the user.",
		},
		{
			name:       "missing person and role prompts",
			args:       []string{"users", "update-org-role", "--json"},
			wantSilent: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := txTestState()
			graph := state["graph"].(map[string]any)
			graph["cu1"] = map[string]any{"type": "cliUser", "id": "cu1", "name": "deploy-key", "orgRoleId": "r1"}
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

func TestUsersUpdateOrgRoleSameRole(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"users", "update-org-role", "parity-basic@parity.local", "Basic User", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("same-role dispatch: %+v", *actions)
	}
	if stdout != `{"ok":true}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}
