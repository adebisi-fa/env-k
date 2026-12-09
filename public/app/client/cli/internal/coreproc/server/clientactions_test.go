package server

import (
	"encoding/json"
	"testing"
)

// Tier B (port-cli-to-go §7.2): producer-wrapped proxies, state-only client
// actions, and the account lifecycle (SIGN_OUT / REMOVE_FROM_ORG / DELETE_ORG).

func TestProxiedRenameOrg(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	f.api.proxy = map[string]any{"graph": f.graph, "graphUpdatedAt": json.Number("101")}

	_, err := f.store.proxiedAction(testUserID, "test-client", "envkey/api/RENAME_ORG",
		map[string]any{"name": "Renamed Org"}, nil, f.api,
		actionSpec{kind: actionAsync, loggableType: "orgAction", graphAction: true})
	if err != nil {
		t.Fatal(err)
	}
	c := f.store.clientSlice("test-client")
	if _, ok := asMap(c["isRenaming"])[testOrgID]; ok {
		t.Fatal("isRenaming must be cleared on success")
	}
	if _, ok := asMap(c["renameErrors"])[testOrgID]; ok {
		t.Fatal("renameErrors must stay clear on success")
	}
	if got := asString(f.store.auth(testUserID)["orgName"]); got != "Renamed Org" {
		t.Fatalf("orgName = %q, want Renamed Org", got)
	}
}

func TestProxiedFailureRunsProducers(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	// CHECK_EMAIL_TOKEN_VALID is not in the fake's canned list: errUnknownAPI.
	_, err := f.store.proxiedAction(testUserID, "test-client", "envkey/api/CHECK_EMAIL_TOKEN_VALID",
		map[string]any{"token": "t"}, nil, f.api,
		actionSpec{kind: actionAsync, loggableType: "hostAction"})
	if err == nil {
		t.Fatal("expected the API call to fail")
	}
	c := f.store.clientSlice("test-client")
	if _, ok := c["isVerifyingEmailCode"]; ok {
		t.Fatal("endStateProducer must clear isVerifyingEmailCode on failure")
	}
	if c["verifyEmailCodeError"] == nil {
		t.Fatal("failureStateProducer must set verifyEmailCodeError")
	}
}

func TestProxiedUpdateOrgSettingsCrypto(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	f.api.proxy = map[string]any{"graph": f.graph, "graphUpdatedAt": json.Number("101")}
	_, err := f.store.proxiedAction(testUserID, "test-client", "envkey/api/UPDATE_ORG_SETTINGS",
		map[string]any{"crypto": map[string]any{"requiresPassphrase": true, "requiresLockout": true, "lockoutMs": json.Number("60000")}},
		nil, f.api, actionSpec{kind: actionAsync, loggableType: "orgAction", graphAction: true})
	if err != nil {
		t.Fatal(err)
	}
	auth := f.store.auth(testUserID)
	if v, _ := auth["requiresPassphrase"].(bool); !v {
		t.Fatal("requiresPassphrase not applied to the auth record")
	}
	if _, ok := numberInt(auth["lockoutMs"]); !ok {
		t.Fatal("lockoutMs not applied to the auth record")
	}
}

func TestProxiedFetchOrgStatsWritesAccountSlice(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	f.api.proxy = map[string]any{"orgStats": map[string]any{"totalUsers": json.Number("3")}}
	if _, err := f.store.proxiedAction(testUserID, "test-client", "envkey/api/FETCH_ORG_STATS",
		map[string]any{}, nil, f.api, actionSpec{kind: actionAsync, loggableType: "authAction"}); err != nil {
		t.Fatal(err)
	}
	acct := f.store.accountState(testUserID)
	if asMap(acct["orgStats"]) == nil {
		t.Fatal("orgStats must land in the account slice")
	}
	if numberString(asMap(acct["orgStats"])["totalUsers"]) != "3" {
		t.Fatal("orgStats content lost")
	}
}

func TestSignOut(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	acct := f.store.accountState(testUserID)
	acct["pendingInvites"] = []any{"keep-me"}
	acct["graph"] = map[string]any{"x": map[string]any{"type": "org"}}
	f.store.ensureClient("test-client")["generatedInvites"] = []any{"stale"}

	f.store.signOut(testUserID, "test-client", map[string]any{}, nil, f.api)

	if last := f.api.calls[len(f.api.calls)-1]; last != "envkey/api/CLEAR_TOKEN" {
		t.Fatalf("last API call = %s, want CLEAR_TOKEN", last)
	}
	acct = f.store.accountState(testUserID)
	if len(asMap(acct["graph"])) != 0 {
		t.Fatal("sign out must reset the account graph")
	}
	if len(asSlice(acct["pendingInvites"])) != 1 {
		t.Fatal("sign out must keep pendingInvites")
	}
	if auth := f.store.auth(testUserID); auth == nil || auth["token"] != nil {
		t.Fatal("sign out must drop the token but keep the account")
	}
	if len(asSlice(f.store.clientSlice("test-client")["generatedInvites"])) != 0 {
		t.Fatal("sign out must reset the client slice")
	}
}

