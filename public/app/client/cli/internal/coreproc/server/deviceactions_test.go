package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/envkey/envkey/public/app/client/cli/internal/state"
	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// newDeviceFixture is newTestFixture plus a real config dir with the device
// key and persisted local state written the way the TS core leaves them, so
// SaveDeviceKey / lock / unlock reload run end to end.
func newDeviceFixture(t *testing.T) (*testFixture, string) {
	t.Helper()
	f := newTestFixture(t)
	dir := t.TempDir()
	f.store.configDir = dir

	auth, err := crypto.GenerateSymmetricKey()
	if err != nil {
		t.Fatal(err)
	}
	key, err := crypto.GenerateSymmetricKey()
	if err != nil {
		t.Fatal(err)
	}
	dk := &state.DeviceKey{Auth: auth, Key: key, Source: "file"}
	if err := state.SaveDeviceKey(dir, nil, dk); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteLocalState(dir, dk, f.store.persistedState()); err != nil {
		t.Fatal(err)
	}
	f.store.deviceKey = dk
	return f, dir
}

func TestDevicePassphraseLockUnlock(t *testing.T) {
	f, dir := newDeviceFixture(t)
	store := f.store

	if err := store.setDevicePassphrase(map[string]any{"passphrase": "correct horse battery"}, 42); err != nil {
		t.Fatal(err)
	}
	if store.deviceKey.Key == "" || store.deviceKey.EncryptedKey == nil {
		t.Fatalf("passphrase must wrap the device key: %+v", store.deviceKey)
	}
	if requires, _ := store.proc["requiresPassphrase"].(bool); !requires {
		t.Fatal("requiresPassphrase not set")
	}
	if ms, _ := numberInt(store.proc["deviceKeyUpdatedAt"]); ms != 42 {
		t.Fatalf("deviceKeyUpdatedAt = %v, want 42", store.proc["deviceKeyUpdatedAt"])
	}

	// The persister rewrites local-state with the rotated key after the action.
	if err := state.WriteLocalState(dir, store.deviceKey, store.persistedState()); err != nil {
		t.Fatal(err)
	}

	// Reload from disk: the keystore now carries both halves.
	reloaded, err := state.LoadDeviceKey(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Key == "" || reloaded.EncryptedKey == nil {
		t.Fatalf("saved device key = %+v", reloaded)
	}

	// LOCK_DEVICE: key dropped, store cleared, locked flag set.
	if err := store.lockDeviceLocked(); err != nil {
		t.Fatal(err)
	}
	if locked, _ := store.proc["locked"].(bool); !locked {
		t.Fatal("lock must set proc.locked")
	}
	if store.deviceKey.Key != "" {
		t.Fatal("lock must drop the plaintext key")
	}
	if accounts := asMap(store.proc["orgUserAccounts"]); len(accounts) != 0 {
		t.Fatalf("lock must clear in-memory state, got %d accounts", len(accounts))
	}

	// Wrong passphrase fails without touching state.
	if err := store.unlockDevice("wrong passphrase"); err != errDecryptionFailed {
		t.Fatalf("wrong passphrase err = %v, want errDecryptionFailed", err)
	}
	if locked, _ := store.proc["locked"].(bool); !locked {
		t.Fatal("failed unlock must stay locked")
	}

	// Right passphrase reloads the persisted state (MERGE_PERSISTED).
	if err := store.unlockDevice("correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if locked, _ := store.proc["locked"].(bool); locked {
		t.Fatal("unlock must clear proc.locked")
	}
	if auth := asMap(asMap(store.proc["orgUserAccounts"])[testUserID]); auth == nil {
		t.Fatal("unlock must reload the persisted orgUserAccounts")
	}
	if store.deviceKey.Key == "" {
		t.Fatal("unlock must restore the plaintext key")
	}
}

func TestDeviceLockoutCapsAtOrgMinimum(t *testing.T) {
	f := newTestFixture(t)
	store := f.store
	auth := asMap(asMap(store.proc["orgUserAccounts"])[testUserID])
	auth["requiresLockout"] = true
	auth["lockoutMs"] = json.Number("300000")

	// Above the lowest org requirement: rejected (Math.min semantics).
	store.setDeviceLockout(map[string]any{"lockoutMs": json.Number("600000")})
	if _, ok := store.proc["lockoutMs"]; ok {
		t.Fatal("lockout above the org cap must be rejected")
	}

	// At or below: accepted.
	store.setDeviceLockout(map[string]any{"lockoutMs": json.Number("120000")})
	if ms, _ := numberInt(store.proc["lockoutMs"]); ms != 120000 {
		t.Fatalf("lockoutMs = %v, want 120000", store.proc["lockoutMs"])
	}

	// Clearing is refused while an org requires a lockout.
	store.clearDeviceLockout()
	if _, ok := store.proc["lockoutMs"]; !ok {
		t.Fatal("clear must no-op while an org requires a lockout")
	}

	auth["requiresLockout"] = false
	store.clearDeviceLockout()
	if _, ok := store.proc["lockoutMs"]; ok {
		t.Fatal("clear must drop lockoutMs once no org requires it")
	}
}

func TestClearDevicePassphrasePolicy(t *testing.T) {
	f, _ := newDeviceFixture(t)
	store := f.store
	if err := store.setDevicePassphrase(map[string]any{"passphrase": "correct horse battery"}, 1); err != nil {
		t.Fatal(err)
	}

	auth := asMap(asMap(store.proc["orgUserAccounts"])[testUserID])
	auth["requiresPassphrase"] = true
	if err := store.clearDevicePassphrase(2); err != errPassphraseOrgs {
		t.Fatalf("err = %v, want errPassphraseOrgs", err)
	}

	auth["requiresPassphrase"] = false
	if err := store.clearDevicePassphrase(3); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.proc["requiresPassphrase"]; ok {
		t.Fatal("clear must drop requiresPassphrase")
	}
	if store.deviceKey.EncryptedKey != nil {
		t.Fatal("clear must re-init the key without the passphrase wrapper")
	}
}

func TestForgetDevice(t *testing.T) {
	f := newTestFixture(t)
	store := f.store
	accounts := asMap(store.proc["orgUserAccounts"])
	accounts["user-2"] = map[string]any{"type": "clientUserAuth", "token": "t2", "userId": "user-2"}
	store.proc["defaultAccountId"] = testUserID
	store.ensureAccount(testUserID)["marker"] = true

	store.forgetDevice(testUserID, "client-1", map[string]any{"accountId": testUserID}, nil, f.api)

	if asMap(accounts[testUserID]) != nil {
		t.Fatal("forgotten account must be dropped from orgUserAccounts")
	}
	if _, ok := store.accountStates[testUserID]; ok {
		t.Fatal("forgotten account slice must be dropped")
	}
	if id, _ := store.proc["defaultAccountId"].(string); id != "user-2" {
		t.Fatalf("defaultAccountId = %q, want the remaining account", id)
	}
	sawRevoke := false
	for _, call := range f.api.calls {
		if call == "envkey/api/FORGET_DEVICE" {
			sawRevoke = true
		}
	}
	if !sawRevoke {
		t.Fatal("forget must best-effort revoke the device on the server")
	}
}

// TestLockDeviceHTTP covers the server.ts special cases: 422 without a
// passphrase, then {success, state: lockedState} with one.
func TestLockDeviceHTTP(t *testing.T) {
	f, _ := newDeviceFixture(t)
	body := `{"action":{"type":"envkey/client/LOCK_DEVICE","payload":{}},"context":{"clientId":"c1","accountIdOrCliKey":"` + testUserID + `"}}`
	rec := runAction(t, f, body)
	if rec.Code != 422 {
		t.Fatalf("lock without passphrase status = %d, want 422: %s", rec.Code, rec.Body.String())
	}

	if err := f.store.setDevicePassphrase(map[string]any{"passphrase": "correct horse battery"}, 1); err != nil {
		t.Fatal(err)
	}
	rec = runAction(t, f, body)
	if rec.Code != 200 {
		t.Fatalf("lock status = %d: %s", rec.Code, rec.Body.String())
	}
	var res map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if ok, _ := res["success"].(bool); !ok {
		t.Fatalf("lock response = %v", res)
	}
	lockedState := asMap(res["state"])
	if locked, _ := lockedState["locked"].(bool); !locked {
		t.Fatalf("lock state must be lockedState: %v", res)
	}
	if _, ok := lockedState["accountStates"]; !ok {
		t.Fatal("lock state must carry accountStates")
	}

	// Unlock through the HTTP surface: the response diffs start from
	// lockedState and end unlocked.
	unlock := `{"action":{"type":"envkey/client/UNLOCK_DEVICE","payload":{"passphrase":"correct horse battery"}},"context":{"clientId":"c1","accountIdOrCliKey":"` + testUserID + `"}}`
	rec = runAction(t, f, unlock)
	if rec.Code != 200 {
		t.Fatalf("unlock status = %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if locked, _ := asMap(f.store.proc)["locked"].(bool); locked {
		t.Fatal("unlock response must leave the store unlocked")
	}
	sawLockedPatch := false
	for _, raw := range asSlice(res["diffs"]) {
		op := asMap(raw)
		if asString(op["path"]) == "/locked" {
			sawLockedPatch = true
		}
	}
	if !sawLockedPatch {
		t.Fatalf("unlock diffs must clear /locked (before = lockedState): %v", res["diffs"])
	}
}

// TestUnlockWhileUnlocked: server.ts:502-506 returns 422, not a no-op success.
func TestUnlockWhileUnlocked(t *testing.T) {
	f, _ := newDeviceFixture(t)
	body := `{"action":{"type":"envkey/client/UNLOCK_DEVICE","payload":{"passphrase":"x"}},"context":{"clientId":"c1","accountIdOrCliKey":"` + testUserID + `"}}`
	rec := runAction(t, f, body)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), "Device isn't locked") {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
}

// TestLockDeviceExactError: the documented/TS passphrase error string.
func TestLockDeviceExactError(t *testing.T) {
	f, _ := newDeviceFixture(t)
	body := `{"action":{"type":"envkey/client/LOCK_DEVICE","payload":{}},"context":{"clientId":"c1","accountIdOrCliKey":"` + testUserID + `"}}`
	rec := runAction(t, f, body)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), "Cannot lock device if no passphrase is set.") {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
}

