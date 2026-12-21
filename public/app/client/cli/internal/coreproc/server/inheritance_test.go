package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// inheritanceFixture gives env-1 an inherited cell referencing a committed
// sibling env-2, with env-2's plaintext available to the core.
func inheritanceFixture(t *testing.T) *testFixture {
	t.Helper()
	f := ownerFixture(t)
	acct := f.store.accountState(testUserID)
	graph := acct["graph"].(map[string]any)
	graph["env-2"] = map[string]any{
		"type": "environment", "id": "env-2", "envParentId": testAppID,
		"isSub": false, "environmentRoleId": "env-role-1",
		"envUpdatedAt": 100, "envsOrLocalsUpdatedAt": 100, "updatedAt": 100,
	}

	envs := asMap(acct["envs"])
	baseKey, err := crypto.GenerateSymmetricKey()
	if err != nil {
		t.Fatal(err)
	}
	envs[envComposite("env-2", "env")] = map[string]any{
		"key": baseKey,
		"env": map[string]any{"MONGO_URL": map[string]any{"val": "two"}},
	}
	envs[envComposite("env-2", "meta")] = map[string]any{
		"key": baseKey,
		"env": map[string]any{"variables": map[string]any{"MONGO_URL": map[string]any{}}, "inherits": map[string]any{}},
	}
	envs[envComposite("env-2", "inherits")] = map[string]any{
		"key": baseKey, "env": map[string]any{"inherits": map[string]any{}},
	}

	env1 := asMap(envs[envComposite(testEnvID, "env")])
	if env1 == nil {
		t.Fatal("env-1 not fetched")
	}
	env1["env"] = map[string]any{"MONGO_URL": map[string]any{"inheritsEnvironmentId": "env-2"}}
	if asMap(asMap(acct["changesets"])["env-2"]) == nil {
		changesetKey, err := crypto.GenerateSymmetricKey()
		if err != nil {
			t.Fatal(err)
		}
		if asMap(acct["changesets"]) == nil {
			acct["changesets"] = map[string]any{}
		}
		asMap(acct["changesets"])["env-2"] = map[string]any{"key": changesetKey, "changesets": []any{}}
	}

	f.api.perAction = map[string]map[string]any{
		"envkey/api/UPDATE_ENVS": {"graphUpdatedAt": json.Number("300"), "diffs": []any{}},
	}
	return f
}

func overridePayload(t *testing.T, payload map[string]any, envID, baseID string) map[string]any {
	t.Helper()
	blobs := asMap(asMap(asMap(payload["blobs"])[testAppID])["environments"])
	envBlob := asMap(blobs[envID])
	if envBlob == nil {
		t.Fatalf("missing env blob for %s: %v", envID, blobs)
	}
	overrides := asMap(envBlob["inheritanceOverrides"])
	return asMap(overrides[baseID])
}

func wrappedOverride(t *testing.T, payload map[string]any, envID, baseID string) any {
	t.Helper()
	keys := asMap(payload["keys"])
	return asMap(asMap(asMap(asMap(asMap(asMap(keys["users"])[testUserID])[testDeviceID])[testAppID])["environments"])[envID])["inheritanceOverrides"].(map[string]any)[baseID]
}

func snapshotVal(t *testing.T, f *testFixture, payload map[string]any, envID, baseID, key string) (string, bool) {
	t.Helper()
	sealed := overridePayload(t, payload, envID, baseID)
	if sealed == nil {
		return "", false
	}
	overrideKey := asString(f.store.envEntry(testUserID, configComposite(envID, "env", baseID))["key"])
	var wire crypto.EncryptedData
	wire.Data = asString(sealed["data"])
	wire.Nonce = asString(sealed["nonce"])
	plain, err := crypto.DecryptSymmetric(&wire, []byte(overrideKey))
	if err != nil {
		t.Fatal(err)
	}
	var cells map[string]any
	if err := json.Unmarshal(plain, &cells); err != nil {
		t.Fatal(err)
	}
	cell, ok := cells[key]
	return asString(asMap(cell)["val"]), ok
}

