package server

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

func TestCreateRecoveryKeyWrapsKeys(t *testing.T) {
	f := inviteFixture(t)
	if grant := asMap(f.store.accountState(testUserID)["graph"])["app-1|user-1"]; grant == nil {
		asMap(f.store.accountState(testUserID)["graph"])["app-1|user-1"] = map[string]any{
			"type": "appUserGrant", "id": "app-1|user-1", "appId": testAppID,
			"userId": testUserID, "appRoleId": "app-role-dev",
		}
	}
	f.api.proxy = map[string]any{
		"graphUpdatedAt": json.Number("170"),
		"diffs": []any{map[string]any{
			"op": "add", "path": "/recovery-1",
			"value": map[string]any{"type": "recoveryKey", "id": "recovery-1", "userId": testUserID},
		}},
	}
	res, err := f.store.createRecoveryKey(testUserID, "c1", nil, f.api)
	if err != nil {
		t.Fatal(err)
	}
	phrase := asString(asMap(res)["encryptionKey"])
	if len(strings.Fields(phrase)) != crypto.RecoveryPhraseLength {
		t.Fatalf("phrase = %q", phrase)
	}
	if err := crypto.ValidateRecoveryPhrase(phrase); err != nil {
		t.Fatalf("invalid phrase: %v", err)
	}

	payload := f.api.lastPayload
	recovery := asMap(payload["recoveryKey"])
	if len(asString(recovery["identityHash"])) != 64 {
		t.Fatalf("identityHash = %v", recovery["identityHash"])
	}
	// The encrypted recovery privkey decrypts with the phrase and matches the
	// signed pubkey.
	encPriv := asMap(recovery["encryptedPrivkey"])
	var encData crypto.EncryptedData
	encData.Data = asString(encPriv["data"])
	encData.Nonce = asString(encPriv["nonce"])
	privkey, err := crypto.DecryptRecoveryPrivkey(&encData, phrase)
	if err != nil {
		t.Fatal(err)
	}
	pubkey, err := decodePubkey(recovery["pubkey"])
	if err != nil {
		t.Fatal(err)
	}
	if err := crypto.VerifyPubkeyWithPrivkey(pubkey, privkey); err != nil {
		t.Fatalf("recovery keypair: %v", err)
	}
	// signedTrustedRoot verifies with the recovery pubkey.
	signedRoot := asMap(payload["signedTrustedRoot"])
	sealed, err := base64.StdEncoding.DecodeString(asString(signedRoot["data"]))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := crypto.VerifySignedCleartext(sealed, pubkey); err != nil {
		t.Fatalf("signedTrustedRoot: %v", err)
	}

	// The user's env key is wrapped to the recovery pubkey and decrypts back.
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

	// Producers + response diff.
	generated := asMap(f.store.clientSlice("c1")["generatedRecoveryKey"])
	if asString(generated["encryptionKey"]) != phrase {
		t.Fatalf("generatedRecoveryKey = %v", generated)
	}
	if _, ok := f.store.clientSlice("c1")["isGeneratingRecoveryKey"]; ok {
		t.Fatal("isGeneratingRecoveryKey must clear")
	}
	if asMap(asMap(f.store.accountState(testUserID)["graph"])["recovery-1"]) == nil {
		t.Fatal("response diff not applied")
	}
}
