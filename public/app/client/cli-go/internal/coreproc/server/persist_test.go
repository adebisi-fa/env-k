package server

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/state"
)

// fixtureAccountID returns the signed-in account the committed fixture holds.
func fixtureAccountID(t *testing.T, dir string) string {
	t.Helper()
	st, err := state.Load(dir, emptyKeyring{})
	if err != nil {
		t.Fatalf("loading fixture state: %v", err)
	}
	identity, err := st.Identity("", "")
	if err != nil {
		t.Fatalf("fixture identity: %v", err)
	}
	return identity.UserID
}

func readPersisted(t *testing.T, dir string) map[string]any {
	t.Helper()
	dk, err := state.LoadDeviceKey(dir, emptyKeyring{})
	if err != nil {
		t.Fatalf("loading device key: %v", err)
	}
	persisted, err := loadPersistedState(dir, dk)
	if err != nil {
		t.Fatalf("loading persisted state: %v", err)
	}
	return persisted
}

func pendingCount(persisted map[string]any, accountID string) int {
	accounts := asMap(persisted["accountStates"])
	acct := asMap(accounts[accountID])
	pending, _ := acct["pendingEnvUpdates"].([]any)
	return len(pending)
}

// envs set -> core restart keeps the pending edit (file_store.ts
// STATE_PERSISTENCE_KEYS + the three account-state fields).
func TestPersistPendingEditSurvivesRestart(t *testing.T) {
	dir := fixtureStateCopy(t)
	accountID := fixtureAccountID(t, dir)
	srv, token := startServerAt(t, dir, nil)
	ua := coreprocUserAgent(t, token)

	action := `{"action":{"type":"envkey/client/UPDATE_ENTRY_VAL","payload":{` +
		`"envParentId":"app-persist","environmentId":"env-persist",` +
		`"entryKey":"PERSIST_KEY","update":{"val":"persisted-value"}}},` +
		`"context":{"client":{"clientName":"cli","clientVersion":"2.5.0"},` +
		`"accountIdOrCliKey":"` + accountID + `","clientId":"persist-client"}}`
	if status, body := post(t, "http://"+srv.MainAddr()+"/action", ua, action); status != 200 {
		t.Fatalf("action status = %d (%s)", status, body)
	}

	srv.persister.flush()
	srv.Shutdown()

	persisted := readPersisted(t, dir)
	if got := pendingCount(persisted, accountID); got != 1 {
		t.Fatalf("persisted pending updates = %d, want 1 (%v)", got, persisted["accountStates"])
	}
	if _, ok := persisted["lastActiveAt"]; !ok {
		t.Fatal("lastActiveAt was not persisted")
	}

	// Restart on the same config dir: the pending edit is in /state again.
	restarted, restartedToken := startServerAt(t, dir, nil)
	status, body := get(t, "http://"+restarted.MainAddr()+"/state?clientId=persist-client&accountIdOrCliKey="+accountID,
		coreprocUserAgent(t, restartedToken))
	if status != 200 {
		t.Fatalf("/state status = %d (%s)", status, body)
	}
	var snapshot map[string]any
	if err := json.Unmarshal([]byte(body), &snapshot); err != nil {
		t.Fatal(err)
	}
	pending, _ := snapshot["pendingEnvUpdates"].([]any)
	if len(pending) != 1 {
		t.Fatalf("post-restart pending updates = %d (%s)", len(pending), body)
	}
}

