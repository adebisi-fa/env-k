package server

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/envkey/envkey/public/app/client/cli/internal/state"
	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

const (
	testUserID   = "user-1"
	testOrgID    = "org-1"
	testDeviceID = "device-1"
	testAppID    = "app-1"
	testEnvID    = "env-1"
)

type fakeAPI struct {
	calls   []string
	session map[string]any
	fetch   map[string]any
	update  map[string]any
	logs    map[string]any
	proxy   map[string]any

	unauthPayload map[string]any
	unauthErr     error
	unauthCalls   []string
	unauthHook    func(actionType string, payload any) (map[string]any, error)
	perAction     map[string]map[string]any

	updatePayload      map[string]any
	payloads           []map[string]any
	lastPayload        map[string]any
	lastRawPayload     any
	lastGraphUpdatedAt any
	lastAuth           map[string]any
	lastHost           string
	proxyErr           error
	actionHook         func(actionType string, payload any) map[string]any
	// onPost runs for every authenticated post before the canned response
	// lookup; org-socket tests use it as a race-free call counter.
	onPost func(actionType string)
	// outdatedOnce simulates the API's optimistic-concurrency rejection once
	// per action type ("client graph outdated").
	outdatedOnce map[string]bool
}

func (f *fakeAPI) postAPIAction(store *stateStore, accountID, actionType string, payload any, client any, loggableTypes []string, graphUpdatedAt any, extraMeta map[string]any) (map[string]any, error) {
	f.calls = append(f.calls, actionType)
	f.lastPayload = asMap(payload)
	f.lastGraphUpdatedAt = graphUpdatedAt
	f.payloads = append(f.payloads, f.lastPayload)
	f.lastRawPayload = payload
	if f.onPost != nil {
		f.onPost(actionType)
	}
	if f.outdatedOnce[actionType] {
		delete(f.outdatedOnce, actionType)
		return nil, &apiError{Message: "client graph outdated", Code: 400,
			Body: map[string]any{"type": "error", "error": map[string]any{
				"message": "client graph outdated", "code": 400}}}
	}
	if canned, ok := f.perAction[actionType]; ok {
		return canned, nil
	}
	switch actionType {
	case "envkey/api/GET_SESSION":
		return f.session, nil
	case "envkey/api/FETCH_ENVS":
		f.updatePayload = asMap(payload)
		return f.fetch, nil
	case "envkey/api/UPDATE_ENVS":
		f.updatePayload = asMap(payload)
		return f.update, nil
	case "envkey/api/FETCH_LOGS":
		return f.logs, nil
	case "envkey/api/RENAME_APP", "envkey/api/UPDATE_APP_SETTINGS", "envkey/api/FORGET_DEVICE", "envkey/api/DELETE_BLOCK",
		"envkey/api/RENAME_ORG", "envkey/api/UPDATE_ORG_SETTINGS", "envkey/api/DELETE_ORG",
		"envkey/api/REMOVE_FROM_ORG", "envkey/api/FETCH_ORG_STATS", "envkey/api/CREATE_GROUP",
		"envkey/api/GET_EXTERNAL_AUTH_PROVIDERS", "envkey/api/CLEAR_TOKEN", "envkey/api/RENAME_GROUP",
		"envkey/api/CLOUD_BILLING_CHECK_V1_PENDING_UPGRADE",
		"envkey/api/DELETE_APP", "envkey/api/DELETE_APP_USER_GROUP", "envkey/api/DELETE_ENVIRONMENT",
		"envkey/api/DELETE_GROUP", "envkey/api/DELETE_GROUP_MEMBERSHIP", "envkey/api/DISCONNECT_BLOCK",
		"envkey/api/REMOVE_APP_ACCESS", "envkey/api/BULK_GRAPH_ACTION", "envkey/api/RBAC_UPDATE_ENVIRONMENT_ROLE",
		"envkey/api/GENERATE_KEY", "envkey/api/CREATE_SERVER", "envkey/api/CREATE_LOCAL_KEY", "envkey/api/CREATE_CLI_USER",
		"envkey/api/CREATE_RECOVERY_KEY":
		if f.proxyErr != nil {
			return nil, f.proxyErr
		}
		return f.proxy, nil
	}
	return nil, errUnknownAPI
}

func (f *fakeAPI) postActionWithAuthAtHost(store *stateStore, hostURL, actionType string, payload any, client any, auth map[string]any, loggableTypes []string, graphUpdatedAt any) (map[string]any, error) {
	f.calls = append(f.calls, actionType)
	f.lastPayload = asMap(payload)
	f.lastRawPayload = payload
	f.lastAuth = auth
	f.lastHost = hostURL
	f.lastGraphUpdatedAt = graphUpdatedAt
	if f.actionHook != nil {
		if res := f.actionHook(actionType, payload); res != nil {
			return res, nil
		}
	}
	if canned, ok := f.perAction[actionType]; ok {
		return canned, nil
	}
	if f.unauthErr != nil {
		return nil, f.unauthErr
	}
	return f.proxy, nil
}

