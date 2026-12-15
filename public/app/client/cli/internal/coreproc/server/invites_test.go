package server

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// INVITE_USERS / APPROVE_DEVICES (task 7.3c).

// TestKeyableIdentityHashMatchesTS pins the exact JSON bytes the server
// re-serializes: the expected hashes come from node's
// sha256(JSON.stringify(...)) for the same inputs.
func TestKeyableIdentityHashMatchesTS(t *testing.T) {
	pubkey := map[string]any{"keys": map[string]any{
		"signingKey": "sign", "encryptionKey": "enc",
	}}
	email := "a@b"
	hash, err := keyableIdentityHash("invitedBy", "invitee", "orgUser", "user-1",
		pubkey, &email, "c@d", "api.test", "KEY22")
	if err != nil {
		t.Fatal(err)
	}
	if hash != "48297cc9ccdc09ec31045271c746f970130cb666176d1b34a56dd0bae641ecc7" {
		t.Fatalf("invite identityHash = %s", hash)
	}

	hash, err = keyableIdentityHash("deviceGrantedBy", "grantee", "cliUser", "user-2",
		pubkey, nil, "e@f", "api.test", "KEY33")
	if err != nil {
		t.Fatal(err)
	}
	if hash != "9f778b6453d60d742b3b996b8457ac89b3486f64a2d9503cec5bf3158e8b0bda" {
		t.Fatalf("grant identityHash = %s", hash)
	}
}

func inviteFixture(t *testing.T) *testFixture {
	t.Helper()
	f := loadedEnvFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["role-1"] = map[string]any{"type": "orgRole", "id": "role-1"}
	graph["role-basic"] = map[string]any{
		"type": "orgRole", "id": "role-basic",
		"permissions": []any{"apps_read_permitted"},
	}
	graph["env-role-1"] = map[string]any{"type": "environmentRole", "id": "env-role-1"}
	asMap(graph[testEnvID])["envUpdatedAt"] = 100
	graph["app-role-dev"] = map[string]any{
		"type": "appRole", "id": "app-role-dev",
		"permissions": []any{"app_read", "app_read_own_locals"},
	}
	graph["app-role-dev|env-role-1"] = map[string]any{
		"type": "appRoleEnvironmentRole", "id": "app-role-dev|env-role-1",
		"appRoleId": "app-role-dev", "environmentRoleId": "env-role-1",
		"permissions": []any{"read", "read_meta", "read_inherits", "read_history"},
	}
	f.api.proxy = map[string]any{
		"graphUpdatedAt": json.Number("150"),
		"diffs": []any{map[string]any{
			"op": "add", "path": "/invite-1",
			"value": map[string]any{"type": "invite", "id": "invite-1", "inviteeId": "pending"},
		}},
	}
	return f
}

