package server

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

const testEncryptionKey = "abcdefghij012345678901"

func base58String(s string) string {
	const alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
	n := new(big.Int).SetBytes([]byte(s))
	base := big.NewInt(58)
	mod := new(big.Int)
	var out []byte
	for n.Sign() > 0 {
		n.DivMod(n, base, mod)
		out = append(out, alphabet[mod.Int64()])
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return string(out)
}

func rawPrivForTest(t *testing.T, privkey *crypto.Privkey) map[string]any {
	t.Helper()
	raw, err := json.Marshal(privkey)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// inviteLifecycleFixture builds a load response for a signed invite plus the
// accept response hook derived from the request's device key.
func inviteLifecycleFixture(t *testing.T) (*testFixture, string, string, *crypto.Privkey, map[string]any) {
	t.Helper()
	return keyableLifecycleFixture(t, inviteFlow)
}

// keyableLifecycleFixture builds a load response for either flow.
func keyableLifecycleFixture(t *testing.T, flow keyableFlow) (*testFixture, string, string, *crypto.Privkey, map[string]any) {
	t.Helper()
	f := newTestFixture(t)
	invitePubkey, invitePrivkey, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	signedInvitePubkey, err := crypto.SignPubkey(invitePubkey, f.privkey)
	if err != nil {
		t.Fatal(err)
	}
	inviterEmail := "inviter@test"
	identityHash, err := keyableIdentityHash(flow.hashByField, flow.hashTargetField, "orgUser", testUserID,
		rawPubkeyForTest(t, f.pubkey), &inviterEmail, "invitee@test", "api.test", testEncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	rootHash, err := pubkeyHash(f.pubkey)
	if err != nil {
		t.Fatal(err)
	}
	trustedRoot := map[string]any{rootHash: []any{"root", rawPubkeyForTest(t, f.pubkey)}}
	signedRoot, err := crypto.SignJsonTS(trustedRoot, invitePrivkey)
	if err != nil {
		t.Fatal(err)
	}
	encPriv, err := crypto.EncryptRecoveryPrivkey(invitePrivkey, testEncryptionKey)
	if err != nil {
		t.Fatal(err)
	}

	graph := map[string]any{
		"org-2":  map[string]any{"type": "org", "id": "org-2", "name": "Org 2"},
		"role-1": map[string]any{"type": "orgRole", "id": "role-1"},
		testUserID: map[string]any{
			"type": "orgUser", "id": testUserID, "email": inviterEmail, "orgRoleId": "role-1",
		},
		testDeviceID: map[string]any{
			"type": "orgUserDevice", "id": testDeviceID, "userId": testUserID,
			"pubkey": rawPubkeyForTest(t, f.pubkey), "approvedByType": "creator",
		},
		"user-2": map[string]any{
			"type": "orgUser", "id": "user-2", "email": "invitee@test", "orgRoleId": "role-1",
		},
		flow.keyField + "-1": map[string]any{
			"type": flow.keyField, "id": flow.keyField + "-1",
			"pubkey": rawPubkeyForTest(t, signedInvitePubkey), "signedById": testDeviceID,
			flow.targetField: "user-2", flow.byUserField: testUserID,
			flow.byDeviceField: testDeviceID, "expiresAt": 9999,
		},
		"app-1":      map[string]any{"type": "app", "id": "app-1", "name": "App", "envsOrLocalsUpdatedAt": 100},
		"env-role-1": map[string]any{"type": "environmentRole", "id": "env-role-1"},
		testEnvID: map[string]any{
			"type": "environment", "id": testEnvID, "envParentId": "app-1",
			"environmentRoleId": "env-role-1", "envUpdatedAt": 100,
		},
		"app-role-full": map[string]any{
			"type": "appRole", "id": "app-role-full", "hasFullEnvironmentPermissions": true,
		},
		"app-1|user-2": map[string]any{
			"type": "appUserGrant", "id": "app-1|user-2", "appId": "app-1",
			"userId": "user-2", "appRoleId": "app-role-full",
		},
	}

	envKey, err := crypto.GenerateSymmetricKey()
	if err != nil {
		t.Fatal(err)
	}
	wrappedKey, err := crypto.Encrypt([]byte(envKey), invitePubkey, f.privkey)
	if err != nil {
		t.Fatal(err)
	}
	envBlob := crypto.EncryptSymmetric([]byte(`{"FOO":{"val":"bar"}}`), []byte(envKey))

	loadResponse := map[string]any{
		"type": "loaded" + flow.keyField, "graph": graph, "graphUpdatedAt": 1,
		"signedTrustedRoot": map[string]any{"data": signedRoot.Data},
		"orgId":             "org-2", "timestamp": 10,
		flow.keyField: map[string]any{
			"id":               flow.keyField + "-1",
			"encryptedPrivkey": map[string]any{"data": encPriv.Data, "nonce": encPriv.Nonce},
			"pubkey":           rawPubkeyForTest(t, signedInvitePubkey),
			flow.byUserField:   testUserID, flow.byDeviceField: testDeviceID,
			flow.targetField: "user-2", "deviceId": "device-x",
		},
		"envs": map[string]any{
			"keys": map[string]any{
				envComposite(testEnvID, "env"): map[string]any{
					"type": "userEncryptedKey", "encryptedById": testDeviceID,
					"data": encryptedDataForTest(t, wrappedKey),
				},
			},
			"blobs": map[string]any{
				envComposite(testEnvID, "env"): map[string]any{
					"type": "encryptedBlob", "encryptedById": testDeviceID,
					"data": encryptedDataForTest(t, envBlob),
				},
			},
		},
		"changesets": map[string]any{"keys": map[string]any{}, "blobs": map[string]any{}},
	}
	f.api.proxy = loadResponse
	f.api.actionHook = func(actionType string, payload any) map[string]any {
		if actionType != flow.apiAccept {
			return nil
		}
		req := asMap(payload)
		device := asMap(req["device"])
		acceptGraph := map[string]any{}
		for id, obj := range graph {
			acceptGraph[id] = obj
		}
		approvalField := flow.keyField + "Id"
		if flow.keyField == "deviceGrant" {
			approvalField = "deviceGrantId"
		}
		acceptGraph["device-2"] = map[string]any{
			"type": "orgUserDevice", "id": "device-2", "name": asString(device["name"]),
			"userId": "user-2", "pubkey": device["pubkey"],
			"approvedByType": flow.keyField, approvalField: flow.keyField + "-1",
		}
		return map[string]any{
			"token": "tok", "userId": "user-2", "orgId": "org-2", "deviceId": "device-2",
			"graph": acceptGraph, "graphUpdatedAt": 2, "timestamp": 20,
			"signedTrustedRoot": device["signedTrustedRoot"],
			"hostType":          "cloud", "email": "invitee@test", "provider": "email",
			"uid": "invitee@test", "firstName": "I", "lastName": "Two",
		}
	}
	prefix := "i"
	if flow == deviceGrantFlow {
		prefix = "dg"
	}
	emailToken := prefix + "_test_" + base58String("api.test")
	return f, identityHash, emailToken, invitePrivkey, loadResponse
}

func TestLoadInviteAcceptsKeysOnlyResponse(t *testing.T) {
	f, identityHash, emailToken, _, loadResponse := inviteLifecycleFixture(t)
	envs := asMap(loadResponse["envs"])
	delete(envs, "blobs")
	changesets := asMap(loadResponse["changesets"])
	delete(changesets, "blobs")
	f.api.proxy = loadResponse

	if _, err := f.store.loadKeyable(inviteFlow, "c1", map[string]any{
		"encryptionToken": identityHash + "_" + testEncryptionKey,
		"emailToken":      emailToken,
	}, nil, f.api); err != nil {
		t.Fatalf("keys-only invite load must not require blobs: %v", err)
	}
	if asString(f.store.envEntry("user-2", envComposite(testEnvID, "env"))["key"]) == "" {
		t.Fatal("keys-only invite load must retain the decrypted env key")
	}
}

func TestLoadInviteRejectsUntrustedEncryptedBy(t *testing.T) {
	f, identityHash, emailToken, _, loadResponse := inviteLifecycleFixture(t)
	graph := asMap(loadResponse["graph"])
	graph["untrusted-device"] = map[string]any{
		"type": "orgUserDevice", "id": "untrusted-device", "userId": testUserID,
		"approvedByType": "invite", "inviteId": "missing-invite",
		"pubkey": rawPubkeyForTest(t, f.pubkey),
	}
	for _, rawKey := range asMap(asMap(loadResponse["envs"])["keys"]) {
		asMap(rawKey)["encryptedById"] = "untrusted-device"
	}
	f.api.proxy = loadResponse

	if _, err := f.store.loadKeyable(inviteFlow, "c1", map[string]any{
		"encryptionToken": identityHash + "_" + testEncryptionKey,
		"emailToken":      emailToken,
	}, nil, f.api); err == nil {
		t.Fatal("untrusted encryptedById keyable must be rejected")
	}
	if acct := f.store.accountState("user-2"); acct != nil && len(asMap(acct["graph"])) != 0 {
		t.Fatal("failed invite load must not keep the response graph")
	}
}

func TestLoadAndAcceptInvite(t *testing.T) {
	f, identityHash, emailToken, invitePrivkey, _ := inviteLifecycleFixture(t)
	encryptionToken := identityHash + "_" + testEncryptionKey

	res, err := f.store.loadKeyable(inviteFlow, "c1", map[string]any{
		"encryptionToken": encryptionToken, "emailToken": emailToken,
	}, nil, f.api)
	if err != nil {
		t.Fatal(err)
	}
	if asString(asMap(res)["loadedInviteIdentityHash"]) != identityHash {
		t.Fatalf("load result = %v", res)
	}
	if f.api.lastHost != "https://api.test" {
		t.Fatalf("host = %q", f.api.lastHost)
	}
	if asString(f.api.lastAuth["type"]) != "loadInviteAuthParams" || asString(f.api.lastAuth["identityHash"]) != identityHash {
		t.Fatalf("load auth = %v", f.api.lastAuth)
	}
	acct := f.store.accountState("user-2")
	if asMap(acct["trustedRoot"]) == nil {
		t.Fatal("trustedRoot not verified")
	}
	if asString(f.store.envEntry("user-2", envComposite(testEnvID, "env"))["key"]) == "" {
		t.Fatal("env keys not decrypted into the invitee account")
	}
	loadedPrivkey := asMap(f.store.clientSlice("c1")["loadedInvitePrivkey"])
	if loadedPrivkey == nil {
		t.Fatal("loadedInvitePrivkey missing")
	}

	// Accept.
	if _, err := f.store.acceptKeyable(inviteFlow, "c1", map[string]any{"deviceName": "new-device"}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if got := f.api.calls[len(f.api.calls)-1]; got != "envkey/api/ACCEPT_INVITE" {
		t.Fatalf("posted %q", got)
	}
	if asString(f.api.lastAuth["type"]) != "acceptInviteAuthParams" {
		t.Fatalf("accept auth = %v", f.api.lastAuth)
	}
	if got := numberString(f.api.lastGraphUpdatedAt); got != "1" {
		t.Fatalf("accept graphUpdatedAt = %q, want loaded graphUpdatedAt 1", got)
	}
	// The detached signature verifies with the invite key over
	// JSON.stringify([identityHash, emailToken]).
	sigBytes, err := base64.StdEncoding.DecodeString(asString(f.api.lastAuth["signature"]))
	if err != nil {
		t.Fatal(err)
	}
	msg, err := json.Marshal([]string{identityHash, emailToken})
	if err != nil {
		t.Fatal(err)
	}
	inviteSigningKey, err := base64.StdEncoding.DecodeString(invitePrivkey.Keys.SigningKey)
	if err != nil {
		t.Fatal(err)
	}
	invitePub := inviteSigningKey[32:]
	if !ed25519.Verify(invitePub, msg, sigBytes) {
		t.Fatal("accept signature does not verify with the invite key")
	}

	// The new device got the env key (self-sealed envelope).
	auth := asMap(f.store.auth("user-2"))
	if asString(auth["token"]) != "tok" || asString(auth["deviceId"]) != "device-2" {
		t.Fatalf("auth = %v", auth)
	}
	devicePrivkey, err := rawToPrivkey(auth["privkey"])
	if err != nil {
		t.Fatal(err)
	}
	newDevice := asMap(asMap(asMap(f.api.lastPayload["keys"])["newDevice"])["app-1"])
	wrapped := asMap(asMap(asMap(newDevice["environments"])[testEnvID])["env"])
	var wire crypto.EncryptedData
	wire.Data = asString(wrapped["data"])
	wire.Nonce = asString(wrapped["nonce"])
	deviceRaw := asMap(f.store.graph("user-2")["device-2"])
	devicePubkey, err := decodePubkey(deviceRaw["pubkey"])
	if err != nil {
		t.Fatal(err)
	}
	plain, err := crypto.Decrypt(&wire, devicePubkey, devicePrivkey)
	if err != nil {
		t.Fatal(err)
	}
	if want := asString(f.store.envEntry("user-2", envComposite(testEnvID, "env"))["key"]); string(plain) != want {
		t.Fatalf("wrapped device key = %q, want %q", plain, want)
	}

	if _, ok := f.store.clientSlice("c1")["loadedInvite"]; ok {
		t.Fatal("loadedInvite must clear after accept")
	}
	if !truthy(f.store.clientSlice("c1")["didAcceptInvite"]) {
		t.Fatal("didAcceptInvite must be set")
	}
}

// TestAcceptInviteVerificationFailureRollsBack: a failed signed-root verify
// must not leave the half-registered account/auth in state.
func TestAcceptInviteVerificationFailureRollsBack(t *testing.T) {
	f, identityHash, emailToken, _, _ := inviteLifecycleFixture(t)
	if _, err := f.store.loadKeyable(inviteFlow, "c1", map[string]any{
		"encryptionToken": identityHash + "_" + testEncryptionKey,
		"emailToken":      emailToken,
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	orig := f.api.actionHook
	f.api.actionHook = func(actionType string, payload any) map[string]any {
		res := orig(actionType, payload)
		if actionType == inviteFlow.apiAccept && res != nil {
			wrongPubkey, wrongPrivkey, err := crypto.GenerateKeypair()
			if err != nil {
				t.Fatal(err)
			}
			_ = wrongPubkey
			signed, err := crypto.SignJsonTS(f.trusted, wrongPrivkey)
			if err != nil {
				t.Fatal(err)
			}
			res["signedTrustedRoot"] = map[string]any{"data": signed.Data}
		}
		return res
	}
	beforeDefault := f.store.proc["defaultAccountId"]
	if _, err := f.store.acceptKeyable(inviteFlow, "c1", map[string]any{"deviceName": "d2"}, nil, f.api); err == nil {
		t.Fatal("expected verification failure")
	}
	if f.store.auth("user-2") != nil {
		t.Fatal("failed accept must not leave the auth record")
	}
	// The load-time graph stays (that is expected UI state); the accept's new
	// device/auth must not survive.
	if graph := f.store.graph("user-2"); asMap(graph["device-2"]) != nil {
		t.Fatalf("failed accept must not leave the accepted device: %v", graph)
	}
	if f.store.proc["defaultAccountId"] != beforeDefault {
		t.Fatal("failed accept must not change defaultAccountId")
	}
}

func TestLoadInviteRejectsTamperedHash(t *testing.T) {
	f, identityHash, emailToken, _, loadResponse := inviteLifecycleFixture(t)
	// Flip the invitee email in the response graph: the recomputed hash no
	// longer matches the token.
	asMap(asMap(loadResponse["graph"])["user-2"])["email"] = "other@test"
	f.api.proxy = loadResponse
	_, err := f.store.loadKeyable(inviteFlow, "c1", map[string]any{
		"encryptionToken": identityHash + "_" + testEncryptionKey, "emailToken": emailToken,
	}, nil, f.api)
	if err == nil {
		t.Fatal("tampered invite must fail the integrity check")
	}
	if _, ok := f.store.clientSlice("c1")["loadedInvite"]; ok {
		t.Fatal("failed load must not store the invite")
	}
}

func TestLoadAndAcceptDeviceGrant(t *testing.T) {
	f, identityHash, emailToken, _, _ := keyableLifecycleFixture(t, deviceGrantFlow)
	encryptionToken := identityHash + "_" + testEncryptionKey
	if _, err := f.store.loadKeyable(deviceGrantFlow, "c1", map[string]any{
		"encryptionToken": encryptionToken, "emailToken": emailToken,
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if asString(f.api.lastAuth["type"]) != "loadDeviceGrantAuthParams" {
		t.Fatalf("load auth = %v", f.api.lastAuth)
	}
	if asMap(f.store.clientSlice("c1")["loadedDeviceGrant"]) == nil {
		t.Fatal("loadedDeviceGrant missing")
	}
	if f.api.lastHost != "https://api.test" {
		t.Fatalf("load host = %q", f.api.lastHost)
	}
	if _, err := f.store.acceptKeyable(deviceGrantFlow, "c1", map[string]any{"deviceName": "grant-device"}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if f.api.lastHost != "https://api.test" {
		t.Fatalf("accept host = %q", f.api.lastHost)
	}
	if got := f.api.calls[len(f.api.calls)-1]; got != "envkey/api/ACCEPT_DEVICE_GRANT" {
		t.Fatalf("posted %q", got)
	}
	if asString(f.api.lastAuth["type"]) != "acceptDeviceGrantAuthParams" {
		t.Fatalf("accept auth = %v", f.api.lastAuth)
	}
	if got := numberString(f.api.lastGraphUpdatedAt); got != "1" {
		t.Fatalf("accept graphUpdatedAt = %q, want loaded graphUpdatedAt 1", got)
	}
	if auth := asMap(f.store.auth("user-2")); asString(auth["deviceId"]) != "device-2" || asString(auth["token"]) != "tok" {
		t.Fatalf("auth = %v", auth)
	}
	if !truthy(f.store.clientSlice("c1")["didAcceptDeviceGrant"]) {
		t.Fatal("didAcceptDeviceGrant must be set")
	}
	if _, ok := f.store.clientSlice("c1")["loadedDeviceGrant"]; ok {
		t.Fatal("loadedDeviceGrant must clear after accept")
	}
}

func TestLoadAndRedeemRecoveryKey(t *testing.T) {
	f := newTestFixture(t)
	recoveryPubkey, recoveryPrivkey, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	signedRecoveryPubkey, err := crypto.SignPubkey(recoveryPubkey, f.privkey)
	if err != nil {
		t.Fatal(err)
	}
	phrase, err := crypto.GenerateRecoveryPhrase()
	if err != nil {
		t.Fatal(err)
	}
	identityHash, err := crypto.RecoveryKeyIdentityHash("api.test", phrase)
	if err != nil {
		t.Fatal(err)
	}
	rootHash, err := pubkeyHash(f.pubkey)
	if err != nil {
		t.Fatal(err)
	}
	root := map[string]any{rootHash: []any{"root", rawPubkeyForTest(t, f.pubkey)}}
	signedRoot, err := crypto.SignJsonTS(root, recoveryPrivkey)
	if err != nil {
		t.Fatal(err)
	}
	encPriv, err := crypto.EncryptRecoveryPrivkey(recoveryPrivkey, phrase)
	if err != nil {
		t.Fatal(err)
	}

	graph := map[string]any{
		"org-3":  map[string]any{"type": "org", "id": "org-3", "name": "Org 3"},
		"role-1": map[string]any{"type": "orgRole", "id": "role-1"},
		testUserID: map[string]any{
			"type": "orgUser", "id": testUserID, "email": "creator@test", "orgRoleId": "role-1",
		},
		testDeviceID: map[string]any{
			"type": "orgUserDevice", "id": testDeviceID, "userId": testUserID,
			"pubkey": rawPubkeyForTest(t, f.pubkey), "approvedByType": "creator",
		},
		"user-3": map[string]any{
			"type": "orgUser", "id": "user-3", "email": "recover@test", "orgRoleId": "role-1",
		},
		"recovery-1": map[string]any{
			"type": "recoveryKey", "id": "recovery-1", "userId": "user-3",
			"deviceId": "device-r", "creatorDeviceId": testDeviceID,
			"pubkey": rawPubkeyForTest(t, signedRecoveryPubkey), "signedById": testDeviceID,
		},
		"app-1":      map[string]any{"type": "app", "id": "app-1", "name": "App", "envsOrLocalsUpdatedAt": 100},
		"env-role-1": map[string]any{"type": "environmentRole", "id": "env-role-1"},
		testEnvID: map[string]any{
			"type": "environment", "id": testEnvID, "envParentId": "app-1",
			"environmentRoleId": "env-role-1", "envUpdatedAt": 100,
		},
		"app-role-full": map[string]any{
			"type": "appRole", "id": "app-role-full", "hasFullEnvironmentPermissions": true,
		},
		"app-1|user-3": map[string]any{
			"type": "appUserGrant", "id": "app-1|user-3", "appId": "app-1",
			"userId": "user-3", "appRoleId": "app-role-full",
		},
	}
	envKey, err := crypto.GenerateSymmetricKey()
	if err != nil {
		t.Fatal(err)
	}
	wrappedKey, err := crypto.Encrypt([]byte(envKey), recoveryPubkey, f.privkey)
	if err != nil {
		t.Fatal(err)
	}
	envBlob := crypto.EncryptSymmetric([]byte(`{"FOO":{"val":"bar"}}`), []byte(envKey))

	f.api.proxy = map[string]any{
		"type": "loadedRecoveryKey", "graph": graph, "graphUpdatedAt": 1,
		"signedTrustedRoot": map[string]any{"data": signedRoot.Data},
		"orgId":             "org-3", "timestamp": 10,
		"recoveryKey": map[string]any{
			"id":               "recovery-1",
			"encryptedPrivkey": map[string]any{"data": encPriv.Data, "nonce": encPriv.Nonce},
			"pubkey":           rawPubkeyForTest(t, signedRecoveryPubkey),
			"userId":           "user-3", "deviceId": "device-r", "creatorDeviceId": testDeviceID,
		},
		"envs": map[string]any{
			"keys": map[string]any{
				envComposite(testEnvID, "env"): map[string]any{
					"type": "userEncryptedKey", "encryptedById": testDeviceID,
					"data": encryptedDataForTest(t, wrappedKey),
				},
			},
			"blobs": map[string]any{
				envComposite(testEnvID, "env"): map[string]any{
					"type": "encryptedBlob", "encryptedById": testDeviceID,
					"data": encryptedDataForTest(t, envBlob),
				},
			},
		},
		"changesets": map[string]any{"keys": map[string]any{}, "blobs": map[string]any{}},
	}

	if _, err := f.store.loadRecoveryKey(testUserID, "c1", map[string]any{
		"encryptionKey": phrase, "hostUrl": "api.test", "emailToken": "",
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if f.api.lastHost != "https://api.test" {
		t.Fatalf("host = %q", f.api.lastHost)
	}
	if asString(f.api.lastAuth["type"]) != "loadRecoveryKeyAuthParams" || asString(f.api.lastAuth["identityHash"]) != identityHash {
		t.Fatalf("load auth = %v", f.api.lastAuth)
	}
	if asMap(f.store.clientSlice("c1")["loadedRecoveryKey"]) == nil {
		t.Fatal("loadedRecoveryKey missing")
	}
	if asString(f.store.envEntry("user-3", envComposite(testEnvID, "env"))["key"]) == "" {
		t.Fatal("recovery envs not decrypted")
	}

	// Redeem.
	f.api.actionHook = func(actionType string, payload any) map[string]any {
		if actionType != "envkey/api/REDEEM_RECOVERY_KEY" {
			return nil
		}
		device := asMap(asMap(payload)["device"])
		acceptGraph := map[string]any{}
		for id, obj := range graph {
			acceptGraph[id] = obj
		}
		acceptGraph["device-r2"] = map[string]any{
			"type": "orgUserDevice", "id": "device-r2", "name": asString(device["name"]),
			"userId": "user-3", "pubkey": device["pubkey"],
			"approvedByType": "recoveryKey", "recoveryKeyId": "recovery-1",
		}
		return map[string]any{
			"token": "rtok", "userId": "user-3", "orgId": "org-3", "deviceId": "device-r2",
			"graph": acceptGraph, "graphUpdatedAt": 2, "timestamp": 20,
			"signedTrustedRoot": device["signedTrustedRoot"],
			"hostType":          "cloud", "email": "recover@test", "provider": "email",
			"uid": "recover@test",
		}
	}
	if _, err := f.store.redeemRecoveryKey(testUserID, "c1", map[string]any{"deviceName": "recovered"}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if got := f.api.calls[len(f.api.calls)-1]; got != "envkey/api/REDEEM_RECOVERY_KEY" {
		t.Fatalf("posted %q", got)
	}
	if asString(f.api.lastAuth["type"]) != "redeemRecoveryKeyAuthParams" {
		t.Fatalf("redeem auth = %v", f.api.lastAuth)
	}
	if got := numberString(f.api.lastGraphUpdatedAt); got != "1" {
		t.Fatalf("redeem graphUpdatedAt = %q, want loaded graphUpdatedAt 1", got)
	}
	// Signature over JSON.stringify([identityHash]) with the recovery key.
	sigBytes, err := base64.StdEncoding.DecodeString(asString(f.api.lastAuth["signature"]))
	if err != nil {
		t.Fatal(err)
	}
	msg, err := json.Marshal([]string{identityHash})
	if err != nil {
		t.Fatal(err)
	}
	recoverySigningKey, err := base64.StdEncoding.DecodeString(recoveryPrivkey.Keys.SigningKey)
	if err != nil {
		t.Fatal(err)
	}
	if !ed25519.Verify(recoverySigningKey[32:], msg, sigBytes) {
		t.Fatal("redeem signature does not verify with the recovery key")
	}
	// The new device got the env key.
	auth := asMap(f.store.auth("user-3"))
	devicePrivkey, err := rawToPrivkey(auth["privkey"])
	if err != nil {
		t.Fatal(err)
	}
	newDevice := asMap(asMap(asMap(f.api.lastPayload["keys"])["newDevice"])["app-1"])
	wrapped := asMap(asMap(asMap(newDevice["environments"])[testEnvID])["env"])
	var wire crypto.EncryptedData
	wire.Data = asString(wrapped["data"])
	wire.Nonce = asString(wrapped["nonce"])
	devicePubkey, err := decodePubkey(asMap(f.store.graph("user-3")["device-r2"])["pubkey"])
	if err != nil {
		t.Fatal(err)
	}
	plain, err := crypto.Decrypt(&wire, devicePubkey, devicePrivkey)
	if err != nil {
		t.Fatal(err)
	}
	if want := asString(f.store.envEntry("user-3", envComposite(testEnvID, "env"))["key"]); string(plain) != want {
		t.Fatalf("device key = %q, want %q", plain, want)
	}
	if !truthy(f.store.clientSlice("c1")["didRedeemRecoveryKey"]) {
		t.Fatal("didRedeemRecoveryKey must be set")
	}
	if _, ok := f.store.clientSlice("c1")["loadedRecoveryKey"]; ok {
		t.Fatal("loadedRecoveryKey must clear after redeem")
	}
}
