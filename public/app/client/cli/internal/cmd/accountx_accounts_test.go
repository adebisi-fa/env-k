package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAccountsAcceptInvite(t *testing.T) {
	state := writeState()
	state["loadedInvite"] = map[string]any{
		"type": "invite", "id": "inv1", "inviteeId": "u2", "invitedByUserId": "u1",
	}
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		if actionType == "envkey/client/ACCEPT_INVITE" {
			state["orgUserAccounts"].(map[string]any)["u2"] = map[string]any{
				"type": "clientUserAuth", "token": "session", "userId": "u2",
				"orgId": "o1", "orgName": "Parity Org", "email": "parity-basic@parity.local",
				"deviceName": "dev", "privKey": map[string]any{"keys": map[string]any{}},
			}
		}
	}, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "accounts", "accept-invite",
		"-i", "i_abc_parity.local", "-e", "identityhash_enc", "--name", "dev", "--json")
	if code != 0 {
		t.Fatalf("exit %d stderr %q stdout %q", code, stderr, stdout)
	}
	if len(*actions) != 3 {
		t.Fatalf("actions = %+v", *actions)
	}
	if (*actions)[0].Type != "envkey/client/LOAD_INVITE" ||
		(*actions)[1].Type != "envkey/client/ACCEPT_INVITE" ||
		(*actions)[2].Type != "envkey/client/CREATE_RECOVERY_KEY" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"emailToken":"i_abc_parity.local","encryptionToken":"identityhash_enc"}` {
		t.Fatalf("load payload = %s", got)
	}
	if got := payloadJSON(t, (*actions)[1].Payload); got != `{"deviceName":"dev","emailToken":"i_abc_parity.local","encryptionToken":"identityhash_enc"}` {
		t.Fatalf("accept payload = %s", got)
	}
	if stdout != "{\"ok\":true,\"id\":\"u2\",\"isDefault\":false}\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestAccountsAcceptDeviceGrant(t *testing.T) {
	state := writeState()
	state["loadedDeviceGrant"] = map[string]any{
		"type": "deviceGrant", "id": "dg1", "granteeId": "u2", "grantedByUserId": "u1",
	}
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		if actionType == "envkey/client/ACCEPT_DEVICE_GRANT" {
			state["orgUserAccounts"].(map[string]any)["u2"] = map[string]any{
				"type": "clientUserAuth", "token": "session", "userId": "u2",
				"orgId": "o1", "orgName": "Parity Org", "email": "parity-basic@parity.local",
				"deviceName": "dev", "privKey": map[string]any{"keys": map[string]any{}},
			}
		}
	}, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "accounts", "accept-invite",
		"-i", "dg_abc_parity.local", "-e", "identityhash_enc", "--name", "dev", "--json")
	if code != 0 {
		t.Fatalf("exit %d stderr %q stdout %q", code, stderr, stdout)
	}
	if len(*actions) != 3 {
		t.Fatalf("actions = %+v", *actions)
	}
	if (*actions)[0].Type != "envkey/client/LOAD_DEVICE_GRANT" ||
		(*actions)[1].Type != "envkey/client/ACCEPT_DEVICE_GRANT" ||
		(*actions)[2].Type != "envkey/client/CREATE_RECOVERY_KEY" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"emailToken":"dg_abc_parity.local","encryptionToken":"identityhash_enc"}` {
		t.Fatalf("load payload = %s", got)
	}
	if got := payloadJSON(t, (*actions)[1].Payload); got != `{"deviceName":"dev","emailToken":"dg_abc_parity.local","encryptionToken":"identityhash_enc"}` {
		t.Fatalf("accept payload = %s", got)
	}
	if stdout != "{\"ok\":true,\"id\":\"u2\",\"isDefault\":false}\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestAccountsAcceptInviteInvalidToken(t *testing.T) {
	srv, actions := writeFakeCore(t, writeState(), nil, nil)
	stdout, _, code := runWithFakeCore(t, srv.URL, tempConfig(t), "accounts", "accept-invite",
		"-i", "nope", "-e", "enc", "--json")
	if code != 1 || len(*actions) != 0 {
		t.Fatalf("exit %d actions %+v stdout %q", code, *actions, stdout)
	}
	if !strings.Contains(stdout, "Invite token is invalid.") {
		t.Fatalf("stdout %q", stdout)
	}
}

