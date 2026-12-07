// Package server implements the Go core process's lifecycle surface from
// docs/core-process-api.md: the two HTTP listeners (main 19047, status 19049)
// and the local WebSocket listener (19048), all bound to 127.0.0.1.
//
// Task 4.1 owns server scaffolding, UA authentication, health, /stop, the
// status-port routes and version reporting. Core state semantics are task
// 4.2: GET /state and POST /action answer a structured 501 and the WebSocket
// listener authenticates the handshake and closes with code 4001. Do not
// implement state here.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli-go/internal/state"
	"github.com/gorilla/mux"
)

// notImplementedBody is the structured 501 body for the state/action surface
// owned by task 4.2. Clients key on the HTTP status; the code field makes the
// boundary explicit in logs.
type notImplementedBody struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

func notImplemented(route string) notImplementedBody {
	return notImplementedBody{
		Error: "Not implemented: " + route + " is owned by task 4.2 (core state semantics).",
		Code:  "not_implemented",
	}
}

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
	// Logf receives request and lifecycle lines (nil: log.Printf).
	Logf func(format string, args ...any)
}

// DefaultConfig returns the protocol defaults with the environment override
// used by sandbox tests (coreproc.DefaultPorts).
func DefaultConfig() Config {
	ports := coreproc.DefaultPorts()
	return Config{
		MainPort:   ports.Main,
		WSPort:     ports.WS,
		StatusPort: ports.Status,
		Version:    coreproc.CLIVersion,
	}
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
	return &Server{
		cfg:  cfg,
		auth: &authenticator{dir: cfg.ConfigDir, keyring: cfg.Keyring},
		done: make(chan struct{}),
	}, nil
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
	mainMux.HandleFunc("/state", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotImplemented, notImplemented("GET /state"))
	}).Methods(http.MethodGet)
	mainMux.HandleFunc("/action", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotImplemented, notImplemented("POST /action"))
	}).Methods(http.MethodPost)

	statusMux := mux.NewRouter()
	statusMux.Use(s.logMiddleware)
	statusMux.HandleFunc("/alive", s.handleStatusAlive).Methods(http.MethodGet)
	statusMux.HandleFunc("/v1-alive", s.handleV1Alive).Methods(http.MethodGet)
	statusMux.HandleFunc("/v1-upgrade-status", s.handleV1UpgradeStatus).Methods(http.MethodGet)

	wsMux := mux.NewRouter()
	wsMux.Use(s.logMiddleware)
	wsMux.PathPrefix("/").HandlerFunc(s.handleWebSocket)

	s.mainServer = &http.Server{Handler: mainMux}
	s.wsServer = &http.Server{Handler: wsMux}
	s.statusServer = &http.Server{Handler: statusMux}

	// Set before the serving goroutines start: the status listener only
	// reports alive once every listener (including main) is bound.
	s.mainStarted = true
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

func (s *Server) handleV1UpgradeStatus(w http.ResponseWriter, _ *http.Request) {
	// v1UpgradeStatus is undefined in a fresh core process; JSON.stringify
	// drops undefined fields, so the TS body is {}.
	writeJSON(w, http.StatusOK, struct{}{})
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

// authMiddleware mirrors the TS ordering: /alive and /stop are
// unauthenticated; every other path (including 404s, as in express) requires
// a valid User-Agent token. Missing/bad token -> 401 {"error":"Unauthorized"}.
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/alive" || r.URL.Path == "/stop" {
			next.ServeHTTP(w, r)
			return
		}
		if !s.auth.valid(r.Header.Get("User-Agent")) {
			writeJSON(w, http.StatusUnauthorized, struct {
				Error string `json:"error"`
			}{"Unauthorized"})
			return
		}
		next.ServeHTTP(w, r)
	})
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
