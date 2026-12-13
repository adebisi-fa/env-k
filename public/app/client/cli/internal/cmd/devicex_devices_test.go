package cmd

import (
	"testing"
)

func TestDevicesAuthorizeDispatch(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		if actionType == "envkey/client/APPROVE_DEVICES" {
			state["generatedDeviceGrants"] = []any{map[string]any{
				"identityHash": "grant-hash", "encryptionKey": "grant-key",
				"granteeId": "u1",
			}}
		}
	}, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"devices", "authorize", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/APPROVE_DEVICES" {
		t.Fatalf("actions = %+v", *actions)
	}
	if body := payloadJSON(t, (*actions)[0].Payload); body != `[{"granteeId":"u1"}]` {
		t.Fatalf("payload = %s", body)
	}
	if stdout != `{"ok":true,"encryptionToken":"grant-hash_grant-key"}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestDevicesAuthorizeForPersonDispatch(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		if actionType == "envkey/client/APPROVE_DEVICES" {
			state["generatedDeviceGrants"] = []any{map[string]any{
				"identityHash": "h", "encryptionKey": "k", "granteeId": "u3",
			}}
		}
	}, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"devices", "authorize", "parity-basic@parity.local", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if body := payloadJSON(t, (*actions)[0].Payload); body != `[{"granteeId":"u2"}]` {
		t.Fatalf("payload = %s", body)
	}
	if stdout != `{"ok":true,"encryptionToken":"h_k"}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestDevicesPendingList(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"devices", "pending", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("list dispatched: %+v", *actions)
	}
	want := `{"ok":true,"grants":[{"id":"dg1","granteeId":"u2","grantedByUserId":"u1","createdAt":103}]}` + "\n"
	if stdout != want {
		t.Fatalf("stdout = %q, want %q", stdout, want)
	}
}

func TestDevicesRevokePendingDispatch(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"devices", "revoke-pending", "dg1", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/REVOKE_DEVICE_GRANT" {
		t.Fatalf("actions = %+v", *actions)
	}
	if body := payloadJSON(t, (*actions)[0].Payload); body != `{"id":"dg1"}` {
		t.Fatalf("payload = %s", body)
	}
	if stdout != `{"ok":true}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestDevicesRevokePendingPrompts(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	p := &scriptedPrompter{answers: []string{"dg1"}}
	stdout, stderr, code := runWithFakeCorePrompt(t, srv.URL, tempConfig(t), p,
		"devices", "revoke-pending")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/REVOKE_DEVICE_GRANT" {
		t.Fatalf("actions = %+v", *actions)
	}
}

func TestDevicesRevokeDispatch(t *testing.T) {
	state := txTestState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"devices", "revoke", "laptop-one", "--json")
	if code != 0 {
		t.Fatalf("exit %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/REVOKE_DEVICE" {
		t.Fatalf("actions = %+v", *actions)
	}
	if body := payloadJSON(t, (*actions)[0].Payload); body != `{"id":"d1"}` {
		t.Fatalf("payload = %s", body)
	}
	if stdout != `{"ok":true}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestDevicesErrors(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		wantError  string
		wantSilent bool
	}{
		{
			name:      "authorize unknown person",
			args:      []string{"devices", "authorize", "nobody@parity.local", "--json"},
			wantError: "The org user was not found.",
		},
		{
			name:      "revoke unknown device",
			args:      []string{"devices", "revoke", "nope", "--json"},
			wantError: "Device not found.",
		},
		{
			name:      "revoke-pending not permitted",
			args:      []string{"devices", "revoke-pending", "nope", "--json"},
			wantError: "You aren't permitted to revoke this device grant.",
		},
		{
			name:       "revoke prompts",
			args:       []string{"devices", "revoke", "--json"},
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
