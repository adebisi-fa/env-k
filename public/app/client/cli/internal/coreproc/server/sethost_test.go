package server

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSetAccountHostClearsCachedState(t *testing.T) {
	f := loadedEnvFixture(t)
	acct := f.store.accountState(testUserID)
	acct["trustedRoot"] = f.trusted
	acct["signedTrustedRoot"] = f.signedRoot
	acct["graphUpdatedAt"] = 100
	acct["pendingEnvUpdates"] = []any{map[string]any{"meta": map[string]any{"environmentId": testEnvID}}}
	authBefore := f.store.auth(testUserID)
	tokenBefore := asString(authBefore["token"])
	privkeyBefore, _ := json.Marshal(authBefore["privkey"])

	res, err := f.store.setAccountHost(testUserID, "https://envk.example.com:8443")
	if err != nil {
		t.Fatal(err)
	}
	if asString(res["hostUrl"]) != "envk.example.com:8443" ||
		asString(res["oldHostUrl"]) != "test.local" || res["changed"] != true {
		t.Fatalf("result = %+v", res)
	}

	auth := f.store.auth(testUserID)
	if asString(auth["hostUrl"]) != "envk.example.com:8443" {
		t.Fatalf("hostUrl = %v", auth["hostUrl"])
	}
	// Identity material is untouched.
	if asString(auth["token"]) != tokenBefore || asString(auth["deviceId"]) != testDeviceID {
		t.Fatalf("identity mutated: %+v", auth)
	}
	privkeyAfter, _ := json.Marshal(auth["privkey"])
	if string(privkeyAfter) != string(privkeyBefore) {
		t.Fatal("account privkey mutated")
	}

	// Remote cache is gone; local intent is kept.
	for _, key := range []string{"graph", "graphUpdatedAt", "trustedRoot",
		"signedTrustedRoot", "trustedSessionPubkeys", "envs", "changesets",
		"envsFetchedAt", "changesetsFetchedAt"} {
		if _, ok := acct[key]; ok {
			t.Fatalf("%s not cleared: %v", key, acct[key])
		}
	}
	if pending := asSlice(acct["pendingEnvUpdates"]); len(pending) != 1 {
		t.Fatalf("pendingEnvUpdates = %v, want preserved", acct["pendingEnvUpdates"])
	}
}

func TestSetAccountHostUnchangedAndErrors(t *testing.T) {
	f := loadedEnvFixture(t)
	res, err := f.store.setAccountHost(testUserID, "test.local")
	if err != nil {
		t.Fatal(err)
	}
	if res["changed"] != false {
		t.Fatalf("same-host result = %+v", res)
	}
	if len(asMap(f.store.accountState(testUserID)["graph"])) == 0 {
		t.Fatal("same host must not clear the cached graph")
	}

	if _, err := f.store.setAccountHost(testUserID, "http://envk.example.com"); err == nil {
		t.Fatal("http host accepted")
	}
	if _, err := f.store.setAccountHost("missing", "envk.example.com"); err == nil {
		t.Fatal("unknown account accepted")
	}

	f.store.proc["cliKeyAccounts"] = map[string]any{
		sha256Sum([]byte("cli-key")): map[string]any{"type": "clientCliAuth", "hostUrl": "test.local"},
	}
	if _, err := f.store.setAccountHost("cli-key", "envk.example.com"); err == nil ||
		!strings.Contains(err.Error(), "embed their host") {
		t.Fatalf("cli-key account err = %v", err)
	}
}

func TestSetAccountHostAction(t *testing.T) {
	f := loadedEnvFixture(t)
	body := `{"action":{"type":"envkey/client/SET_ACCOUNT_HOST","payload":{"accountId":"` + testUserID +
		`","hostUrl":"https://migrated.example.com"}},"context":{"clientId":"c1","accountIdOrCliKey":"` + testUserID + `"}}`
	rec := runAction(t, f, body)
	if rec.Code != 200 {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var parsed map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	if success, _ := parsed["success"].(bool); !success {
		t.Fatalf("action failed: %s", rec.Body.String())
	}
	payload := asMap(asMap(parsed["resultAction"])["payload"])
	if asString(payload["hostUrl"]) != "migrated.example.com" {
		t.Fatalf("payload = %v", payload)
	}
	if asString(f.store.auth(testUserID)["hostUrl"]) != "migrated.example.com" {
		t.Fatal("auth host not updated")
	}
}
