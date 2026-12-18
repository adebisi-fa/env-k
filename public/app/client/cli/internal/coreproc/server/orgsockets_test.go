package server

import (
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func withFastOrgSockets(t *testing.T) {
	t.Helper()
	oldHandshake, oldJitter, oldRetry := orgSocketHandshakeTimeout, orgSocketJitterMax, orgSocketRetryBase
	oldPing, oldRead := orgSocketPingInterval, orgSocketReadTimeout
	oldDebounce, oldDebounceJitter := orgSocketDebounce, orgSocketDebounceJitter
	orgSocketHandshakeTimeout = time.Second
	orgSocketJitterMax = 0
	orgSocketRetryBase = 5 * time.Millisecond
	orgSocketPingInterval = time.Hour
	orgSocketReadTimeout = time.Hour
	orgSocketDebounce = 5 * time.Millisecond
	orgSocketDebounceJitter = 0
	t.Cleanup(func() {
		orgSocketHandshakeTimeout, orgSocketJitterMax, orgSocketRetryBase = oldHandshake, oldJitter, oldRetry
		orgSocketPingInterval, orgSocketReadTimeout = oldPing, oldRead
		orgSocketDebounce, orgSocketDebounceJitter = oldDebounce, oldDebounceJitter
	})
}

type orgSocketRemote struct {
	attempts     atomic.Int32
	onConn       func(*websocket.Conn, int)
	rejectStatus int
	auths        chan string
	server       *httptest.Server
}

func (r *orgSocketRemote) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	n := int(r.attempts.Add(1))
	r.auths <- req.Header.Get("Authorization")
	if r.rejectStatus != 0 {
		w.WriteHeader(r.rejectStatus)
		return
	}
	conn, err := upgrader.Upgrade(w, req, nil)
	if err != nil {
		return
	}
	if r.onConn != nil {
		go r.onConn(conn, n)
		return
	}
	go readForever(conn)
}

func readForever(conn *websocket.Conn) {
	defer conn.Close()
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
	}
}

type orgSocketRig struct {
	f        *testFixture
	srv      *Server
	remote   *orgSocketRemote
	sessions atomic.Int32
}

func newOrgSocketRig(t *testing.T, onConn func(*websocket.Conn, int)) *orgSocketRig {
	t.Helper()
	withFastOrgSockets(t)
	rig := &orgSocketRig{f: newTestFixture(t)}
	rig.remote = &orgSocketRemote{
		onConn: onConn, auths: make(chan string, 16),
	}
	rig.remote.server = httptest.NewTLSServer(rig.remote)
	rig.f.store.auth(testUserID)["hostUrl"] = strings.TrimPrefix(rig.remote.server.URL, "https://")
	rig.f.api.onPost = func(actionType string) {
		if actionType == "envkey/api/GET_SESSION" {
			rig.sessions.Add(1)
		}
	}
	rig.srv = &Server{
		store: rig.f.store,
		api:   rig.f.api,
		ws:    newWSHub(),
		cfg:   Config{Logf: func(string, ...any) {}},
	}
	rig.srv.orgSockets = newOrgSocketManager(rig.srv)
	rig.srv.orgSockets.dialer = &websocket.Dialer{
		HandshakeTimeout: time.Second,
		TLSClientConfig:  &tls.Config{InsecureSkipVerify: true},
	}
	t.Cleanup(func() {
		rig.srv.orgSockets.closeAll()
		rig.remote.server.Close()
	})
	return rig
}

func (r *orgSocketRig) dialLocalUI(t *testing.T) *websocket.Conn {
	t.Helper()
	ready := make(chan struct{})
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		conn, err := upgrader.Upgrade(w, req, nil)
		if err != nil {
			return
		}
		r.srv.ws.add(conn)
		close(ready)
		defer func() {
			r.srv.ws.remove(conn)
			conn.Close()
		}()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	conn, _, err := websocket.DefaultDialer.Dial(
		"ws"+strings.TrimPrefix(local.URL, "http")+"/", nil)
	if err != nil {
		local.Close()
		t.Fatal(err)
	}
	<-ready
	t.Cleanup(func() {
		conn.Close()
		local.Close()
	})
	return conn
}