// Commit then restart: the persisted store no longer contains the committed
// pending edit (no stale resurrection).
func TestPersistCommitClearsPendingAfterRestart(t *testing.T) {
	dir := fixtureStateCopy(t)
	dk, err := state.LoadDeviceKey(dir, emptyKeyring{})
	if err != nil {
		t.Fatal(err)
	}

	// The rich fixture supplies the graph/envs COMMIT_ENVS needs.
	f := newTestFixture(t)
	f.store.configDir = dir
	f.store.deviceKey = dk
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.fetchEnvs(testUserID, map[string]any{"byEnvParentId": map[string]any{
		testAppID: map[string]any{"envs": true},
	}}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if err := f.store.updateEntryVal(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": testEnvID,
		"entryKey": "FOO", "update": map[string]any{"val": "persisted"},
	}, nowMillis()); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteLocalState(dir, dk, f.store.persistedState()); err != nil {
		t.Fatal(err)
	}
	if got := pendingCount(readPersisted(t, dir), testUserID); got != 1 {
		t.Fatalf("pre-commit persisted pending = %d, want 1", got)
	}

	// Commit with the same store, persist, and restart.
	if err := f.store.commitEnvs(testUserID, map[string]any{"message": "persist test"}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteLocalState(dir, dk, f.store.persistedState()); err != nil {
		t.Fatal(err)
	}
	if got := pendingCount(readPersisted(t, dir), testUserID); got != 0 {
		t.Fatalf("post-commit persisted pending = %d, want 0", got)
	}
}

// lockProbe is a test-only json.Marshaler placed in the proc map. It records
// whether store.mu was held while the snapshot was JSON-marshaled:
//   - fixed writer: marshals inside store.mu -> TryLock fails -> held == true
//   - pre-fix writer: marshals after unlocking -> TryLock succeeds -> held == false
//
// TryLock on a mutex already held by the calling goroutine returns false (it
// does not block), so this is deterministic and cannot deadlock.
type lockProbe struct {
	store *stateStore
	calls int
	held  bool
}

func (p *lockProbe) MarshalJSON() ([]byte, error) {
	p.calls++
	if p.store.mu.TryLock() {
		p.store.mu.Unlock()
		p.held = false
	} else {
		p.held = true
	}
	return []byte(`"probe"`), nil
}

// Regression (final-review re-review): the persisted snapshot must be
// JSON-marshaled while store.mu is held. Actions mutate nested
// orgUserAccounts/accountStates maps in place under that lock; encoding the
// snapshot after unlocking raced with them (json marshal read vs mapassign)
// and could panic the core. The probe makes the check deterministic: no
// goroutine interleaving or timing window is involved.
func TestPersistWriteMarshalsUnderStateLock(t *testing.T) {
	f := newTestFixture(t)
	f.store.configDir = t.TempDir()
	f.store.deviceKey = &state.DeviceKey{
		Auth: "abcdefghijklmnopqrstuv",
		Key:  "abcdefghijklmnopqrstuv",
	}
	probe := &lockProbe{store: f.store}
	f.store.proc["persistenceLockProbe"] = probe

	p := newPersister(f.store, func(string, ...any) {})
	p.write()

	if probe.calls == 0 {
		t.Fatal("persistence writer never marshaled the snapshot")
	}
	if !probe.held {
		t.Fatal("persistence writer marshaled state outside store.mu (data race with actions)")
	}
	if _, err := loadPersistedState(f.store.configDir, f.store.deviceKey); err != nil {
		t.Fatalf("persisted state is not readable: %v", err)
	}
}

func TestPersistWritesLastActiveAndAuthTimes(t *testing.T) {
	dir := fixtureStateCopy(t)
	dk, err := state.LoadDeviceKey(dir, emptyKeyring{})
	if err != nil {
		t.Fatal(err)
	}
	f := newTestFixture(t)
	f.store.configDir = dir
	f.store.deviceKey = dk
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	now := nowMillis()
	f.store.touch(testUserID, "cli", now)
	if err := state.WriteLocalState(dir, dk, f.store.persistedState()); err != nil {
		t.Fatal(err)
	}

	persisted := readPersisted(t, dir)
	if got := numberString(persisted["lastActiveAt"]); got != numberString(now) {
		t.Fatalf("lastActiveAt = %q, want %q", got, numberString(now))
	}
	auth := asMap(asMap(persisted["orgUserAccounts"])[testUserID])
	if got := numberString(auth["lastAuthAt"]); got != "120" {
		t.Fatalf("lastAuthAt = %q, want 120", got)
	}
	acct := asMap(asMap(persisted["accountStates"])[testUserID])
	if _, ok := acct["pendingInvites"]; !ok {
		t.Fatal("accountStates entry lost the default pendingInvites field")
	}
	if _, ok := persisted["clientStates"]; ok {
		t.Fatal("clientStates must not be persisted")
	}
	if _, ok := persisted["networkUnreachable"]; ok {
		t.Fatal("networkUnreachable must not be persisted")
	}
}

// TS compatibility: the file store written by Go decrypts with tweetnacl +
// sha256 exactly like file_store.ts/get(). Skips when the repo's node
// toolchain is unavailable.
func TestPersistedStateReadableByTSReader(t *testing.T) {
	dir := fixtureStateCopy(t)
	dk, err := state.LoadDeviceKey(dir, emptyKeyring{})
	if err != nil {
		t.Fatal(err)
	}
	value := map[string]any{
		"orgUserAccounts": map[string]any{},
		"accountStates": map[string]any{
			"account-1": map[string]any{"pendingEnvUpdates": []any{}},
		},
		"defaultAccountId": "account-1",
	}
	if err := state.WriteLocalState(dir, dk, value); err != nil {
		t.Fatal(err)
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	root := repoRoot(t)
	if _, err := os.Stat(filepath.Join(root, "node_modules", "tweetnacl")); err != nil {
		t.Skip("tweetnacl not installed")
	}
	const script = `
const fs = require("fs"), crypto = require("crypto"), nacl = require("tweetnacl");
const key = crypto.createHash("sha256").update(process.argv[1], "utf8").digest();
const store = JSON.parse(fs.readFileSync(process.argv[2], "utf8"));
const e = store["local-state"];
const plain = nacl.secretbox.open(Buffer.from(e.data, "base64"), Buffer.from(e.nonce, "base64"), key);
if (!plain) process.exit(2);
process.stdout.write(Buffer.from(plain).toString("utf8"));
`
	cmd := exec.Command(node, "-e", script, dk.Key, state.FileStorePath(dir))
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("TS reader (tweetnacl) could not decrypt the Go-written store: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(out, &decoded); err != nil {
		t.Fatalf("TS reader decoded invalid JSON: %v (%s)", err, out)
	}
	if decoded["defaultAccountId"] != "account-1" {
		t.Fatalf("TS reader state mismatch: %s", out)
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "node_modules", "tweetnacl")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func coreprocUserAgent(t *testing.T, token string) string {
	t.Helper()
	return "EnvKey-Client|cli-go-test|" + token
}
