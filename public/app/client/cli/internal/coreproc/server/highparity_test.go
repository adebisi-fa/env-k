package server

import (
	"net/http"
	"testing"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/gorilla/websocket"
)

// trust.go: TS treats isRoot:true as root even without approvedByType creator.
func TestTrustAttrsHonorsIsRoot(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["root-device"] = map[string]any{
		"type": "orgUserDevice", "id": "root-device", "userId": testUserID,
		"approvedByType": "invite", "isRoot": true,
		"pubkey": rawPubkeyForTest(t, f.pubkey),
	}
	attrs, err := trustAttrsFor(f.store, testUserID, "root-device")
	if err != nil {
		t.Fatal(err)
	}
	if !attrs.isRoot {
		t.Fatal("isRoot:true device must classify as root")
	}
}

// deviceactions.go: TS checks lockout in request middleware, not only on the
// 10-second ticker.
func TestLockoutRunsPerRequest(t *testing.T) {
	srv, token := startTestServer(t)
	srv.store.mu.Lock()
	if err := srv.store.setDevicePassphrase(map[string]any{"passphrase": "lockout-pass"}, nowMillis()); err != nil {
		srv.store.mu.Unlock()
		t.Fatal(err)
	}
	srv.store.proc["lockoutMs"] = 1000
	srv.store.proc["lastActiveAt"] = nowMillis() - 5000
	srv.store.mu.Unlock()

	status, body := get(t, "http://"+srv.MainAddr()+"/state?clientId=lockout-test", coreproc.UserAgent(token))
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	srv.store.mu.Lock()
	locked, _ := srv.store.proc["locked"].(bool)
	srv.store.mu.Unlock()
	if !locked {
		t.Fatal("expired lockout must lock before serving the request")
	}
}

// ws.go: token mode accepts the UA token on HTTP; the WS handshake must too.
func TestTokenModeWebSocketAcceptsUserAgent(t *testing.T) {
	dir := fixtureStateCopy(t)
	srv, token := startServerAt(t, dir, func(cfg *Config) { cfg.AuthMode = AuthModeToken })
	url := "ws://" + srv.WSAddr() + "/"
	headers := http.Header{"User-Agent": []string{coreproc.UserAgent(token)}}
	conn, _, err := websocket.DefaultDialer.Dial(url, headers)
	if err != nil {
		t.Fatalf("UA-authenticated WS dial: %v", err)
	}
	conn.Close()
}

// initenvs.go: TS includes every CLI user whose deactivatedAt is falsey,
// including a missing field, and excludes numeric deactivation timestamps.
func TestCLIDeviceSelection(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["cli-active"] = map[string]any{"type": "cliUser", "id": "cli-active", "pubkey": rawPubkeyForTest(t, f.pubkey)}
	graph["cli-inactive"] = map[string]any{
		"type": "cliUser", "id": "cli-inactive", "deactivatedAt": 1700000000000,
		"pubkey": rawPubkeyForTest(t, f.pubkey),
	}

	active := f.store.devicePubkeysForUser(testUserID, "cli-active", nowMillis())
	if len(active) != 1 || active[0].ID != "cli" {
		t.Fatalf("active CLI user devices = %+v, want [cli]", active)
	}
	inactive := f.store.devicePubkeysForUser(testUserID, "cli-inactive", nowMillis())
	if len(inactive) != 0 {
		t.Fatalf("inactive CLI user devices = %+v, want none", inactive)
	}

	// Org-user devices carry numeric deactivation timestamps too.
	graph["u-active"] = map[string]any{"type": "orgUser", "id": "u-active", "orgRoleId": "role-1"}
	graph["d-active"] = map[string]any{
		"type": "orgUserDevice", "id": "d-active", "userId": "u-active",
		"pubkey": rawPubkeyForTest(t, f.pubkey),
	}
	graph["d-dead"] = map[string]any{
		"type": "orgUserDevice", "id": "d-dead", "userId": "u-active",
		"deactivatedAt": 1700000000000, "pubkey": rawPubkeyForTest(t, f.pubkey),
	}
	devices := f.store.devicePubkeysForUser(testUserID, "u-active", nowMillis())
	if len(devices) != 1 || devices[0].ID != "d-active" {
		t.Fatalf("active org devices = %+v, want [d-active]", devices)
	}
}
