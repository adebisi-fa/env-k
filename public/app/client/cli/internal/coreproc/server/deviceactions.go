package server

// Device security actions (port-cli-to-go §7.2/§7.4): the passphrase/lockout
// settings and the lock/unlock flow from core_process handlers/client_device.ts
// + server.ts's locked-device special cases. The device key itself lives in
// the TS keystore (keytar on darwin/win32, the conf fallback file on Linux);
// state.SaveDeviceKey writes back to whichever store it came from.

import (
	"errors"
	"math"
	"os"
	"time"

	"github.com/envkey/envkey/public/app/client/cli/internal/state"
	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

const (
	actionSetDevicePassphrase   = "envkey/client/SET_DEVICE_PASSPHRASE"
	actionClearDevicePassphrase = "envkey/client/CLEAR_DEVICE_PASSPHRASE"
	actionSetDeviceLockout      = "envkey/client/SET_DEVICE_LOCKOUT"
	actionClearDeviceLockout    = "envkey/client/CLEAR_DEVICE_LOCKOUT"
	actionUnlockDevice          = "envkey/client/UNLOCK_DEVICE"
	actionLockDevice            = "envkey/client/LOCK_DEVICE"
	actionInitDevice            = "envkey/client/INIT_DEVICE"
	actionForgetDevice          = "envkey/client/FORGET_DEVICE"
)

var (
	errDeviceKeyNotFound = errors.New("Device key not found.")
	errDecryptionFailed  = errors.New("Decryption failed")
	errPassphraseOrgs    = errors.New("Cannot remove passphrase because user belongs to orgs that require one.")
)

// orgUserAuths iterates the proc orgUserAccounts entries.
func orgUserAuths(proc map[string]any) []map[string]any {
	accounts, _ := proc["orgUserAccounts"].(map[string]any)
	out := make([]map[string]any, 0, len(accounts))
	for _, raw := range accounts {
		if auth := asMap(raw); auth != nil {
			out = append(out, auth)
		}
	}
	return out
}

func anyAccountRequires(proc map[string]any, key string) bool {
	for _, auth := range orgUserAuths(proc) {
		if truthy, _ := auth[key].(bool); truthy {
			return true
		}
	}
	return false
}

// initDeviceKey mirrors key_store.ts initDeviceKey(passphrase?): keep the
// existing auth (request authentication), generate a fresh symmetric key,
// optionally wrap it with the passphrase, persist, and mark unlocked.
// Callers hold store.mu.
func (s *stateStore) initDeviceKey(passphrase string) error {
	if s.configDir == "" {
		return errors.New("no config dir: device key cannot be stored")
	}
	auth := ""
	if s.deviceKey != nil {
		auth = s.deviceKey.Auth
	}
	if auth == "" {
		var err error
		if auth, err = crypto.GenerateSymmetricKey(); err != nil {
			return err
		}
	}
	key, err := crypto.GenerateSymmetricKey()
	if err != nil {
		return err
	}
	dk := &state.DeviceKey{Auth: auth, Key: key}
	if passphrase != "" {
		enc, err := crypto.EncryptSymmetricWithPassphrase([]byte(key), passphrase)
		if err != nil {
			return err
		}
		dk.EncryptedKey = enc
	}
	if err := state.SaveDeviceKey(s.configDir, s.keyring, dk); err != nil {
		return err
	}
	s.deviceKey = dk
	delete(s.proc, "locked")
	return nil
}

// unlockDevice mirrors server.ts unlockDevice: key_store.unlock (decrypt the
// wrapped key with the passphrase and persist it unlocked) then clearStore +
// initReduxStore (defaults + MERGE_PERSISTED of the now-readable local state).
func (s *stateStore) unlockDevice(passphrase string) error {
	if s.deviceKey == nil {
		return errDeviceKeyNotFound
	}
	if s.deviceKey.Key == "" {
		if s.deviceKey.EncryptedKey == nil {
			return errDeviceKeyNotFound
		}
		key, err := crypto.DecryptSymmetricWithPassphrase(s.deviceKey.EncryptedKey, passphrase)
		if err != nil || len(key) == 0 {
			return errDecryptionFailed
		}
		dk := *s.deviceKey
		dk.Key = string(key)
		if err := state.SaveDeviceKey(s.configDir, s.keyring, &dk); err != nil {
			return err
		}
		s.deviceKey = &dk
	}
	s.resetToDefaults()
	if persisted, err := loadPersistedState(s.configDir, s.deviceKey); err == nil {
		s.mergePersisted(persisted)
	}
	return nil
}

// lockDeviceLocked mirrors server.ts lockDevice: clear the in-memory store and
// key_store.lock (persist the key without its plaintext half).
func (s *stateStore) lockDeviceLocked() error {
	if s.deviceKey == nil {
		return errDeviceKeyNotFound
	}
	if s.deviceKey.Key == "" {
		return nil // already locked
	}
	if s.deviceKey.EncryptedKey == nil {
		return nil // can't lock a device with no passphrase
	}
	dk := *s.deviceKey
	dk.Key = ""
	if err := state.SaveDeviceKey(s.configDir, s.keyring, &dk); err != nil {
		return err
	}
	s.deviceKey = &dk
	s.resetToDefaults()
	s.proc["locked"] = true
	return nil
}

// resetToDefaults is clearStore(): proc back to the embedded defaults, slices
// dropped (the snapshot falls back to defaults).
func (s *stateStore) resetToDefaults() {
	s.proc = cloneMap(s.defaults.Proc)
	s.clientStates = map[string]map[string]any{}
	s.accountStates = map[string]map[string]any{}
}

// initDeviceProducer is the INIT_DEVICE procStateProducer: default the device
// name to the hostname and stamp deviceKeyUpdatedAt.
func (s *stateStore) initDeviceProducer(now int64) {
	if asString(s.proc["defaultDeviceName"]) == "" {
		if host, err := os.Hostname(); err == nil && host != "" {
			s.proc["defaultDeviceName"] = host
		}
	}
	s.proc["deviceKeyUpdatedAt"] = now
}

// setDevicePassphrase: producer sets requiresPassphrase (Boolean(passphrase)
// || undefined), handler runs initDeviceKey(passphrase) + INIT_DEVICE.
func (s *stateStore) setDevicePassphrase(payload map[string]any, now int64) error {
	passphrase := asString(payload["passphrase"])
	if passphrase != "" {
		s.proc["requiresPassphrase"] = true
	} else {
		delete(s.proc, "requiresPassphrase")
	}
	if err := s.initDeviceKey(passphrase); err != nil {
		return err
	}
	s.initDeviceProducer(now)
	return nil
}

// clearDevicePassphrase: refuse while any org requires a passphrase, then
// initDeviceKey() (fresh unwrapped key) + INIT_DEVICE; the producer drops
// requiresPassphrase and lockoutMs.
func (s *stateStore) clearDevicePassphrase(now int64) error {
	if anyAccountRequires(s.proc, "requiresPassphrase") {
		return errPassphraseOrgs
	}
	delete(s.proc, "requiresPassphrase")
	delete(s.proc, "lockoutMs")
	if err := s.initDeviceKey(""); err != nil {
		return err
	}
	s.initDeviceProducer(now)
	return nil
}

// setDeviceLockout: reject a lockout higher than the lowest one any org
// requires (Math.min over an empty set is Infinity — no constraint).
func (s *stateStore) setDeviceLockout(payload map[string]any) {
	lockoutMs, ok := numberInt(payload["lockoutMs"])
	if !ok {
		return
	}
	lowest := int64(math.MaxInt64)
	for _, auth := range orgUserAuths(s.proc) {
		if requires, _ := auth["requiresLockout"].(bool); !requires {
			continue
		}
		if ms, ok := numberInt(auth["lockoutMs"]); ok && ms > 0 && ms < lowest {
			lowest = ms
		}
	}
	if lockoutMs > lowest {
		return // log("Cannot set a lockout higher than the lowest required by any org.")
	}
	s.proc["lockoutMs"] = payload["lockoutMs"]
}

// clearDeviceLockout: refuse while any org requires a lockout.
func (s *stateStore) clearDeviceLockout() {
	if anyAccountRequires(s.proc, "requiresLockout") {
		return // log("Cannot remove lockout because user belongs to orgs that require one.")
	}
	delete(s.proc, "lockoutMs")
}

// forgetDevice mirrors handlers/devices.ts FORGET_DEVICE: best-effort server
// revoke, then drop the account (auth record + account slice), reset the
// acting client slice, and re-pick defaultAccountId.
func (s *stateStore) forgetDevice(contextAccountID, clientID string, payload map[string]any, client any, api apiPoster) {
	accountID := asString(payload["accountId"])
	if accountID == "" {
		accountID = contextAccountID
	}
	accounts, _ := s.proc["orgUserAccounts"].(map[string]any)
	if auth := asMap(accounts[accountID]); auth != nil && asString(auth["token"]) != "" {
		// "try to revoke device from server; if we can't, still clear it"
		_, _ = api.postAPIAction(s, accountID, "envkey/api/FORGET_DEVICE", map[string]any{}, client, nil, nil, nil)
	}
	delete(accounts, accountID)
	delete(s.accountStates, accountID)
	delete(s.clientStates, clientID)

	if defaultAccountID, _ := s.proc["defaultAccountId"].(string); defaultAccountID == accountID {
		delete(s.proc, "defaultAccountId")
	}
	if len(accounts) == 1 {
		for _, raw := range accounts {
			if auth := asMap(raw); auth != nil {
				s.proc["defaultAccountId"] = asString(auth["userId"])
			}
		}
	}
}

// lockoutLoop mirrors server.ts procHeartbeatLoop/lockoutIfNeeded: every 10
// seconds, lock the device when it has been idle past the configured lockout.
func (s *Server) lockoutLoop() {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-ticker.C:
			s.lockoutIfNeeded()
		}
	}
}

func (s *Server) lockoutIfNeeded() {
	store := s.store
	if store == nil {
		return
	}
	justLocked := false
	store.mu.Lock()
	if locked, _ := store.proc["locked"].(bool); !locked {
		lockoutMs, lockoutOK := numberInt(store.proc["lockoutMs"])
		lastActive, lastActiveOK := numberInt(store.proc["lastActiveAt"])
		if lockoutOK && lockoutMs > 0 && lastActiveOK && lastActive > 0 && nowMillis()-lastActive > lockoutMs {
			if err := store.lockDeviceLocked(); err == nil {
				justLocked = true
			}
		}
	}
	store.mu.Unlock()

	// server.ts lockDevice: localSocketUpdate({type: "update"}) — the UI
	// refetches full state and lands on Client.lockedState.
	if justLocked && s.ws != nil {
		s.ws.broadcast(map[string]any{"type": "update"})
	}
}
