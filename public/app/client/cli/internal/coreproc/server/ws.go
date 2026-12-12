package server

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Message types the desktop UI consumes from the local socket
// (ui/src/components/root.tsx onSocketMessage):
//   - "diffs": RFC-6902 patches applied to the UI's core state
//   - "closing": the core is shutting down; the UI reconnects
//
// "update" is not cosmetic: the UI handles it by calling fetchCoreState()
// (a full-state refetch), emitted by the TS after REFRESH_SESSION/upgrade
// work. The Go core does not port the background refresh loop
// (refresh_sessions), so no live source emits it today; account additions or
// removals performed by such a background refresh therefore won't reach the
// open UI until it reconnects/refetches. "envActionStatus"/"importStatus" are
// progress frames and are likewise not emitted. Task 4.3 implements the
// state-convergence subset only; see scripts/parity/ui_session/README.md.
const (
	wsTypeDiffs   = "diffs"
	wsTypeClosing = "closing"
)

var upgrader = websocket.Upgrader{
	// The TS ws server verifies only the UA token; the handshake comes from
	// the Tauri webview, whose Origin is not an http(s) loopback origin.
	// Loopback binding + the UA token are the guard, matching the TS.
	CheckOrigin: func(*http.Request) bool { return true },
}

const wsWriteTimeout = 2 * time.Second

// wsHub tracks authenticated local-socket connections. The TS
// `localSocketUpdate` broadcasts to every OPEN client; gorilla connections do
// not allow concurrent writers, so broadcasts are serialized here.
type wsHub struct {
	mu    sync.Mutex
	conns map[*websocket.Conn]struct{}
}

func newWSHub() *wsHub {
	return &wsHub{conns: map[*websocket.Conn]struct{}{}}
}

func (h *wsHub) add(conn *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.conns[conn] = struct{}{}
}

func (h *wsHub) remove(conn *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.conns, conn)
}

// broadcast sends one JSON message to every connected client and returns how
// many writes succeeded. A failed client is dropped (the TS send throws and is
// not retried; the UI reconnects and refetches state).
func (h *wsHub) broadcast(msg any) int {
	raw, err := json.Marshal(msg)
	if err != nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	sent := 0
	for conn := range h.conns {
		_ = conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
		if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
			delete(h.conns, conn)
			_ = conn.Close()
			continue
		}
		sent++
	}
	return sent
}

// closeAll sends the TS shutdown `{"type":"closing"}` frame and closes every
// client (server.ts shutdownNetworking).
func (h *wsHub) closeAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for conn := range h.conns {
		_ = conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"closing"}`))
		_ = conn.Close()
		delete(h.conns, conn)
	}
}

// handleWebSocket authenticates the handshake exactly like /state: the UA
// token in ua mode, the bearer/query token in token mode. Invalid/missing auth
// gets an HTTP 401 handshake refusal, as in the TS verifyClient. Valid clients
// stay connected and receive broadcasts; inbound frames are read and discarded
// (the TS server registers no message handler).
func (s *Server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	authorized := false
	if s.cfg.AuthMode == AuthModeToken {
		// The local CLI/desktop UA token is a trusted local credential on
		// HTTP; browsers cannot set User-Agent, so it skips the origin guard
		// here too.
		if s.auth.valid(r.Header.Get("User-Agent")) {
			authorized = true
		}
		// Same browser guards as HTTP: allowlisted Origin, loopback-or-origin
		// Host, and the WS listener's own failed-token budget.
		if !authorized && s.browserGuard(w, r) {
			return
		}
		if !authorized {
			authorized = s.auth.validWS(r)
		}
		if !authorized {
			if blocked, retry := s.wsFails.recordFail(); blocked {
				tooManyRequests(w, retry)
				return
			}
		}
	} else {
		authorized = s.auth.valid(r.Header.Get("User-Agent"))
	}
	if !authorized {
		unauthorized(w)
		return
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		// Upgrade already wrote an HTTP error response.
		return
	}
	s.ws.add(conn)
	defer func() {
		s.ws.remove(conn)
		_ = conn.Close()
	}()

	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
	}
}
