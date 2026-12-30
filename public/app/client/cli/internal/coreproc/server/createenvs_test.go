package server

import (
	"encoding/json"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

func ownerFixture(t *testing.T) *testFixture {
	t.Helper()
	f := loadedEnvFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["role-1"] = map[string]any{"type": "orgRole", "id": "role-1", "isDefault": true, "defaultName": "Org Owner"}
	graph["env-role-1"] = map[string]any{"type": "environmentRole", "id": "env-role-1"}
	asMap(graph[testEnvID])["envUpdatedAt"] = 100
	graph["app-role-full"] = map[string]any{
		"type": "appRole", "id": "app-role-full", "hasFullEnvironmentPermissions": true,
	}
	graph["app-1|user-1"] = map[string]any{
		"type": "appUserGrant", "id": "app-1|user-1", "appId": testAppID,
		"userId": testUserID, "appRoleId": "app-role-full",
	}
	return f
}

// A newly created app's empty env has no symmetric keys under
// optimizeEmptyEnvs; the first commit with content must generate them instead
// of failing with "missing config key".
func TestCommitEnvsGeneratesKeysForOptimizedEmptyEnv(t *testing.T) {
	f := ownerFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	asMap(graph[testOrgID])["optimizeEmptyEnvs"] = true
	graph["env-empty"] = map[string]any{
		"type": "environment", "id": "env-empty", "envParentId": testAppID,
		"environmentRoleId": "env-role-1",
	}
	f.api.perAction = map[string]map[string]any{
		"envkey/api/UPDATE_ENVS": {"graphUpdatedAt": json.Number("180"), "diffs": []any{}},
	}
	if err := f.store.commitEnvs(testUserID, map[string]any{
		"pendingEnvironmentIds": []any{"env-empty"}, "initEnvs": true,
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if key := asString(f.store.envEntry(testUserID, envComposite("env-empty", "env"))["key"]); key != "" {
		t.Fatalf("optimized empty env got key %q", key)
	}
	if err := f.store.updateEntryVal(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": "env-empty", "entryKey": "FOO",
		"update": map[string]any{"val": "bar"},
	}, nowMillis(), nil, f.api); err != nil {
		t.Fatal(err)
	}
	if err := f.store.commitEnvs(testUserID, map[string]any{
		"pendingEnvironmentIds": []any{"env-empty"},
	}, nil, f.api); err != nil {
		t.Fatalf("commit failed: %v", err)
	}
	key := asString(f.store.envEntry(testUserID, envComposite("env-empty", "env"))["key"])
	if key == "" {
		t.Fatal("commit did not generate env key")
	}
	blob := asMap(asMap(asMap(asMap(f.api.lastPayload["blobs"])[testAppID])["environments"])["env-empty"])
	sealed := asMap(blob["env"])
	plain, err := crypto.DecryptSymmetric(&crypto.EncryptedData{
		Data: asString(sealed["data"]), Nonce: asString(sealed["nonce"]),
	}, []byte(key))
	if err != nil {
		t.Fatal(err)
	}
	var decrypted map[string]any
	if err := json.Unmarshal(plain, &decrypted); err != nil {
		t.Fatal(err)
	}
	if got := asString(asMap(decrypted["FOO"])["val"]); got != "bar" {
		t.Fatalf("committed FOO = %q, want bar", got)
	}

	// Removing the last variable keeps the existing key and commits an empty env.
	if err := f.store.entryAction(testUserID, actionRemoveEntry, map[string]any{
		"envParentId": testAppID, "environmentId": "env-empty", "entryKey": "FOO",
	}, nowMillis(), nil, f.api); err != nil {
		t.Fatal(err)
	}
	if err := f.store.commitEnvs(testUserID, map[string]any{
		"pendingEnvironmentIds": []any{"env-empty"},
	}, nil, f.api); err != nil {
		t.Fatalf("empty commit failed: %v", err)
	}
	if got := asString(f.store.envEntry(testUserID, envComposite("env-empty", "env"))["key"]); got != key {
		t.Fatalf("key changed on empty commit: %q -> %q", key, got)
	}
	blob = asMap(asMap(asMap(asMap(f.api.lastPayload["blobs"])[testAppID])["environments"])["env-empty"])
	sealed = asMap(blob["env"])
	plain, err = crypto.DecryptSymmetric(&crypto.EncryptedData{
		Data: asString(sealed["data"]), Nonce: asString(sealed["nonce"]),
	}, []byte(key))
	if err != nil {
		t.Fatal(err)
	}
	decrypted = map[string]any{}
	if err := json.Unmarshal(plain, &decrypted); err != nil {
		t.Fatal(err)
	}
	if len(decrypted) != 0 {
		t.Fatalf("empty commit env = %v, want {}", decrypted)
	}
}

// upgradeCrypto keeps optimized-empty envs keyless and emits no changeset blob.
func TestCommitEnvsUpgradeCryptoKeepsOptimizedEmptyEnvKeyless(t *testing.T) {
	f := ownerFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	asMap(graph[testOrgID])["optimizeEmptyEnvs"] = true
	graph["env-empty"] = map[string]any{
		"type": "environment", "id": "env-empty", "envParentId": testAppID,
		"environmentRoleId": "env-role-1",
	}
	f.api.perAction = map[string]map[string]any{
		"envkey/api/UPDATE_ENVS": {"graphUpdatedAt": json.Number("180"), "diffs": []any{}},
	}
	if err := f.store.commitEnvs(testUserID, map[string]any{
		"pendingEnvironmentIds": []any{"env-empty"}, "initEnvs": true,
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if err := f.store.commitEnvs(testUserID, map[string]any{
		"pendingEnvironmentIds": []any{"env-empty"}, "upgradeCrypto": true,
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if key := asString(f.store.envEntry(testUserID, envComposite("env-empty", "env"))["key"]); key != "" {
		t.Fatalf("upgradeCrypto minted env key: %q", key)
	}
	blob := asMap(asMap(asMap(asMap(f.api.lastPayload["blobs"])[testAppID])["environments"])["env-empty"])
	for _, part := range []string{"env", "meta", "inherits"} {
		sealed := asMap(blob[part])
		if sealed == nil || asString(sealed["nonce"]) != "" || !isValidEmptyVal(asString(sealed["data"])) {
			t.Fatalf("upgradeCrypto %s blob = %v", part, sealed)
		}
	}
	if blob["changesetsById"] != nil {
		t.Fatalf("upgradeCrypto wrote changesetsById: %v", blob)
	}
}

// A keyless sub-environment wraps keyable parents with subEnv and parent env keys.
func TestInitEnvsWrapsSubEnvironmentKeyables(t *testing.T) {
	f := ownerFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["env-sub"] = map[string]any{
		"type": "environment", "id": "env-sub", "envParentId": testAppID,
		"environmentRoleId": "env-role-1", "isSub": true, "parentEnvironmentId": testEnvID,
	}
	envkeyPub, envkeyPriv, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	graph["lk-sub"] = map[string]any{
		"type": "localKey", "id": "lk-sub", "environmentId": "env-sub",
		"appId": testAppID, "userId": testUserID,
	}
	graph["ge-sub"] = map[string]any{
		"type": "generatedEnvkey", "id": "ge-sub", "keyableParentId": "lk-sub",
		"pubkey": rawPubkeyForTest(t, envkeyPub),
	}
	result, err := f.store.initEnvParams(testUserID, []string{"env-sub"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ge := asMap(asMap(asMap(result.keys["keyableParents"])["lk-sub"])["ge-sub"])
	subKey := asString(asMap(result.envsAfter[configComposite("env-sub", "env", "")])["key"])
	if subKey == "" {
		t.Fatal("sub env key not generated")
	}
	if got := decryptWith(t, asMap(ge["subEnv"])["data"], envkeyPriv, f.pubkey); got != subKey {
		t.Fatalf("subEnv key = %q, want %q", got, subKey)
	}
	if got := decryptWith(t, asMap(ge["env"])["data"], envkeyPriv, f.pubkey); got != f.envKey {
		t.Fatalf("parent env key = %q, want %q", got, f.envKey)
	}
}

func decryptWith(t *testing.T, leaf any, recipientPriv *crypto.Privkey, senderPub any) string {
	t.Helper()
	enc := asMap(leaf)
	var wire crypto.EncryptedData
	wire.Data = asString(enc["data"])
	wire.Nonce = asString(enc["nonce"])
	sender, err := decodePubkey(senderPub)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := crypto.Decrypt(&wire, sender, recipientPriv)
	if err != nil {
		t.Fatal(err)
	}
	return string(plain)
}

// TestCommitEnvsInitEnvs: a new block environment gets fresh keys, wrapped for
// the permitted user's device, with sealed blobs and an empty changeset map.
func TestCommitEnvsInitEnvs(t *testing.T) {
	f := ownerFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["block-1"] = map[string]any{
		"type": "block", "id": "block-1", "name": "Shared",
		"envsOrLocalsUpdatedAt": 100, "localsUpdatedAtByUserId": map[string]any{},
	}
	graph["benv-1"] = map[string]any{
		"type": "environment", "id": "benv-1", "envParentId": "block-1",
		"environmentRoleId": "env-role-1",
	}
	f.api.perAction = map[string]map[string]any{
		"envkey/api/UPDATE_ENVS": {"graphUpdatedAt": json.Number("180"), "diffs": []any{}},
	}

	if err := f.store.commitEnvs(testUserID, map[string]any{
		"pendingEnvironmentIds": []any{"benv-1"}, "initEnvs": true,
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}

	payload := f.api.lastPayload
	keys := asMap(payload["keys"])
	deviceParts := asMap(asMap(asMap(asMap(asMap(keys["users"])[testUserID])["device-1"])["block-1"])["environments"])
	benvParts := asMap(deviceParts["benv-1"])
	if benvParts["env"] == nil || benvParts["meta"] == nil || benvParts["inherits"] == nil || benvParts["changesets"] == nil {
		t.Fatalf("init parts = %v", benvParts)
	}
	// Read the generated key from the post-commit account state and prove the
	// wrapped key decrypts to it.
	envKey := asString(f.store.envEntry(testUserID, envComposite("benv-1", "env"))["key"])
	if envKey == "" {
		t.Fatal("initEnvs must store the generated env key")
	}
	if got := decryptWith(t, benvParts["env"], f.privkey, f.pubkey); got != envKey {
		t.Fatalf("wrapped env key = %q, want %q", got, envKey)
	}

	// Blobs sealed under the generated keys decrypt to the empty env/meta.
	blobs := asMap(asMap(asMap(payload["blobs"])["block-1"])["environments"])
	blob := asMap(blobs["benv-1"])
	var sealed crypto.EncryptedData
	sealed.Data = asString(asMap(blob["env"])["data"])
	sealed.Nonce = asString(asMap(blob["env"])["nonce"])
	plain, err := crypto.DecryptSymmetric(&sealed, []byte(envKey))
	if err != nil {
		t.Fatal(err)
	}
	if string(plain) != "{}" {
		t.Fatalf("env blob = %s", plain)
	}
	if asMap(blob["changesetsById"]) == nil {
		t.Fatalf("changesetsById = %v", blob["changesetsById"])
	}

	if asString(asMap(f.store.accountState(testUserID)["changesets"])["benv-1"].(map[string]any)["key"]) == "" {
		t.Fatal("changeset key not stored")
	}
	if asMap(payload["keys"])["encryptedByTrustChain"] != nil {
		t.Fatal("no keyables: encryptedByTrustChain must be absent")
	}
}

// TestCommitEnvsInitEnvsRepairsMissingChangesetKey: a reused environment that
// already has config keys but no changeset key is initialized instead of
// failing the commit (org import reuses base environments).
func TestCommitEnvsInitEnvsRepairsMissingChangesetKey(t *testing.T) {
	f := ownerFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["block-1"] = map[string]any{
		"type": "block", "id": "block-1", "name": "Shared",
		"envsOrLocalsUpdatedAt": 100, "localsUpdatedAtByUserId": map[string]any{},
	}
	graph["benv-1"] = map[string]any{
		"type": "environment", "id": "benv-1", "envParentId": "block-1",
		"environmentRoleId": "env-role-1",
	}
	acct := f.store.accountState(testUserID)
	envs := asMap(acct["envs"])
	if envs == nil {
		envs = map[string]any{}
		acct["envs"] = envs
	}
	for _, part := range []string{"env", "meta", "inherits"} {
		envs[envComposite("benv-1", part)] = map[string]any{
			"key": "existing-" + part + "-key", "env": map[string]any{},
		}
	}
	// No changeset key for benv-1.
	f.api.perAction = map[string]map[string]any{
		"envkey/api/UPDATE_ENVS": {"graphUpdatedAt": json.Number("180"), "diffs": []any{}},
	}

	if err := f.store.commitEnvs(testUserID, map[string]any{
		"pendingEnvironmentIds": []any{"benv-1"}, "initEnvs": true,
	}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if asString(asMap(asMap(acct["changesets"])["benv-1"])["key"]) == "" {
		t.Fatal("initEnvs must repair the missing changeset key")
	}
	// Existing config keys are reused, not regenerated.
	if got := asString(f.store.envEntry(testUserID, envComposite("benv-1", "env"))["key"]); got != "existing-env-key" {
		t.Fatalf("env key = %q, want existing-env-key", got)
	}
}

// TestCreateBlockInitializesEnvs: CREATE_BLOCK then COMMIT_ENVS initEnvs for
// the block's environments.
func TestCreateBlockInitializesEnvs(t *testing.T) {
	f := ownerFixture(t)
	f.api.perAction = map[string]map[string]any{
		"envkey/api/CREATE_BLOCK": {
			"graphUpdatedAt": json.Number("200"),
			"diffs": []any{
				map[string]any{"op": "add", "path": "/block-2", "value": map[string]any{
					"type": "block", "id": "block-2", "name": "new",
					"envsOrLocalsUpdatedAt": 200, "localsUpdatedAtByUserId": map[string]any{},
					"createdAt": json.Number("200"),
				}},
				map[string]any{"op": "add", "path": "/benv-2", "value": map[string]any{
					"type": "environment", "id": "benv-2", "envParentId": "block-2",
					"environmentRoleId": "env-role-1", "createdAt": json.Number("200"),
				}},
			},
		},
		"envkey/api/UPDATE_ENVS": {"graphUpdatedAt": json.Number("201"), "diffs": []any{}},
	}
	if _, err := f.store.createBlockInitialized(testUserID, "c1", map[string]any{"name": "new"}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	sawCreate, sawUpdate := false, false
	for _, call := range f.api.calls {
		if call == "envkey/api/CREATE_BLOCK" {
			sawCreate = true
		}
		if call == "envkey/api/UPDATE_ENVS" {
			sawUpdate = true
		}
	}
	if !sawCreate || !sawUpdate {
		t.Fatalf("calls = %v", f.api.calls)
	}
	keys := asMap(f.api.lastPayload["keys"])
	parts := asMap(asMap(asMap(asMap(asMap(keys["users"])[testUserID])["device-1"])["block-2"])["environments"])
	if asMap(parts["benv-2"])["env"] == nil {
		t.Fatalf("benv-2 not initialized: %v", parts)
	}
	if asString(f.store.clientSlice("c1")["isCreatingBlock"]) != "" {
		t.Fatal("isCreatingBlock must clear")
	}
}

// TestCreateEnvironmentRoleInitializesEnvs: the role sweep commits envs that
// lack envUpdatedAt.
func TestCreateEnvironmentRoleInitializesEnvs(t *testing.T) {
	f := ownerFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["env-3"] = map[string]any{
		"type": "environment", "id": "env-3", "envParentId": testAppID,
		"environmentRoleId": "env-role-1",
	}
	f.api.perAction = map[string]map[string]any{
		"envkey/api/RBAC_CREATE_ENVIRONMENT_ROLE": {"graphUpdatedAt": json.Number("220"), "diffs": []any{}},
		"envkey/api/UPDATE_ENVS":                  {"graphUpdatedAt": json.Number("221"), "diffs": []any{}},
	}
	if _, err := f.store.createEnvironmentRoleInitialized(testUserID, "c1", map[string]any{"name": "QA"}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	sawUpdate := false
	for _, call := range f.api.calls {
		if call == "envkey/api/UPDATE_ENVS" {
			sawUpdate = true
		}
	}
	if !sawUpdate {
		t.Fatalf("role sweep must init env-3; calls = %v", f.api.calls)
	}
	keys := asMap(f.api.lastPayload["keys"])
	parts := asMap(asMap(asMap(asMap(asMap(keys["users"])[testUserID])["device-1"])[testAppID])["environments"])
	if asMap(parts["env-3"])["env"] == nil {
		t.Fatalf("env-3 not initialized: %v", parts)
	}
}
