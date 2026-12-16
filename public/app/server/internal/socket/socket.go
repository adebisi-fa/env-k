// Package socket ports the TS WebSocket server (runtimes/express/src/socket.ts):
// Authorization-header handshake auth for org devices and generated envkeys, a
// 30s ping / 10s pong heartbeat, JSON org-update broadcasts and plaintext
// "{index}|{totalConnections}" envkey updates.
package socket

import (
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/auth"
	"github.com/envkey/envkey/public/app/server/internal/db"
)

const (
	heartbeatInterval = 30 * time.Second
	pongTimeout       = 10 * time.Second
	maxPayload        = 5 * 1024
	closeForbidden    = 4001
)

type deviceConn struct {
	orgID, userID, deviceID string
	consumerIP              string
	conn                    *websocket.Conn
	writeMu                 sync.Mutex // gorilla allows one concurrent writer
}

type envkeyConn struct {
	orgID, generatedEnvkeyID, connectionID string
	seq                                    int64
	consumerIP                             string
	conn                                   *websocket.Conn
	writeMu                                sync.Mutex
}

type socketServer struct {
	pool *sql.DB
	env  *api.Env

	mu                sync.Mutex
	userConnections   map[string]map[string]map[string]*deviceConn // org -> user -> device
	byDevice          map[string]*deviceConn
	envkeyConnections map[string]map[string]map[string]*envkeyConn // org -> envkey -> connection
	byConnection      map[string]*envkeyConn
	nextSeq           int64
}

// Default is the process-wide server the action pipeline broadcasts through; it
// is nil (broadcasts are no-ops) until Start runs.
var Default *socketServer

