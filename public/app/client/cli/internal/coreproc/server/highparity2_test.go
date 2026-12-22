package server

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// recovery_keys.ts load failure clears graph/trust state.
func TestLoadRecoveryKeyFailureClearsTrustState(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	acct := f.store.accountState(testUserID)
	if len(asMap(acct["graph"])) == 0 || len(asMap(acct["trustedRoot"])) == 0 {
		t.Fatal("fixture must start with graph/trust state")
	}
	f.api.unauthErr = errors.New("load failed")
	phrase, err := crypto.GenerateRecoveryPhrase()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.loadRecoveryKey(testUserID, "c1", map[string]any{
		"encryptionKey": phrase, "hostUrl": "test.local",
	}, nil, f.api); err == nil {
		t.Fatal("load failure expected")
	}
	if len(asMap(acct["graph"])) != 0 {
		t.Fatal("failure must clear graph")
	}
	for _, key := range []string{"graphUpdatedAt", "signedTrustedRoot", "trustedRoot"} {
		if _, ok := acct[key]; ok {
			t.Fatalf("failure must clear %s", key)
		}
	}
	if len(asMap(acct["trustedSessionPubkeys"])) != 0 {
		t.Fatal("failure must clear trustedSessionPubkeys")
	}
	if _, ok := f.store.clientSlice("c1")["loadedRecoveryKey"]; ok {
		t.Fatal("failure must clear loadedRecoveryKey")
	}
}

// recovery_keys.ts redeem failure clears graph/trust and rolls back the
// pre-added trusted session pubkey.
func TestRedeemRecoveryKeyFailureClearsTrustState(t *testing.T) {
	f := loadedEnvFixture(t)
	c := f.store.clientSlice("c1")
	c["loadedRecoveryKey"] = map[string]any{
		"userId": testUserID, "deviceId": testDeviceID, "creatorDeviceId": testDeviceID,
		"pubkey": rawPubkeyForTest(t, f.pubkey),
	}
	c["loadedRecoveryPrivkey"] = privkeyToRaw(f.privkey)
	c["loadedRecoveryKeyIdentityHash"] = "identity"
	c["loadedRecoveryKeyHostUrl"] = "test.local"
	acct := f.store.accountState(testUserID)
	acct["trustedSessionPubkeys"] = map[string]any{"stale": []any{"orgUserDevice"}}
	f.api.unauthErr = errors.New("redeem failed")

	if _, err := f.store.redeemRecoveryKey(testUserID, "c1", map[string]any{"deviceName": "new-device"}, nil, f.api); err == nil {
		t.Fatal("redeem failure expected")
	}
	if len(asMap(acct["graph"])) != 0 {
		t.Fatal("failure must clear graph")
	}
	if len(asMap(acct["trustedSessionPubkeys"])) != 0 {
		t.Fatal("failure must roll back trustedSessionPubkeys")
	}
	for _, key := range []string{"graphUpdatedAt", "signedTrustedRoot", "trustedRoot"} {
		if _, ok := acct[key]; ok {
			t.Fatalf("failure must clear %s", key)
		}
	}
}

// EXPORT_ORG debugData must hash variable names and values.
func TestExportOrgDebugDataHashesSecrets(t *testing.T) {
	f := loadedEnvFixture(t)
	path := t.TempDir() + "/org.envkey"
	res, err := f.store.exportOrg(testUserID, "c1", map[string]any{
		"filePath": path, "debugData": true,
	}, nil, f.api)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var encrypted crypto.EncryptedData
	if err := json.Unmarshal(raw, &encrypted); err != nil {
		t.Fatal(err)
	}
	plain, err := crypto.DecryptSymmetric(&encrypted, []byte(asString(asMap(res)["encryptionKey"])))
	if err != nil {
		t.Fatal(err)
	}
	var archive map[string]any
	if err := json.Unmarshal(plain, &archive); err != nil {
		t.Fatal(err)
	}
	env := asMap(asMap(archive["envs"])[testEnvID])
	variables := asMap(env["variables"])
	if _, leaked := variables["FOO"]; leaked {
		t.Fatal("debug archive leaked the variable name")
	}
	if len(variables) != 1 {
		t.Fatalf("debug variables = %v", variables)
	}
	for key, rawCell := range variables {
		if len(key) != 10 {
			t.Fatalf("hashed key %q length = %d, want 10", key, len(key))
		}
		cell := asMap(rawCell)
		if asString(cell["val"]) == "one" {
			t.Fatal("debug archive leaked the variable value")
		}
		if len(asString(cell["val"])) != 54 {
			t.Fatalf("hashed value length = %d, want 54", len(asString(cell["val"])))
		}
	}
}