func TestInviteUsersWrapsKeys(t *testing.T) {
	f := inviteFixture(t)
	items := []any{map[string]any{
		"user": map[string]any{"email": "invitee@test", "orgRoleId": "role-basic"},
		"appUserGrants": []any{map[string]any{
			"appId": testAppID, "appRoleId": "app-role-dev",
		}},
	}}
	generated, err := f.store.bulkInvites(testUserID, "c1", items, nil, f.api)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.api.calls[len(f.api.calls)-1]; got != "envkey/api/BULK_GRAPH_ACTION" {
		t.Fatalf("posted %q", got)
	}
	sub := asMap(asSlice(f.api.lastRawPayload)[0])
	if asString(sub["type"]) != "envkey/api/CREATE_INVITE" {
		t.Fatalf("sub type = %v", sub["type"])
	}
	payload := asMap(sub["payload"])
	if len(asString(payload["identityHash"])) != 64 {
		t.Fatalf("identityHash = %v", payload["identityHash"])
	}
	if asMap(payload["signedTrustedRoot"])["data"] == nil {
		t.Fatal("missing signedTrustedRoot")
	}

	// The generated invite carries the encryption key; the encrypted privkey
	// decrypts with it and matches the signed pubkey.
	gen := asMap(asSlice(generated)[0])
	encryptionKey := asString(gen["encryptionKey"])
	encPriv := asMap(payload["encryptedPrivkey"])
	var encData crypto.EncryptedData
	encData.Data = asString(encPriv["data"])
	encData.Nonce = asString(encPriv["nonce"])
	privkey, err := crypto.DecryptRecoveryPrivkey(&encData, encryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	pubkey, err := decodePubkey(payload["pubkey"])
	if err != nil {
		t.Fatal(err)
	}
	if err := crypto.VerifyPubkeyWithPrivkey(pubkey, privkey); err != nil {
		t.Fatalf("invite keypair: %v", err)
	}

	// The env key the invitee can read is wrapped to the invite pubkey and
	// decrypts back (sender = current device pubkey).
	newDevice := asMap(asMap(asMap(payload["keys"])["newDevice"])[testAppID])
	wrapped := asMap(asMap(asMap(newDevice["environments"])[testEnvID])["env"])
	var wire crypto.EncryptedData
	wire.Data = asString(wrapped["data"])
	wire.Nonce = asString(wrapped["nonce"])
	plain, err := crypto.Decrypt(&wire, f.pubkey, privkey)
	if err != nil {
		t.Fatal(err)
	}
	if want := asString(f.store.envEntry(testUserID, envComposite(testEnvID, "env"))["key"]); string(plain) != want {
		t.Fatalf("wrapped key = %q, want %q", plain, want)
	}

	// Producers.
	c := f.store.clientSlice("c1")
	if n := len(asSlice(c["generatedInvites"])); n != 1 {
		t.Fatalf("generatedInvites = %v", c["generatedInvites"])
	}
	if n := len(asSlice(c["pendingInvites"])); n != 0 {
		t.Fatalf("pendingInvites = %v", c["pendingInvites"])
	}
	if asMap(asMap(f.store.accountState(testUserID)["graph"])["invite-1"]) == nil {
		t.Fatal("bulk response diff not applied")
	}
}

// Regression: the HTTP layer must pass array-shaped client payloads through
// unchanged. The asMap coercion turned APPROVE_DEVICES's [{granteeId}] into
// {}, the bulk builder produced no sub-actions, and the empty
// BULK_GRAPH_ACTION posted a null payload that crashed the API
// (handler.ts reads action.payload[0]).
func TestApproveDevicesActionShipsArrayPayload(t *testing.T) {
	f := inviteFixture(t)
	f.api.proxy = map[string]any{
		"graphUpdatedAt": json.Number("160"),
		"diffs": []any{map[string]any{
			"op": "add", "path": "/grant-1",
			"value": map[string]any{"type": "deviceGrant", "id": "grant-1", "granteeId": testUserID},
		}},
	}
	body := `{"action":{"type":"envkey/client/APPROVE_DEVICES","payload":[{"granteeId":"` + testUserID + `"}]},` +
		`"context":{"clientId":"c1","accountIdOrCliKey":"` + testUserID + `"}}`
	rec := runAction(t, f, body)
	if rec.Code != 200 {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got := f.api.calls[len(f.api.calls)-1]; got != "envkey/api/BULK_GRAPH_ACTION" {
		t.Fatalf("posted %q", got)
	}
	subs := asSlice(f.api.lastRawPayload)
	if len(subs) != 1 {
		t.Fatalf("sub-actions = %v, want 1", f.api.lastRawPayload)
	}
	if asString(asMap(subs[0])["type"]) != "envkey/api/CREATE_DEVICE_GRANT" {
		t.Fatalf("sub = %v", subs[0])
	}
}

func TestApproveDevicesWrapsKeys(t *testing.T) {
	f := inviteFixture(t)
	f.api.proxy = map[string]any{
		"graphUpdatedAt": json.Number("160"),
		"diffs": []any{map[string]any{
			"op": "add", "path": "/grant-1",
			"value": map[string]any{"type": "deviceGrant", "id": "grant-1", "granteeId": testUserID},
		}},
	}
	generated, err := f.store.bulkApproveDevices(testUserID, "c1", []any{
		map[string]any{"granteeId": testUserID},
	}, nil, f.api, 100)
	if err != nil {
		t.Fatal(err)
	}
	sub := asMap(asSlice(f.api.lastRawPayload)[0])
	if asString(sub["type"]) != "envkey/api/CREATE_DEVICE_GRANT" {
		t.Fatalf("sub type = %v", sub["type"])
	}
	payload := asMap(sub["payload"])
	if asString(payload["granteeId"]) != testUserID {
		t.Fatalf("payload = %v", payload)
	}
	gen := asMap(asSlice(generated)[0])
	encPriv := asMap(payload["encryptedPrivkey"])
	var encData crypto.EncryptedData
	encData.Data = asString(encPriv["data"])
	encData.Nonce = asString(encPriv["nonce"])
	privkey, err := crypto.DecryptRecoveryPrivkey(&encData, asString(gen["encryptionKey"]))
	if err != nil {
		t.Fatal(err)
	}
	pubkey, err := decodePubkey(payload["pubkey"])
	if err != nil {
		t.Fatal(err)
	}
	if err := crypto.VerifyPubkeyWithPrivkey(pubkey, privkey); err != nil {
		t.Fatalf("grant keypair: %v", err)
	}
	_ = base64.StdEncoding
}

func TestCreateCliUserSelfHostedHostSuffix(t *testing.T) {
	f := inviteFixture(t)
	auth := f.store.auth(testUserID)
	auth["hostType"] = "self-hosted"
	auth["hostUrl"] = "self.local"
	f.api.proxy = map[string]any{"graphUpdatedAt": json.Number("175"), "diffs": []any{}}
	res, err := f.store.createCliUser(testUserID, "c1", map[string]any{
		"name": "bot", "orgRoleId": "role-basic",
	}, nil, f.api, 100)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(asString(asMap(res)["cliKey"]), "-")
	if len(parts) != 3 || parts[2] != "self.local" {
		t.Fatalf("self-hosted cliKey = %q, want bare host suffix", asString(asMap(res)["cliKey"]))
	}
}

func TestCreateCliUserWrapsKeys(t *testing.T) {
	f := inviteFixture(t)
	f.api.proxy = map[string]any{
		"graphUpdatedAt": json.Number("175"),
		"diffs": []any{map[string]any{
			"op": "add", "path": "/cli-1",
			"value": map[string]any{"type": "cliUser", "id": "cli-1", "name": "bot", "orgRoleId": "role-basic"},
		}},
	}
	res, err := f.store.createCliUser(testUserID, "c1", map[string]any{
		"name": "bot", "orgRoleId": "role-basic",
		"appUserGrants": []any{map[string]any{"appId": testAppID, "appRoleId": "app-role-dev"}},
	}, nil, f.api, 100)
	if err != nil {
		t.Fatal(err)
	}
	cliKey := asString(asMap(res)["cliKey"])
	parts := strings.Split(cliKey, "-")
	if len(parts) != 2 || len(parts[0]) != 22 || len(parts[1]) != 22 {
		t.Fatalf("cliKey = %q", cliKey)
	}
	payload := f.api.lastPayload
	if asString(payload["cliKeyIdPart"]) != parts[0] {
		t.Fatalf("cliKeyIdPart = %v", payload["cliKeyIdPart"])
	}
	encPriv := asMap(payload["encryptedPrivkey"])
	var encData crypto.EncryptedData
	encData.Data = asString(encPriv["data"])
	encData.Nonce = asString(encPriv["nonce"])
	privkey, err := crypto.DecryptRecoveryPrivkey(&encData, parts[1])
	if err != nil {
		t.Fatal(err)
	}
	pubkey, err := decodePubkey(payload["pubkey"])
	if err != nil {
		t.Fatal(err)
	}
	if err := crypto.VerifyPubkeyWithPrivkey(pubkey, privkey); err != nil {
		t.Fatalf("cli keypair: %v", err)
	}
	newDevice := asMap(asMap(asMap(payload["keys"])["newDevice"])[testAppID])
	wrapped := asMap(asMap(asMap(newDevice["environments"])[testEnvID])["env"])
	var wire crypto.EncryptedData
	wire.Data = asString(wrapped["data"])
	wire.Nonce = asString(wrapped["nonce"])
	plain, err := crypto.Decrypt(&wire, f.pubkey, privkey)
	if err != nil {
		t.Fatal(err)
	}
	if want := asString(f.store.envEntry(testUserID, envComposite(testEnvID, "env"))["key"]); string(plain) != want {
		t.Fatalf("wrapped key = %q, want %q", plain, want)
	}
	if n := len(asSlice(f.store.clientSlice("c1")["generatedCliUsers"])); n != 1 {
		t.Fatalf("generatedCliUsers = %v", f.store.clientSlice("c1")["generatedCliUsers"])
	}
}
