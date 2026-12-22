// Package server implements the Go core process from docs/core-process-api.md:
// the two HTTP listeners (main 19047, status 19049) and the local WebSocket
// listener (19048), all bound to 127.0.0.1.
//
// Task 4.1 owns the lifecycle surface: UA authentication, health, /stop, the
// status-port routes and version reporting. Task 4.2 adds GET /state and the
// POST /action subset exercised by the recorded desktop-UI session (see
// scripts/parity/ui_session). Actions outside that subset fail closed with the
// documented not-implemented response. Task 4.3 adds the local-socket push
// subset: state diffs after actions and the shutdown "closing" frame.
package server

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/state"
	"github.com/gorilla/mux"
)

// Auth modes selected by startup configuration.
const (
	// AuthModeUA is the desktop and 2.5.0 compatibility contract: the
	// EnvKey-Client User-Agent token on authenticated routes, with /alive and
	// /stop open. The desktop shell passes it explicitly.
	AuthModeUA = "ua"
	// AuthModeToken is the default: Authorization: Bearer on HTTP, ?token=
	// (or the same header) on the WebSocket handshake, and every route except
	// /alive authenticated. The local CLI/desktop UA token is also accepted,
	// so CLI commands keep working without an Origin (browsers cannot set
	// User-Agent).
	AuthModeToken = "token"
)

// AuthModeEnv is the startup configuration variable for the auth mode.
const AuthModeEnv = "ENVK_CORE_AUTH_MODE"

// Config is one server instance. Zero ports bind an ephemeral port (tests);
// CLI production uses DefaultConfig.
type Config struct {
	MainPort   int
	WSPort     int
	StatusPort int
	// ConfigDir holds the TS keystore; empty resolves through state.Dir.
	ConfigDir string
	// Keyring is the OS credential-store seam (nil: platform default).
	Keyring state.Keyring
	// Version is the cliVersion reported by /alive and the status routes.
	Version string
	// AuthMode is "token" (default) or "ua"; empty means token.
	AuthMode string
	// AllowedOrigins are the web origins permitted in token mode
	// (ENVK_CORE_ALLOWED_ORIGINS). DefaultConfig defaults empty to
	// DefaultAllowedOrigin (https://cloud.env-k.dev); a Config passed
	// directly to New with no origins still fails closed with 403.
	AllowedOrigins []string
	// LogFilePath receives POST /log batches (empty:
	// ~/.envkey/logs/core.log, the desktop daemon log).
	LogFilePath string
	// RunErrorReport invokes the installed CLI's error-report command
	// (nil: the platform default `envkey core report-error` spawn).
	RunErrorReport func(message, user, email string) error
	// Logf receives request and lifecycle lines (nil: log.Printf).
	Logf func(format string, args ...any)
}

// DefaultConfig returns the protocol defaults with the environment overrides
// used by sandbox tests (coreproc.DefaultPorts) and the auth-mode startup
// setting.
func DefaultConfig() Config {
	ports := coreproc.DefaultPorts()
	mode := os.Getenv(AuthModeEnv)
	if mode == "" {
		mode = AuthModeToken
	}
	return Config{
		MainPort:       ports.Main,
		WSPort:         ports.WS,
		StatusPort:     ports.Status,
		Version:        coreproc.CLIVersion,
		AuthMode:       mode,
		AllowedOrigins: allowedOriginsOrDefault(os.Getenv(AllowedOriginsEnv)),
	}
}

// allowedOriginsOrDefault parses the environment allowlist and falls back to
// DefaultAllowedOrigin when nothing usable is configured.
func allowedOriginsOrDefault(raw string) []string {
	if origins := parseAllowedOrigins(raw); len(origins) > 0 {
		return origins
	}
	return []string{DefaultAllowedOrigin}
}

// Server is a started core-process listener set.
type Server struct {
	cfg Config

	mainLn   net.Listener
	wsLn     net.Listener
	statusLn net.Listener

	mainServer   *http.Server
	wsServer     *http.Server
	statusServer *http.Server

	auth *authenticator
	ws   *wsHub

	// token-mode browser guards (see browser.go)
	allowedOrigins map[string]struct{}
	allowedHosts   map[string]struct{}
	mainFails      failLimiter
	statusFails    failLimiter
	wsFails        failLimiter

	store      *stateStore
	persister  *persister
	api        apiPoster
	orgSockets *orgSocketManager

	mainStarted bool
	done        chan struct{}
	closeOnce   sync.Once
}