// TestLockedRecoveryKeyAccepted: LOAD_RECOVERY_KEY re-initializes the locked
// device (server.ts:469-490) instead of taking the 403 gate.
func TestLockedRecoveryKeyAccepted(t *testing.T) {
	f, _ := newDeviceFixture(t)
	f.store.proc["locked"] = true
	body := `{"action":{"type":"envkey/client/LOAD_RECOVERY_KEY","payload":{}},"context":{"clientId":"c1"}}`
	rec := runAction(t, f, body)
	if rec.Code == 403 {
		t.Fatalf("LOAD_RECOVERY_KEY was blocked by the locked gate: %s", rec.Body.String())
	}
	if locked, _ := f.store.proc["locked"].(bool); locked {
		t.Fatal("LOAD_RECOVERY_KEY on a locked device must re-initialize/unlock")
	}
}

// TestLockedActionGate: while locked, only UNLOCK_DEVICE/INIT_DEVICE/LOAD_RECOVERY_KEY pass.
func TestLockedActionGate(t *testing.T) {
	f, _ := newDeviceFixture(t)
	f.store.proc["locked"] = true
	body := `{"action":{"type":"envkey/client/SET_DEVICE_LOCKOUT","payload":{"lockoutMs":1000}},"context":{"clientId":"c1"}}`
	rec := runAction(t, f, body)
	if rec.Code != 403 || !strings.Contains(rec.Body.String(), "LOCKED") {
		t.Fatalf("locked action status = %d body = %s", rec.Code, rec.Body.String())
	}

	// INIT_DEVICE re-initializes the device key (server.ts init(true)) and
	// unlocks with a fresh state.
	rec = runAction(t, f, `{"action":{"type":"envkey/client/INIT_DEVICE","payload":{}},"context":{"clientId":"c1"}}`)
	if rec.Code != 200 {
		t.Fatalf("locked INIT_DEVICE status = %d: %s", rec.Code, rec.Body.String())
	}
	if locked, _ := f.store.proc["locked"].(bool); locked {
		t.Fatal("INIT_DEVICE on a locked device must unlock")
	}
	if f.store.deviceKey.EncryptedKey != nil {
		t.Fatal("forced re-init must drop the passphrase wrapper")
	}
	if _, ok := f.store.proc["deviceKeyUpdatedAt"]; !ok {
		t.Fatal("INIT_DEVICE producer must stamp deviceKeyUpdatedAt")
	}
}

