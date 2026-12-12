package server

import (
	"encoding/json"
	"testing"
)

// Tier A (port-cli-to-go §7.1): the generic proxy forwards and merges the
// response graph exactly like handler.ts's graphAction success reducer.

func TestProxyGraphActionMergesGraph(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	newGraph := map[string]any{
		testOrgID: map[string]any{"type": "org", "id": testOrgID},
		testAppID: map[string]any{"type": "app", "id": testAppID, "name": "renamed"},
	}
	f.api.proxy = map[string]any{"graph": newGraph, "graphUpdatedAt": json.Number("999")}

	res, err := f.store.proxyGraphAction(testUserID, "envkey/api/RENAME_APP",
		map[string]any{"id": testAppID, "name": "renamed"}, nil, f.api,
		actionSpec{kind: actionAsync, loggableType: "orgAction", graphAction: true})
	if err != nil {
		t.Fatal(err)
	}
	if asString(asMap(asMap(res["graph"])[testAppID])["name"]) != "renamed" {
		t.Fatal("response should carry the new graph (TS aliases the same object)")
	}
	acct := f.store.accountState(testUserID)
	if got := asString(asMap(asMap(acct["graph"])[testAppID])["name"]); got != "renamed" {
		t.Fatalf("merged app name = %q, want renamed", got)
	}
	if got := numberString(acct["graphUpdatedAt"]); got != "999" {
		t.Fatalf("graphUpdatedAt = %q, want 999", got)
	}
}

func TestProxyGraphActionAppliesDiffs(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	f.api.proxy = map[string]any{
		"diffs": []any{
			map[string]any{"op": "replace", "path": "/" + testAppID + "/name", "value": "patched"},
		},
		"graphUpdatedAt": json.Number("1000"),
	}
	if _, err := f.store.proxyGraphAction(testUserID, "envkey/api/UPDATE_APP_SETTINGS",
		map[string]any{"id": testAppID}, nil, f.api,
		actionSpec{kind: actionAsync, loggableType: "orgAction", graphAction: true}); err != nil {
		t.Fatal(err)
	}
	acct := f.store.accountState(testUserID)
	if got := asString(asMap(asMap(acct["graph"])[testAppID])["name"]); got != "patched" {
		t.Fatalf("patched app name = %q, want patched", got)
	}
	if got := numberString(acct["graphUpdatedAt"]); got != "1000" {
		t.Fatalf("graphUpdatedAt = %q, want 1000", got)
	}
}

func TestProxyGraphActionNonGraphLeavesState(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	before := f.store.accountState(testUserID)["graphUpdatedAt"]
	f.api.proxy = map[string]any{"ok": true}
	res, err := f.store.proxyGraphAction(testUserID, "envkey/api/FORGET_DEVICE",
		map[string]any{"id": testDeviceID}, nil, f.api,
		actionSpec{kind: actionAsync, loggableType: "authAction", graphAction: false})
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := res["ok"].(bool); !ok {
		t.Fatal("proxy did not return the API payload")
	}
	acct := f.store.accountState(testUserID)
	if numberString(acct["graphUpdatedAt"]) != numberString(before) {
		t.Fatal("non-graph proxy mutated graphUpdatedAt")
	}
}

func TestProxyGraphActionDropsOrphanedUpdates(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	grantWriteAccess(t, f)
	acct := f.store.accountState(testUserID)
	acct["pendingEnvUpdates"] = []any{
		map[string]any{"meta": map[string]any{"environmentId": "env-gone"}},
		map[string]any{"meta": map[string]any{"environmentId": testEnvID}},
	}
	f.api.proxy = map[string]any{"graph": f.graph, "graphUpdatedAt": json.Number("1001")}
	if _, err := f.store.proxyGraphAction(testUserID, "envkey/api/DELETE_BLOCK",
		map[string]any{"id": "b1"}, nil, f.api,
		actionSpec{kind: actionAsync, loggableType: "orgAction", graphAction: true}); err != nil {
		t.Fatal(err)
	}
	kept := asSlice(acct["pendingEnvUpdates"])
	if len(kept) != 1 {
		t.Fatalf("expected 1 surviving pending update, got %d", len(kept))
	}
	if got := asString(asMap(asMap(kept[0])["meta"])["environmentId"]); got != testEnvID {
		t.Fatalf("survivor env = %q, want %s", got, testEnvID)
	}
}