// New validates the config and returns an unstarted server.
func New(cfg Config) (*Server, error) {
	if cfg.Version == "" {
		cfg.Version = coreproc.CLIVersion
	}
	if cfg.Logf == nil {
		cfg.Logf = log.Printf
	}
	switch cfg.AuthMode {
	case "":
		cfg.AuthMode = AuthModeToken
	case AuthModeUA, AuthModeToken:
	default:
		return nil, fmt.Errorf("invalid core auth mode %q (want %q or %q)", cfg.AuthMode, AuthModeUA, AuthModeToken)
	}
	if cfg.ConfigDir == "" {
		dir, err := state.Dir("")
		if err != nil {
			return nil, err
		}
		cfg.ConfigDir = dir
	}
	if cfg.Keyring == nil {
		cfg.Keyring = state.DefaultKeyring()
	}
	if cfg.LogFilePath == "" {
		if home, err := state.HomeDir(); err == nil {
			cfg.LogFilePath = filepath.Join(home, ".envkey", "logs", "core.log")
		}
	}
	if cfg.RunErrorReport == nil {
		cfg.RunErrorReport = runInstalledErrorReport
	}
	store, err := newStateStore(cfg.ConfigDir, cfg.Keyring)
	if err != nil {
		return nil, err
	}
	store.logf = cfg.Logf
	allowed := make(map[string]struct{}, len(cfg.AllowedOrigins))
	for _, o := range cfg.AllowedOrigins {
		allowed[o] = struct{}{}
	}
	srv := &Server{
		cfg:            cfg,
		auth:           &authenticator{dir: cfg.ConfigDir, keyring: cfg.Keyring},
		ws:             newWSHub(),
		store:          store,
		persister:      newPersister(store, cfg.Logf),
		api:            newAPIClient(),
		allowedOrigins: allowed,
		allowedHosts:   originHosts(cfg.AllowedOrigins),
		done:           make(chan struct{}),
	}
	srv.orgSockets = newOrgSocketManager(srv)
	return srv, nil
}

// Start binds 127.0.0.1 on the three listener ports and starts serving.
// Port 0 binds an ephemeral port (tests; MainAddr/WSAddr/StatusAddr expose
// the bound address). On error every listener opened so far is closed.
func (s *Server) Start() error {
	mainLn, err := listenLoopback(s.cfg.MainPort)
	if err != nil {
		return fmt.Errorf("core process main listener: %w", err)
	}
	wsLn, err := listenLoopback(s.cfg.WSPort)
	if err != nil {
		mainLn.Close()
		return fmt.Errorf("core process websocket listener: %w", err)
	}
	statusLn, err := listenLoopback(s.cfg.StatusPort)
	if err != nil {
		mainLn.Close()
		wsLn.Close()
		return fmt.Errorf("core process status listener: %w", err)
	}
	s.mainLn, s.wsLn, s.statusLn = mainLn, wsLn, statusLn

	mainMux := mux.NewRouter()
	mainMux.Use(s.logMiddleware)
	mainMux.Use(s.authMiddleware)
	mainMux.HandleFunc("/alive", s.handleMainAlive).Methods(http.MethodGet)
	mainMux.HandleFunc("/stop", s.handleStop).Methods(http.MethodGet)
	mainMux.HandleFunc("/state", s.handleState).Methods(http.MethodGet)
	mainMux.HandleFunc("/action", s.handleAction).Methods(http.MethodPost)
	mainMux.HandleFunc("/log", s.handleUILog).Methods(http.MethodPost)
	mainMux.HandleFunc("/report-error", s.handleReportError).Methods(http.MethodPost)
	// TS serves the v1 upgrade routes on the main app, not the status worker.
	mainMux.HandleFunc("/v1-alive", s.handleV1Alive).Methods(http.MethodGet)
	mainMux.HandleFunc("/v1-upgrade-status", s.handleV1UpgradeStatus).Methods(http.MethodGet)

	statusMux := mux.NewRouter()
	statusMux.Use(s.logMiddleware)
	statusMux.Use(s.statusAuthMiddleware)
	statusMux.HandleFunc("/alive", s.handleStatusAlive).Methods(http.MethodGet)
	statusMux.HandleFunc("/v1-alive", s.handleV1Alive).Methods(http.MethodGet)
	statusMux.HandleFunc("/v1-upgrade-status", s.handleV1UpgradeStatus).Methods(http.MethodGet)

	wsMux := mux.NewRouter()
	wsMux.Use(s.logMiddleware)
	wsMux.PathPrefix("/").HandlerFunc(s.handleWebSocket)

	if s.cfg.AuthMode == AuthModeToken {
		// CORS preflight must reach the browser guard: mux answers method
		// mismatches before middleware, so OPTIONS needs a (last, catch-all)
		// route to be routed through it. browserGuard always answers
		// preflight, so the fallback below is unreachable in practice.
		mainMux.PathPrefix("/").Methods(http.MethodOptions).HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusMethodNotAllowed)
			})
	}

	s.mainServer = &http.Server{Handler: mainMux}
	s.wsServer = &http.Server{Handler: wsMux}
	s.statusServer = &http.Server{Handler: statusMux}

	// Set before the serving goroutines start: the status listener only
	// reports alive once every listener (including main) is bound.
	s.mainStarted = true
	s.persister.start()
	if s.store != nil && s.store.freshDeviceKey {
		// TS initReduxStore queues the INIT_DEVICE state right after creating
		// the device key; write it on boot so deviceKeyUpdatedAt survives.
		s.persister.notify()
	}
	if s.orgSockets != nil {
		s.orgSockets.resolve(true)
	}
	go s.lockoutLoop()
	go s.serve(s.mainServer, mainLn, "main")
	go s.serve(s.wsServer, wsLn, "websocket")
	go s.serve(s.statusServer, statusLn, "status")

	s.cfg.Logf("core process listening on 127.0.0.1:%d (main), %d (websocket), %d (status)",
		s.port(mainLn), s.port(wsLn), s.port(statusLn))
	return nil
}