func TestRemoveFromOrg(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	accounts := f.store.proc["orgUserAccounts"].(map[string]any)
	accounts["user-2"] = map[string]any{"type": "clientUserAuth", "userId": "user-2", "token": "t2"}

	f.api.proxy = map[string]any{"graph": f.graph, "graphUpdatedAt": json.Number("101")}
	if _, err := f.store.proxiedAction(testUserID, "test-client", "envkey/api/REMOVE_FROM_ORG",
		map[string]any{"id": "user-2"}, nil, f.api,
		actionSpec{kind: actionAsync, loggableType: "orgAction", graphAction: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok := accounts["user-2"]; ok {
		t.Fatal("user-2 must be removed")
	}
	if asString(f.store.proc["defaultAccountId"]) != testUserID {
		t.Fatal("single remaining account becomes defaultAccountId")
	}
	if f.store.auth(testUserID) == nil {
		t.Fatal("acting account must survive removing someone else")
	}
}

func TestDeleteOrgResetsActingAccount(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	f.store.ensureClient("test-client")
	f.api.proxy = map[string]any{"graph": map[string]any{}, "graphUpdatedAt": json.Number("101")}
	if _, err := f.store.proxiedAction(testUserID, "test-client", "envkey/api/DELETE_ORG",
		map[string]any{}, nil, f.api,
		actionSpec{kind: actionAsync, loggableType: "authAction", loggableType2: "orgAction", graphAction: true}); err != nil {
		t.Fatal(err)
	}
	if f.store.auth(testUserID) != nil {
		t.Fatal("delete org must remove the account")
	}
	if _, ok := f.store.clientStates["test-client"]; ok {
		t.Fatal("delete org must reset the client slice")
	}
}

func TestStateOnlyPendingInviteRoundTrip(t *testing.T) {
	f := newTestFixture(t)
	run := func(actionType string, payload map[string]any, raw any) {
		t.Helper()
		fn := stateOnlyActions[actionType]
		if fn == nil {
			t.Fatalf("no state-only handler for %s", actionType)
		}
		fn(f.store, "test-client", testUserID, payload, raw)
	}
	run("envkey/client/ADD_PENDING_INVITE", map[string]any{"email": "a@b.c"}, nil)
	run("envkey/client/ADD_PENDING_INVITE", map[string]any{"email": "d@e.f"}, nil)
	invites := asSlice(f.store.accountState(testUserID)["pendingInvites"])
	if len(invites) != 2 {
		t.Fatalf("pendingInvites = %d, want 2", len(invites))
	}
	run("envkey/client/EDIT_PENDING_INVITE", map[string]any{
		"index": json.Number("0"), "pending": map[string]any{"email": "a@b.c", "orgRoleId": "role-2"},
	}, nil)
	invites = asSlice(f.store.accountState(testUserID)["pendingInvites"])
	if asString(asMap(invites[0])["orgRoleId"]) != "role-2" {
		t.Fatal("EDIT_PENDING_INVITE did not replace the entry")
	}
	run("envkey/client/REMOVE_PENDING_INVITE", nil, json.Number("1"))
	invites = asSlice(f.store.accountState(testUserID)["pendingInvites"])
	if len(invites) != 1 || asString(asMap(invites[0])["orgRoleId"]) != "role-2" {
		t.Fatalf("REMOVE_PENDING_INVITE removed the wrong entry: %v", invites)
	}
}

func TestStateOnlyProcWrites(t *testing.T) {
	f := newTestFixture(t)
	stateOnlyActions["envkey/client/SET_UI_LAST_SELECTED_ACCOUNT_ID"](f.store, "test-client", testUserID,
		map[string]any{"selectedAccountId": testUserID}, nil)
	if asString(f.store.proc["uiLastSelectedAccountId"]) != testUserID {
		t.Fatal("uiLastSelectedAccountId not written to proc")
	}
	stateOnlyActions["envkey/client/SET_DEFAULT_DEVICE_NAME"](f.store, "test-client", testUserID,
		map[string]any{"name": "laptop"}, nil)
	if asString(f.store.proc["defaultDeviceName"]) != "laptop" {
		t.Fatal("defaultDeviceName not written to proc")
	}
	stateOnlyActions["envkey/client/SKIP_SELF_HOSTED_UPGRADE_FOR_NOW"](f.store, "test-client", testUserID, map[string]any{}, nil)
	if _, ok := numberInt(f.store.proc["skippedSelfHostedUpgradeAt"]); !ok {
		t.Fatal("skippedSelfHostedUpgradeAt not set")
	}
}

func TestStateOnlyGeneratedClearsAndResets(t *testing.T) {
	f := newTestFixture(t)
	c := f.store.clientSlice("test-client")
	c["generatedEnvkeys"] = map[string]any{"kp-1": "x", "kp-2": "y"}
	c["generatedInvites"] = []any{"i"}
	c["loadedInvite"] = "stale"
	c["throttleError"] = map[string]any{"message": "429"}

	stateOnlyActions["envkey/client/CLEAR_GENERATED_ENVKEY"](f.store, "test-client", testUserID,
		map[string]any{"keyableParentId": "kp-1"}, nil)
	if len(asMap(c["generatedEnvkeys"])) != 1 {
		t.Fatal("CLEAR_GENERATED_ENVKEY must drop one key")
	}
	stateOnlyActions["envkey/client/CLEAR_ALL_GENERATED_ENVKEYS"](f.store, "test-client", testUserID, map[string]any{}, nil)
	if len(asMap(c["generatedEnvkeys"])) != 0 {
		t.Fatal("CLEAR_ALL_GENERATED_ENVKEYS must empty the map")
	}
	stateOnlyActions["envkey/client/CLEAR_GENERATED_INVITES"](f.store, "test-client", testUserID, map[string]any{}, nil)
	if len(asSlice(c["generatedInvites"])) != 0 {
		t.Fatal("CLEAR_GENERATED_INVITES must empty the list")
	}
	stateOnlyActions["envkey/client/RESET_INVITE"](f.store, "test-client", testUserID, map[string]any{}, nil)
	if _, ok := c["loadedInvite"]; ok {
		t.Fatal("RESET_INVITE must clear loadedInvite")
	}
	stateOnlyActions["envkey/client/CLEAR_THROTTLE_ERROR"](f.store, "test-client", testUserID, map[string]any{}, nil)
	if _, ok := c["throttleError"]; ok {
		t.Fatal("CLEAR_THROTTLE_ERROR must clear throttleError")
	}
}

func TestResetEnvsFiltersAndRecalcsReverse(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.fetchEnvs(testUserID, map[string]any{"envParentIds": []any{testAppID}}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	// Two pending edits on the same env: FOO then BAR.
	if err := f.store.updateEntryVal(testUserID, map[string]any{
		"environmentId": testEnvID, "entryKey": "FOO", "update": map[string]any{"val": "two"},
	}, 1); err != nil {
		t.Fatal(err)
	}
	if err := f.store.updateEntryVal(testUserID, map[string]any{
		"environmentId": testEnvID, "entryKey": "BAR", "update": map[string]any{"val": "x"},
	}, 2); err != nil {
		t.Fatal(err)
	}
	acct := f.store.accountState(testUserID)
	if len(asSlice(acct["pendingEnvUpdates"])) != 2 {
		t.Fatal("setup: expected 2 pending updates")
	}

	stateOnlyActions["envkey/client/RESET_ENVS"](f.store, "test-client", testUserID,
		map[string]any{"envParentId": testAppID, "environmentId": testEnvID, "entryKeys": []any{"FOO"}}, nil)

	kept := asSlice(acct["pendingEnvUpdates"])
	if len(kept) != 1 {
		t.Fatalf("kept %d updates, want 1 (BAR)", len(kept))
	}
	if keys := toStringSlice(asMap(asMap(kept[0])["meta"])["entryKeys"]); len(keys) != 1 || keys[0] != "BAR" {
		t.Fatalf("kept update = %v, want BAR", keys)
	}
	// Recalced reverse must undo BAR against the committed env (FOO=one kept).
	reverse := asSlice(asMap(asMap(kept[0])["payload"])["reverse"])
	if len(reverse) == 0 {
		t.Fatal("reverse patch not recalculated")
	}
	if _, ok := numberInt(acct["pendingEnvsUpdatedAt"]); !ok {
		t.Fatal("pendingEnvsUpdatedAt not bumped")
	}

	// No entryKeys: everything pending for the env is dropped.
	if err := f.store.updateEntryVal(testUserID, map[string]any{
		"environmentId": testEnvID, "entryKey": "BAZ", "update": map[string]any{"val": "z"},
	}, 3); err != nil {
		t.Fatal(err)
	}
	stateOnlyActions["envkey/client/RESET_ENVS"](f.store, "test-client", testUserID,
		map[string]any{"envParentId": testAppID, "environmentId": testEnvID}, nil)
	if len(asSlice(acct["pendingEnvUpdates"])) != 0 {
		t.Fatal("RESET_ENVS without entryKeys must drop all pending updates for the env")
	}
}
