package server

import (
	"encoding/json"
	"testing"
)

// IMPORT_ENVIRONMENT + REVERT_ENVIRONMENT (port-cli-to-go §7.2).

const testEnv2ID = "11111111-1111-4111-8111-111111111111"

func envFixtureWithSibling(t *testing.T) *testFixture {
	t.Helper()
	f := loadedEnvFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph[testEnv2ID] = map[string]any{
		"type": "environment", "id": testEnv2ID, "envParentId": testAppID,
		"isSub": false, "environmentRoleId": "env-role-1",
		"encryptedById": "device-0", "envsOrLocalsUpdatedAt": 100, "updatedAt": 100,
	}
	return f
}

func lastPending(t *testing.T, f *testFixture) map[string]any {
	t.Helper()
	updates := pendingUpdates(f)
	if len(updates) == 0 {
		t.Fatal("expected a pending env update")
	}
	return asMap(updates[len(updates)-1])
}

func pendingVariables(t *testing.T, f *testFixture, pending map[string]any) map[string]any {
	t.Helper()
	env, err := f.store.pendingEnvWithMeta(testUserID, testEnvID)
	if err != nil {
		t.Fatal(err)
	}
	return asMap(env["variables"])
}

func TestImportEnvironmentBasics(t *testing.T) {
	f := envFixtureWithSibling(t)
	err := f.store.importEnvironment(testUserID, map[string]any{
		"envParentId":   testAppID,
		"environmentId": testEnvID,
		"parsed": map[string]any{
			"NEW":   "v",
			"EMPTY": "",
			"UNDEF": nil,
			"LINK":  "inherits:" + testEnv2ID,
			"BAD":   "inherits:not-a-uuid",
		},
	}, 10)
	if err != nil {
		t.Fatal(err)
	}
	pending := lastPending(t, f)
	if asString(asMap(pending["payload"])["type"]) != "" { // sanity: pending is the update map
		t.Fatal("unexpected pending shape")
	}
	vars := pendingVariables(t, f, pending)
	if got := asString(asMap(vars["NEW"])["val"]); got != "v" {
		t.Fatalf("NEW = %v", vars["NEW"])
	}
	if empty, _ := asMap(vars["EMPTY"])["isEmpty"].(bool); !empty {
		t.Fatalf("EMPTY must be {val,isEmpty}: %v", vars["EMPTY"])
	}
	if undef, _ := asMap(vars["UNDEF"])["isUndefined"].(bool); !undef {
		t.Fatalf("UNDEF must be {isUndefined}: %v", vars["UNDEF"])
	}
	if got := asString(asMap(vars["LINK"])["inheritsEnvironmentId"]); got != testEnv2ID {
		t.Fatalf("LINK = %v", vars["LINK"])
	}
	if got := asString(asMap(vars["BAD"])["val"]); got != "inherits:not-a-uuid" {
		t.Fatalf("non-uuid inherits value must import as a plain string: %v", vars["BAD"])
	}
}

func TestImportEnvironmentCycleGuard(t *testing.T) {
	f := envFixtureWithSibling(t)
	// env-2 inherits FOO from env-1; importing FOO=inherits:env-2 into env-1
	// would close the cycle and must be skipped.
	envs := asMap(f.store.accountState(testUserID)["envs"])
	envs[envComposite(testEnv2ID, "env")] = map[string]any{
		"key": "", "env": map[string]any{"FOO": map[string]any{"inheritsEnvironmentId": testEnvID}},
	}

	err := f.store.importEnvironment(testUserID, map[string]any{
		"envParentId":   testAppID,
		"environmentId": testEnvID,
		"parsed":        map[string]any{"FOO": "inherits:" + testEnv2ID},
	}, 11)
	if err != nil {
		t.Fatal(err)
	}
	vars := pendingVariables(t, f, nil)
	if got := asString(asMap(vars["FOO"])["val"]); got != "one" {
		t.Fatalf("cyclic inherits must be skipped (FOO stays committed): %v", vars["FOO"])
	}
	if len(pendingUpdates(f)) != 0 {
		t.Fatalf("a skipped import must not queue a pending update: %v", pendingUpdates(f))
	}
}

