package server

import (
	"encoding/json"
	"testing"
)

func loggedAction(id, txID string) map[string]any {
	return map[string]any{"id": id, "transactionId": txID}
}

func TestFetchLogsAndClearLogs(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	f.api.logs = map[string]any{
		"logs":            []any{loggedAction("a", "tx1"), loggedAction("b", "tx1"), loggedAction("c", "tx2")},
		"totalCount":      json.Number("3"),
		"countReachedLim": nil,
		"deletedGraph":    map[string]any{"gone-1": map[string]any{"type": "orgUser"}},
		"ips":             []any{"1.2.3.4"},
	}

	params := map[string]any{"scope": "org", "orgIds": []any{testOrgID}, "pageNum": json.Number("0")}
	if _, err := f.store.fetchLogs(testUserID, "test-client", params, nil, f.api); err != nil {
		t.Fatal(err)
	}
	proc := f.store.clientSlice("test-client")
	if _, ok := proc["isFetchingLogs"]; ok {
		t.Fatal("isFetchingLogs must be cleared after the fetch")
	}
	pairs := asSlice(proc["loggedActionsWithTransactionIds"])
	if len(pairs) != 2 {
		t.Fatalf("expected 2 transactions, got %d", len(pairs))
	}
	first := asSlice(pairs[0])
	if asString(first[0]) != "tx1" || len(asSlice(first[1])) != 2 {
		t.Fatalf("first group = %v, want tx1 with 2 actions", first)
	}
	if asString(first[0]) == "" {
		t.Fatal("empty transaction id")
	}
	if _, ok := proc["logsTotalCount"]; !ok {
		t.Fatal("logsTotalCount not set on page 0")
	}
	if len(asMap(proc["deletedGraph"])) != 1 || len(asSlice(proc["logIps"])) != 1 {
		t.Fatal("deletedGraph/logIps not stored")
	}
	if asMap(proc["fetchLogParams"])["scope"] != "org" {
		t.Fatal("fetchLogParams not stored")
	}
	if _, ok := asMap(proc["fetchLogParams"])["pageNum"]; ok {
		t.Fatal("fetchLogParams must omit pageNum")
	}

	// Page 2 with the same params appends and keeps the page-0 fields.
	f.api.logs = map[string]any{"logs": []any{loggedAction("d", "tx3")}}
	if _, err := f.store.fetchLogs(testUserID, "test-client", map[string]any{
		"scope": "org", "orgIds": []any{testOrgID}, "pageNum": json.Number("1"),
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if len(asSlice(proc["loggedActionsWithTransactionIds"])) != 3 {
		t.Fatal("page 1 did not append its transaction")
	}

	// A page-0 fetch with different params resets first (stateProducer).
	f.api.logs = map[string]any{"logs": []any{loggedAction("e", "tx4")}}
	if _, err := f.store.fetchLogs(testUserID, "test-client", map[string]any{
		"scope": "user", "pageNum": json.Number("0"),
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	pairs = asSlice(proc["loggedActionsWithTransactionIds"])
	if len(pairs) != 1 || asString(asSlice(pairs[0])[0]) != "tx4" {
		t.Fatalf("changed params did not reset the page: %v", pairs)
	}

	f.store.clearLogs("test-client")
	if len(asSlice(proc["loggedActionsWithTransactionIds"])) != 0 ||
		len(asMap(proc["deletedGraph"])) != 0 || len(asSlice(proc["logIps"])) != 0 {
		t.Fatal("clearLogs did not reset proc fields")
	}
	for _, key := range []string{"fetchLogParams", "fetchLogsError", "logsTotalCount"} {
		if _, ok := proc[key]; ok {
			t.Fatalf("clearLogs left %s", key)
		}
	}
}
