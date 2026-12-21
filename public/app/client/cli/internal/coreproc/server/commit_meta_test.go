package server

import (
	"encoding/json"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// Deleting a variable must also drop its meta entry; a stale meta cell is
// merged back into the env on the next read and resurrects the variable.
func TestCommitDropsDeletedVariableFromMeta(t *testing.T) {
	f := loadedEnvFixture(t)
	acct := f.store.accountState(testUserID)
	meta := asMap(asMap(acct["envs"])[envComposite(testEnvID, "meta")])
	meta["env"] = map[string]any{
		"variables": map[string]any{
			"FOO":   map[string]any{},
			"STALE": map[string]any{"isUndefined": true},
		},
		"inherits": map[string]any{},
	}
	f.api.perAction = map[string]map[string]any{
		"envkey/api/UPDATE_ENVS": {"graphUpdatedAt": json.Number("300"), "diffs": []any{}},
	}

	if err := f.store.entryAction(testUserID, actionRemoveEntry, map[string]any{
		"envParentId": testAppID, "environmentId": testEnvID, "entryKey": "STALE",
	}, 1); err != nil {
		t.Fatal(err)
	}
	if err := f.store.commitEnvs(testUserID, map[string]any{
		"pendingEnvironmentIds": []any{testEnvID},
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}

	metaBlob := asMap(asMap(asMap(asMap(f.api.lastPayload["blobs"])[testAppID])["environments"])[testEnvID])["meta"]
	var wire crypto.EncryptedData
	wire.Data = asString(asMap(metaBlob)["data"])
	wire.Nonce = asString(asMap(metaBlob)["nonce"])
	metaKey := asString(f.store.envEntry(testUserID, envComposite(testEnvID, "meta"))["key"])
	plain, err := crypto.DecryptSymmetric(&wire, []byte(metaKey))
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(plain, &parsed); err != nil {
		t.Fatal(err)
	}
	if _, ok := asMap(parsed["variables"])["STALE"]; ok {
		t.Fatalf("deleted variable survived in meta: %s", plain)
	}
}

// A direct commit must fetch environments that are not in state first, like TS
// fetchRequiredEnvs; otherwise it fails with "environment is not fetched".
func TestCommitFetchesMissingEnvironment(t *testing.T) {
	f := loadedEnvFixture(t)
	acct := f.store.accountState(testUserID)
	for _, part := range []string{"env", "meta", "inherits"} {
		delete(asMap(acct["envs"]), envComposite(testEnvID, part))
	}
	f.api.calls = nil
	f.api.perAction = map[string]map[string]any{
		"envkey/api/UPDATE_ENVS": {"graphUpdatedAt": json.Number("300"), "diffs": []any{}},
	}
	if err := f.store.updateEntryVal(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": testEnvID, "entryKey": "FOO",
		"update": map[string]any{"val": "fetched"},
	}, 1); err != nil {
		t.Fatal(err)
	}
	if err := f.store.commitEnvs(testUserID, map[string]any{
		"pendingEnvironmentIds": []any{testEnvID},
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	sawFetch := false
	for _, call := range f.api.calls {
		if call == "envkey/api/FETCH_ENVS" {
			sawFetch = true
		}
	}
	if !sawFetch {
		t.Fatalf("commit did not fetch the missing env: %v", f.api.calls)
	}
	if f.store.envEntry(testUserID, envComposite(testEnvID, "env")) == nil {
		t.Fatal("env was not restored after fetch")
	}
}
