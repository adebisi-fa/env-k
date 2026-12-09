package server

import (
	"encoding/json"
	"testing"
)

// Env editor entry + row actions (port-cli-to-go §7.2).

// grantWriteAccess adds an app role with full env permissions plus a grant to
// the acting user, and lets them read their own locals.
func grantWriteAccess(t *testing.T, f *testFixture) {
	t.Helper()
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["role-1"] = map[string]any{"type": "orgRole", "id": "role-1"}
	graph["env-role-1"] = map[string]any{"type": "environmentRole", "id": "env-role-1"}
	graph["app-role-full"] = map[string]any{
		"type": "appRole", "id": "app-role-full",
		"hasFullEnvironmentPermissions": true,
		"permissions":                   []any{"app_read_own_locals"},
	}
	graph["grant-1"] = map[string]any{
		"type": "appUserGrant", "id": "grant-1",
		"userId": testUserID, "appId": testAppID, "appRoleId": "app-role-full",
	}
}

func loadedEnvFixture(t *testing.T) *testFixture {
	t.Helper()
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.fetchEnvs(testUserID, map[string]any{"envParentIds": []any{testAppID}}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	return f
}

func pendingUpdates(f *testFixture) []any {
	return asSlice(f.store.accountState(testUserID)["pendingEnvUpdates"])
}

func TestEntryActionsQueuePendingUpdates(t *testing.T) {
	f := loadedEnvFixture(t)

	// CREATE_ENTRY NEWKEY = "n"
	if err := f.store.entryAction(testUserID, actionCreateEntry, map[string]any{
		"environmentId": testEnvID, "entryKey": "NEW", "val": map[string]any{"val": "n"},
	}, 1); err != nil {
		t.Fatal(err)
	}
	updates := pendingUpdates(f)
	if len(updates) != 1 || asString(updates[0].(map[string]any)["type"]) != actionCreateEntry {
		t.Fatalf("expected 1 CREATE_ENTRY pending update, got %v", updates)
	}

	// UPDATE_ENTRY rename NEW -> RENAMED: NEW exists only in the pending
	// state, so clearOverwritten drops the create and the re-diff against the
	// committed env is empty — TS queues that empty pending (no second
	// diffs.length check after clearOverwritten, updates.ts:96-121) and Go
	// matches byte for byte.
	if err := f.store.entryAction(testUserID, actionUpdateEntry, map[string]any{
		"environmentId": testEnvID, "entryKey": "NEW", "newEntryKey": "RENAMED",
	}, 2); err != nil {
		t.Fatal(err)
	}
	updates = pendingUpdates(f)
	if len(updates) != 1 || len(asSlice(asMap(asMap(updates[0])["payload"])["diffs"])) != 0 {
		t.Fatalf("rename of a pending-only key must leave one empty-diff pending: %v", updates)
	}

	// REMOVE_ENTRY RENAMED: absent from the committed env -> first empty check
	// short-circuits, the junk pending is untouched.
	if err := f.store.entryAction(testUserID, actionRemoveEntry, map[string]any{
		"environmentId": testEnvID, "entryKey": "RENAMED",
	}, 3); err != nil {
		t.Fatal(err)
	}
	if len(pendingUpdates(f)) != 1 {
		t.Fatalf("remove of an absent key must be a no-op: %v", pendingUpdates(f))
	}

	// UPDATE_ENTRY on the committed FOO renames it with its committed value
	// (the empty-diff junk pending has no entryKeys, so it is not overwritten).
	if err := f.store.entryAction(testUserID, actionUpdateEntry, map[string]any{
		"environmentId": testEnvID, "entryKey": "FOO", "newEntryKey": "FOO2",
	}, 4); err != nil {
		t.Fatal(err)
	}
	updates = pendingUpdates(f)
	if len(updates) != 2 {
		t.Fatalf("expected junk + FOO rename queued, got %v", updates)
	}
	sawAdd := false
	for _, raw := range updates {
		for _, op := range asSlice(asMap(asMap(raw)["payload"])["diffs"]) {
			if asString(asMap(op)["op"]) == "add" && asString(asMap(op)["path"]) == "/variables/FOO2" {
				sawAdd = true
			}
		}
	}
	if !sawAdd {
		t.Fatalf("rename diff must add /variables/FOO2: %v", updates)
	}
}

func TestRowActionsRequireWritePermission(t *testing.T) {
	f := loadedEnvFixture(t)
	err := f.store.rowAction(testUserID, actionUpdateEntryRow, map[string]any{
		"envParentId": testAppID, "entryKey": "FOO", "newEntryKey": "FOO2",
	}, 1)
	if err == nil {
		t.Fatal("unganted user must not pass the write check")
	}
	if err != errEntryWrite {
		t.Fatalf("err = %v, want errEntryWrite", err)
	}
}

func TestRowActionsWithGrant(t *testing.T) {
	f := loadedEnvFixture(t)
	grantWriteAccess(t, f)

	// UPDATE_ENTRY_ROW renames FOO across the env parent's environments.
	if err := f.store.rowAction(testUserID, actionUpdateEntryRow, map[string]any{
		"envParentId": testAppID, "entryKey": "FOO", "newEntryKey": "FOO2",
	}, 1); err != nil {
		t.Fatal(err)
	}
	updates := pendingUpdates(f)
	if len(updates) != 1 || asString(asMap(asMap(updates[0])["meta"])["environmentId"]) != testEnvID {
		t.Fatalf("UPDATE_ENTRY_ROW pending = %v", updates)
	}

	// CREATE_ENTRY_ROW covers real envs and own locals ("app|user").
	if err := f.store.rowAction(testUserID, actionCreateEntryRow, map[string]any{
		"envParentId": testAppID,
		"entryKey":    "NEW",
		"vals": map[string]any{
			testEnvID:                    map[string]any{"val": "v"},
			testAppID + "|" + testUserID: nil, // undefined locals value
		},
	}, 2); err != nil {
		t.Fatal(err)
	}
	updates = pendingUpdates(f)
	if len(updates) != 3 {
		t.Fatalf("expected rename + env create + locals create, got %v", updates)
	}
	localsQueued := false
	for _, raw := range updates {
		meta := asMap(asMap(raw)["meta"])
		if asString(meta["environmentId"]) == testAppID+"|"+testUserID {
			localsQueued = true
			diffs := asSlice(asMap(asMap(raw)["payload"])["diffs"])
			found := false
			for _, op := range diffs {
				if asString(asMap(op)["path"]) == "/variables/NEW" {
					found = true
					val := asMap(asMap(op)["value"])
					if v, ok := val["isUndefined"].(bool); !ok || !v {
						t.Fatalf("nil locals val must become {isUndefined:true}: %v", val)
					}
				}
			}
			if !found {
				t.Fatalf("locals pending missing NEW diff: %v", diffs)
			}
		}
	}
	if !localsQueued {
		t.Fatal("own-locals create must queue a pending update")
	}

	// REMOVE_ENTRY_ROW drops FOO2 (renamed) from every env.
	if err := f.store.rowAction(testUserID, actionRemoveEntryRow, map[string]any{
		"envParentId": testAppID, "entryKey": "FOO2",
	}, 3); err != nil {
		t.Fatal(err)
	}
	if len(pendingUpdates(f)) == 0 {
		t.Fatal("REMOVE_ENTRY_ROW must queue removals")
	}
}

func TestRowActionRequiresAuth(t *testing.T) {
	f := newTestFixture(t)
	err := f.store.rowAction("", actionRemoveEntryRow, map[string]any{
		"envParentId": testAppID, "entryKey": "FOO",
	}, 1)
	if err != errEntryAuth {
		t.Fatalf("err = %v, want errEntryAuth", err)
	}
}

func TestUpdateOrgSettingsLockoutRemoval(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	auth := f.store.auth(testUserID)
	auth["requiresLockout"] = true
	auth["lockoutMs"] = json.Number("60000")
	f.api.proxy = map[string]any{"graph": f.graph, "graphUpdatedAt": json.Number("101")}
	if _, err := f.store.proxiedAction(testUserID, "test-client", "envkey/api/UPDATE_ORG_SETTINGS",
		map[string]any{"crypto": map[string]any{"requiresLockout": false}},
		nil, f.api, actionSpec{kind: actionAsync, loggableType: "orgAction", graphAction: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.store.auth(testUserID)["lockoutMs"]; ok {
		t.Fatal("requiresLockout=false must delete lockoutMs")
	}
}
