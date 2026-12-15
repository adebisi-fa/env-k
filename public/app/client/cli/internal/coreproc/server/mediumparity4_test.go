package server

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// context.hostUrl overrides the account/default API host.
func TestRequestHostOverride(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	oldDefault := defaultAPIHost
	defaultAPIHost = "127.0.0.1:1"
	defer func() { defaultAPIHost = oldDefault }()
	f.store.hostOverride = srv.URL

	client := &apiClient{http: srv.Client()}
	if _, err := client.postAPIAction(f.store, testUserID, "envkey/api/TEST",
		map[string]any{}, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/action" {
		t.Fatalf("request path = %q", gotPath)
	}
}

// REFRESH_SESSION refetches loaded environments.
func TestRefreshSessionRefetchesLoadedEnvs(t *testing.T) {
	f := loadedEnvFixture(t)
	acct := f.store.accountState(testUserID)
	acct["envsFetchedAt"] = map[string]any{testAppID: 100}
	delete(asMap(acct["envs"]), envComposite(testEnvID, "env"))
	before := len(f.api.calls)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if f.store.envEntry(testUserID, envComposite(testEnvID, "env")) == nil {
		t.Fatal("refresh must refetch loaded environments")
	}
	fetched := false
	for _, call := range f.api.calls[before:] {
		if call == "envkey/api/FETCH_ENVS" {
			fetched = true
		}
	}
	if !fetched {
		t.Fatal("refresh did not dispatch FETCH_ENVS")
	}
}

// initEnvironmentsIfNeeded initializes missing locals after a session.
func TestInitSessionEnvironmentsCommitsMissingLocals(t *testing.T) {
	f := ownerFixture(t)
	grantWriteAccess(t, f)
	before := len(f.api.calls)
	if err := f.store.initSessionEnvironments(testUserID, nil, f.api); err != nil {
		t.Fatal(err)
	}
	posted := false
	for _, call := range f.api.calls[before:] {
		if call == "envkey/api/UPDATE_ENVS" {
			posted = true
		}
	}
	if !posted {
		t.Fatal("missing locals must trigger COMMIT_ENVS init")
	}
}

// upgradeCryptoIfNeeded commits writable envs when the org predates 2.1.
func TestUpgradeSessionCrypto(t *testing.T) {
	f := ownerFixture(t)
	grantWriteAccess(t, f)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	delete(asMap(graph[testOrgID]), "upgradedCrypto-2.1.0")
	asMap(graph[testEnvID])["envUpdatedAt"] = 100
	delete(asMap(graph[testEnvID]), "upgradedCrypto-2.1.0")
	if err := f.store.updateEntryVal(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": testEnvID, "entryKey": "FOO",
		"update": map[string]any{"val": "pending"},
	}, 1); err != nil {
		t.Fatal(err)
	}
	if err := f.store.upgradeSessionCrypto(testUserID, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if f.api.updatePayload == nil || f.api.updatePayload["upgradeCrypto"] != true {
		t.Fatalf("UPDATE_ENVS payload = %v, want upgradeCrypto:true", f.api.updatePayload)
	}
	blob := asMap(asMap(asMap(f.api.updatePayload["blobs"])[testAppID])["environments"])
	if asMap(asMap(blob[testEnvID])["changesets"]) != nil {
		t.Fatal("upgradeCrypto must not write a changeset blob")
	}
	var sealed crypto.EncryptedData
	envBlob := asMap(asMap(blob[testEnvID])["env"])
	sealed.Data, sealed.Nonce = asString(envBlob["data"]), asString(envBlob["nonce"])
	plain, err := crypto.DecryptSymmetric(&sealed, []byte(f.envKey))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), "pending") {
		t.Fatalf("upgradeCrypto must ignore pending edits: %s", plain)
	}
	if len(pendingUpdates(f)) == 0 {
		t.Fatal("upgradeCrypto must leave pending edits intact")
	}
}

