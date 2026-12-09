package server

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// REGISTER (§7.3 quick win): local keygen + signed trusted root + the
// newAccountStateProducer state writes.

func registerResponse() map[string]any {
	return map[string]any{
		"token": "new-token", "userId": "user-2", "orgId": "org-2", "deviceId": "device-2",
		"graph": map[string]any{
			"org-2": map[string]any{
				"type": "org", "id": "org-2", "name": "New Org",
				"settings": map[string]any{
					"crypto": map[string]any{"requiresPassphrase": true, "requiresLockout": true, "lockoutMs": 60000},
				},
			},
		},
		"graphUpdatedAt": 200,
		"timestamp":      1000,
		"hostType":       "cloud",
		"email":          "new@test", "firstName": "New", "lastName": "User",
		"provider": "email", "uid": "new@test",
	}
}

func TestRegisterCreatesAccount(t *testing.T) {
	f := newTestFixture(t)
	// A fresh registration happens with no accounts on the device.
	f.store.proc["orgUserAccounts"] = map[string]any{}
	delete(f.store.proc, "defaultAccountId")
	f.api.proxy = registerResponse()

	res, err := f.store.register("c1", map[string]any{
		"hostType":               "cloud",
		"org":                    map[string]any{"name": "New Org", "settings": map[string]any{}},
		"user":                   map[string]any{"email": "new@test", "firstName": "New", "lastName": "User"},
		"device":                 map[string]any{"name": "my-device"},
		"provider":               "email",
		"emailVerificationToken": "evt",
	}, nil, f.api)
	if err != nil {
		t.Fatal(err)
	}
	if asString(res["token"]) != "new-token" {
		t.Fatalf("register result = %v", res)
	}

	// Request payload: device pubkey + signed trusted root, provider extras.
	req := f.api.unauthPayload
	device := asMap(req["device"])
	if asString(device["name"]) != "my-device" {
		t.Fatalf("device = %v", device)
	}
	signed := asMap(device["signedTrustedRoot"])
	if asString(signed["data"]) == "" {
		t.Fatal("device must carry a signed trusted root")
	}
	if asString(req["emailVerificationToken"]) != "evt" || asString(req["provider"]) != "email" {
		t.Fatalf("request payload = %v", req)
	}

	// The signed root verifies against the device pubkey it embeds.
	rawPubkey := asMap(device["pubkey"])
	pubkey, err := decodePubkey(rawPubkey)
	if err != nil {
		t.Fatal(err)
	}
	rootHash, err := pubkeyHash(pubkey)
	if err != nil {
		t.Fatal(err)
	}

	acct := f.store.accountState("user-2")
	if numberIntOrZero(acct["graphUpdatedAt"]) != 200 {
		t.Fatalf("graphUpdatedAt = %v", acct["graphUpdatedAt"])
	}
	trusted := asMap(acct["trustedRoot"])
	rootEntry := asSlice(trusted[rootHash])
	if len(rootEntry) != 2 || asString(rootEntry[0]) != "root" {
		t.Fatalf("trustedRoot = %v", trusted)
	}

	// orgUserAccounts entry: token + privkey + host metadata + org crypto.
	accounts := asMap(f.store.proc["orgUserAccounts"])
	auth := asMap(accounts["user-2"])
	if auth == nil {
		t.Fatal("orgUserAccounts must gain the new account")
	}
	if asString(auth["token"]) != "new-token" || asString(auth["orgName"]) != "New Org" {
		t.Fatalf("auth = %v", auth)
	}
	if asString(auth["hostUrl"]) != defaultAPIHost {
		t.Fatalf("hostUrl = %v, want %s", auth["hostUrl"], defaultAPIHost)
	}
	if v, _ := auth["requiresPassphrase"].(bool); !v {
		t.Fatalf("requiresPassphrase must come from org settings: %v", auth)
	}
	if ms, _ := numberInt(auth["lockoutMs"]); ms != 60000 {
		t.Fatalf("lockoutMs = %v", auth["lockoutMs"])
	}
	if asString(f.store.proc["defaultAccountId"]) != "user-2" {
		t.Fatalf("defaultAccountId = %v", f.store.proc["defaultAccountId"])
	}
	privkeyJSON, err := json.Marshal(auth["privkey"])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(privkeyJSON), "signingKey") || strings.Contains(string(privkeyJSON), `"signingKey":""`) {
		t.Fatalf("auth privkey = %s", privkeyJSON)
	}
	if _, ok := f.store.clientSlice("c1")["isRegistering"]; ok {
		t.Fatal("end producer must clear isRegistering")
	}
	if _, ok := f.store.clientSlice("c1")["registrationError"]; ok {
		t.Fatal("success must leave registrationError clear")
	}
}

func TestRegisterFailure(t *testing.T) {
	f := newTestFixture(t)
	f.api.unauthErr = errors.New("email already registered")
	_, err := f.store.register("c1", map[string]any{
		"hostType": "cloud",
		"org":      map[string]any{"name": "New Org"},
		"user":     map[string]any{"email": "new@test"},
		"device":   map[string]any{"name": "d"},
	}, nil, f.api)
	if err == nil {
		t.Fatal("expected the registration to fail")
	}
	c := f.store.clientSlice("c1")
	if asMap(c["registrationError"]) == nil {
		t.Fatal("failure producer must set registrationError")
	}
	if _, ok := c["isRegistering"]; ok {
		t.Fatal("end producer must clear isRegistering on failure")
	}
	if asMap(f.store.proc["orgUserAccounts"])["user-2"] != nil {
		t.Fatal("failed registration must not add an account")
	}
}

func TestRegisterSelfHostedDeployUnsupported(t *testing.T) {
	f := newTestFixture(t)
	_, err := f.store.register("c1", map[string]any{
		"hostType": "self-hosted",
		"org":      map[string]any{"name": "Org"},
		"user":     map[string]any{"email": "a@b"},
		"device":   map[string]any{"name": "d"},
	}, nil, f.api)
	if err == nil {
		t.Fatal("self-hosted deployment registration must be refused")
	}
}

func numberIntOrZero(v any) int64 {
	n, _ := numberInt(v)
	return n
}

// TestRegisterHTTPResponseCarriesNewAccount: successAccountIdFn semantics —
// the response diffs must include the new account's graph/trustedRoot.
func TestRegisterHTTPResponseCarriesNewAccount(t *testing.T) {
	f := newTestFixture(t)
	f.store.proc["orgUserAccounts"] = map[string]any{}
	delete(f.store.proc, "defaultAccountId")
	f.api.proxy = registerResponse()
	body := `{"action":{"type":"envkey/client/REGISTER","payload":{"hostType":"cloud","org":{"name":"New Org"},"user":{"email":"new@test"},"device":{"name":"d"},"provider":"email","emailVerificationToken":"evt"}},"context":{"clientId":"c1"}}`
	rec := runAction(t, f, body)
	if rec.Code != 200 {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var res map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if ok, _ := res["success"].(bool); !ok {
		t.Fatalf("response = %v", res)
	}
	sawGraph := false
	for _, raw := range asSlice(res["diffs"]) {
		path := asString(asMap(raw)["path"])
		if path == "/graph" || strings.HasPrefix(path, "/graph/") {
			sawGraph = true
		}
	}
	if !sawGraph {
		t.Fatalf("register diffs must create the new account graph: %v", res["diffs"])
	}
}
