package server

import (
	"encoding/json"
	"testing"
)

func TestProcessRevocationRequestsSignsKeyables(t *testing.T) {
	f := ownerFixture(t)
	pubkey := rawPubkeyForTest(t, f.pubkey)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["target-device"] = map[string]any{
		"type": "orgUserDevice", "id": "target-device", "userId": testUserID,
		"pubkey": pubkey,
	}
	graph["req-1"] = map[string]any{
		"type": "pubkeyRevocationRequest", "id": "req-1", "targetId": "target-device",
	}
	graph["server-1"] = map[string]any{
		"type": "server", "id": "server-1", "signedById": "target-device",
		"pubkey": pubkey,
	}
	f.api.perAction = map[string]map[string]any{
		actionRevokeTrustedPubkeys: {
			"graphUpdatedAt": json.Number("200"),
			"diffs":          []any{},
		},
	}

	if _, err := f.store.processRevocationRequests(testUserID, "c1", nil, nil, f.api); err != nil {
		t.Fatal(err)
	}
	payload := f.api.lastPayload
	if got := asString(asMap(payload["byRequestId"])["req-1"]); got != "target-device" {
		t.Fatalf("byRequestId = %v", payload["byRequestId"])
	}
	signed := asMap(asMap(payload["signedPubkeys"])["server-1"])
	if asString(signed["signature"]) == "" {
		t.Fatalf("keyable was not signed: %v", payload["signedPubkeys"])
	}
	if _, ok := signed["keys"].(map[string]any); !ok {
		t.Fatalf("signed pubkey keys missing: %v", signed)
	}
}

func TestProcessRevocationRequestsRejectsUnauthenticated(t *testing.T) {
	f := ownerFixture(t)
	if _, err := f.store.processRevocationRequests("missing", "c1", nil, nil, f.api); err == nil {
		t.Fatal("expected authentication error")
	}
}