func TestAccountsSignInNoAccounts(t *testing.T) {
	state := map[string]any{
		"locked": false, "orgUserAccounts": map[string]any{}, "graph": map[string]any{},
	}
	srv, _ := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "accounts", "sign-in", "--json")
	if code != 0 {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if stdout != "{\"ok\":true}\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestAccountsSignInEmailDispatchesVerification(t *testing.T) {
	state := writeState()
	state["orgUserAccounts"].(map[string]any)["u1"].(map[string]any)["provider"] = "email"
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, _, code := runWithFakeCore(t, srv.URL, tempConfig(t), "accounts", "sign-in",
		"--account", "parity-owner@parity.local", "--json")
	if code != 1 {
		t.Fatalf("exit %d stdout %q", code, stdout)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/CREATE_EMAIL_VERIFICATION" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"authType":"sign_in","email":"parity-owner@parity.local"}` {
		t.Fatalf("payload = %s", got)
	}
	if stdout != "" {
		t.Fatalf("prompt failure must be silent in auto mode, stdout %q", stdout)
	}
}

func TestAccountsSignOut(t *testing.T) {
	srv, actions := writeFakeCore(t, writeState(), nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "accounts", "sign-out", "--json")
	if code != 0 {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/SIGN_OUT" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"accountId":"u1"}` {
		t.Fatalf("payload = %s", got)
	}
	if stdout != "{\"ok\":true}\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestAccountsLockSetsPassphraseThenLocks(t *testing.T) {
	state := writeState()
	delete(state, "requiresPassphrase")
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithPrompt(t, srv.URL, tempConfig(t),
		&scriptedPrompter{answers: []string{"longenoughpass", "longenoughpass"}}, "accounts", "lock")
	if code != 0 {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 2 ||
		(*actions)[0].Type != "envkey/client/SET_DEVICE_PASSPHRASE" ||
		(*actions)[1].Type != "envkey/client/LOCK_DEVICE" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"passphrase":"longenoughpass"}` {
		t.Fatalf("payload = %s", got)
	}
	if strings.Contains(stdout, "longenoughpass") {
		t.Fatal("passphrase must never be printed")
	}
	if !strings.Contains(stdout, "EnvKey is locked on this device.") {
		t.Fatalf("stdout %q", stdout)
	}
}

func TestAccountsUnlockPromptsPassphrase(t *testing.T) {
	state := writeState()
	state["locked"] = true
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		if actionType == "envkey/client/UNLOCK_DEVICE" {
			state["locked"] = false
		}
	}, nil)
	stdout, stderr, code := runWithPrompt(t, srv.URL, tempConfig(t),
		&scriptedPrompter{answers: []string{"devicepassphrase"}}, "accounts", "unlock")
	if code != 0 {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/UNLOCK_DEVICE" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"passphrase":"devicepassphrase"}` {
		t.Fatalf("payload = %s", got)
	}
	if strings.Contains(stdout, "devicepassphrase") {
		t.Fatal("passphrase must never be printed")
	}
	if !strings.Contains(stdout, "EnvKey is now unlocked.") {
		t.Fatalf("stdout %q", stdout)
	}
}

func TestAccountsSetPassphraseRemove(t *testing.T) {
	state := writeState()
	state["requiresPassphrase"] = true
	state["lockoutMs"] = 3600000
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "accounts", "set-passphrase", "--remove", "--json")
	if code != 0 {
		t.Fatalf("exit %d stderr %q stdout %q", code, stderr, stdout)
	}
	if len(*actions) != 2 ||
		(*actions)[0].Type != "envkey/client/CLEAR_DEVICE_PASSPHRASE" ||
		(*actions)[1].Type != "envkey/client/CLEAR_DEVICE_LOCKOUT" {
		t.Fatalf("actions = %+v", *actions)
	}
}

func TestAccountsSetLockout(t *testing.T) {
	state := writeState()
	state["requiresPassphrase"] = true
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "accounts", "set-lockout", "30", "--json")
	if code != 0 {
		t.Fatalf("exit %d stderr %q stdout %q", code, stderr, stdout)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/SET_DEVICE_LOCKOUT" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"lockoutMs":1800000}` {
		t.Fatalf("payload = %s", got)
	}
}