// Start serves the socket listener on port until the process exits.
func Start(pool *sql.DB, env *api.Env, port int) error {
	s := &socketServer{
		pool:              pool,
		env:               env,
		userConnections:   map[string]map[string]map[string]*deviceConn{},
		byDevice:          map[string]*deviceConn{},
		envkeyConnections: map[string]map[string]map[string]*envkeyConn{},
		byConnection:      map[string]*envkeyConn{},
	}
	Default = s

	mux := http.NewServeMux()
	// one listener for both plain HTTP (/ and /health) and WebSocket upgrades,
	// matching the TS socket server's httpServer + upgrade handling
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if websocket.IsWebSocketUpgrade(r) {
			s.handleUpgrade(w, r)
			return
		}
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte("Socket Server OK"))
		case "/health":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"type":"success"}`))
		default:
			http.NotFound(w, r)
		}
	})

	log.Printf("socket server waiting for connections on :%d (heartbeat %s)", port, heartbeatInterval)
	return http.ListenAndServe(":"+strconv.Itoa(port), mux)
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	// TLS terminates at the deployment proxy, as with the TS server.
	CheckOrigin: func(r *http.Request) bool { return true },
}

func (s *socketServer) handleUpgrade(w http.ResponseWriter, r *http.Request) {
	ip := r.Header.Get("X-Forwarded-For")
	if ip == "" {
		ip = clientIP(r)
	}
	raw := r.Header.Get("Authorization")
	if raw == "" {
		s.reject(w, r, closeForbidden, "forbidden")
		return
	}
	var params struct {
		auth.Params
		EnvkeyIDPart string `json:"envkeyIdPart"`
		ConnectionID string `json:"connectionId"`
	}
	if err := json.Unmarshal([]byte(raw), &params); err != nil {
		s.reject(w, r, closeForbidden, "forbidden")
		return
	}

	switch params.Type {
	case "tokenAuthParams":
		tx, err := s.pool.BeginTx(r.Context(), nil)
		if err != nil {
			s.reject(w, r, closeForbidden, "forbidden")
			return
		}
		defer tx.Rollback()
		ac, err := auth.Authenticate(r.Context(), tx, params.Params, ip,
			time.Now().UnixMilli(), s.env.NodeEnv)
		if err != nil {
			s.reject(w, r, closeForbidden, "forbidden")
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		conn.SetReadLimit(maxPayload)
		orgID, userID := bodyID(ac.Org), bodyID(ac.User)
		deviceID := ac.DeviceID()
		s.addDevice(orgID, userID, deviceID, ip, conn)
	case "fetchEnvkeySocketAuthParams":
		generated, err := db.GetDBBySecondaryIndex(r.Context(), s.pool,
			params.EnvkeyIDPart, nil, "")
		if err != nil || generated == nil || generated.DeletedAt != nil {
			s.reject(w, r, closeForbidden, "forbidden")
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		conn.SetReadLimit(maxPayload)
		orgID := generated.Pkey
		s.addEnvkey(orgID, bodyID(generated), params.ConnectionID, ip, conn)
	default:
		s.reject(w, r, closeForbidden, "forbidden")
	}
}

// reject mirrors socket.ts's "handleUpgrade then close(4001)": clients see a
// completed upgrade immediately followed by the close code.
func (s *socketServer) reject(w http.ResponseWriter, r *http.Request, code int, reason string) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(code, reason), time.Now().Add(time.Second))
	conn.Close()
}

func clientIP(r *http.Request) string {
	host := r.RemoteAddr
	for i := len(host) - 1; i >= 0; i-- {
		if host[i] == ':' {
			return host[:i]
		}
	}
	return host
}

func bodyID(o *db.Object) string {
	if o == nil {
		return ""
	}
	id, _ := o.Body["id"].(string)
	return id
}

func (s *socketServer) addDevice(orgID, userID, deviceID, ip string, conn *websocket.Conn) {
	s.mu.Lock()
	if existing := s.byDevice[deviceID]; existing != nil {
		existing.conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
			time.Now().Add(time.Second))
		existing.conn.Close()
	}
	if s.userConnections[orgID] == nil {
		s.userConnections[orgID] = map[string]map[string]*deviceConn{}
	}
	if s.userConnections[orgID][userID] == nil {
		s.userConnections[orgID][userID] = map[string]*deviceConn{}
	}
	d := &deviceConn{orgID: orgID, userID: userID, deviceID: deviceID, consumerIP: ip, conn: conn}
	s.userConnections[orgID][userID][deviceID] = d
	s.byDevice[deviceID] = d
	s.mu.Unlock()

	go s.heartbeat(conn, &d.writeMu, func() { s.clearDevice(d) })
}

func (s *socketServer) addEnvkey(orgID, generatedEnvkeyID, connectionID, ip string, conn *websocket.Conn) {
	s.mu.Lock()
	if existing := s.byConnection[connectionID]; existing != nil {
		existing.conn.Close()
	}
	if s.envkeyConnections[orgID] == nil {
		s.envkeyConnections[orgID] = map[string]map[string]*envkeyConn{}
	}
	if s.envkeyConnections[orgID][generatedEnvkeyID] == nil {
		s.envkeyConnections[orgID][generatedEnvkeyID] = map[string]*envkeyConn{}
	}
	s.nextSeq++
	e := &envkeyConn{orgID: orgID, generatedEnvkeyID: generatedEnvkeyID,
		connectionID: connectionID, seq: s.nextSeq, consumerIP: ip, conn: conn}
	s.envkeyConnections[orgID][generatedEnvkeyID][connectionID] = e
	s.byConnection[connectionID] = e
	s.mu.Unlock()

	go s.heartbeat(conn, &e.writeMu, func() { s.clearEnvkey(e) })
}

// heartbeat pings every 30s and closes when no pong arrives within 10s.
func (s *socketServer) heartbeat(conn *websocket.Conn, writeMu *sync.Mutex, clear func()) {
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(heartbeatInterval + pongTimeout))
	})
	conn.SetReadDeadline(time.Now().Add(heartbeatInterval + pongTimeout))

	done := make(chan struct{})
	var stopOnce sync.Once
	stop := func() { stopOnce.Do(func() { close(done) }) }
	go func() {
		ticker := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				writeMu.Lock()
				conn.SetWriteDeadline(time.Now().Add(pongTimeout))
				err := conn.WriteControl(websocket.PingMessage, nil,
					time.Now().Add(pongTimeout))
				writeMu.Unlock()
				if err != nil {
					stop()
					conn.Close()
					return
				}
			case <-done:
				return
			}
		}
	}()

	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			stop()
			clear()
			conn.Close()
			return
		}
	}
}

func (s *socketServer) clearDevice(d *deviceConn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// a reconnect replaces the map entry; only the connection that is still
	// current may remove it (the old socket's read loop also calls clear)
	if s.byDevice[d.deviceID] != d {
		return
	}
	delete(s.byDevice, d.deviceID)
	if byUser := s.userConnections[d.orgID]; byUser != nil {
		if devices := byUser[d.userID]; devices != nil && devices[d.deviceID] == d {
			delete(devices, d.deviceID)
			if len(devices) == 0 {
				delete(byUser, d.userID)
			}
		}
		if len(byUser) == 0 {
			delete(s.userConnections, d.orgID)
		}
	}
}

func (s *socketServer) clearEnvkey(e *envkeyConn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byConnection[e.connectionID] != e {
		return
	}
	delete(s.byConnection, e.connectionID)
	if byEnvkey := s.envkeyConnections[e.orgID]; byEnvkey != nil {
		if conns := byEnvkey[e.generatedEnvkeyID]; conns != nil && conns[e.connectionID] == e {
			delete(conns, e.connectionID)
			if len(conns) == 0 {
				delete(byEnvkey, e.generatedEnvkeyID)
			}
		}
		if len(byEnvkey) == 0 {
			delete(s.envkeyConnections, e.orgID)
		}
	}
}

// OrgUpdate is the JSON message device sockets receive.
type OrgUpdate struct {
	ActionTypes []string `json:"actionTypes"`
	ActorID     string   `json:"actorId,omitempty"`
}

// BroadcastOrg mirrors sendOrgUpdate: every device in the org except the
// acting one (and outside the optional user/device scope) gets the update.
func BroadcastOrg(orgID string, actionTypes []string, actorID, skipDeviceID string,
	userIDs, deviceIDs []string) {
	if Default == nil || len(actionTypes) == 0 {
		return
	}
	Default.broadcastOrg(orgID, OrgUpdate{ActionTypes: actionTypes, ActorID: actorID},
		skipDeviceID, userIDs, deviceIDs)
}

func (s *socketServer) broadcastOrg(orgID string, msg OrgUpdate, skipDeviceID string,
	userIDs, deviceIDs []string) {
	payload, _ := json.Marshal(msg)
	s.mu.Lock()
	type orgTarget struct {
		conn    *websocket.Conn
		writeMu *sync.Mutex
	}
	var targets []orgTarget
	for userID, devices := range s.userConnections[orgID] {
		if len(userIDs) > 0 && !contains(userIDs, userID) {
			continue
		}
		for deviceID, d := range devices {
			if deviceID == skipDeviceID {
				continue
			}
			if len(deviceIDs) > 0 && !contains(deviceIDs, deviceID) {
				continue
			}
			targets = append(targets, orgTarget{conn: d.conn, writeMu: &d.writeMu})
		}
	}
	s.mu.Unlock()

	for _, t := range targets {
		t.writeMu.Lock()
		t.conn.SetWriteDeadline(time.Now().Add(pongTimeout))
		err := t.conn.WriteMessage(websocket.TextMessage, payload)
		t.writeMu.Unlock()
		if err != nil {
			t.conn.Close()
		}
	}
}

// BroadcastEnvkeys mirrors sendEnvkeyUpdate: each connection of the updated
// generated envkeys receives "{index}|{totalConnections}", index by insertion.
func BroadcastEnvkeys(orgID string, generatedEnvkeyIDs []string) {
	if Default == nil || len(generatedEnvkeyIDs) == 0 {
		return
	}
	Default.broadcastEnvkeys(orgID, generatedEnvkeyIDs)
}

func (s *socketServer) broadcastEnvkeys(orgID string, generatedEnvkeyIDs []string) {
	for _, generatedEnvkeyID := range generatedEnvkeyIDs {
		s.mu.Lock()
		conns := s.envkeyConnections[orgID][generatedEnvkeyID]
		total := len(conns)
		type target struct {
			conn    *websocket.Conn
			writeMu *sync.Mutex
			index   int
		}
		ids := make([]string, 0, total)
		for id := range conns {
			ids = append(ids, id)
		}
		// insertion order, like the TS object key order (not lexical)
		sort.Slice(ids, func(i, j int) bool { return conns[ids[i]].seq < conns[ids[j]].seq })
		targets := make([]target, 0, total)
		for i, id := range ids {
			targets = append(targets, target{conn: conns[id].conn, writeMu: &conns[id].writeMu, index: i})
		}
		s.mu.Unlock()

		for _, t := range targets {
			msg := strconv.Itoa(t.index) + "|" + strconv.Itoa(total)
			t.writeMu.Lock()
			t.conn.SetWriteDeadline(time.Now().Add(pongTimeout))
			err := t.conn.WriteMessage(websocket.TextMessage, []byte(msg))
			t.writeMu.Unlock()
			if err != nil {
				t.conn.Close()
			}
		}
	}
}

// ClearEnvkey closes and forgets every connection of one generated envkey
// (clearEnvkeySockets with noReconnect=true).
func ClearEnvkey(orgID, generatedEnvkeyID string) {
	if Default == nil {
		return
	}
	Default.clearMatchingEnvkey(func(e *envkeyConn) bool {
		return e.orgID == orgID && e.generatedEnvkeyID == generatedEnvkeyID
	})
}

// ClearOrgEnvkeys closes every envkey connection in one org
// (clearOrgEnvkeySockets with noReconnect=true).
func ClearOrgEnvkeys(orgID string) {
	if Default == nil {
		return
	}
	Default.clearMatchingEnvkey(func(e *envkeyConn) bool {
		return e.orgID == orgID
	})
}

func (s *socketServer) clearMatchingEnvkey(match func(*envkeyConn) bool) {
	s.mu.Lock()
	var closes []*websocket.Conn
	for connectionID, e := range s.byConnection {
		if !match(e) {
			continue
		}
		closes = append(closes, e.conn)
		delete(s.byConnection, connectionID)
		if byEnvkey := s.envkeyConnections[e.orgID]; byEnvkey != nil {
			if conns := byEnvkey[e.generatedEnvkeyID]; conns != nil && conns[e.connectionID] == e {
				delete(conns, e.connectionID)
				if len(conns) == 0 {
					delete(byEnvkey, e.generatedEnvkeyID)
				}
			}
			if len(byEnvkey) == 0 {
				delete(s.envkeyConnections, e.orgID)
			}
		}
	}
	s.mu.Unlock()
	for _, conn := range closes {
		conn.SetWriteDeadline(time.Now().Add(time.Second))
		conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(closeForbidden, "forbidden"),
			time.Now().Add(time.Second))
		conn.Close()
	}
}

// ClearDevice closes and forgets one device connection (clearDeviceSocket).
func ClearDevice(orgID, userID, deviceID string) {
	if Default == nil {
		return
	}
	Default.clearMatching(func(d *deviceConn) bool {
		return d.orgID == orgID && d.userID == userID && d.deviceID == deviceID
	})
}

// ClearUser closes every device connection of one user.
func ClearUser(orgID, userID string) {
	if Default == nil {
		return
	}
	Default.clearMatching(func(d *deviceConn) bool {
		return d.orgID == orgID && d.userID == userID
	})
}

// ClearOrg closes every device connection of one org.
func ClearOrg(orgID string) {
	if Default == nil {
		return
	}
	Default.clearMatching(func(d *deviceConn) bool {
		return d.orgID == orgID
	})
}

func (s *socketServer) clearMatching(match func(*deviceConn) bool) {
	s.mu.Lock()
	var closes []*websocket.Conn
	for deviceID, d := range s.byDevice {
		if !match(d) {
			continue
		}
		closes = append(closes, d.conn)
		delete(s.byDevice, deviceID)
		for uid, devices := range s.userConnections[d.orgID] {
			if devices[d.deviceID] == d {
				delete(devices, d.deviceID)
				if len(devices) == 0 {
					delete(s.userConnections[d.orgID], uid)
				}
			}
		}
		if len(s.userConnections[d.orgID]) == 0 {
			delete(s.userConnections, d.orgID)
		}
	}
	s.mu.Unlock()
	for _, conn := range closes {
		conn.SetWriteDeadline(time.Now().Add(time.Second))
		conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(closeForbidden, "forbidden"),
			time.Now().Add(time.Second))
		conn.Close()
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
