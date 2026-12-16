package server

import (
	"encoding/json"
	"testing"
)

// TestOutdatedGraphRetriesAfterRefresh mirrors handler.ts: a 400
// "client graph outdated" refreshes the session and re-dispatches the root
// action once. INVITE_USERS is the reported case (regenerating a pending
// user's invitation).
func TestOutdatedGraphRetriesAfterRefresh(t *testing.T) {
	f := inviteFixture(t)
	oldJitter := outdatedGraphRefreshMaxJitterMs
	outdatedGraphRefreshMaxJitterMs = 0
	defer func() { outdatedGraphRefreshMaxJitterMs = oldJitter }()

	// Avoid the session-refresh crypto upgrade path (it would post UPDATE_ENVS).
	asMap(asMap(f.store.accountState(testUserID)["graph"])[testOrgID])["upgradedCrypto-2.1.0"] = true
	// The refresh must move graphUpdatedAt; the retried bulk meta uses it.
	f.session["graphUpdatedAt"] = int64(777)
	f.api.outdatedOnce = map[string]bool{"envkey/api/BULK_GRAPH_ACTION": true}

	body := `{"action":{"type":"envkey/client/INVITE_USERS","payload":[{"user":{"email":"invitee@test","orgRoleId":"role-basic"}}]},` +
		`"context":{"clientId":"c1","accountIdOrCliKey":"` + testUserID + `"}}`
	rec := runAction(t, f, body)
	if rec.Code != 200 {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var parsed map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	if success, _ := parsed["success"].(bool); !success {
		t.Fatalf("action did not retry: %s", rec.Body.String())
	}

	var bulk, sessions int
	for _, call := range f.api.calls {
		switch call {
		case "envkey/api/BULK_GRAPH_ACTION":
			bulk++
		case "envkey/api/GET_SESSION":
			sessions++
		}
	}
	if bulk != 2 {
		t.Fatalf("BULK_GRAPH_ACTION calls = %d, want 2 (fail + retry): %v", bulk, f.api.calls)
	}
	if sessions == 0 {
		t.Fatalf("no session refresh before retry: %v", f.api.calls)
	}
	if got := numberString(asMap(asMap(asSlice(f.api.lastRawPayload)[0])["meta"])["graphUpdatedAt"]); got != "777" {
		t.Fatalf("retried graphUpdatedAt = %q, want 777", got)
	}
	if got := numberString(f.store.accountState(testUserID)["graphUpdatedAt"]); got != "150" {
		t.Fatalf("account graphUpdatedAt = %q, want the post-action value 150", got)
	}
}