// Run starts the server and blocks until /stop or a termination signal, then
// shuts every listener down.
func (s *Server) Run(ctx context.Context) error {
	if err := s.Start(); err != nil {
		return err
	}
	s.Wait(ctx)
	return nil
}

// Wait blocks until /stop, ctx cancellation or SIGINT/SIGTERM, then shuts
// every listener down. Call after Start when the caller needs to report
// liveness in between.
func (s *Server) Wait(ctx context.Context) {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)

	select {
	case <-ctx.Done():
	case <-sig:
	case <-s.done:
	}
	s.Shutdown()
}

// Shutdown closes all listeners and stops the HTTP servers. Safe to call more
// than once and from the /stop handler.
func (s *Server) Shutdown() {
	s.closeOnce.Do(func() {
		if s.orgSockets != nil {
			s.orgSockets.closeAll()
		}
		// TS shutdownNetworking: tell local-socket clients the core is going
		// away (the UI reconnects and refetches full state).
		if s.ws != nil {
			s.ws.closeAll()
		}
		// gracefulShutdown awaits the final persist before exiting.
		s.persister.flush()
		for _, ln := range []net.Listener{s.mainLn, s.wsLn, s.statusLn} {
			if ln != nil {
				_ = ln.Close()
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		for _, srv := range []*http.Server{s.mainServer, s.wsServer, s.statusServer} {
			if srv != nil {
				_ = srv.Shutdown(ctx)
			}
		}
		close(s.done)
	})
}

// Done is closed once the server has shut down.
func (s *Server) Done() <-chan struct{} { return s.done }

// MainAddr / WSAddr / StatusAddr are the bound 127.0.0.1 addresses (useful
// with port 0 in tests).
func (s *Server) MainAddr() string   { return addrString(s.mainLn) }
func (s *Server) WSAddr() string     { return addrString(s.wsLn) }
func (s *Server) StatusAddr() string { return addrString(s.statusLn) }

func (s *Server) serve(srv *http.Server, ln net.Listener, name string) {
	if err := srv.Serve(ln); err != nil &&
		!errors.Is(err, http.ErrServerClosed) &&
		!errors.Is(err, net.ErrClosed) {
		s.cfg.Logf("core process %s listener stopped: %v", name, err)
	}
}

func (s *Server) handleMainAlive(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, struct {
		CLIVersion string `json:"cliVersion"`
	}{s.cfg.Version})
}

func (s *Server) handleStatusAlive(w http.ResponseWriter, _ *http.Request) {
	// TS status worker answers 503 until the master signals mainStarted
	// (and then falls through into a second write; the Go port returns 503
	// and stops, per docs/core-process-api.md quirk 1).
	if !s.mainStarted {
		http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
		return
	}
	s.handleMainAlive(w, nil)
}

func (s *Server) handleV1Alive(w http.ResponseWriter, _ *http.Request) {
	s.handleMainAlive(w, nil)
}

func (s *Server) handleV1UpgradeStatus(w http.ResponseWriter, r *http.Request) {
	status := asString(s.store.proc["v1UpgradeStatus"])
	tokens := s.store.proc["v1UpgradeInviteTokensById"]
	switch status {
	case "finished":
		if tokens != nil {
			if !verifyV1UpgradeAuth(r.Header.Get("Authorization"), nowMillis()) {
				http.Error(w, "v1 signature invalid", http.StatusUnauthorized)
				return
			}
		}
		body := map[string]any{"upgradeStatus": "finished"}
		if tokens != nil {
			body["inviteTokensById"] = tokens
		}
		delete(s.store.proc, "v1UpgradeStatus")
		delete(s.store.proc, "v1UpgradeInviteTokensById")
		s.backgroundStateUpdate()
		writeJSON(w, http.StatusOK, body)
	case "canceled":
		delete(s.store.proc, "v1UpgradeStatus")
		delete(s.store.proc, "v1UpgradeInviteTokensById")
		s.backgroundStateUpdate()
		writeJSON(w, http.StatusOK, map[string]any{"upgradeStatus": "canceled"})
	default:
		if status == "" {
			writeJSON(w, http.StatusOK, struct{}{})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"upgradeStatus": status})
	}
}

