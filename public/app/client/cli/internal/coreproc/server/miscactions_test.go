package server

import (
	"encoding/json"
	"testing"
)

// Misc offline tier: vanta reset, V1 upgrade reset, the V1 billing check
// producer proxy, and the RENAME_GROUP proxy registration.

func TestVantaResetExternalAuth(t *testing.T) {
	f := newTestFixture(t)
	c := f.store.clientSlice("c1")
	for _, k := range []string{
		"vantaCompletedExternalAuth", "vantaPendingExternalAuthSession",
		"vantaConnectingAccount", "vantaIsAuthorizingExternallyForSessionId",
		"vantaAuthorizingExternallyErrorMessage",
	} {
		c[k] = "set"
	}
	stateOnlyActions["envkey/client/INTEGRATIONS_VANTA_RESET_EXTERNAL_AUTH"](f.store, "c1", testUserID, map[string]any{}, nil)
	for _, k := range []string{
		"vantaCompletedExternalAuth", "vantaPendingExternalAuthSession",
		"vantaConnectingAccount", "vantaIsAuthorizingExternallyForSessionId",
		"vantaAuthorizingExternallyErrorMessage",
	} {
		if _, ok := c[k]; ok {
			t.Fatalf("%s must be deleted", k)
		}
	}
}

func TestResetV1Upgrade(t *testing.T) {
	f := newTestFixture(t)
	f.store.proc["v1UpgradeStatus"] = "loading"
	f.store.proc["v1UpgradeAccountId"] = "acc"
	f.store.proc["hasV1PendingUpgrade"] = true
	acct := f.store.ensureAccount(testUserID)
	acct["unfilteredOrgArchive"] = map[string]any{}
	acct["importOrgStatus"] = "importing"
	f.store.clientSlice("c1")["importStatus"] = "importing"

	stateOnlyActions["envkey/client/RESET_V1_UPGRADE"](f.store, "c1", testUserID,
		map[string]any{"cancelUpgrade": true}, nil)

	for _, k := range []string{"v1UpgradeAccountId", "hasV1PendingUpgrade"} {
		if _, ok := f.store.proc[k]; ok {
			t.Fatalf("%s must be deleted", k)
		}
	}
	if got := asString(f.store.proc["v1UpgradeStatus"]); got != "canceled" {
		t.Fatalf("v1UpgradeStatus = %q, want canceled", got)
	}
	if _, ok := acct["unfilteredOrgArchive"]; ok {
		t.Fatal("unfilteredOrgArchive must be deleted")
	}
	if _, ok := acct["importOrgStatus"]; ok {
		t.Fatal("importOrgStatus must be deleted")
	}
	if _, ok := f.store.clientSlice("c1")["importStatus"]; ok {
		t.Fatal("client importStatus must be deleted (updateImportStatus(undefined))")
	}
}

func TestCloudBillingCheckV1PendingUpgrade(t *testing.T) {
	f := newTestFixture(t)
	f.api.proxy = map[string]any{"hasPendingUpgrade": true}
	_, err := f.store.proxiedAction(testUserID, "test-client", "envkey/api/CLOUD_BILLING_CHECK_V1_PENDING_UPGRADE",
		map[string]any{}, nil, f.api,
		actionSpec{kind: actionAsync, loggableType: "hostAction", unauthenticated: true})
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := f.store.proc["hasV1PendingUpgrade"].(bool); !v {
		t.Fatal("success must set proc.hasV1PendingUpgrade")
	}
	if _, ok := f.store.proc["isCheckingV1PendingUpgrade"]; ok {
		t.Fatal("isCheckingV1PendingUpgrade must be cleared on success")
	}
	if _, ok := f.store.proc["checkV1PendingUpgradeError"]; ok {
		t.Fatal("checkV1PendingUpgradeError must stay clear on success")
	}
}

func TestRenameGroupProxiesGraphDiff(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	f.api.proxy = map[string]any{
		"graphUpdatedAt": json.Number("101"),
		"diffs": []any{
			map[string]any{"op": "replace", "path": "/group-1/name", "value": "Renamed"},
		},
	}
	f.store.accountStates[testUserID]["graph"].(map[string]any)["group-1"] = map[string]any{"type": "group", "id": "group-1", "name": "Old"}
	_, err := f.store.proxyGraphAction(testUserID, "envkey/api/RENAME_GROUP",
		map[string]any{"id": "group-1", "name": "Renamed"}, nil, f.api,
		actionSpec{kind: actionAsync, loggableType: "orgAction", graphAction: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := asString(asMap(f.store.accountStates[testUserID]["graph"])["group-1"].(map[string]any)["name"]); got != "Renamed" {
		t.Fatalf("group name = %q, want the response diff applied", got)
	}
	if _, ok := recordedActionSubset["envkey/api/RENAME_GROUP"]; !ok {
		t.Fatal("RENAME_GROUP must be registered (the UI dispatches it)")
	}
}