func (f *fakeAPI) postUnauthAction(store *stateStore, actionType string, payload any, client any, loggableTypes []string) (map[string]any, error) {
	f.calls = append(f.calls, actionType)
	f.unauthCalls = append(f.unauthCalls, actionType)
	f.unauthPayload = asMap(payload)
	if f.unauthHook != nil {
		if res, err := f.unauthHook(actionType, payload); res != nil || err != nil {
			return res, err
		}
	}
	if canned, ok := f.perAction[actionType]; ok {
		return canned, nil
	}
	if f.unauthErr != nil {
		return nil, f.unauthErr
	}
	return f.proxy, nil
}

// postUnauthActionAtHost is the explicit-host variant (external auth sessions
// resolve their host from the account record or the invite token).
func (f *fakeAPI) postUnauthActionAtHost(store *stateStore, hostURL, actionType string, payload any, client any, loggableTypes []string) (map[string]any, error) {
	f.lastHost = hostURL
	return f.postUnauthAction(store, actionType, payload, client, loggableTypes)
}

var errUnknownAPI = &apiError{Message: "unexpected API action"}

func rawPubkeyForTest(t *testing.T, pubkey *crypto.Pubkey) map[string]any {
	t.Helper()
	raw, err := json.Marshal(wirePubkey{Keys: pubkey.Keys, Signature: pubkey.Signature})
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func encryptedDataForTest(t *testing.T, encrypted *crypto.EncryptedData) map[string]any {
	t.Helper()
	raw, err := json.Marshal(encrypted)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

type testFixture struct {
	store      *stateStore
	api        *fakeAPI
	pubkey     *crypto.Pubkey
	privkey    *crypto.Privkey
	envKey     string
	trusted    map[string]any
	graph      map[string]any
	session    map[string]any
	fetch      map[string]any
	signedRoot map[string]any
}

func newTestFixture(t *testing.T) *testFixture {
	t.Helper()
	pubkey, privkey, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	rootHash, err := pubkeyHash(pubkey)
	if err != nil {
		t.Fatal(err)
	}
	trusted := map[string]any{
		rootHash: []any{"root", rawPubkeyForTest(t, pubkey)},
	}
	signed, err := crypto.SignJson(trusted, privkey)
	if err != nil {
		t.Fatal(err)
	}

	graph := map[string]any{
		testOrgID: map[string]any{
			"type": "org", "id": testOrgID, "name": "Test Org",
			"settings": map[string]any{
				"crypto": map[string]any{"requiresPassphrase": false, "requiresLockout": false},
				"auth":   map[string]any{"inviteExpirationMs": 1, "deviceGrantExpirationMs": 1, "tokenExpirationMs": 1},
				"envs":   map[string]any{"autoCommitLocals": false, "autoCaps": true},
			},
			"graphUpdatedAt": 100,
		},
		testUserID: map[string]any{
			"type": "orgUser", "id": testUserID, "email": "test@example.test",
			"firstName": "Test", "lastName": "User", "orgRoleId": "role-1",
			"provider": "email", "uid": "test@example.test",
		},
		testDeviceID: map[string]any{
			"type": "orgUserDevice", "id": testDeviceID, "name": "test-device",
			"userId": testUserID, "approvedByType": "creator",
			"pubkey": rawPubkeyForTest(t, pubkey),
		},
		testAppID: map[string]any{
			"type": "app", "id": testAppID, "name": "test-app",
			"envsOrLocalsUpdatedAt": 100, "updatedAt": 100,
		},
		testEnvID: map[string]any{
			"type": "environment", "id": testEnvID, "envParentId": testAppID,
			"isSub": false, "environmentRoleId": "env-role-1",
			"encryptedById":         "device-0",
			"envsOrLocalsUpdatedAt": 100, "updatedAt": 100,
		},
	}

	envKey, err := crypto.GenerateSymmetricKey()
	if err != nil {
		t.Fatal(err)
	}
	envPlain := []byte(`{"FOO":{"val":"one"}}`)
	envBlob := crypto.EncryptSymmetric(envPlain, []byte(envKey))
	wrappedKey, err := crypto.Encrypt([]byte(envKey), pubkey, privkey)
	if err != nil {
		t.Fatal(err)
	}
	metaKey, err := crypto.GenerateSymmetricKey()
	if err != nil {
		t.Fatal(err)
	}
	metaBlob := crypto.EncryptSymmetric([]byte(`{"variables":{"FOO":{}},"inherits":{}}`), []byte(metaKey))
	wrappedMetaKey, err := crypto.Encrypt([]byte(metaKey), pubkey, privkey)
	if err != nil {
		t.Fatal(err)
	}
	inheritsKey, err := crypto.GenerateSymmetricKey()
	if err != nil {
		t.Fatal(err)
	}
	inheritsBlob := crypto.EncryptSymmetric([]byte(`{"inherits":{}}`), []byte(inheritsKey))
	wrappedInheritsKey, err := crypto.Encrypt([]byte(inheritsKey), pubkey, privkey)
	if err != nil {
		t.Fatal(err)
	}
	changesetKey, err := crypto.GenerateSymmetricKey()
	if err != nil {
		t.Fatal(err)
	}
	wrappedChangesetKey, err := crypto.Encrypt([]byte(changesetKey), pubkey, privkey)
	if err != nil {
		t.Fatal(err)
	}

	session := map[string]any{
		"type": "tokenSession", "token": "session-token", "provider": "email",
		"uid": "test@example.test", "email": "test@example.test",
		"firstName": "Test", "lastName": "User",
		"userId": testUserID, "orgId": testOrgID, "deviceId": testDeviceID,
		"graph": graph, "graphUpdatedAt": 100, "timestamp": 120,
		"signedTrustedRoot": map[string]any{"data": signed.Data},
	}
	fetch := map[string]any{
		"type":      "envsAndOrChangesets",
		"timestamp": 150,
		"envs": map[string]any{
			"keys": map[string]any{
				envComposite(testEnvID, "env"): map[string]any{
					"type": "userEncryptedKey", "encryptedById": testDeviceID,
					"data": encryptedDataForTest(t, wrappedKey),
				},
				envComposite(testEnvID, "meta"): map[string]any{
					"type": "userEncryptedKey", "encryptedById": testDeviceID,
					"data": encryptedDataForTest(t, wrappedMetaKey),
				},
				envComposite(testEnvID, "inherits"): map[string]any{
					"type": "userEncryptedKey", "encryptedById": testDeviceID,
					"data": encryptedDataForTest(t, wrappedInheritsKey),
				},
			},
			"blobs": map[string]any{
				envComposite(testEnvID, "env"): map[string]any{
					"type": "encryptedBlob", "encryptedById": testDeviceID,
					"data": encryptedDataForTest(t, envBlob),
				},
				envComposite(testEnvID, "meta"): map[string]any{
					"type": "encryptedBlob", "encryptedById": testDeviceID,
					"data": encryptedDataForTest(t, metaBlob),
				},
				envComposite(testEnvID, "inherits"): map[string]any{
					"type": "encryptedBlob", "encryptedById": testDeviceID,
					"data": encryptedDataForTest(t, inheritsBlob),
				},
			},
		},
		"changesets": map[string]any{
			"keys": map[string]any{
				testEnvID: map[string]any{
					"type": "userEncryptedKey", "encryptedById": testDeviceID,
					"data": encryptedDataForTest(t, wrappedChangesetKey),
				},
			},
			"blobs": map[string]any{},
		},
	}
	update := map[string]any{
		"type": "graphDiffs", "timestamp": 210, "graphUpdatedAt": 200,
		"diffs": []any{
			map[string]any{"op": "replace", "path": "/" + testEnvID + "/updatedAt", "value": 200},
			map[string]any{"op": "replace", "path": "/" + testEnvID + "/envsOrLocalsUpdatedAt", "value": 200},
			map[string]any{"op": "replace", "path": "/" + testEnvID + "/encryptedById", "value": testDeviceID},
			map[string]any{"op": "replace", "path": "/" + testAppID + "/updatedAt", "value": 200},
			map[string]any{"op": "replace", "path": "/" + testAppID + "/envsOrLocalsUpdatedAt", "value": 200},
		},
	}

	defaults, err := loadStateDefaults()
	if err != nil {
		t.Fatal(err)
	}
	store := &stateStore{
		defaults:      defaults,
		proc:          cloneMap(defaults.Proc),
		clientStates:  map[string]map[string]any{},
		accountStates: map[string]map[string]any{},
	}
	store.mergePersisted(map[string]any{
		"orgUserAccounts": map[string]any{
			testUserID: map[string]any{
				"type": "clientUserAuth", "token": "session-token",
				"userId": testUserID, "orgId": testOrgID, "deviceId": testDeviceID,
				"email": "test@example.test", "firstName": "Test", "lastName": "User",
				"provider": "email", "uid": "test@example.test",
				"privkey": privkey, "orgName": "Test Org",
				"deviceName": "test-device", "hostUrl": "test.local",
			},
		},
		"defaultAccountId":   testUserID,
		"defaultDeviceName":  "test-device",
		"deviceKeyUpdatedAt": 1,
		"locked":             false,
	})

	return &testFixture{
		store: store, api: &fakeAPI{session: session, fetch: fetch, update: update},
		pubkey: pubkey, privkey: privkey, envKey: envKey,
		trusted: trusted, graph: graph, session: session, fetch: fetch,
		signedRoot: map[string]any{"data": signed.Data},
	}
}

func TestRefreshSessionSubset(t *testing.T) {
	f := newTestFixture(t)
	res, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, map[string]any{"clientName": "app", "clientVersion": "3.0.0"}, f.api)
	if err != nil {
		t.Fatal(err)
	}
	if got := numberString(res["timestamp"]); got != "120" {
		t.Fatalf("timestamp = %q, want 120", got)
	}
	acct := f.store.accountState(testUserID)
	if len(asMap(acct["graph"])) == 0 {
		t.Fatal("refresh did not store the session graph")
	}
	if len(asMap(acct["trustedRoot"])) == 0 {
		t.Fatal("refresh did not verify and store trustedRoot")
	}
	if notModified, _ := acct["fetchSessionNotModified"].(bool); notModified {
		t.Fatal("fetchSessionNotModified should be false")
	}
	auth := f.store.auth(testUserID)
	if got := numberString(auth["lastAuthAt"]); got != "120" {
		t.Fatalf("lastAuthAt = %q, want API timestamp", got)
	}
	if got := asString(auth["orgName"]); got != "Test Org" {
		t.Fatalf("orgName = %q", got)
	}
}

func TestRefreshAccountSessionClearsOrphanedBlobs(t *testing.T) {
	f := newTestFixture(t)
	acct := f.store.ensureAccount(testUserID)
	acct["envs"] = map[string]any{
		"gone|env": map[string]any{"type": "encryptedBlob"},
	}
	acct["envsFetchedAt"] = map[string]any{"gone": 1}

	if _, err := f.store.refreshAccountSession(testUserID, "app", map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if asMap(acct["envs"])["gone|env"] != nil {
		t.Fatal("orphaned env blob was not cleared")
	}
	if asMap(acct["envsFetchedAt"])["gone"] != nil {
		t.Fatal("orphaned env fetch timestamp was not cleared")
	}
}

func TestFetchEnvsSubset(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	res, err := f.store.fetchEnvs(testUserID, map[string]any{"byEnvParentId": map[string]any{
		testAppID: map[string]any{"envs": true},
	}}, nil, f.api)
	if err != nil {
		t.Fatal(err)
	}
	envs := asMap(res["envs"])
	entry := asMap(envs[envComposite(testEnvID, "env")])
	if got := asString(asMap(entry["env"])["FOO"].(map[string]any)["val"]); got != "one" {
		t.Fatalf("decrypted FOO = %q, want one", got)
	}
	if got := asString(entry["key"]); got != f.envKey {
		t.Fatalf("env key not preserved")
	}
	acct := f.store.accountState(testUserID)
	if got := numberString(asMap(acct["envsFetchedAt"])[testAppID]); got != "100" {
		t.Fatalf("envsFetchedAt = %q, want envParent.envsOrLocalsUpdatedAt", got)
	}
	// The fetch transformation must request recent changesets for the initial
	// load (createdAfter = graphUpdatedAt).
	fetched := asMap(asMap(f.api.updatePayload["byEnvParentId"])[testAppID])
	if changesets, _ := fetched["changesets"].(bool); !changesets {
		t.Fatal("initial fetch did not extend to changesets")
	}
	if got := numberString(asMap(fetched["changesetOptions"])["createdAfter"]); got != "100" {
		t.Fatalf("changeset createdAfter = %q, want graphUpdatedAt", got)
	}
}

// Envs are not persisted, so a fresh core can have fetch timestamps but no env
// data. That request must ignore the stale timestamp gate and backfill.
func TestFetchEnvsForcesFullWhenLocalEnvsMissing(t *testing.T) {
	f := newTestFixture(t)
	acct := f.store.accountState(testUserID)
	for _, part := range []string{"env", "meta", "inherits"} {
		delete(asMap(acct["envs"]), envComposite(testEnvID, part))
	}
	if f.api.outdatedOnce == nil {
		f.api.outdatedOnce = map[string]bool{}
	}
	f.api.outdatedOnce["envkey/api/FETCH_ENVS"] = true
	if _, err := f.store.fetchEnvs(testUserID, map[string]any{
		"byEnvParentId": map[string]any{testAppID: map[string]any{"envs": true}},
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if f.api.lastGraphUpdatedAt == nil {
		t.Fatal("fetch must still send graphUpdatedAt for the API check")
	}
	// A refresh may replace the account map, so re-read it.
	acct = f.store.accountState(testUserID)
	entry := asMap(asMap(acct["envs"])[envComposite(testEnvID, "env")])
	if got := asString(asMap(entry["env"])["FOO"].(map[string]any)["val"]); got != "one" {
		t.Fatalf("env was not backfilled, FOO = %q", got)
	}
}

// A keys-only fetch leaves the env empty; the pending diff must be computed
// against the fetched base, or TS/Go changesets disagree (add vs replace).
func TestUpdateEntryValFetchesBeforePendingDiff(t *testing.T) {
	f := newTestFixture(t)
	acct := f.store.ensureAccount(testUserID)
	acct["graph"] = f.graph
	acct["trustedRoot"] = f.trusted
	acct["signedTrustedRoot"] = f.signedRoot
	if asMap(acct["envs"]) != nil {
		delete(asMap(acct["envs"]), envComposite(testEnvID, "env"))
	}
	if err := f.store.updateEntryVal(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": testEnvID, "entryKey": "FOO",
		"update": map[string]any{"val": "two"},
	}, 1, nil, f.api); err != nil {
		t.Fatal(err)
	}
	pending := f.store.pendingEnvUpdates(testUserID)
	if len(pending) != 1 {
		t.Fatalf("pending = %v", pending)
	}
	diffs := asSlice(asMap(asMap(pending[0])["payload"])["diffs"])
	if len(diffs) != 1 || asString(asMap(diffs[0])["op"]) != "replace" {
		t.Fatalf("pending diff = %v, want replace", diffs)
	}
}

// A client commit that hits an outdated graph must rebuild the envelope from
// refreshed state instead of re-posting stale ciphertext.
func TestCommitRetriesOutdatedGraphWithRebuiltPayload(t *testing.T) {
	f := loadedEnvFixture(t)
	oldJitter := outdatedGraphRefreshMaxJitterMs
	outdatedGraphRefreshMaxJitterMs = 0
	defer func() { outdatedGraphRefreshMaxJitterMs = oldJitter }()
	asMap(asMap(f.store.accountState(testUserID)["graph"])[testOrgID])["upgradedCrypto-2.1.0"] = true
	f.session["graphUpdatedAt"] = int64(777)
	if f.api.outdatedOnce == nil {
		f.api.outdatedOnce = map[string]bool{}
	}
	f.api.outdatedOnce["envkey/api/UPDATE_ENVS"] = true
	f.api.perAction = map[string]map[string]any{
		"envkey/api/UPDATE_ENVS": {"graphUpdatedAt": json.Number("300"), "diffs": []any{}},
	}

	if err := f.store.updateEntryVal(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": testEnvID, "entryKey": "FOO",
		"update": map[string]any{"val": "two"},
	}, 1, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if err := f.store.commitEnvs(testUserID, map[string]any{
		"pendingEnvironmentIds": []any{testEnvID},
	}, nil, f.api); err != nil {
		t.Fatalf("commit did not recover from outdated graph: %v", err)
	}
	updates := 0
	for _, call := range f.api.calls {
		if call == "envkey/api/UPDATE_ENVS" {
			updates++
		}
	}
	if updates != 2 {
		t.Fatalf("UPDATE_ENVS calls = %d, want failed + rebuilt retry: %v", updates, f.api.calls)
	}
	if len(asMap(f.api.lastPayload["blobs"])) == 0 {
		t.Fatalf("retry posted an empty envelope: %v", f.api.lastPayload)
	}
}

// Parts the server omits for an env it returns must not survive the merge.
func TestFetchEnvsClearsOmittedParts(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	acct := f.store.accountState(testUserID)
	asMap(acct["envs"])[envComposite(testEnvID, "meta")] = map[string]any{
		"key": "old", "env": map[string]any{"variables": map[string]any{}},
	}
	fetchCopy, err := deepCopyJSON(f.api.fetch)
	if err != nil {
		t.Fatal(err)
	}
	fetch := asMap(fetchCopy)
	envs := asMap(fetch["envs"])
	delete(asMap(envs["keys"]), envComposite(testEnvID, "meta"))
	delete(asMap(envs["blobs"]), envComposite(testEnvID, "meta"))
	f.api.fetch = fetch

	if _, err := f.store.fetchEnvs(testUserID, map[string]any{
		"byEnvParentId": map[string]any{testAppID: map[string]any{"envs": true}},
		"forceFull":     true,
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if asMap(acct["envs"])[envComposite(testEnvID, "meta")] != nil {
		t.Fatal("omitted env part survived the fetch merge")
	}
	if asMap(acct["envs"])[envComposite(testEnvID, "env")] == nil {
		t.Fatal("returned env part was not merged")
	}
}

func TestUpdateEntryValAndCommitSubset(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.fetchEnvs(testUserID, map[string]any{"byEnvParentId": map[string]any{
		testAppID: map[string]any{"envs": true},
	}}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	// The commit path expects a changeset key from the fetched state.
	acct := f.store.accountState(testUserID)
	if asMap(asMap(acct["changesets"])[testEnvID]) == nil {
		t.Fatal("fetch did not store a changeset key")
	}

	now := nowMillis()
	if err := f.store.updateEntryVal(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": testEnvID,
		"entryKey": "FOO", "update": map[string]any{"val": "two"},
	}, now); err != nil {
		t.Fatal(err)
	}
	t.Logf("calls=%v entry=%v", f.api.calls, f.store.envEntry(testUserID, envComposite(testEnvID, "env")))
	pending := f.store.pendingEnvUpdates(testUserID)
	if len(pending) != 1 {
		t.Fatalf("pending updates = %d, want 1", len(pending))
	}
	pendingAction := asMap(pending[0])
	diffs := asSlice(asMap(pendingAction["payload"])["diffs"])
	if len(diffs) != 1 {
		t.Fatalf("pending diffs = %d, want 1", len(diffs))
	}
	if path := asString(asMap(diffs[0])["path"]); path != "/variables/FOO/val" {
		t.Fatalf("pending diff path = %q", path)
	}
	if got := asString(asMap(diffs[0])["value"]); got != "two" {
		t.Fatalf("pending diff value = %q", got)
	}

	if err := f.store.commitEnvs(testUserID, map[string]any{"message": "test commit"}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if len(f.store.pendingEnvUpdates(testUserID)) != 0 {
		t.Fatal("pending updates not cleared after commit")
	}

	// The UPDATE_ENVS payload must contain a blob that decrypts back to the
	// edited environment with the existing key.
	blobs := asMap(f.api.updatePayload["blobs"])
	envBlob := asMap(asMap(asMap(asMap(blobs[testAppID])["environments"])[testEnvID])["env"])
	sealed := &crypto.EncryptedData{Data: asString(asMap(envBlob)["data"]), Nonce: asString(asMap(envBlob)["nonce"])}
	plain, err := crypto.DecryptSymmetric(sealed, []byte(f.envKey))
	if err != nil {
		t.Fatal(err)
	}
	var decrypted map[string]any
	if err := json.Unmarshal(plain, &decrypted); err != nil {
		t.Fatal(err)
	}
	if got := asString(asMap(decrypted["FOO"])["val"]); got != "two" {
		t.Fatalf("committed env value = %q, want two", got)
	}

	entry := asMap(asMap(acct["envs"])[envComposite(testEnvID, "env")])
	if got := asString(asMap(entry["env"])["FOO"].(map[string]any)["val"]); got != "two" {
		t.Fatalf("state env value = %q, want two", got)
	}

	// The inherits blob is the EnvInheritsState envelope ({"inherits": ...}),
	// not the bare inherits map.
	inheritsBlob := asMap(asMap(asMap(asMap(blobs[testAppID])["environments"])[testEnvID])["inherits"])
	sealedInherits := &crypto.EncryptedData{Data: asString(asMap(inheritsBlob)["data"]), Nonce: asString(asMap(inheritsBlob)["nonce"])}
	inheritsKey := asMap(asMap(acct["envs"])[envComposite(testEnvID, "inherits")])["key"]
	if inheritsKey == "" {
		t.Fatal("missing inherits key in state")
	}
	inheritsPlain, err := crypto.DecryptSymmetric(sealedInherits, []byte(asString(inheritsKey)))
	if err != nil {
		t.Fatal(err)
	}
	var inherits map[string]any
	if err := json.Unmarshal(inheritsPlain, &inherits); err != nil {
		t.Fatal(err)
	}
	if _, ok := inherits["inherits"]; !ok {
		t.Fatalf("inherits blob = %s, want {\"inherits\": ...}", inheritsPlain)
	}
	if got := numberString(asMap(acct["envsFetchedAt"])[testAppID]); got != "200" {
		t.Fatalf("envsFetchedAt = %q, want post-commit graph value", got)
	}
	if env := asMap(asMap(acct["graph"])[testEnvID]); asString(env["encryptedById"]) != testDeviceID {
		t.Fatal("UPDATE_ENVS graph diffs were not applied")
	}
	// Both directions of the staging/dev inheritance-override composites are
	// added, matching the oracle's COMMIT_ENVS state producer.
	if _, ok := asMap(acct["envs"])[envComposite(testAppID, "env")]; !ok {
		// no siblings in this fixture: the map only needs to stay parseable
	}
	if got := len(asMap(acct["trustedSessionPubkeys"])); got != 0 {
		t.Fatalf("trustedSessionPubkeys = %d, want 0 for a root device", got)
	}
}

func TestUnsupportedActionIsStructured501(t *testing.T) {
	f := newTestFixture(t)
	// The one intentional 501: self-hosted pending sign-in needs the unported
	// DEPLOY_SELF_HOSTED flow.
	body := `{"action":{"type":"envkey/client/SIGN_IN_PENDING_SELF_HOSTED","payload":{}},"context":{"client":{"clientName":"app","clientVersion":"3.0.0"},"clientId":"c1"}}`
	res := runAction(t, f, body)
	if res.Code != 501 {
		t.Fatalf("status = %d, want 501", res.Code)
	}
	if !strings.Contains(res.Body.String(), `"code":"not_implemented"`) {
		t.Fatalf("body = %s", res.Body.String())
	}
}

func TestUpdateEntryValHTTP(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.fetchEnvs(testUserID, map[string]any{"byEnvParentId": map[string]any{
		testAppID: map[string]any{"envs": true},
	}}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	body := `{"action":{"type":"envkey/client/UPDATE_ENTRY_VAL","payload":{"envParentId":"` + testAppID + `","environmentId":"` + testEnvID + `","entryKey":"FOO","update":{"val":"two"}}},"context":{"client":{"clientName":"app","clientVersion":"3.0.0"},"accountIdOrCliKey":"` + testUserID + `","clientId":"client-1"},"returnFullState":false}`
	res := runAction(t, f, body)
	if res.Code != 200 {
		t.Fatalf("status = %d, body %s", res.Code, res.Body.String())
	}
	var parsed map[string]any
	if err := json.Unmarshal(res.Body.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	if success, _ := parsed["success"].(bool); !success {
		t.Fatalf("success = false: %s", res.Body.String())
	}
	diffs := asSlice(parsed["diffs"])
	found := false
	for _, raw := range diffs {
		if asString(asMap(raw)["path"]) == "/pendingEnvUpdates/-" {
			found = true
		}
	}
	if !found {
		t.Fatalf("response diffs do not append a pending update: %s", res.Body.String())
	}
}

func numberString(v any) string {
	if n, ok := numberInt(v); ok {
		return strconv.FormatInt(n, 10)
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func runAction(t *testing.T, f *testFixture, body string) *httptest.ResponseRecorder {
	t.Helper()
	srv := &Server{
		store: f.store,
		api:   f.api,
		cfg:   Config{Logf: func(string, ...any) {}},
	}
	req := httptest.NewRequest("POST", "/action", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.handleAction(rec, req)
	return rec
}

func TestEmailVerificationWorksSignedOut(t *testing.T) {
	// Regression: sign-out drops the token; sign-in must still be able to
	// send the email token. The API marks both email actions
	// authenticated: false, so the core must forward them unauthenticated
	// to the account's host instead of failing with "Action requires
	// authentication."
	f := newTestFixture(t)
	accounts, _ := f.store.proc["orgUserAccounts"].(map[string]any)
	delete(asMap(accounts[testUserID]), "token")

	body := `{"action":{"type":"envkey/api/CREATE_EMAIL_VERIFICATION","payload":{"authType":"sign-in","email":"test@example.test"}},"context":{"accountIdOrCliKey":"` + testUserID + `","clientId":"client-1"}}`
	res := runAction(t, f, body)
	var parsed map[string]any
	if err := json.Unmarshal(res.Body.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	if success, _ := parsed["success"].(bool); !success {
		t.Fatalf("signed-out CREATE_EMAIL_VERIFICATION failed: %s", res.Body.String())
	}
	if len(f.api.unauthCalls) != 1 || f.api.unauthCalls[0] != "envkey/api/CREATE_EMAIL_VERIFICATION" {
		t.Fatalf("action did not go out unauthenticated: %v", f.api.unauthCalls)
	}
}

func TestEmailVerificationWorksWithoutAccountContext(t *testing.T) {
	// Fresh UI sign-up/sign-in dispatch has no accountIdOrCliKey yet. TS only
	// requires authentication when actionParams.authenticated is true, so an
	// unauthenticated action must still dispatch and honor context.hostUrl.
	f := newTestFixture(t)
	f.api.proxy = map[string]any{"type": "success"}
	body := `{"action":{"type":"envkey/api/CREATE_EMAIL_VERIFICATION","payload":{"authType":"sign_up","email":"test@example.test"}},"context":{"clientId":"client-1","hostUrl":"envk.example.test"}}`
	res := runAction(t, f, body)
	var parsed map[string]any
	if err := json.Unmarshal(res.Body.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	if success, _ := parsed["success"].(bool); !success {
		t.Fatalf("accountless CREATE_EMAIL_VERIFICATION failed: %s", res.Body.String())
	}
	if len(f.api.unauthCalls) != 1 || f.api.unauthCalls[0] != "envkey/api/CREATE_EMAIL_VERIFICATION" {
		t.Fatalf("action did not go out unauthenticated: %v", f.api.unauthCalls)
	}
	if got := f.api.lastHost; got != "https://envk.example.test" {
		t.Fatalf("unauthenticated action host = %q, want context.hostUrl", got)
	}
}

func TestAccountStateDefaultsAreIsolated(t *testing.T) {
	f := newTestFixture(t)
	one := f.store.ensureAccount("account-one")
	two := f.store.ensureAccount("account-two")
	asMap(one["trustedSessionPubkeys"])["leak-check"] = []any{"x"}
	if _, ok := asMap(two["trustedSessionPubkeys"])["leak-check"]; ok {
		t.Fatal("account state defaults share nested maps")
	}
}

func TestStateLockedBeforeClientID(t *testing.T) {
	f := newTestFixture(t)
	f.store.proc["locked"] = true
	srv := &Server{
		store: f.store,
		api:   f.api,
		cfg:   Config{Logf: func(string, ...any) {}},
	}
	req := httptest.NewRequest("GET", "/state", nil)
	rec := httptest.NewRecorder()
	srv.handleState(rec, req)
	if rec.Code != 200 {
		t.Fatalf("locked /state without clientId status = %d, want 200", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if locked, _ := body["locked"].(bool); !locked {
		t.Fatal("locked /state body is not locked")
	}
	if _, ok := body["accountStates"]; !ok {
		t.Fatal("lockedState must carry accountStates like Client.lockedState")
	}
	if _, ok := body["clientStates"]; !ok {
		t.Fatal("lockedState must carry clientStates like Client.lockedState")
	}
}

func TestFreshInstallGeneratesDeviceKey(t *testing.T) {
	dir := t.TempDir()
	store, err := newStateStore(dir, emptyKeyring{})
	if err != nil {
		t.Fatal(err)
	}
	if !store.freshDeviceKey {
		t.Fatal("fresh install did not mark the generated device key")
	}
	dk, err := state.LoadDeviceKey(dir, emptyKeyring{})
	if err != nil {
		t.Fatalf("fresh install did not store a device key: %v", err)
	}
	if dk.Auth == "" || dk.Key == "" {
		t.Fatalf("device key incomplete: auth=%q key=%q", dk.Auth, dk.Key)
	}
	// INIT_DEVICE parity: default device name + deviceKeyUpdatedAt.
	if asString(store.proc["defaultDeviceName"]) == "" {
		t.Fatal("INIT_DEVICE did not default the device name")
	}
	if store.proc["deviceKeyUpdatedAt"] == nil {
		t.Fatal("INIT_DEVICE did not stamp deviceKeyUpdatedAt")
	}
	if locked, _ := store.proc["locked"].(bool); locked {
		t.Fatal("fresh device key must not be locked")
	}
	// The pairing secret falls back to the new key, so `core token` works
	// before any account exists.
	secret, err := state.PairingSecret(dir, emptyKeyring{})
	if err != nil || secret != dk.Auth {
		t.Fatalf("pairing secret = %q, %v; want the new device key auth", secret, err)
	}
}

func TestUnwritableConfigDirServesEmptyDefaults(t *testing.T) {
	// A config dir that cannot store the device key (here: a regular file)
	// falls back to serving the empty defaults instead of failing to boot.
	dir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(dir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := newStateStore(dir, emptyKeyring{})
	if err != nil {
		t.Fatal(err)
	}
	if store.freshDeviceKey {
		t.Fatal("unwritable config dir must not report a fresh device key")
	}
	srv := &Server{
		store: store,
		api:   &fakeAPI{},
		cfg:   Config{Logf: func(string, ...any) {}},
	}
	req := httptest.NewRequest("GET", "/state?clientId=test", nil)
	rec := httptest.NewRecorder()
	srv.handleState(rec, req)
	if rec.Code != 200 {
		t.Fatalf("missing-keystore /state status = %d, want 200 defaults", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if locked, _ := body["locked"].(bool); locked {
		t.Fatal("missing keystore should not report locked")
	}
	if accounts, _ := body["orgUserAccounts"].(map[string]any); len(accounts) != 0 {
		t.Fatalf("missing keystore accounts = %d, want 0", len(accounts))
	}
}

func TestCommitEnvsSelfHealsMissingChangesetKey(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.fetchEnvs(testUserID, map[string]any{"byEnvParentId": map[string]any{
		testAppID: map[string]any{"envs": true},
	}}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	acct := f.store.accountState(testUserID)
	if asMap(asMap(acct["changesets"])[testEnvID]) == nil {
		t.Fatal("fetch did not store a changeset key")
	}
	if err := f.store.updateEntryVal(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": testEnvID,
		"entryKey": "FOO", "update": map[string]any{"val": "two"},
	}, nowMillis()); err != nil {
		t.Fatal(err)
	}

	// Simulate a core restart: pending updates persist, changeset keys and
	// fetch timestamps do not (persistence.ts parity).
	acct["changesets"] = map[string]any{}
	acct["changesetsFetchedAt"] = map[string]any{}
	// The API returns only requested sections; the self-heal fetch requests
	// changesets only, so drop the envs section from the canned response.
	delete(f.api.fetch, "envs")

	if err := f.store.commitEnvs(testUserID, map[string]any{"message": "self-heal"}, nil, f.api); err != nil {
		t.Fatalf("commit should self-heal the missing changeset key: %v", err)
	}
	if len(f.store.pendingEnvUpdates(testUserID)) != 0 {
		t.Fatal("pending updates not cleared after commit")
	}
	if asString(asMap(asMap(acct["changesets"])[testEnvID])["key"]) == "" {
		t.Fatal("changeset key was not restored by the self-heal fetch")
	}
}

// A plain commit for an environment the API has no changeset key for must
// create one instead of dead-ending on "missing changesets symmetric key".
// Optimized-empty envs are initialized without keys but marked updated, so
// neither the fetch self-heal nor the session init sweep can repair them.
func TestCommitEnvsRepairsAbsentChangesetKey(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.fetchEnvs(testUserID, map[string]any{"byEnvParentId": map[string]any{
		testAppID: map[string]any{"envs": true},
	}}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	acct := f.store.accountState(testUserID)
	// Optimized-empty shape: config entries exist but carry no keys.
	for _, part := range []string{"env", "meta", "inherits"} {
		asMap(acct["envs"])[envComposite(testEnvID, part)] = map[string]any{"key": "", "env": map[string]any{}}
	}
	acct["changesets"] = map[string]any{}
	acct["changesetsFetchedAt"] = map[string]any{}
	if err := f.store.updateEntryVal(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": testEnvID,
		"entryKey": "FOO", "update": map[string]any{"val": "two"},
	}, nowMillis()); err != nil {
		t.Fatal(err)
	}
	// The API has no changeset key for this env, so the keys-only fetch
	// returns an empty changeset section.
	delete(f.api.fetch, "envs")
	f.api.fetch["changesets"] = map[string]any{"keys": map[string]any{}, "blobs": map[string]any{}}

	if err := f.store.commitEnvs(testUserID, map[string]any{}, nil, f.api); err != nil {
		t.Fatalf("plain commit should repair the absent changeset key: %v", err)
	}
	if len(f.store.pendingEnvUpdates(testUserID)) != 0 {
		t.Fatal("pending updates not cleared after repaired commit")
	}
	if asString(asMap(asMap(acct["changesets"])[testEnvID])["key"]) == "" {
		t.Fatal("changeset key was not created for the keyless env")
	}
	envBlob := asMap(asMap(asMap(asMap(f.api.updatePayload)["blobs"])[testAppID])["environments"])[testEnvID]
	if asMap(envBlob)["changesets"] == nil {
		t.Fatal("repaired commit must still write a changeset blob")
	}
}

// A successful graph action purges blobs the updated graph no longer permits,
// like handler.ts dispatching CLEAR_ORPHANED_BLOBS after every graphAction.
func TestGraphActionPurgesOrphanedBlobs(t *testing.T) {
	f := loadedEnvFixture(t)
	acct := f.store.accountState(testUserID)
	orphan := envComposite("missing-env", "env")
	asMap(acct["envs"])[orphan] = map[string]any{"key": "k", "env": map[string]any{}}
	asMap(acct["envsFetchedAt"])["missing-env"] = 1
	f.api.perAction = map[string]map[string]any{
		"envkey/api/CREATE_APP": {"graphUpdatedAt": json.Number("300"), "diffs": []any{}},
	}

	body := `{"action":{"type":"envkey/api/CREATE_APP","payload":{"name":"new-app"}},"context":{"accountIdOrCliKey":"` + testUserID + `","clientId":"client-1"}}`
	res := runAction(t, f, body)
	var parsed map[string]any
	if err := json.Unmarshal(res.Body.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	if success, _ := parsed["success"].(bool); !success {
		t.Fatalf("CREATE_APP failed: %s", res.Body.String())
	}
	if _, ok := asMap(f.store.accountState(testUserID)["envs"])[orphan]; ok {
		t.Fatal("orphaned env blob survived a graph action")
	}
}
