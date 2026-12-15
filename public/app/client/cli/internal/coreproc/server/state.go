package server

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/envkey/envkey/public/app/client/cli/internal/state"
	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// state_defaults.json is generated from the frozen TS client type defaults
// (`Client.defaultProcState/defaultAccountState/defaultClientState`) so /state
// carries exactly the keys the TS core's JSON.stringify emits (defined values
// only; undefined fields are dropped by JSON).
//
//go:embed state_defaults.json
var stateDefaultsJSON []byte

type stateDefaults struct {
	Proc    map[string]any `json:"proc"`
	Account map[string]any `json:"account"`
	Client  map[string]any `json:"client"`
}

// stateStore is the Go core process's state: the TS ProcState split into the
// proc-level map plus per-client/per-account slices. Values stay generic JSON
// so the session's trace drives the shape instead of a second 460-field model.
type stateStore struct {
	mu sync.Mutex

	defaults stateDefaults

	proc          map[string]any
	clientStates  map[string]map[string]any
	accountStates map[string]map[string]any

	deviceKey *state.DeviceKey
	keyring   state.Keyring
	configDir string

	// freshDeviceKey marks a first boot that generated the device key (TS
	// initReduxStore parity); the server persists the INIT_DEVICE state once
	// the persister starts.
	freshDeviceKey bool

	// hostOverride is context.hostUrl for the current dispatch.
	hostOverride string

	// logf is set by the server for store-level diagnostics (nil-safe).
	logf func(string, ...any)
}

func decodeJSONMap(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	return m, nil
}

func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func loadStateDefaults() (stateDefaults, error) {
	var d stateDefaults
	if err := json.Unmarshal(stateDefaultsJSON, &d); err != nil {
		return d, fmt.Errorf("embedded state defaults: %w", err)
	}
	return d, nil
}

// newStateStore loads the TS device key and the persisted `local-state`
// (file_store.ts STATE_PERSISTENCE_KEYS) exactly like the TS core's
// initReduxStore + MERGE_PERSISTED path.
//
// On a fresh install it also generates the device key + INIT_DEVICE state,
// as server.ts's initReduxStore does when hasDeviceKey() is false. The key is
// local: the pairing token and persistence depend on it, no account does.
// Only a config dir that cannot store the key falls back to serving empty
// defaults. A locked keystore (`encryptedKey` without `key`, as on
// macOS/Windows/Linux) sets locked=true, and GET /state returns
// Client.lockedState before clientId validation, in the same order as
// server.ts.
func newStateStore(configDir string, keyring state.Keyring) (*stateStore, error) {
	defaults, err := loadStateDefaults()
	if err != nil {
		return nil, err
	}
	store := &stateStore{
		defaults:      defaults,
		proc:          cloneMap(defaults.Proc),
		clientStates:  map[string]map[string]any{},
		accountStates: map[string]map[string]any{},
		configDir:     configDir,
		keyring:       keyring,
	}

	dk, err := state.LoadDeviceKey(configDir, keyring)
	if err != nil {
		// Fresh install (server.ts initReduxStore generates the key and
		// dispatches INIT_DEVICE when hasDeviceKey() is false). If the config
		// dir cannot store one, keep serving the empty defaults.
		if initErr := store.initDeviceKey(""); initErr != nil {
			return store, nil
		}
		store.initDeviceProducer(nowMillis())
		store.freshDeviceKey = true
		return store, nil
	}
	store.deviceKey = dk
	if dk.Key == "" && dk.EncryptedKey != nil {
		store.proc["locked"] = true
	}

	persisted, err := loadPersistedState(configDir, dk)
	if err != nil {
		return store, nil // corrupt/missing persisted state: start from defaults
	}
	store.mergePersisted(persisted)
	return store, nil
}

func loadPersistedState(configDir string, dk *state.DeviceKey) (map[string]any, error) {
	if dk.Key == "" {
		return nil, errors.New("device key is locked")
	}
	raw, err := os.ReadFile(state.FileStorePath(configDir))
	if err != nil {
		return nil, err
	}
	var fileStore map[string]crypto.EncryptedData
	if err := json.Unmarshal(raw, &fileStore); err != nil {
		return nil, err
	}
	encrypted, ok := fileStore[state.LocalStateKey]
	if !ok {
		return nil, fmt.Errorf("no %q entry", state.LocalStateKey)
	}
	plain, err := crypto.DecryptSymmetric(&encrypted, []byte(dk.Key))
	if err != nil {
		return nil, err
	}
	return decodeJSONMap(plain)
}

