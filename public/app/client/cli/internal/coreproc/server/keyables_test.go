package server

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// Keyable keygen (task 7.3c): GENERATE_KEY.

func keyableFixture(t *testing.T) *testFixture {
	t.Helper()
	f := loadedEnvFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["role-1"] = map[string]any{"type": "orgRole", "id": "role-1"}
	graph["env-role-1"] = map[string]any{"type": "environmentRole", "id": "env-role-1"}
	asMap(graph[testEnvID])["envUpdatedAt"] = 100
	graph["server-1"] = map[string]any{
		"type": "server", "id": "server-1", "name": "server",
		"appId": testAppID, "environmentId": testEnvID,
	}
	return f
}

func TestGenerateKeyWrapsEnvKey(t *testing.T) {
	f := keyableFixture(t)
	f.api.proxy = map[string]any{
		"graphUpdatedAt": json.Number("130"),
		"diffs": []any{map[string]any{
			"op": "add", "path": "/gen-real",
			"value": map[string]any{
				"type": "generatedEnvkey", "id": "gen-real",
				"keyableParentId": "server-1", "keyableParentType": "server",
				"appId": testAppID, "environmentId": testEnvID,
			},
		}},
	}

	res, err := f.store.generateKey(testUserID, "c1", map[string]any{
		"appId": testAppID, "keyableParentType": "server", "keyableParentId": "server-1",
	}, nil, f.api, 100)
	if err != nil {
		t.Fatal(err)
	}
	if asString(res["keyableParentId"]) != "server-1" {
		t.Fatalf("result = %v", res)
	}
	envkeyIDPart := asString(res["envkeyIdPart"])
	if len(envkeyIDPart) < 3 || envkeyIDPart[:2] != "ek" {
		t.Fatalf("envkeyIdPart = %q", envkeyIDPart)
	}
	encryptionKey := asString(res["encryptionKey"])
	if len(encryptionKey) != 22 {
		t.Fatalf("encryptionKey = %q", encryptionKey)
	}

	if got := f.api.calls[len(f.api.calls)-1]; got != "envkey/api/GENERATE_KEY" {
		t.Fatalf("posted %q", got)
	}
	payload := f.api.lastPayload
	pubkeyRaw := asMap(payload["pubkey"])
	pubkey, err := decodePubkey(pubkeyRaw)
	if err != nil {
		t.Fatal(err)
	}
	// The encrypted privkey decrypts with the returned encryption key.
	encPriv := asMap(payload["encryptedPrivkey"])
	var encData crypto.EncryptedData
	encData.Data = asString(encPriv["data"])
	encData.Nonce = asString(encPriv["nonce"])
	privkey, err := crypto.DecryptRecoveryPrivkey(&encData, encryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := crypto.VerifyPubkeyWithPrivkey(pubkey, privkey); err != nil {
		t.Fatalf("pubkey/privkey mismatch: %v", err)
	}
	// The signed trusted root verifies with the generated pubkey.
	signedRoot := asMap(payload["signedTrustedRoot"])
	sealed, err := base64.StdEncoding.DecodeString(asString(signedRoot["data"]))
	if err != nil {
		t.Fatal(err)
	}
	clear, err := crypto.VerifySignedCleartext(sealed, pubkey)
	if err != nil {
		t.Fatalf("signedTrustedRoot: %v", err)
	}
	root, err := decodeJSONMap(clear)
	if err != nil || len(root) == 0 {
		t.Fatalf("trusted root content = %v, %v", root, err)
	}

	// The env key is wrapped to the generated envkey's pubkey.
	ge := asMap(asMap(asMap(payload["keys"])["keyableParents"])["server-1"])["generatedEnvkey"]
	wrapped := asMap(asMap(asMap(ge)["env"])["data"])
	var wire crypto.EncryptedData
	wire.Data = asString(wrapped["data"])
	wire.Nonce = asString(wrapped["nonce"])
	plain, err := crypto.Decrypt(&wire, f.pubkey, privkey)
	if err != nil {
		t.Fatal(err)
	}
	if want := asString(f.store.envEntry(testUserID, envComposite(testEnvID, "env"))["key"]); string(plain) != want {
		t.Fatalf("wrapped env key = %q, want %q", plain, want)
	}
	if asMap(payload["encryptedByTrustChain"]) == nil {
		t.Fatal("keyable wrapping must carry encryptedByTrustChain")
	}

	// ADD_TRUSTED_SESSION_PUBKEY + generatedEnvkeys producers.
	pubkeyID, err := pubkeyHash(pubkey)
	if err != nil {
		t.Fatal(err)
	}
	session := asMap(f.store.accountState(testUserID)["trustedSessionPubkeys"])
	entry := asSlice(session[pubkeyID])
	if len(entry) != 3 || asString(entry[0]) != "generatedEnvkey" {
		t.Fatalf("trustedSessionPubkeys[%s] = %v", pubkeyID, session[pubkeyID])
	}
	generated := asMap(f.store.clientSlice("c1")["generatedEnvkeys"])
	if asMap(generated["server-1"]) == nil {
		t.Fatalf("generatedEnvkeys = %v", generated)
	}
	if _, ok := asMap(f.store.clientSlice("c1")["isGeneratingKey"])["server-1"]; ok {
		t.Fatal("isGeneratingKey must clear")
	}
}

func TestCreateServerGeneratesKey(t *testing.T) {
	f := keyableFixture(t)
	f.api.perAction = map[string]map[string]any{
		"envkey/api/CREATE_SERVER": {
			"graphUpdatedAt": json.Number("140"),
			"diffs": []any{map[string]any{
				"op": "add", "path": "/server-2",
				"value": map[string]any{
					"type": "server", "id": "server-2", "name": "new",
					"appId": testAppID, "environmentId": testEnvID, "createdAt": json.Number("140"),
				},
			}},
		},
		"envkey/api/GENERATE_KEY": {
			"graphUpdatedAt": json.Number("141"),
			"diffs": []any{map[string]any{
				"op": "add", "path": "/gen-2",
				"value": map[string]any{
					"type": "generatedEnvkey", "id": "gen-2",
					"keyableParentId": "server-2", "keyableParentType": "server",
					"appId": testAppID, "environmentId": testEnvID,
				},
			}},
		},
	}
	if _, err := f.store.createKeyableParent(testUserID, "c1", actionCreateServer, map[string]any{
		"appId": testAppID, "environmentId": testEnvID, "name": "new",
	}, nil, f.api, 100); err != nil {
		t.Fatal(err)
	}
	sawCreate, sawGenerate := false, false
	for _, call := range f.api.calls {
		if call == "envkey/api/CREATE_SERVER" {
			sawCreate = true
		}
		if call == "envkey/api/GENERATE_KEY" {
			sawGenerate = true
		}
	}
	if !sawCreate || !sawGenerate {
		t.Fatalf("calls = %v", f.api.calls)
	}
	generated := asMap(f.store.clientSlice("c1")["generatedEnvkeys"])
	if asMap(generated["server-2"]) == nil {
		t.Fatalf("generatedEnvkeys = %v", generated)
	}
}