// TestLockoutLoopLocksIdleDevice: the heartbeat lock locks an idle device.
func TestLockoutLoopLocksIdleDevice(t *testing.T) {
	f, _ := newDeviceFixture(t)
	if err := f.store.setDevicePassphrase(map[string]any{"passphrase": "correct horse battery"}, 1); err != nil {
		t.Fatal(err)
	}
	f.store.proc["lockoutMs"] = json.Number("1000")
	f.store.proc["lastActiveAt"] = nowMillis() - 60000

	srv := &Server{store: f.store, cfg: Config{Logf: func(string, ...any) {}}}
	srv.lockoutIfNeeded()
	if locked, _ := f.store.proc["locked"].(bool); !locked {
		t.Fatal("idle device past lockoutMs must lock")
	}
}

func TestHTTPSurfaceMustNotNeedPersister(t *testing.T) {
	// Regression guard: the device actions call s.persister.notify() with a
	// nil persister in the httptest server; it must stay nil-safe.
	f, _ := newDeviceFixture(t)
	rec := runAction(t, f, `{"action":{"type":"envkey/client/INIT_DEVICE","payload":{}},"context":{"clientId":"c1"}}`)
	if rec.Code != 200 {
		t.Fatalf("INIT_DEVICE status = %d", rec.Code)
	}
}