const v1UpgradeSignerPubkey = "EHeJA64P3q1sD0Mrg3KnqkLPLkbsuMm5MIxTLli3GlE="

// verifyV1UpgradeAuth mirrors core/lib/v1_upgrade.ts: detached signature over
// the timestamp, valid for 24 hours.
func verifyV1UpgradeAuth(header string, now int64) bool {
	if header == "" {
		return false
	}
	var payload struct {
		TS        int64  `json:"ts"`
		Signature string `json:"signature"`
	}
	if err := json.Unmarshal([]byte(header), &payload); err != nil || payload.TS == 0 {
		return false
	}
	pubkey, err := base64.StdEncoding.DecodeString(v1UpgradeSignerPubkey)
	if err != nil || len(pubkey) != ed25519.PublicKeySize {
		return false
	}
	signature, err := base64.StdEncoding.DecodeString(payload.Signature)
	if err != nil || len(signature) != ed25519.SignatureSize {
		return false
	}
	if !ed25519.Verify(ed25519.PublicKey(pubkey), []byte(strconv.FormatInt(payload.TS, 10)), signature) {
		return false
	}
	return now-payload.TS < 24*60*60*1000
}

func (s *Server) handleStop(w http.ResponseWriter, _ *http.Request) {
	s.cfg.Logf("Received /stop request")
	const body = "Stopping local server..."
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	go s.Shutdown()
}

func (s *Server) logMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.cfg.Logf("%s %s", r.Method, r.URL.Path)
		next.ServeHTTP(w, r)
	})
}

// authMiddleware is the one authentication middleware for both modes.
//
// ua (desktop/legacy parity): /alive and /stop are unauthenticated; every
// other main-listener path (including 404s, as in express) requires a valid
// User-Agent token. The status listener keeps its TS surface (no UA auth).
//
// token (default): every route on every listener except /alive requires
// Authorization: Bearer <token>; /stop is authenticated too. The WebSocket
// handshake presents the same token (ws.go). The EnvKey-Client UA token is
// also accepted (browsers cannot set User-Agent) so the local CLI and desktop
// keep working; it skips the browser-origin guard.
//
// Missing/bad credentials -> 401 {"error":"Unauthorized"}.
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return s.authenticate(next, true)
}

func (s *Server) statusAuthMiddleware(next http.Handler) http.Handler {
	return s.authenticate(next, false)
}

func (s *Server) authenticate(next http.Handler, mainListener bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/alive" {
			next.ServeHTTP(w, r)
			return
		}
		// lockoutMiddleware parity: check expiry before serving, not only on
		// the background ticker.
		s.lockoutIfNeeded()
		if s.cfg.AuthMode == AuthModeToken {
			// The local CLI and desktop present the UA token; a browser
			// cannot set User-Agent, so this is a trusted local credential
			// that skips the origin guard. Browsers use bearer + allowlist.
			if s.auth.valid(r.Header.Get("User-Agent")) {
				next.ServeHTTP(w, r)
				return
			}
			// Browser-origin protections run before bearer auth
			// (web-access-core).
			if s.browserGuard(w, r) {
				return
			}
			if !s.auth.validBearer(r.Header.Get("Authorization")) {
				if blocked, retry := s.failFor(mainListener).recordFail(); blocked {
					tooManyRequests(w, retry)
					return
				}
				unauthorized(w)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		// ua mode: the status listener has no auth surface (TS parity).
		if !mainListener || r.URL.Path == "/stop" {
			next.ServeHTTP(w, r)
			return
		}
		if !s.auth.valid(r.Header.Get("User-Agent")) {
			unauthorized(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func unauthorized(w http.ResponseWriter) {
	writeJSON(w, http.StatusUnauthorized, struct {
		Error string `json:"error"`
	}{"Unauthorized"})
}

func listenLoopback(port int) (net.Listener, error) {
	// Ruling (port-cli-to-go ledger): bind 127.0.0.1 only. The TS server binds
	// all interfaces and exposes unauthenticated /alive + /stop on the LAN;
	// the Go port deliberately fails closed instead of replicating that flaw.
	return net.Listen("tcp4", net.JoinHostPort("127.0.0.1", fmt.Sprint(port)))
}

func (s *Server) port(ln net.Listener) int {
	if tcp, ok := ln.Addr().(*net.TCPAddr); ok {
		return tcp.Port
	}
	return 0
}

func addrString(ln net.Listener) string {
	if ln == nil {
		return ""
	}
	return ln.Addr().String()
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	raw, err := json.Marshal(body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}
