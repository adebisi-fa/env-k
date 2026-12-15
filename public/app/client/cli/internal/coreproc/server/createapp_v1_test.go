package server

// Tests for the two UI actions the original audit missed (CREATE_APP,
// START_V1_UPGRADE) and the always-diffs failure contract.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

func TestCreateAppInitializesEnvsAndWritesConfig(t *testing.T) {
	f := ownerFixture(t)
	f.api.perAction = map[string]map[string]any{
		"envkey/api/CREATE_APP": {
			"graphUpdatedAt": json.Number("210"),
			"diffs": []any{
				map[string]any{"op": "add", "path": "/app-2", "value": map[string]any{
					"type": "app", "id": "app-2", "name": "New App",
					"createdAt": json.Number("210"), "envsOrLocalsUpdatedAt": json.Number("0"),
				}},
				// The API grants the creator the org's default app role.
				map[string]any{"op": "add", "path": "/app-2-owner", "value": map[string]any{
					"type": "appRole", "id": "app-2-owner", "appId": "app-2",
					"isDefault": true, "defaultName": "Org Owner", "hasFullEnvironmentPermissions": true,
				}},
				map[string]any{"op": "add", "path": "/app-2|user-1", "value": map[string]any{
					"type": "appUserGrant", "id": "app-2|user-1", "appId": "app-2",
					"userId": testUserID, "appRoleId": "app-2-owner",
				}},
			},
		},
		"envkey/api/UPDATE_ENVS": {"graphUpdatedAt": json.Number("211"), "diffs": []any{}},
	}
	dir := t.TempDir()

	res, err := f.store.createAppInitialized(testUserID, "c1", map[string]any{
		"name": "New App", "settings": map[string]any{}, "path": dir,
	}, nil, f.api)
	if err != nil {
		t.Fatal(err)
	}
	if res != nil {
		t.Fatalf("success payload = %v", res)
	}

	raw, err := os.ReadFile(filepath.Join(dir, ".envkey"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if asString(cfg["orgId"]) != testOrgID || asString(cfg["appId"]) != "app-2" {
		t.Fatalf(".envkey = %v", cfg)
	}

	sawCreate, sawCommit := false, false
	for _, call := range f.api.calls {
		switch call {
		case "envkey/api/CREATE_APP":
			sawCreate = true
		case "envkey/api/UPDATE_ENVS":
			sawCommit = true
		}
	}
	if !sawCreate || !sawCommit {
		t.Fatalf("calls = %v", f.api.calls)
	}
	createPayload := f.api.lastPayload
	if _, ok := createPayload["path"]; ok {
		t.Fatalf("CREATE_APP payload must omit path: %v", createPayload)
	}
	c := f.store.clientSlice("c1")
	if _, ok := c["isCreatingApp"]; ok {
		t.Fatal("isCreatingApp must clear")
	}
	if _, ok := c["createAppError"]; ok {
		t.Fatal("createAppError must stay unset")
	}
}

func TestFailureResponseCarriesDiffs(t *testing.T) {
	f := ownerFixture(t)
	f.api.proxyErr = errors.New("boom")
	body := `{"action":{"type":"envkey/client/CREATE_APP","payload":{"name":"Nope"}},"context":{"client":{"clientName":"app","clientVersion":"3.0.0"},"clientId":"c1","accountIdOrCliKey":"` + testUserID + `"}}`
	rec := runAction(t, f, body)
	if rec.Code != 200 {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"success":false`) {
		t.Fatalf("body = %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"diffs":[]`) {
		t.Fatalf("failure must ship producer diffs: %s", rec.Body.String())
	}
}

func TestStartV1UpgradeExistingAccount(t *testing.T) {
	withFastExternalAuth(t)
	f := ownerFixture(t)

	key := testEncryptionKey
	archive := map[string]any{
		"schemaVersion": 1.0, "isV1Upgrade": true,
		"org":                     map[string]any{"id": "v1-org", "name": "V1 Org", "settings": defaultUpgradeOrgSettings()},
		"apps":                    []any{},
		"blocks":                  []any{},
		"baseEnvironments":        []any{},
		"subEnvironments":         []any{},
		"defaultOrgRoles":         []any{},
		"defaultAppRoles":         []any{},
		"defaultEnvironmentRoles": []any{},
		"orgUsers":                []any{},
		"cliUsers":                []any{},
		"servers":                 []any{},
		"appUserGrants":           []any{},
		"envs":                    map[string]any{},
	}
	raw, err := json.Marshal(archive)
	if err != nil {
		t.Fatal(err)
	}
	encrypted := crypto.EncryptSymmetric(raw, []byte(key))
	file := filepath.Join(t.TempDir(), "v1-archive.json")
	encRaw, err := json.Marshal(encrypted)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, encRaw, 0o644); err != nil {
		t.Fatal(err)
	}

	s := f.store
	s.proc["v1ClientAliveAt"] = nowMillis()
	s.proc["v1UpgradeLoaded"] = map[string]any{
		"filePath": file, "encryptionKey": key,
		"orgName":  "V1 Org",
		"creator":  map[string]any{"email": "v1@test", "firstName": "V", "lastName": "One"},
		"numUsers": json.Number("3"), "ts": json.Number("1"), "signature": "sig",
	}
	f.api.perAction = map[string]map[string]any{
		"envkey/api/STARTED_ORG_IMPORT":  {"type": "graphDiffs", "diffs": []any{}, "graphUpdatedAt": json.Number("300")},
		"envkey/api/FINISHED_ORG_IMPORT": {"type": "graphDiffs", "diffs": []any{}, "graphUpdatedAt": json.Number("301")},
	}

	res, err := s.startV1Upgrade(testUserID, "c1", map[string]any{
		"accountId": testUserID, "importOrgUsers": true, "importLocalKeys": false,
	}, nil, f.api, nil)
	if err != nil {
		t.Fatal(err)
	}
	if asString(asMap(res)["accountId"]) != testUserID {
		t.Fatalf("result = %v", res)
	}
	if got := asString(s.proc["v1UpgradeStatus"]); got != "finished" {
		t.Fatalf("v1UpgradeStatus = %q", got)
	}
	if got := asString(s.proc["v1UpgradeAccountId"]); got != testUserID {
		t.Fatalf("v1UpgradeAccountId = %q", got)
	}
	var startedPayload map[string]any
	for i, call := range f.api.calls {
		if call == "envkey/api/STARTED_ORG_IMPORT" && i < len(f.api.payloads) {
			startedPayload = f.api.payloads[i]
		}
	}
	if startedPayload == nil {
		t.Fatalf("calls = %v", f.api.calls)
	}
	if !truthy(startedPayload["isV1UpgradeIntoExistingOrg"]) || asMap(startedPayload["v1Upgrade"]) == nil {
		t.Fatalf("STARTED payload = %v", startedPayload)
	}
}

func TestStartV1UpgradeGuards(t *testing.T) {
	withFastExternalAuth(t)

	t.Run("no loaded data", func(t *testing.T) {
		f := ownerFixture(t)
		f.store.proc["v1ClientAliveAt"] = nowMillis()
		_, err := f.store.startV1Upgrade(testUserID, "c1", map[string]any{}, nil, f.api, nil)
		if err == nil || failurePayload(err)["type"] != "clientError" {
			t.Fatalf("err = %v", err)
		}
		if got := asString(f.store.proc["v1UpgradeStatus"]); got != "error" {
			t.Fatalf("v1UpgradeStatus = %q", got)
		}
	})

	t.Run("v1 not running", func(t *testing.T) {
		f := ownerFixture(t)
		f.store.proc["v1ClientAliveAt"] = nowMillis() - 60000
		f.store.proc["v1UpgradeLoaded"] = map[string]any{"fileName": "x", "encryptionKey": "y"}
		_, err := f.store.startV1Upgrade(testUserID, "c1", map[string]any{}, nil, f.api, nil)
		if err == nil {
			t.Fatal("expected failure")
		}
		payload := failurePayload(err)
		if asString(payload["errorReason"]) != "EnvKey v1 is not running" {
			t.Fatalf("payload = %v", payload)
		}
		if _, ok := payload["errorStatus"]; !ok {
			t.Fatalf("payload = %v", payload)
		}
	})

	t.Run("already upgrading", func(t *testing.T) {
		f := ownerFixture(t)
		f.store.proc["v1UpgradeAccountId"] = testUserID
		f.store.proc["v1ClientAliveAt"] = nowMillis()
		f.store.proc["v1UpgradeLoaded"] = map[string]any{"fileName": "x", "encryptionKey": "y"}
		_, err := f.store.startV1Upgrade(testUserID, "c1", map[string]any{}, nil, f.api, nil)
		if err == nil {
			t.Fatal("expected failure")
		}
		if got := failurePayload(err); asString(asMap(got["error"])["name"]) != "AlreadyUpgradingError" {
			t.Fatalf("payload = %v", got)
		}
	})
}