func (s *stateStore) mergePersisted(persisted map[string]any) {
	if persisted == nil {
		return
	}
	for k, v := range persisted {
		switch k {
		case "accountStates":
			states, _ := v.(map[string]any)
			for accountID, raw := range states {
				fields, _ := raw.(map[string]any)
				if fields == nil {
					continue
				}
				acct, err := deepCopyJSON(s.defaults.Account)
				if err != nil {
					continue
				}
				state := asMap(acct)
				for fk, fv := range fields {
					state[fk] = fv
				}
				s.accountStates[accountID] = state
			}
		case "clientStates":
			// Not persisted by the TS client store; ignore if present.
		default:
			s.proc[k] = v
		}
	}
}

func (s *stateStore) ensureAccount(accountID string) map[string]any {
	if accountID == "" {
		return nil
	}
	acct := s.accountStates[accountID]
	if acct == nil {
		cloned, err := deepCopyJSON(s.defaults.Account)
		if err != nil {
			cloned = cloneMap(s.defaults.Account)
		}
		acct = asMap(cloned)
		s.accountStates[accountID] = acct
	}
	return acct
}

func (s *stateStore) ensureClient(clientID string) map[string]any {
	if clientID == "" {
		return nil
	}
	client := s.clientStates[clientID]
	if client == nil {
		cloned, err := deepCopyJSON(s.defaults.Client)
		if err != nil {
			cloned = cloneMap(s.defaults.Client)
		}
		client = asMap(cloned)
		s.clientStates[clientID] = client
	}
	return client
}

// snapshot merges proc + client slice + account slice exactly like TS
// core_process/src/lib/state/index.ts getState.
func (s *stateStore) snapshot(clientID, accountID string) map[string]any {
	out := cloneMap(s.proc)
	delete(out, "clientStates")
	delete(out, "accountStates")

	client := s.clientStates[clientID]
	if client == nil {
		client = s.defaults.Client
	}
	for k, v := range client {
		out[k] = v
	}

	acct := s.accountStates[accountID]
	if acct == nil {
		acct = s.defaults.Account
	}
	for k, v := range acct {
		out[k] = v
	}
	return out
}

// touch applies the reducers every EnvKey action shares: proc.lastActiveAt and,
// when the account slice exists and the acting client is not the internal
// "core" client, accountLastActiveAt.
func (s *stateStore) touch(accountID, clientID string, now int64) {
	s.proc["lastActiveAt"] = now
	if accountID != "" && clientID != "" && clientID != "core" {
		if acct := s.accountStates[accountID]; acct != nil {
			acct["accountLastActiveAt"] = now
		}
	}
}

func (s *stateStore) auth(accountID string) map[string]any {
	accounts, _ := s.proc["orgUserAccounts"].(map[string]any)
	if accounts == nil {
		return nil
	}
	auth, _ := accounts[accountID].(map[string]any)
	return auth
}

// lookupAuth mirrors TS getAuth: org-user accounts take precedence, otherwise
// the raw CLI key resolves to cliKeyAccounts[sha256(cliKey)].
func (s *stateStore) lookupAuth(accountID string) map[string]any {
	if auth := s.auth(accountID); auth != nil {
		return auth
	}
	if accountID == "" {
		return nil
	}
	accounts, _ := s.proc["cliKeyAccounts"].(map[string]any)
	if accounts == nil {
		return nil
	}
	auth, _ := accounts[sha256Sum([]byte(accountID))].(map[string]any)
	return auth
}

func (s *stateStore) authIDs(accountID string) (token, userID, orgID, deviceID string, hostURL string) {
	auth := s.lookupAuth(accountID)
	if auth == nil {
		return "", "", "", "", ""
	}
	str := func(k string) string {
		v, _ := auth[k].(string)
		return v
	}
	return str("token"), str("userId"), str("orgId"), str("deviceId"), str("hostUrl")
}

func (s *stateStore) accountPrivkey(accountID string) (*crypto.Privkey, error) {
	auth := s.lookupAuth(accountID)
	if auth == nil {
		return nil, errors.New("account not found")
	}
	raw, err := json.Marshal(auth["privkey"])
	if err != nil {
		return nil, err
	}
	var privkey crypto.Privkey
	if err := json.Unmarshal(raw, &privkey); err != nil {
		return nil, errors.New("account has no decrypted privkey")
	}
	if privkey.Keys.SigningKey == "" || privkey.Keys.EncryptionKey == "" {
		return nil, errors.New("account has no decrypted privkey")
	}
	return &privkey, nil
}

func (s *stateStore) graph(accountID string) map[string]any {
	acct := s.accountStates[accountID]
	if acct == nil {
		return nil
	}
	graph, _ := acct["graph"].(map[string]any)
	return graph
}

func (s *stateStore) accountState(accountID string) map[string]any {
	return s.accountStates[accountID]
}
