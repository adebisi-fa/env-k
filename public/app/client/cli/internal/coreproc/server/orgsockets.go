package server

// Remote org sockets: the Go port of core_process/src/org_sockets.ts and
// handlers/socket.ts. One authenticated WebSocket per signed-in org account.
// A push message refreshes that account's session and tells open local UIs to
// refetch, which is how another device's edits become visible without a manual
// action.

import (
	"encoding/json"
	"errors"
	"math/rand"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/gorilla/websocket"
)

// Timing seams. Tests shorten these instead of sleeping for production
// intervals.
var (
	orgSocketHandshakeTimeout = 5 * time.Second
	orgSocketJitterMax        = 3 * time.Second
	orgSocketRetryBase        = 5 * time.Second
	orgSocketPingInterval     = 10 * time.Second
	orgSocketReadTimeout      = 70 * time.Second
	orgSocketDebounce         = 400 * time.Millisecond
	orgSocketDebounceJitter   = 200 * time.Millisecond
)

// orgSocketManager owns the account connections, retry timers and debounce
// timers. Network work never runs while mu is held.
type orgSocketManager struct {
	srv *Server

	mu            sync.Mutex
	conns         map[string]*orgSocketConn
	connecting    map[string]bool
	retries       map[string]*time.Timer
	refreshTimers map[string]*time.Timer
	closed        atomic.Bool

	dialer           *websocket.Dialer
	jitterMax        time.Duration
	retryBase        time.Duration
	pingInterval     time.Duration
	readTimeout      time.Duration
	debounce         time.Duration
	debounceJitter   time.Duration
	handshakeTimeout time.Duration
}

type orgSocketConn struct {
	accountID string
	conn      *websocket.Conn
	done      chan struct{}
	stopOnce  sync.Once
	// intentional marks a close caused by reconciliation or shutdown, so the
	// read loop must not refresh or schedule a retry.
	intentional atomic.Bool
}

func (c *orgSocketConn) stop() {
	c.stopOnce.Do(func() {
		close(c.done)
		_ = c.conn.Close()
	})
}

func newOrgSocketManager(srv *Server) *orgSocketManager {
	dialer := *websocket.DefaultDialer
	dialer.HandshakeTimeout = orgSocketHandshakeTimeout
	return &orgSocketManager{
		srv:              srv,
		conns:            map[string]*orgSocketConn{},
		connecting:       map[string]bool{},
		retries:          map[string]*time.Timer{},
		refreshTimers:    map[string]*time.Timer{},
		dialer:           &dialer,
		jitterMax:        orgSocketJitterMax,
		retryBase:        orgSocketRetryBase,
		pingInterval:     orgSocketPingInterval,
		readTimeout:      orgSocketReadTimeout,
		debounce:         orgSocketDebounce,
		debounceJitter:   orgSocketDebounceJitter,
		handshakeTimeout: orgSocketHandshakeTimeout,
	}
}

// resolve reconciles the open sockets with the stored org accounts. skipJitter
// matches the TS post-action resolve, which connects immediately.
func (m *orgSocketManager) resolve(skipJitter bool) {
	if m == nil || m.srv == nil || m.srv.store == nil || m.closed.Load() {
		return
	}
	accountIDs, blocked := m.srv.store.orgSocketAccounts()

	m.mu.Lock()
	if m.closed.Load() {
		m.mu.Unlock()
		return
	}
	valid := make(map[string]bool, len(accountIDs))
	for _, id := range accountIDs {
		valid[id] = true
	}
	for id, conn := range m.conns {
		if blocked || !valid[id] {
			m.dropLocked(id, conn)
		}
	}
	for id, timer := range m.retries {
		if blocked || !valid[id] {
			timer.Stop()
			delete(m.retries, id)
		}
	}
	for id, timer := range m.refreshTimers {
		if blocked || !valid[id] {
			timer.Stop()
			delete(m.refreshTimers, id)
		}
	}
	if !blocked {
		for _, id := range accountIDs {
			if m.conns[id] != nil || m.connecting[id] || m.retries[id] != nil {
				continue
			}
			m.connecting[id] = true
			go m.connect(id, skipJitter, false)
		}
	}
	m.mu.Unlock()
}

func (m *orgSocketManager) dropLocked(accountID string, conn *orgSocketConn) {
	if m.conns[accountID] == conn {
		delete(m.conns, accountID)
	}
	conn.intentional.Store(true)
	conn.stop()
}

