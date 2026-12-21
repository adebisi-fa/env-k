package server

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// api.ts retries 502/503/504 twice before surfacing the failure.
func TestAPIRetriesGatewayFailures(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) <= 2 {
			w.WriteHeader(http.StatusBadGateway)
			w.Write([]byte(`{"error":"upstream"}`))
			return
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	old := apiRetryDelays
	apiRetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { apiRetryDelays = old }()

	client := &apiClient{http: srv.Client()}
	res, err := client.postActionRequestAt(srv.URL, "envkey/api/TEST", map[string]any{}, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if res["ok"] != true || atomic.LoadInt32(&calls) != 3 {
		t.Fatalf("res=%v calls=%d, want success on third attempt", res, calls)
	}
}

// proxy.go clears pending edits the user can no longer write.
func TestClearOrphanedEnvUpdatesUsesAuthz(t *testing.T) {
	f := loadedEnvFixture(t)
	grantWriteAccess(t, f)
	if err := f.store.entryAction(testUserID, actionCreateEntry, map[string]any{
		"environmentId": testEnvID, "entryKey": "NEW", "val": map[string]any{"val": "n"},
	}, 1); err != nil {
		t.Fatal(err)
	}
	if len(pendingUpdates(f)) == 0 {
		t.Fatal("fixture must have a pending update")
	}
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	delete(graph, "grant-1")

	f.store.clearOrphanedEnvUpdates(testUserID)
	if len(pendingUpdates(f)) != 0 {
		t.Fatalf("pending updates = %v, want none after losing write access", pendingUpdates(f))
	}
}

// server.ts omits decrypted env blobs from non-fetch/commit action diffs.
func TestFilterActionDiffState(t *testing.T) {
	snapshot := map[string]any{
		"graph":               map[string]any{"app-1": map[string]any{"id": "app-1"}},
		"envs":                map[string]any{"env-1||env": map[string]any{"key": "k"}},
		"envsFetchedAt":       map[string]any{"app-1": 1},
		"changesets":          map[string]any{"env-1": map[string]any{}},
		"changesetsFetchedAt": map[string]any{"app-1": 1},
		"logs":                []any{},
	}
	for _, actionType := range []string{"envkey/api/RENAME_ORG", actionFetchEnvs, actionCommitEnvs} {
		filtered := filterActionDiffState(actionType, snapshot)
		_, hasEnvs := filtered["envs"]
		if actionType == actionFetchEnvs || actionType == actionCommitEnvs {
			if !hasEnvs {
				t.Fatalf("%s must keep envs", actionType)
			}
			continue
		}
		for _, key := range []string{"envs", "changesets", "envsFetchedAt", "changesetsFetchedAt"} {
			if _, ok := filtered[key]; ok {
				t.Fatalf("%s must omit %s", actionType, key)
			}
		}
		if filtered["graph"] == nil {
			t.Fatal("filter must keep other state")
		}
	}
}

// COMMIT_ENVS with an explicit empty pendingEnvironmentIds commits nothing.
func TestCommitEnvsExplicitEmptyPendingIDs(t *testing.T) {
	f := loadedEnvFixture(t)
	grantWriteAccess(t, f)
	if err := f.store.entryAction(testUserID, actionCreateEntry, map[string]any{
		"environmentId": testEnvID, "entryKey": "NEW", "val": map[string]any{"val": "n"},
	}, 1); err != nil {
		t.Fatal(err)
	}
	before := len(f.api.calls)
	if err := f.store.commitEnvs(testUserID, map[string]any{
		"pendingEnvironmentIds": []any{},
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if len(f.api.calls) != before {
		t.Fatal("explicit empty selection must not commit all pending envs")
	}
	if len(pendingUpdates(f)) == 0 {
		t.Fatal("explicit empty selection must leave pending edits intact")
	}
}

// UPDATE_ENTRY_VAL ignores a circular inheritance update.
func TestUpdateEntryValRejectsCircularInheritance(t *testing.T) {
	f := loadedEnvFixture(t)
	acct := f.store.accountState(testUserID)
	graph := acct["graph"].(map[string]any)
	graph["env-2"] = map[string]any{
		"type": "environment", "id": "env-2", "envParentId": testAppID,
		"environmentRoleId": "env-role-1", "envUpdatedAt": 100,
	}
	acct["envs"].(map[string]any)[envComposite("env-2", "env")] = map[string]any{
		"key": "", "env": map[string]any{
			"X": map[string]any{"val": "two", "inheritsEnvironmentId": testEnvID},
		},
	}

	if err := f.store.updateEntryVal(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": testEnvID, "entryKey": "X",
		"update": map[string]any{"val": "one", "inheritsEnvironmentId": "env-2"},
	}, 1); err != nil {
		t.Fatal(err)
	}
	if len(pendingUpdates(f)) != 0 {
		t.Fatalf("circular inheritance queued pending updates: %v", pendingUpdates(f))
	}
}

// Explicit empty pendingEnvironmentIds must commit nothing even in initEnvs
// and upgradeCrypto modes (TS uses the payload list directly).
func TestCommitEnvsExplicitEmptyPendingIDsInitEnvs(t *testing.T) {
	f := loadedEnvFixture(t)
	f.api.calls = nil
	if err := f.store.commitEnvs(testUserID, map[string]any{
		"pendingEnvironmentIds": []any{}, "initEnvs": true,
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	for _, call := range f.api.calls {
		if call == "envkey/api/UPDATE_ENVS" {
			t.Fatalf("empty selection posted a commit: %v", f.api.calls)
		}
	}
}
