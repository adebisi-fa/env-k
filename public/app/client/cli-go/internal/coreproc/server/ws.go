package server

import (
	"net/http"
	"time"

	"github.com/gorilla/websocket"
)

// wsCloseNotImplemented is the private-use close code for a handshake that
// authenticated successfully but has no message surface yet. Task 4.2 replaces
// the close with the push channel (closing/update/diffs/importStatus/envAction
// Status messages).
const wsCloseNotImplemented = 4001

const wsCloseReason = "core process message surface is not implemented (task 4.2)"

var upgrader = websocket.Upgrader{
	// The TS ws server verifies only the UA token; the handshake comes from
	// the Tauri webview, whose Origin is not an http(s) loopback origin.
	// Loopback binding + the UA token are the guard, matching the TS.
	CheckOrigin: func(*http.Request) bool { return true },
}

// handleWebSocket authenticates the handshake exactly like /state (UA token)
// and then closes with 4001. Invalid/missing auth gets an HTTP 401 handshake
// refusal, as in the TS verifyClient.
func (s *Server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	if !s.auth.valid(r.Header.Get("User-Agent")) {
		writeJSON(w, http.StatusUnauthorized, struct {
			Error string `json:"error"`
		}{"Unauthorized"})
		return
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		// Upgrade already wrote an HTTP error response.
		return
	}
	defer conn.Close()
	_ = conn.WriteControl(
		websocket.CloseMessage,
		websocket.FormatCloseMessage(wsCloseNotImplemented, wsCloseReason),
		time.Now().Add(time.Second),
	)
}