func addChangeset(f *testFixture, createdAt int64, diffs, reverse []any) {
	acct := f.store.accountState(testUserID)
	acct["changesets"] = map[string]any{
		testEnvID: map[string]any{
			"key": "k",
			"changesets": []any{
				map[string]any{
					"createdAt":     createdAt,
					"encryptedById": testDeviceID,
					"createdById":   testUserID,
					"id":            "cs-1",
					"actions": []any{
						map[string]any{
							"type": "envkey/client/UPDATE_ENTRY_VAL",
							"meta": map[string]any{
								"envParentId": testAppID, "environmentId": testEnvID,
								"entryKeys": []any{"FOO"}, "pendingAt": createdAt,
							},
							"payload": map[string]any{"diffs": diffs, "reverse": reverse},
						},
					},
				},
			},
		},
	}
}

func TestRevertEnvironmentForward(t *testing.T) {
	f := envFixtureWithSibling(t)
	addChangeset(f,
		5,
		[]any{map[string]any{"op": "add", "path": "/variables/FOO", "value": map[string]any{"val": "two"}}},
		[]any{map[string]any{"op": "remove", "path": "/variables/FOO"}},
	)
	if err := f.store.revertEnvironment(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": testEnvID, "version": json.Number("1"),
	}, 20); err != nil {
		t.Fatal(err)
	}
	pending := lastPending(t, f)
	if v, _ := numberInt(asMap(pending["payload"])["revert"]); v != 1 {
		t.Fatalf("pending revert = %v, want 1", asMap(pending["payload"])["revert"])
	}
	vars := pendingVariables(t, f, pending)
	if got := asString(asMap(vars["FOO"])["val"]); got != "two" {
		t.Fatalf("reverted FOO = %v, want two", vars["FOO"])
	}
}

func TestRevertEnvironmentReverse(t *testing.T) {
	f := envFixtureWithSibling(t)
	// The committed env is already at "two"; reverse version -1 replays the
	// reverse patch on the committed env, landing back on "one".
	entry := asMap(asMap(f.store.accountState(testUserID)["envs"])[envComposite(testEnvID, "env")])
	entry["env"] = map[string]any{"FOO": map[string]any{"val": "two"}}
	addChangeset(f,
		5,
		[]any{map[string]any{"op": "replace", "path": "/variables/FOO", "value": map[string]any{"val": "two"}}},
		[]any{map[string]any{"op": "replace", "path": "/variables/FOO", "value": map[string]any{"val": "one"}}},
	)
	if err := f.store.revertEnvironment(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": testEnvID,
		"version": json.Number("-1"), "reverse": true,
	}, 21); err != nil {
		t.Fatal(err)
	}
	vars := pendingVariables(t, f, nil)
	if got := asString(asMap(vars["FOO"])["val"]); got != "one" {
		t.Fatalf("reverse revert FOO = %v, want one", vars["FOO"])
	}
}

func TestRevertEnvironmentEntryKeysScoping(t *testing.T) {
	f := envFixtureWithSibling(t)
	addChangeset(f,
		5,
		[]any{map[string]any{"op": "add", "path": "/variables/FOO", "value": map[string]any{"val": "two"}}},
		[]any{map[string]any{"op": "remove", "path": "/variables/FOO"}},
	)
	// A pending edit on another key must survive a scoped revert.
	if err := f.store.entryAction(testUserID, actionCreateEntry, map[string]any{
		"environmentId": testEnvID, "entryKey": "OTHER", "val": map[string]any{"val": "keep"},
	}, 22); err != nil {
		t.Fatal(err)
	}
	if err := f.store.revertEnvironment(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": testEnvID,
		"version": json.Number("1"), "entryKeys": []any{"FOO"},
	}, 23); err != nil {
		t.Fatal(err)
	}
	vars := pendingVariables(t, f, nil)
	if got := asString(asMap(vars["FOO"])["val"]); got != "two" {
		t.Fatalf("scoped revert FOO = %v, want two", vars["FOO"])
	}
	if got := asString(asMap(vars["OTHER"])["val"]); got != "keep" {
		t.Fatalf("out-of-scope pending key must survive: %v", vars["OTHER"])
	}
}