// EXPORT_ORG must carry firewall fields for import.
func TestExportOrgCarriesFirewallFields(t *testing.T) {
	f := loadedEnvFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	asMap(graph[testOrgID])["environmentRoleIpsAllowed"] = map[string]any{"env-role-1": []any{"10.0.0.0/8"}}
	asMap(graph[testAppID])["environmentRoleIpsAllowed"] = map[string]any{"env-role-1": []any{"10.1.0.0/16"}}
	asMap(graph[testAppID])["environmentRoleIpsMergeStrategies"] = map[string]any{"env-role-1": "intersection"}

	path := t.TempDir() + "/org.envkey"
	res, err := f.store.exportOrg(testUserID, "c1", map[string]any{"filePath": path}, nil, f.api)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	var encrypted crypto.EncryptedData
	if err := json.Unmarshal(raw, &encrypted); err != nil {
		t.Fatal(err)
	}
	plain, err := crypto.DecryptSymmetric(&encrypted, []byte(asString(asMap(res)["encryptionKey"])))
	if err != nil {
		t.Fatal(err)
	}
	var archive map[string]any
	if err := json.Unmarshal(plain, &archive); err != nil {
		t.Fatal(err)
	}
	if asMap(asMap(archive["org"])["environmentRoleIpsAllowed"]) == nil {
		t.Fatal("org firewall allowlist missing from archive")
	}
	app := asMap(asSlice(archive["apps"])[0])
	if asMap(app["environmentRoleIpsAllowed"]) == nil || asMap(app["environmentRoleIpsMergeStrategies"]) == nil {
		t.Fatalf("app firewall fields missing: %v", app)
	}
}

// IMPORT_ORG maps archive role ids to target role ids before applying
// firewall settings.
func TestMappedFirewallRoles(t *testing.T) {
	raw := map[string]any{"old-role": []any{"10.0.0.0/8"}, "unmapped": []any{"192.168.0.1"}}
	got := mappedFirewallRoles(raw, map[string]string{"old-role": "new-role"})
	if _, ok := got["new-role"]; !ok {
		t.Fatalf("mapped firewall = %v", got)
	}
	if _, ok := got["unmapped"]; ok {
		t.Fatal("unmapped role must be dropped")
	}
}

// applyImportedFirewall is the real import step: it maps archive role ids to
// target roles and forwards both allowlists and merge strategies.
func TestApplyImportedFirewallUsesMappedRolesAndStrategies(t *testing.T) {
	f := ownerFixture(t)
	archive := map[string]any{
		"org": map[string]any{
			"environmentRoleIpsAllowed": map[string]any{
				"arch-role": []any{"10.0.0.0/8"},
				"unmapped":  []any{"192.168.0.1"},
			},
		},
		"apps": []any{map[string]any{
			"id": "arch-app",
			"environmentRoleIpsAllowed": map[string]any{
				"arch-role": []any{"10.1.0.0/16"},
			},
			"environmentRoleIpsMergeStrategies": map[string]any{
				"arch-role": "override",
			},
		}},
	}
	idMap := map[string]string{"arch-role": "env-role-1", "arch-app": testAppID}
	f.api.perAction = map[string]map[string]any{
		"envkey/api/SET_ORG_ALLOWED_IPS": {"graphUpdatedAt": json.Number("300"), "diffs": []any{}},
		"envkey/api/SET_APP_ALLOWED_IPS": {"graphUpdatedAt": json.Number("301"), "diffs": []any{}},
	}

	if err := f.store.applyImportedFirewall(testUserID, archive, idMap, true, nil, f.api); err != nil {
		t.Fatal(err)
	}
	orgCalls := importedCalls(f, "envkey/api/SET_ORG_ALLOWED_IPS")
	if len(orgCalls) != 1 {
		t.Fatalf("org firewall calls = %v", orgCalls)
	}
	if asMap(orgCalls[0]["environmentRoleIpsAllowed"])["env-role-1"] == nil {
		t.Fatalf("org allowlist not mapped: %v", orgCalls[0])
	}
	if _, ok := asMap(orgCalls[0]["environmentRoleIpsAllowed"])["unmapped"]; ok {
		t.Fatalf("unmapped role survived: %v", orgCalls[0])
	}

	appCalls := importedCalls(f, "envkey/api/SET_APP_ALLOWED_IPS")
	if len(appCalls) != 1 {
		t.Fatalf("app firewall calls = %v", appCalls)
	}
	if asString(appCalls[0]["id"]) != testAppID {
		t.Fatalf("app firewall target = %v", appCalls[0])
	}
	if asMap(appCalls[0]["environmentRoleIpsAllowed"])["env-role-1"] == nil {
		t.Fatalf("app allowlist not mapped: %v", appCalls[0])
	}
	if asString(asMap(appCalls[0]["environmentRoleIpsMergeStrategies"])["env-role-1"]) != "override" {
		t.Fatalf("merge strategy not mapped: %v", appCalls[0])
	}
}
