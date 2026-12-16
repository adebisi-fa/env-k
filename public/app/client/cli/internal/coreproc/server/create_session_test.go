package server

import (
	"encoding/json"
	"strings"
	"testing"
)

// CREATE_SESSION (§7.3 quick win): signed session refresh against the
// account's own host, producer writes, and trusted-root verification.

func TestCreateSession(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	f.api.proxy = map[string]any{
		"type": "tokenSession", "token": "fresh-token",
		"userId": testUserID, "orgId": testOrgID, "deviceId": testDeviceID,
		"graph": f.graph, "graphUpdatedAt": 300, "timestamp": 999,
		"signedTrustedRoot": f.signedRoot,
		"email":             "test@example.test", "provider": "email",
	}
	res, err := f.store.createSession("c1", map[string]any{
		"accountId":              testUserID,
		"emailVerificationToken": "evt",
	}, nil, f.api)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := numberInt(res["timestamp"]); n != 999 {
		t.Fatalf("result = %v", res)
	}
	auth := f.store.auth(testUserID)
	if asString(auth["token"]) != "fresh-token" {
		t.Fatalf("token = %v", auth["token"])
	}
	if n, _ := numberInt(auth["lastAuthAt"]); n != 999 {
		t.Fatalf("lastAuthAt = %v", auth["lastAuthAt"])
	}
	acct := f.store.accountState(testUserID)
	if n, _ := numberInt(acct["graphUpdatedAt"]); n != 300 {
		t.Fatalf("graphUpdatedAt = %v", acct["graphUpdatedAt"])
	}
	if len(asMap(acct["trustedRoot"])) == 0 {
		t.Fatal("verifyCurrentUser must set trustedRoot")
	}

	// The request carried the detached signature and provider token.
	req := f.api.unauthPayload
	if asString(req["emailVerificationToken"]) != "evt" || asString(req["signature"]) == "" {
		t.Fatalf("request = %v", req)
	}
	if asString(req["userId"]) != testUserID || asString(req["provider"]) != "email" {
		t.Fatalf("request identity = %v", req)
	}
	if _, ok := f.store.clientSlice("c1")["isCreatingSession"]; ok {
		t.Fatal("end producer must clear isCreatingSession")
	}
}

func TestCreateSessionRequiresEmailToken(t *testing.T) {
	f := newTestFixture(t)
	_, err := f.store.createSession("c1", map[string]any{"accountId": testUserID}, nil, f.api)
	if err == nil || err.Error() != "emailVerificationToken required" {
		t.Fatalf("err = %v", err)
	}
	c := f.store.clientSlice("c1")
	if asMap(c["createSessionError"]) == nil {
		t.Fatal("failure producer must set createSessionError")
	}
	if _, ok := c["isCreatingSession"]; ok {
		t.Fatal("end producer must clear isCreatingSession on failure")
	}
}

func TestCreateSessionRejectsBadTrustedRoot(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	f.api.proxy = map[string]any{
		"type": "tokenSession", "token": "fresh-token",
		"userId": testUserID, "orgId": testOrgID, "deviceId": testDeviceID,
		"graph": f.graph, "graphUpdatedAt": 300, "timestamp": 999,
		"signedTrustedRoot": map[string]any{"data": "Zm9v"},
	}
	if _, err := f.store.createSession("c1", map[string]any{
		"accountId":              testUserID,
		"emailVerificationToken": "evt",
	}, nil, f.api); err == nil {
		t.Fatal("a bad signedTrustedRoot must fail verification")
	}
}

func TestCreateSessionUsesPayloadAccountWithoutContextAccount(t *testing.T) {
	// UI dispatch on /sign-in/:accountId sends payload.accountId, while a
	// fresh browser/desktop UI may have no selected account in the request
	// context. TS uses payload.accountId to resolve auth and the response
	// diff context.
	f := newTestFixture(t)
	accounts, _ := f.store.proc["orgUserAccounts"].(map[string]any)
	delete(asMap(accounts[testUserID]), "token")
	f.api.proxy = f.session

	body := `{"action":{"type":"envkey/client/CREATE_SESSION","payload":{"accountId":"` + testUserID + `","emailVerificationToken":"evt"}},"context":{"clientId":"c1","hostUrl":"test.local"}}`
	res := runAction(t, f, body)
	var parsed map[string]any
	if err := json.Unmarshal(res.Body.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	if success, _ := parsed["success"].(bool); !success {
		t.Fatalf("sign-in without context accountId failed: %s", res.Body.String())
	}
	if got := asString(f.store.auth(testUserID)["token"]); got != "session-token" {
		t.Fatalf("token after sign-in = %q", got)
	}
	diffsJSON, _ := json.Marshal(parsed["diffs"])
	if !strings.Contains(string(diffsJSON), `"/orgUserAccounts/`+testUserID+`/token"`) {
		t.Fatalf("response diffs do not expose the signed-in account token: %s", diffsJSON)
	}
}

func TestCreateSessionUnknownPayloadAccount(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.createSession("c1", map[string]any{
		"accountId":              "unknown-account",
		"emailVerificationToken": "evt",
	}, nil, f.api); err == nil || err.Error() != "Invalid account" {
		t.Fatalf("err = %v, want Invalid account", err)
	}
	if len(f.api.unauthCalls) != 0 {
		t.Fatalf("unknown account made API calls: %v", f.api.unauthCalls)
	}
}