// connect dials one account. The caller sets connecting[accountID].
func (m *orgSocketManager) connect(accountID string, skipJitter, reconnect bool) {
	authHeader, host, ok := m.srv.store.orgSocketTarget(accountID)
	if !ok {
		m.finishConnect(accountID)
		return
	}
	if !skipJitter {
		time.Sleep(m.jitter())
	}
	if m.closed.Load() {
		m.finishConnect(accountID)
		return
	}

	headers := http.Header{}
	headers.Set("Authorization", authHeader)
	conn, resp, err := m.dialer.Dial("wss://"+host+"/", headers)
	if err != nil {
		m.finishConnect(accountID)
		m.failed(accountID, err, resp)
		return
	}

	valid := m.srv.store.orgSocketAccountValid(accountID)
	m.mu.Lock()
	if m.closed.Load() || !valid {
		delete(m.connecting, accountID)
		m.mu.Unlock()
		_ = conn.Close()
		return
	}
	delete(m.connecting, accountID)
	oc := &orgSocketConn{accountID: accountID, conn: conn, done: make(chan struct{})}
	m.conns[accountID] = oc
	m.mu.Unlock()

	if reconnect {
		// TS: a retried connection refreshes on open so changes made while
		// disconnected are applied.
		go m.refreshAccount(accountID, true)
	}
	go m.pingLoop(oc)
	go m.readLoop(oc)
}

func (m *orgSocketManager) finishConnect(accountID string) {
	m.mu.Lock()
	delete(m.connecting, accountID)
	m.mu.Unlock()
}

// failed handles a dial or handshake error: refresh the account, then retry
// unless the failure was authorization.
func (m *orgSocketManager) failed(accountID string, err error, resp *http.Response) {
	if m.closed.Load() {
		return
	}
	retry, multiplier, alwaysRefresh := classifyOrgSocketFailure(err, resp)
	if m.srv.store.orgSocketAccountValid(accountID) {
		go m.refreshAccount(accountID, alwaysRefresh)
	}
	if retry {
		m.scheduleRetry(accountID, multiplier)
	}
}

func (m *orgSocketManager) readLoop(oc *orgSocketConn) {
	err := m.readMessages(oc)
	m.connClosed(oc, err)
}

func (m *orgSocketManager) readMessages(oc *orgSocketConn) error {
	_ = oc.conn.SetReadDeadline(time.Now().Add(m.readTimeout))
	oc.conn.SetPongHandler(func(string) error {
		return oc.conn.SetReadDeadline(time.Now().Add(m.readTimeout))
	})
	for {
		if _, _, err := oc.conn.ReadMessage(); err != nil {
			return err
		}
		m.scheduleRefresh(oc.accountID)
	}
}

func (m *orgSocketManager) connClosed(oc *orgSocketConn, err error) {
	m.mu.Lock()
	if m.conns[oc.accountID] == oc {
		delete(m.conns, oc.accountID)
	}
	intentional := oc.intentional.Load() || m.closed.Load()
	m.mu.Unlock()
	if intentional {
		return
	}

	retry, multiplier, alwaysRefresh := classifyOrgSocketFailure(err, nil)
	if m.srv.store.orgSocketAccountValid(oc.accountID) {
		go m.refreshAccount(oc.accountID, alwaysRefresh)
	}
	if retry {
		m.scheduleRetry(oc.accountID, multiplier)
	}
}

func (m *orgSocketManager) pingLoop(oc *orgSocketConn) {
	ticker := time.NewTicker(m.pingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-oc.done:
			return
		case <-ticker.C:
			if err := oc.conn.WriteControl(websocket.PingMessage, nil,
				time.Now().Add(m.handshakeTimeout)); err != nil {
				oc.stop()
				return
			}
		}
	}
}

func (m *orgSocketManager) scheduleRetry(accountID string, multiplier int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed.Load() {
		return
	}
	if m.retries[accountID] != nil {
		return
	}
	if multiplier < 1 {
		multiplier = 1
	}
	delay := time.Duration(multiplier)*m.retryBase + m.jitter()
	m.retries[accountID] = time.AfterFunc(delay, func() {
		m.mu.Lock()
		delete(m.retries, accountID)
		if m.closed.Load() || m.conns[accountID] != nil || m.connecting[accountID] {
			m.mu.Unlock()
			return
		}
		m.connecting[accountID] = true
		m.mu.Unlock()
		m.connect(accountID, false, true)
	})
}

func (m *orgSocketManager) scheduleRefresh(accountID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed.Load() {
		return
	}
	if timer := m.refreshTimers[accountID]; timer != nil {
		timer.Stop()
	}
	delay := m.debounce + time.Duration(rand.Int63n(int64(m.debounceJitter)+1))
	m.refreshTimers[accountID] = time.AfterFunc(delay, func() {
		m.mu.Lock()
		delete(m.refreshTimers, accountID)
		m.mu.Unlock()
		// TS's RECEIVED_ORG_SOCKET_MESSAGE path does not honor
		// fetchSessionError; a push always attempts the refresh.
		m.refreshAccount(accountID, true)
	})
}

