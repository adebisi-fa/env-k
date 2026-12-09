package server

import (
	"encoding/json"
	"testing"
)

// Revocation proposers (§7.3a): the graphProposer is local-only; the POST
// carries the payload plus an empty config envelope, and the key-set diff is
// empty because revocations only remove access.

func TestRevocationProxiesCarryEmptyEnvelope(t *testing.T) {
	actions := []string{
		"envkey/api/DELETE_APP",
		"envkey/api/DELETE_APP_USER_GROUP",
		"envkey/api/DELETE_ENVIRONMENT",
		"envkey/api/DELETE_GROUP",
		"envkey/api/DELETE_GROUP_MEMBERSHIP",
		"envkey/api/DISCONNECT_BLOCK",
		"envkey/api/REMOVE_APP_ACCESS",
	}
	for _, actionType := range actions {
		t.Run(actionType, func(t *testing.T) {
			f := newTestFixture(t)
			if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
				t.Fatal(err)
			}
			f.api.proxy = map[string]any{
				"graphUpdatedAt": json.Number("101"),
				"diffs": []any{
					map[string]any{"op": "add", "path": "/" + testAppID + "/deletedAt", "value": json.Number("100")},
				},
			}
			spec := recordedActionSubset[actionType]
			if !spec.envParams || !spec.graphAction {
				t.Fatalf("spec = %+v", spec)
			}
			_, err := f.store.proxiedAction(testUserID, "test-client", actionType,
				map[string]any{"id": testAppID}, nil, f.api, spec)
			if err != nil {
				t.Fatal(err)
			}

			// Request: original payload + empty keys/blobs.
			posted := f.api.lastPayload
			if asString(posted["id"]) != testAppID {
				t.Fatalf("payload = %v", posted)
			}
			keys, keysOK := posted["keys"].(map[string]any)
			blobs, blobsOK := posted["blobs"].(map[string]any)
			if !keysOK || !blobsOK || len(keys) != 0 || len(blobs) != 0 {
				t.Fatalf("envelope = keys:%v blobs:%v", posted["keys"], posted["blobs"])
			}

			// Response diff applied.
			app := asMap(asMap(f.store.accountState(testUserID)["graph"])[testAppID])
			if n, _ := numberInt(app["deletedAt"]); n != 100 {
				t.Fatalf("deletedAt = %v", app["deletedAt"])
			}

			// removeObjectProducers: isRemoving/removeErrors keyed by id clear
			// on success.
			c := f.store.clientSlice("test-client")
			if _, ok := asMap(c["isRemoving"])[testAppID]; ok {
				t.Fatal("isRemoving must be cleared on success")
			}
			if _, ok := asMap(c["removeErrors"])[testAppID]; ok {
				t.Fatal("removeErrors must stay clear on success")
			}
		})
	}
}

func TestRevocationProxyFailureRunsRemoveProducers(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	f.api.proxyErr = errUnknownAPI
	_, err := f.store.proxiedAction(testUserID, "test-client", "envkey/api/DELETE_APP",
		map[string]any{"id": testAppID}, nil, f.api, recordedActionSubset["envkey/api/DELETE_APP"])
	if err == nil {
		t.Fatal("expected the API call to fail")
	}
	c := f.store.clientSlice("test-client")
	errs := asMap(c["removeErrors"])
	if errs[testAppID] == nil {
		t.Fatalf("removeErrors must record the failure: %v", errs)
	}
	if _, ok := asMap(c["isRemoving"])[testAppID]; ok {
		t.Fatal("isRemoving must be cleared after failure")
	}
}