func TestRepairInheritanceWritesSnapshotAndKeys(t *testing.T) {
	f := inheritanceFixture(t)

	if err := f.store.commitEnvs(testUserID, map[string]any{
		"repairInheritance":     true,
		"pendingEnvironmentIds": []any{testEnvID},
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}

	payload := f.api.lastPayload
	sealed := overridePayload(t, payload, testEnvID, "env-2")
	if sealed == nil {
		t.Fatalf("no override blob for env-2: %v", payload["blobs"])
	}

	overrideKey := asString(f.store.envEntry(testUserID, configComposite(testEnvID, "env", "env-2"))["key"])
	if overrideKey == "" {
		t.Fatal("override key not stored in state")
	}
	if value, ok := snapshotVal(t, f, payload, testEnvID, "env-2", "MONGO_URL"); !ok || value != "two" {
		t.Fatalf("snapshot MONGO_URL = %q, present=%v", value, ok)
	}

	wrapped := wrappedOverride(t, payload, testEnvID, "env-2")
	if wrapped == nil {
		t.Fatalf("no wrapped override key: %v", payload["keys"])
	}
	if got := decryptWith(t, wrapped, f.privkey, f.pubkey); got != overrideKey {
		t.Fatalf("wrapped override key = %q, want %q", got, overrideKey)
	}

	// The no-op content commit bumps timestamps and records a changeset.
	envBlob := asMap(asMap(asMap(payload["blobs"])[testAppID])["environments"])[testEnvID]
	if asMap(envBlob)["env"] == nil || asMap(envBlob)["changesets"] == nil {
		t.Fatalf("repair must include env and changeset blobs: %v", envBlob)
	}
}

func TestRepairInheritanceIsIdempotent(t *testing.T) {
	f := inheritanceFixture(t)
	payload := map[string]any{"repairInheritance": true, "pendingEnvironmentIds": []any{testEnvID}}
	if err := f.store.commitEnvs(testUserID, payload, nil, f.api); err != nil {
		t.Fatal(err)
	}
	firstKey := asString(f.store.envEntry(testUserID, configComposite(testEnvID, "env", "env-2"))["key"])
	firstNonce := asString(overridePayload(t, f.api.lastPayload, testEnvID, "env-2")["nonce"])

	if err := f.store.commitEnvs(testUserID, payload, nil, f.api); err != nil {
		t.Fatal(err)
	}
	secondKey := asString(f.store.envEntry(testUserID, configComposite(testEnvID, "env", "env-2"))["key"])
	secondNonce := asString(overridePayload(t, f.api.lastPayload, testEnvID, "env-2")["nonce"])
	if firstKey != secondKey {
		t.Fatalf("repair minted a new key: %q -> %q", firstKey, secondKey)
	}
	if firstNonce == secondNonce {
		t.Fatal("second repair must reseal with a fresh nonce")
	}
}

func TestBaseCommitRefreshesInheritingSibling(t *testing.T) {
	f := inheritanceFixture(t)

	// Change the base value and commit the base environment. This exercises the
	// normal commit path, where the base commit refreshes its inheritors.
	if err := f.store.updateEntryVal(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": "env-2", "entryKey": "MONGO_URL",
		"update": map[string]any{"val": "three"},
	}, 1); err != nil {
		t.Fatal(err)
	}
	if err := f.store.commitEnvs(testUserID, map[string]any{
		"pendingEnvironmentIds": []any{"env-2"},
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}

	if value, ok := snapshotVal(t, f, f.api.lastPayload, testEnvID, "env-2", "MONGO_URL"); !ok || value != "three" {
		t.Fatalf("sibling snapshot MONGO_URL = %q, present=%v", value, ok)
	}
	if wrappedOverride(t, f.api.lastPayload, testEnvID, "env-2") == nil {
		t.Fatal("base commit did not wrap the sibling override key")
	}
}

func TestInheritanceReport(t *testing.T) {
	f := inheritanceFixture(t)
	report, err := f.store.inheritanceReportFor(testUserID, testEnvID)
	if err != nil {
		t.Fatal(err)
	}
	info := report.BaseEnvironment["env-2"]
	if info.KeyState != "missing" {
		t.Fatalf("keyState = %q, want missing", info.KeyState)
	}
	if len(info.Resolved) != 1 || info.Resolved[0] != "MONGO_URL" {
		t.Fatalf("resolved = %v", info.Resolved)
	}
}

func TestInheritanceReportOmittedBaseKey(t *testing.T) {
	f := inheritanceFixture(t)
	envs := asMap(f.store.accountState(testUserID)["envs"])
	envs[envComposite("env-2", "env")] = map[string]any{
		"key": envs[envComposite("env-2", "env")].(map[string]any)["key"],
		"env": map[string]any{},
	}
	report, err := f.store.inheritanceReportFor(testUserID, testEnvID)
	if err != nil {
		t.Fatal(err)
	}
	info := report.BaseEnvironment["env-2"]
	if len(info.Resolved) != 0 || len(info.Omitted) != 1 || info.Omitted[0] != "MONGO_URL" {
		t.Fatalf("report = %#v", info)
	}
}

func TestWrapOverrideKeyFailsClosed(t *testing.T) {
	f := inheritanceFixture(t)
	privkey, err := f.store.accountPrivkey(testUserID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.wrapOverrideKey(testUserID, map[string]any{}, testEnvID, "env-2", "", privkey); err == nil {
		t.Fatal("empty override key must fail")
	}
}

func TestOverrideSnapshotsChainedAndSpecialCells(t *testing.T) {
	f := inheritanceFixture(t)
	acct := f.store.accountState(testUserID)
	graph := acct["graph"].(map[string]any)
	graph["env-3"] = map[string]any{
		"type": "environment", "id": "env-3", "envParentId": testAppID,
		"isSub": false, "environmentRoleId": "env-role-1",
		"envUpdatedAt": 100, "envsOrLocalsUpdatedAt": 100, "updatedAt": 100,
	}
	envs := asMap(acct["envs"])
	key3, err := crypto.GenerateSymmetricKey()
	if err != nil {
		t.Fatal(err)
	}
	envs[envComposite("env-3", "env")] = map[string]any{
		"key": key3, "env": map[string]any{"MONGO_URL": map[string]any{"val": "three"}},
	}
	envs[envComposite("env-3", "meta")] = map[string]any{
		"key": key3, "env": map[string]any{"variables": map[string]any{}, "inherits": map[string]any{}},
	}
	envs[envComposite("env-2", "env")] = map[string]any{
		"key": envs[envComposite("env-2", "env")].(map[string]any)["key"],
		"env": map[string]any{
			"MONGO_URL": map[string]any{"inheritsEnvironmentId": "env-3"},
			"EMPTY":     map[string]any{"val": "", "isEmpty": true},
			"UNDEF":     map[string]any{"isUndefined": true},
		},
	}
	env1 := asMap(envs[envComposite(testEnvID, "env")])
	env1["env"] = map[string]any{
		"MONGO_URL": map[string]any{"inheritsEnvironmentId": "env-2"},
		"EMPTY":     map[string]any{"inheritsEnvironmentId": "env-2"},
		"UNDEF":     map[string]any{"inheritsEnvironmentId": "env-2"},
	}

	snapshots, err := f.store.overrideSnapshots(testUserID, testEnvID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := asString(asMap(snapshots["env-2"].Cells["MONGO_URL"])["inheritsEnvironmentId"]); got != "env-3" {
		t.Fatalf("env-2 chained cell = %#v", snapshots["env-2"].Cells["MONGO_URL"])
	}
	if got := asString(asMap(snapshots["env-3"].Cells["MONGO_URL"])["val"]); got != "three" {
		t.Fatalf("env-3 resolved val = %#v", snapshots["env-3"].Cells["MONGO_URL"])
	}
	if !truthy(asMap(snapshots["env-2"].Cells["EMPTY"])["isEmpty"]) {
		t.Fatalf("empty cell = %#v", snapshots["env-2"].Cells["EMPTY"])
	}
	if !truthy(asMap(snapshots["env-2"].Cells["UNDEF"])["isUndefined"]) {
		t.Fatalf("undefined cell = %#v", snapshots["env-2"].Cells["UNDEF"])
	}

	report, err := f.store.inheritanceReportFor(testUserID, testEnvID)
	if err != nil {
		t.Fatal(err)
	}
	kinds := report.BaseEnvironment["env-2"].Kinds
	if kinds["MONGO_URL"] != "chained" || kinds["EMPTY"] != "empty" || kinds["UNDEF"] != "undefined" {
		t.Fatalf("kinds = %#v", kinds)
	}
}

func TestKeyableParentOverrideKeysAndTrustChain(t *testing.T) {
	f := inheritanceFixture(t)
	envkeyPub, envkeyPriv, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	graph := f.store.graph(testUserID)
	graph["lk-1"] = map[string]any{
		"type": "localKey", "id": "lk-1", "environmentId": testEnvID,
		"appId": testAppID, "userId": testUserID,
	}
	graph["ge-1"] = map[string]any{
		"type": "generatedEnvkey", "id": "ge-1", "keyableParentId": "lk-1",
		"pubkey": rawPubkeyForTest(t, envkeyPub),
	}

	if err := f.store.commitEnvs(testUserID, map[string]any{
		"repairInheritance":     true,
		"pendingEnvironmentIds": []any{testEnvID},
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}

	keys := asMap(f.api.lastPayload["keys"])
	entry := asMap(asMap(asMap(asMap(asMap(keys["keyableParents"])["lk-1"])["ge-1"])["inheritanceOverrides"])["env-2"])["data"]
	if entry == nil {
		t.Fatalf("no keyable override entry: %v", keys["keyableParents"])
	}
	overrideKey := asString(f.store.envEntry(testUserID, configComposite(testEnvID, "env", "env-2"))["key"])
	if got := decryptWith(t, entry, envkeyPriv, f.pubkey); got != overrideKey {
		t.Fatalf("wrapped keyable override = %q, want %q", got, overrideKey)
	}
	if f.api.lastPayload["encryptedByTrustChain"] == nil {
		t.Fatal("keyable parent present but trust chain missing")
	}
}

func TestOverrideKeyablesBlockEnvironment(t *testing.T) {
	f := inheritanceFixture(t)
	envkeyPub, _, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	graph := f.store.graph(testUserID)
	graph["block-1"] = map[string]any{"type": "block", "id": "block-1", "name": "Shared"}
	graph["appBlock-1"] = map[string]any{
		"type": "appBlock", "id": "appBlock-1", "appId": testAppID,
		"blockId": "block-1", "orderIndex": int64(0),
	}
	graph["benv-1"] = map[string]any{
		"type": "environment", "id": "benv-1", "envParentId": "block-1",
		"environmentRoleId": "env-role-1", "envUpdatedAt": 100,
	}
	graph["lk-block"] = map[string]any{
		"type": "localKey", "id": "lk-block", "environmentId": testEnvID,
		"appId": testAppID, "userId": testUserID,
	}
	graph["ge-block"] = map[string]any{
		"type": "generatedEnvkey", "id": "ge-block", "keyableParentId": "lk-block",
		"pubkey": rawPubkeyForTest(t, envkeyPub),
	}

	targets := f.store.overrideKeyables(testUserID, "benv-1")
	found := false
	for _, target := range targets {
		if asString(target.obj["id"]) != "lk-block" {
			continue
		}
		found = true
		want := "blockKeyableParents,block-1"
		if got := strings.Join(target.path, ","); got != want {
			t.Fatalf("path = %q, want %q", got, want)
		}
	}
	if !found {
		t.Fatalf("connected app local key missing from override keyables: %#v", targets)
	}
}

func TestRepairSkipsEmptySnapshot(t *testing.T) {
	f := inheritanceFixture(t)
	envs := asMap(f.store.accountState(testUserID)["envs"])
	envs[envComposite("env-2", "env")] = map[string]any{
		"key": envs[envComposite("env-2", "env")].(map[string]any)["key"],
		"env": map[string]any{},
	}
	if err := f.store.commitEnvs(testUserID, map[string]any{
		"repairInheritance":     true,
		"pendingEnvironmentIds": []any{testEnvID},
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if sealed := overridePayload(t, f.api.lastPayload, testEnvID, "env-2"); sealed != nil {
		t.Fatalf("empty snapshot must not write an override part: %v", sealed)
	}
	if key := f.store.configKey(testUserID, configComposite(testEnvID, "env", "env-2")); key != "" {
		t.Fatalf("empty snapshot minted a key: %q", key)
	}
}

func TestCommitWithoutInheritanceAddsNoOverrides(t *testing.T) {
	f := ownerFixture(t)
	f.api.perAction = map[string]map[string]any{
		"envkey/api/UPDATE_ENVS": {"graphUpdatedAt": json.Number("300"), "diffs": []any{}},
	}
	if err := f.store.updateEntryVal(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": testEnvID, "entryKey": "FOO",
		"update": map[string]any{"val": "changed"},
	}, 1); err != nil {
		t.Fatal(err)
	}
	if err := f.store.commitEnvs(testUserID, map[string]any{
		"pendingEnvironmentIds": []any{testEnvID},
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	for _, rawParent := range asMap(f.api.lastPayload["blobs"]) {
		for _, rawEnv := range asMap(asMap(rawParent)["environments"]) {
			if asMap(rawEnv)["inheritanceOverrides"] != nil {
				t.Fatalf("unexpected inheritanceOverrides: %v", rawEnv)
			}
		}
	}
}

func TestDryRunMakesNoAPICall(t *testing.T) {
	f := inheritanceFixture(t)
	f.api.calls = nil
	if _, err := f.store.inheritanceRepairReport(testUserID, map[string]any{
		"pendingEnvironmentIds": []any{testEnvID},
	}); err != nil {
		t.Fatal(err)
	}
	if len(f.api.calls) != 0 {
		t.Fatalf("dry run called the API: %v", f.api.calls)
	}
}