func TestAccountsSetLockoutRemove(t *testing.T) {
	state := writeState()
	state["lockoutMs"] = 3600000
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, _, code := runWithFakeCore(t, srv.URL, tempConfig(t), "accounts", "set-lockout", "--remove", "--json")
	if code != 0 {
		t.Fatalf("exit %d stdout %q", code, stdout)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/CLEAR_DEVICE_LOCKOUT" {
		t.Fatalf("actions = %+v", *actions)
	}
}

func TestAccountsSetDefault(t *testing.T) {
	srv, actions := writeFakeCore(t, writeState(), nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "accounts", "set-default", "parity-basic@parity.local", "--json")
	if code != 0 {
		t.Fatalf("exit %d stderr %q stdout %q", code, stderr, stdout)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/SELECT_DEFAULT_ACCOUNT" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"accountId":"u2"}` {
		t.Fatalf("payload = %s", got)
	}
}

func TestAccountsSetDefaultDeviceName(t *testing.T) {
	srv, actions := writeFakeCore(t, writeState(), nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "accounts", "set-default-device-name", "dev box", "--json")
	if code != 0 {
		t.Fatalf("exit %d stderr %q stdout %q", code, stderr, stdout)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/SET_DEFAULT_DEVICE_NAME" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"name":"dev box"}` {
		t.Fatalf("payload = %s", got)
	}
}

func TestAccountsForget(t *testing.T) {
	state := writeState()
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		if actionType == "envkey/client/FORGET_DEVICE" {
			delete(state["orgUserAccounts"].(map[string]any), "u1")
		}
	}, nil)
	stdout, stderr, code := runWithPrompt(t, srv.URL, tempConfig(t),
		&scriptedPrompter{answers: []string{"u1", "y"}}, "accounts", "forget")
	if code != 0 {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/FORGET_DEVICE" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); got != `{"accountId":"u1"}` {
		t.Fatalf("payload = %s", got)
	}
	if !strings.Contains(stdout, "The account was forgotten.") {
		t.Fatalf("stdout %q", stdout)
	}
}

func TestAccountsDeviceSettings(t *testing.T) {
	srv, actions := writeFakeCore(t, writeState(), nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "accounts", "device-settings", "--json")
	if code != 0 {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("actions = %+v", *actions)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(stdout), &out); err != nil || out["ok"] != true {
		t.Fatalf("stdout %q err %v", stdout, err)
	}
}

func TestAccountsSignInSAMLUsesExternalAuthSession(t *testing.T) {
	state := writeState()
	acct := state["orgUserAccounts"].(map[string]any)["u1"].(map[string]any)
	acct["provider"] = "saml"
	acct["externalAuthProviderId"] = "provider-1"
	srv, actions := writeFakeCore(t, state, func(actionType string, payload any) {
		if actionType == "envkey/client/CREATE_EXTERNAL_AUTH_SESSION_FOR_LOGIN" {
			state["completedExternalAuth"] = map[string]any{
				"type": "completedExternalAuth", "externalAuthSessionId": "sess-1",
				"userId": "u1", "orgId": "o1", "authType": "sign_in",
			}
		}
	}, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "accounts", "sign-in",
		"--account", "parity-owner@parity.local", "--json")
	if code != 0 {
		t.Fatalf("exit %d stderr %q stdout %q", code, stderr, stdout)
	}
	var types []string
	for _, action := range *actions {
		types = append(types, action.Type)
	}
	joined := strings.Join(types, ",")
	if joined != "envkey/client/CREATE_EXTERNAL_AUTH_SESSION_FOR_LOGIN,envkey/client/CREATE_SESSION" {
		t.Fatalf("actions = %s", joined)
	}
	if got := payloadJSON(t, (*actions)[0].Payload); !strings.Contains(got, `"externalAuthProviderId":"provider-1"`) ||
		!strings.Contains(got, `"authMethod":"saml"`) {
		t.Fatalf("session payload = %s", got)
	}
	if got := payloadJSON(t, (*actions)[1].Payload); got != `{"accountId":"u1","externalAuthSessionId":"sess-1"}` {
		t.Fatalf("create session payload = %s", got)
	}
}