func waitOrgSocket(t *testing.T, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func readLocalUpdate(t *testing.T, conn *websocket.Conn) map[string]any {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	var msg map[string]any
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatal(err)
	}
	return msg
}

func TestOrgSocketConnectsWithSignedAuth(t *testing.T) {
	rig := newOrgSocketRig(t, nil)
	rig.srv.orgSockets.resolve(true)
	waitOrgSocket(t, time.Second, func() bool { return rig.remote.attempts.Load() == 1 })

	var auth map[string]any
	select {
	case raw := <-rig.remote.auths:
		if err := json.Unmarshal([]byte(raw), &auth); err != nil {
			t.Fatalf("authorization header is not JSON: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("no authorization header received")
	}
	if auth["type"] != "tokenAuthParams" || auth["token"] != "session-token" ||
		auth["userId"] != testUserID || auth["orgId"] != testOrgID || auth["deviceId"] != testDeviceID {
		t.Fatalf("auth params = %v", auth)
	}
	if asString(auth["signature"]) == "" {
		t.Fatal("auth params have no signature")
	}
}

func TestOrgSocketStartsOnCoreStart(t *testing.T) {
	withFastOrgSockets(t)
	remote := &orgSocketRemote{auths: make(chan string, 1)}
	remote.server = httptest.NewTLSServer(remote)
	defer remote.server.Close()

	srv, err := New(Config{
		ConfigDir: fixtureStateCopy(t),
		Keyring:   emptyKeyring{},
		AuthMode:  AuthModeUA,
		Logf:      func(string, ...any) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	const fixtureAccountID = "531f8de8-8fa6-4fa3-8df0-de4e06714ef6"
	srv.store.mu.Lock()
	srv.store.auth(fixtureAccountID)["hostUrl"] = strings.TrimPrefix(remote.server.URL, "https://")
	srv.store.mu.Unlock()
	srv.orgSockets.dialer = &websocket.Dialer{
		HandshakeTimeout: time.Second,
		TLSClientConfig:  &tls.Config{InsecureSkipVerify: true},
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Shutdown)
	waitOrgSocket(t, time.Second, func() bool { return remote.attempts.Load() == 1 })
}

func TestOrgSocketSkipsCLIKeyAccounts(t *testing.T) {
	rig := newOrgSocketRig(t, nil)
	rig.f.store.proc["orgUserAccounts"] = map[string]any{}
	rig.srv.orgSockets.resolve(true)
	time.Sleep(30 * time.Millisecond)
	if got := rig.remote.attempts.Load(); got != 0 {
		t.Fatalf("attempts = %d, want 0 for CLI-key-only state", got)
	}
}

func TestOrgSocketMessageRefreshesAndNotifies(t *testing.T) {
	conns := make(chan *websocket.Conn, 1)
	rig := newOrgSocketRig(t, func(conn *websocket.Conn, _ int) {
		conns <- conn
		readForever(conn)
	})
	// A push must refresh even when the account already carries a session
	// error; only the close path honors abortIfError.
	rig.f.store.ensureAccount(testUserID)["fetchSessionError"] = "previous failure"
	local := rig.dialLocalUI(t)
	rig.srv.orgSockets.resolve(true)

	var remote *websocket.Conn
	select {
	case remote = <-conns:
	case <-time.After(time.Second):
		t.Fatal("remote did not connect")
	}

	if err := remote.WriteMessage(websocket.TextMessage, []byte(`{"actionTypes":[]}`)); err != nil {
		t.Fatal(err)
	}
	waitOrgSocket(t, time.Second, func() bool { return rig.sessions.Load() >= 1 })
	msg := readLocalUpdate(t, local)
	if msg["type"] != "update" || msg["accountId"] != testUserID {
		t.Fatalf("local update = %v", msg)
	}

	before := rig.sessions.Load()
	for i := 0; i < 3; i++ {
		if err := remote.WriteMessage(websocket.TextMessage, []byte(`{"actionTypes":[]}`)); err != nil {
			t.Fatal(err)
		}
	}
	waitOrgSocket(t, time.Second, func() bool { return rig.sessions.Load() >= before+1 })
	time.Sleep(30 * time.Millisecond)
	if got := rig.sessions.Load() - before; got != 1 {
		t.Fatalf("burst refreshes = %d, want 1", got)
	}
}

func TestOrgSocketFailedRefreshStillNotifies(t *testing.T) {
	conns := make(chan *websocket.Conn, 1)
	rig := newOrgSocketRig(t, func(conn *websocket.Conn, _ int) {
		conns <- conn
		readForever(conn)
	})
	rig.f.api.session = map[string]any{"type": "error"}
	local := rig.dialLocalUI(t)
	rig.srv.orgSockets.resolve(true)

	var remote *websocket.Conn
	select {
	case remote = <-conns:
	case <-time.After(time.Second):
		t.Fatal("remote did not connect")
	}
	if err := remote.WriteMessage(websocket.TextMessage, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	waitOrgSocket(t, time.Second, func() bool { return rig.sessions.Load() >= 1 })
	msg := readLocalUpdate(t, local)
	if msg["accountId"] != testUserID {
		t.Fatalf("local update = %v", msg)
	}
}

func TestOrgSocketCloseDoesNotRepeatSessionError(t *testing.T) {
	rig := newOrgSocketRig(t, func(conn *websocket.Conn, n int) {
		if n == 1 {
			time.Sleep(5 * time.Millisecond)
			conn.Close()
			return
		}
		readForever(conn)
	})
	// Keep the reconnect outside the assertion window so a close refresh
	// would be visible if it happened.
	rig.srv.orgSockets.retryBase = 500 * time.Millisecond
	rig.f.store.ensureAccount(testUserID)["fetchSessionError"] = "prior failure"
	rig.srv.orgSockets.resolve(true)
	waitOrgSocket(t, time.Second, func() bool { return rig.remote.attempts.Load() == 1 })
	time.Sleep(50 * time.Millisecond)
	if got := rig.sessions.Load(); got != 0 {
		t.Fatalf("close refreshes = %d after an existing session error, want 0", got)
	}
}

func TestOrgSocketNewAccountConnects(t *testing.T) {
	rig := newOrgSocketRig(t, nil)
	rig.srv.orgSockets.resolve(true)
	waitOrgSocket(t, time.Second, func() bool { return rig.remote.attempts.Load() == 1 })

	rig.f.store.mu.Lock()
	accounts := asMap(rig.f.store.proc["orgUserAccounts"])
	accounts["user-2"] = cloneMap(asMap(accounts[testUserID]))
	rig.f.store.mu.Unlock()
	rig.srv.orgSockets.resolve(true)
	waitOrgSocket(t, time.Second, func() bool { return rig.remote.attempts.Load() == 2 })
}

func TestOrgSocketNoRetryOn4001(t *testing.T) {
	rig := newOrgSocketRig(t, func(conn *websocket.Conn, _ int) {
		_ = conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(4001, "forbidden"), time.Now().Add(time.Second))
		conn.Close()
	})
	rig.srv.orgSockets.resolve(true)
	waitOrgSocket(t, time.Second, func() bool { return rig.remote.attempts.Load() == 1 })
	time.Sleep(50 * time.Millisecond)
	if got := rig.remote.attempts.Load(); got != 1 {
		t.Fatalf("attempts = %d after 4001, want 1", got)
	}
	waitOrgSocket(t, time.Second, func() bool { return rig.sessions.Load() >= 1 })
}

func TestOrgSocketThrottledBackoff(t *testing.T) {
	rig := newOrgSocketRig(t, nil)
	rig.remote.rejectStatus = http.StatusTooManyRequests
	rig.srv.orgSockets.resolve(true)
	waitOrgSocket(t, time.Second, func() bool { return rig.remote.attempts.Load() == 1 })
	time.Sleep(100 * time.Millisecond)
	if got := rig.remote.attempts.Load(); got != 1 {
		t.Fatalf("attempts = %d within throttled delay, want 1", got)
	}
}

func TestOrgSocketUnauthorizedStops(t *testing.T) {
	rig := newOrgSocketRig(t, nil)
	rig.remote.rejectStatus = http.StatusUnauthorized
	rig.srv.orgSockets.resolve(true)
	waitOrgSocket(t, time.Second, func() bool { return rig.remote.attempts.Load() == 1 })
	time.Sleep(50 * time.Millisecond)
	if got := rig.remote.attempts.Load(); got != 1 {
		t.Fatalf("attempts = %d after 401, want 1", got)
	}
	waitOrgSocket(t, time.Second, func() bool { return rig.sessions.Load() >= 1 })
}

func TestOrgSocketReconnectsAndRefreshes(t *testing.T) {
	rig := newOrgSocketRig(t, func(conn *websocket.Conn, n int) {
		if n == 1 {
			time.Sleep(5 * time.Millisecond)
			conn.Close()
			return
		}
		readForever(conn)
	})
	rig.srv.orgSockets.resolve(true)
	waitOrgSocket(t, time.Second, func() bool { return rig.remote.attempts.Load() >= 2 })
	waitOrgSocket(t, time.Second, func() bool { return rig.sessions.Load() >= 1 })
}

func TestOrgSocketSignOutCloses(t *testing.T) {
	closed := make(chan struct{})
	rig := newOrgSocketRig(t, func(conn *websocket.Conn, _ int) {
		readForever(conn)
		close(closed)
	})
	rig.srv.orgSockets.resolve(true)
	waitOrgSocket(t, time.Second, func() bool { return rig.remote.attempts.Load() == 1 })

	rig.f.store.mu.Lock()
	delete(rig.f.store.auth(testUserID), "token")
	rig.f.store.mu.Unlock()
	rig.srv.orgSockets.resolve(true)

	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("socket did not close after sign-out")
	}
	time.Sleep(30 * time.Millisecond)
	if got := rig.remote.attempts.Load(); got != 1 {
		t.Fatalf("attempts = %d after sign-out, want 1", got)
	}
}

func TestOrgSocketLockedDoesNotConnect(t *testing.T) {
	rig := newOrgSocketRig(t, nil)
	rig.f.store.proc["locked"] = true
	rig.srv.orgSockets.resolve(true)
	time.Sleep(30 * time.Millisecond)
	if got := rig.remote.attempts.Load(); got != 0 {
		t.Fatalf("attempts = %d while locked, want 0", got)
	}
}

func TestSuccessfulActionResolvesOrgSockets(t *testing.T) {
	rig := newOrgSocketRig(t, nil)
	body := `{"action":{"type":"envkey/client/SET_UI_LAST_SELECTED_URL","payload":{"url":"/org/test"}},"context":{"client":{"clientName":"app","clientVersion":"3.0.0"},"accountIdOrCliKey":"` +
		testUserID + `","clientId":"test-client"},"returnFullState":false}`
	req := httptest.NewRequest(http.MethodPost, "/action", strings.NewReader(body))
	rec := httptest.NewRecorder()
	rig.srv.handleAction(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("action status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	waitOrgSocket(t, time.Second, func() bool { return rig.remote.attempts.Load() == 1 })
}

func TestOrgSocketShutdownStopsRetries(t *testing.T) {
	rig := newOrgSocketRig(t, nil)
	rig.remote.rejectStatus = http.StatusBadGateway
	rig.srv.orgSockets.resolve(true)
	waitOrgSocket(t, time.Second, func() bool { return rig.remote.attempts.Load() == 1 })
	rig.srv.orgSockets.closeAll()
	time.Sleep(50 * time.Millisecond)
	if got := rig.remote.attempts.Load(); got != 1 {
		t.Fatalf("attempts = %d after shutdown, want 1", got)
	}
}
