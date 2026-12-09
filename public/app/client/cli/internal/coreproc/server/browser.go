package server

import (
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Browser-origin protections for token mode (web-access-core): a loopback
// core is reachable from any web page the user visits unless the request's
// Origin and Host are pinned — the classic DNS-rebinding / drive-by attack on
// localhost services. These guards run in token mode only; UA mode keeps the
// frozen 2.5.0 desktop contract.

// AllowedOriginsEnv lists the web origins permitted to talk to a token-mode
// core, comma-separated (e.g. "https://envk.example.com"). Unset means no
// origin is allowed: every token-mode request is rejected 403, fail closed.
const AllowedOriginsEnv = "ENVK_CORE_ALLOWED_ORIGINS"

// Failed-token rate limit: more than tokenFailLimit invalid tokens within
// tokenFailWindow on one listener turns subsequent unauthenticated requests
// into 429 until the window resets.
const (
	tokenFailLimit  = 10
	tokenFailWindow = time.Minute
)

// failLimiter is a fixed-window counter, one per listener.
type failLimiter struct {
	mu    sync.Mutex
	start time.Time
	fails int
}

// recordFail counts one failed token attempt and reports whether the window
// is now over budget, plus the Retry-After seconds.
func (l *failLimiter) recordFail() (blocked bool, retryAfter int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if now.Sub(l.start) > tokenFailWindow {
		l.start, l.fails = now, 0
	}
	l.fails++
	if l.fails <= tokenFailLimit {
		return false, 0
	}
	retry := tokenFailWindow - now.Sub(l.start)
	return true, int(math.Ceil(retry.Seconds()))
}

// reset clears the window (tests separate phases that exhaust the budget).
func (l *failLimiter) reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.start, l.fails = time.Time{}, 0
}

// parseAllowedOrigins normalizes the comma-separated allowlist: lowercase,
// no trailing slash, empties dropped. Only absolute http(s) origins are
// kept: "null" (sandboxed iframes, file:// pages) would let any website
// pass the origin check, and anything else is a misconfiguration.
func parseAllowedOrigins(raw string) []string {
	var out []string
	for _, o := range strings.Split(raw, ",") {
		o = strings.TrimRight(strings.ToLower(strings.TrimSpace(o)), "/")
		if o == "" {
			continue
		}
		if !strings.HasPrefix(o, "http://") && !strings.HasPrefix(o, "https://") {
			continue
		}
		out = append(out, o)
	}
	return out
}

// browserGuard enforces Origin/Host pinning and answers CORS/PNA preflight
// for allowlisted origins. It returns true when it wrote the response.
// Call before token authentication, on every authenticated route.
func (s *Server) browserGuard(w http.ResponseWriter, r *http.Request) bool {
	origin := strings.TrimRight(strings.ToLower(r.Header.Get("Origin")), "/")
	if _, ok := s.allowedOrigins[origin]; origin == "" || !ok {
		// Missing or unlisted origin: reject before any route or auth runs.
		// A plain browser fetch without CORS would fail anyway; failing here
		// keeps the answer explicit.
		writeJSON(w, http.StatusForbidden, struct {
			Error string `json:"error"`
		}{"Forbidden"})
		return true
	}

	if r.Method == http.MethodOptions {
		// Preflight (including Private Network Access probes from https pages
		// reaching loopback). Exact origin, never a wildcard, no credentials.
		h := w.Header()
		h.Set("Vary", "Origin")
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		h.Set("Access-Control-Max-Age", "600")
		if r.Header.Get("Access-Control-Request-Private-Network") == "true" {
			h.Set("Access-Control-Allow-Private-Network", "true")
		}
		w.WriteHeader(http.StatusNoContent)
		return true
	}

	if _, ok := s.allowedHosts[requestHost(r)]; !ok {
		writeJSON(w, http.StatusForbidden, struct {
			Error string `json:"error"`
		}{"Forbidden"})
		return true
	}

	// Actual cross-origin request: the response must carry the exact origin
	// or the browser drops it after the preflight passed. Vary: Origin keeps
	// any cache from reusing one origin's response for another.
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Access-Control-Allow-Origin", origin)
	return false
}

// failFor picks the per-listener rate limiter (the spec budgets per listener).
func (s *Server) failFor(mainListener bool) *failLimiter {
	if mainListener {
		return &s.mainFails
	}
	return &s.statusFails
}

func tooManyRequests(w http.ResponseWriter, retryAfter int) {
	w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	writeJSON(w, http.StatusTooManyRequests, struct {
		Error string `json:"error"`
	}{"Too Many Requests"})
}

// requestHost is the Host header without its port, lowercased.
func requestHost(r *http.Request) string {
	host := strings.ToLower(r.Host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}

// originHosts extracts the hostnames of the allowlisted origins; a request
// may present one of those (or loopback) in its Host header.
func originHosts(origins []string) map[string]struct{} {
	hosts := map[string]struct{}{"localhost": {}, "127.0.0.1": {}}
	for _, o := range origins {
		if u, err := url.Parse(o); err == nil && u.Hostname() != "" {
			hosts[strings.ToLower(u.Hostname())] = struct{}{}
		}
	}
	return hosts
}