// AUTHENTICATE_CLI_KEY verifies and stores a CLI-key account.
func TestAuthenticateCLIKey(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	encryptionKey := "abcdefghijklmnopqrstuv"
	privkeyJSON, err := json.Marshal(privkeyToRaw(f.privkey))
	if err != nil {
		t.Fatal(err)
	}
	encrypted := crypto.EncryptSymmetric(privkeyJSON, []byte(encryptionKey))
	graphCopy, err := deepCopyJSON(f.graph)
	if err != nil {
		t.Fatal(err)
	}
	graph := asMap(graphCopy)
	asMap(graph[testUserID])["pubkey"] = rawPubkeyForTest(t, f.pubkey)
	f.api.perAction = map[string]map[string]any{
		"envkey/api/AUTHENTICATE_CLI_KEY": {
			"type":              "authenticateCliKeyResult",
			"userId":            testUserID,
			"orgId":             testOrgID,
			"graph":             graph,
			"graphUpdatedAt":    json.Number("120"),
			"signedTrustedRoot": f.signedRoot,
			"timestamp":         json.Number("120"),
			"hostType":          "self-hosted",
			"deploymentTag":     "test",
			"encryptedPrivkey":  map[string]any{"data": encrypted.Data, "nonce": encrypted.Nonce},
		},
	}
	cliKey := "cliid-" + encryptionKey + "-test.local"
	res, err := f.store.authenticateCLIKey("c1", map[string]any{"cliKey": cliKey}, nil, f.api)
	if err != nil {
		t.Fatal(err)
	}
	if asString(res["userId"]) != testUserID || asString(res["type"]) != "clientCliAuth" {
		t.Fatalf("result = %v", res)
	}
	if got := asString(res["hostUrl"]); got != "test.local" {
		t.Fatalf("hostUrl = %q, want bare test.local", got)
	}
	hash := sha256Sum([]byte(cliKey))
	stored := asMap(asMap(f.store.proc["cliKeyAccounts"])[hash])
	if stored == nil || asString(stored["userId"]) != testUserID {
		t.Fatalf("cliKeyAccounts = %v", f.store.proc["cliKeyAccounts"])
	}
	if got := asString(stored["hostUrl"]); got != "test.local" {
		t.Fatalf("stored hostUrl = %q, want test.local", got)
	}
	if got := f.store.effectiveHostURL(cliKey); got != "https://test.local" {
		t.Fatalf("effectiveHostURL = %q, want https://test.local", got)
	}
	acct := f.store.accountState(testUserID)
	if len(asMap(acct["graph"])) == 0 || len(asMap(acct["trustedRoot"])) == 0 {
		t.Fatal("CLI-key auth must store the verified graph/trusted root")
	}
	rawAcct := f.store.accountState(cliKey)
	if len(asMap(rawAcct["graph"])) == 0 || len(asMap(rawAcct["trustedRoot"])) == 0 {
		t.Fatal("CLI-key auth must store the account slice under the raw key")
	}

	authParams, err := f.store.signedAuthParams(cliKey)
	if err != nil {
		t.Fatalf("signedAuthParams(cliKey): %v", err)
	}
	if asString(authParams["type"]) != "cliAuthParams" ||
		asString(authParams["userId"]) != testUserID ||
		asString(authParams["orgId"]) != testOrgID {
		t.Fatalf("cliAuthParams = %v", authParams)
	}
	sig, err := base64.StdEncoding.DecodeString(asString(authParams["signature"]))
	if err != nil {
		t.Fatal(err)
	}
	msg, err := json.Marshal([]string{testUserID, testOrgID})
	if err != nil {
		t.Fatal(err)
	}
	signingKey, err := base64.StdEncoding.DecodeString(f.privkey.Keys.SigningKey)
	if err != nil {
		t.Fatal(err)
	}
	if !ed25519.Verify(signingKey[32:], msg, sig) {
		t.Fatal("cliAuthParams signature does not verify over [userId,orgId]")
	}

	// A key without a host suffix stores the bare default host.
	cloudKey := "cliid2-" + encryptionKey
	cloudRes, err := f.store.authenticateCLIKey("c1", map[string]any{"cliKey": cloudKey}, nil, f.api)
	if err != nil {
		t.Fatal(err)
	}
	if got := asString(cloudRes["hostUrl"]); got != defaultAPIHost {
		t.Fatalf("cloud hostUrl = %q, want %q", got, defaultAPIHost)
	}
	if got := f.store.effectiveHostURL(cloudKey); got != "https://"+defaultAPIHost {
		t.Fatalf("cloud effectiveHostURL = %q", got)
	}
}