// refreshAccount runs the REFRESH_SESSION state effect and always notifies the
// UI, even when the refresh fails (TS sends the local update in .finally).
func (m *orgSocketManager) refreshAccount(accountID string, always bool) {
	if m == nil || m.srv == nil || m.srv.store == nil {
		return
	}
	store := m.srv.store
	store.mu.Lock()
	if truthy(store.proc["locked"]) || truthy(store.proc["networkUnreachable"]) {
		store.mu.Unlock()
		return
	}
	auth := store.auth(accountID)
	if auth == nil || asString(auth["token"]) == "" {
		store.mu.Unlock()
		return
	}
	if !always {
		if acct := store.accountStates[accountID]; acct != nil && acct["fetchSessionError"] != nil {
			store.mu.Unlock()
			return
		}
	}
	_, err := store.refreshAccountSession(accountID, "core", map[string]any{}, coreClient(), m.srv.api)
	store.mu.Unlock()

	if m.srv.persister != nil {
		m.srv.persister.notify()
	}
	if m.srv.ws != nil {
		m.srv.ws.broadcastUpdate(accountID)
	}
	if err != nil && m.srv.cfg.Logf != nil {
		m.srv.cfg.Logf("org socket refresh for %s failed: %v", accountID, err)
	}
}

// closeAll stops every connection and timer. It is safe to call more than once.
func (m *orgSocketManager) closeAll() {
	if m == nil {
		return
	}
	m.closed.Store(true)
	m.mu.Lock()
	for id, conn := range m.conns {
		delete(m.conns, id)
		conn.intentional.Store(true)
		conn.stop()
	}
	for id, timer := range m.retries {
		timer.Stop()
		delete(m.retries, id)
	}
	for id, timer := range m.refreshTimers {
		timer.Stop()
		delete(m.refreshTimers, id)
	}
	m.mu.Unlock()
}

// classifyOrgSocketFailure mirrors the TS close handler: 4001 and handshake
// 401 stop retries, 429 and DNS failures use the throttled multiplier.
func classifyOrgSocketFailure(err error, resp *http.Response) (retry bool, multiplier int, alwaysRefresh bool) {
	if websocket.IsCloseError(err, 4001) {
		return false, 1, true
	}
	if resp != nil {
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			return false, 1, true
		case http.StatusTooManyRequests:
			return true, 100, false
		}
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true, 100, false
	}
	if strings.Contains(err.Error(), "429") {
		return true, 100, false
	}
	return true, 1, false
}

func (m *orgSocketManager) jitter() time.Duration {
	if m.jitterMax <= 0 {
		return 0
	}
	return time.Duration(rand.Int63n(int64(m.jitterMax) + 1))
}

func coreClient() map[string]any {
	return map[string]any{"clientName": "core", "clientVersion": coreproc.CLIVersion}
}

// orgSocketAccounts returns the org accounts with a token and whether sockets
// must stay closed. Caller holds no lock.
func (s *stateStore) orgSocketAccounts() (ids []string, blocked bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	blocked = truthy(s.proc["locked"]) || truthy(s.proc["networkUnreachable"])
	accounts := asMap(s.proc["orgUserAccounts"])
	for id, raw := range accounts {
		auth := asMap(raw)
		if auth != nil && asString(auth["token"]) != "" {
			ids = append(ids, id)
		}
	}
	return ids, blocked
}

func (s *stateStore) orgSocketAccountValid(accountID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if truthy(s.proc["locked"]) || truthy(s.proc["networkUnreachable"]) {
		return false
	}
	auth := s.auth(accountID)
	return auth != nil && asString(auth["token"]) != ""
}

// orgSocketTarget builds the signed auth header and the host for one account.
func (s *stateStore) orgSocketTarget(accountID string) (header, host string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if truthy(s.proc["locked"]) || truthy(s.proc["networkUnreachable"]) {
		return "", "", false
	}
	auth := s.auth(accountID)
	if auth == nil || asString(auth["token"]) == "" {
		return "", "", false
	}
	params, err := s.signedAuthParams(accountID)
	if err != nil {
		return "", "", false
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return "", "", false
	}
	_, _, _, _, host = s.authIDs(accountID)
	host = strings.TrimPrefix(host, "https://")
	host = strings.TrimPrefix(host, "http://")
	if host == "" {
		host = defaultAPIHost
	}
	return string(raw), host, true
}
