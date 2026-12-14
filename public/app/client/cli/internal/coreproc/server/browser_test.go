package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/state"
)

// rawGet issues a request with explicit Origin/Host overrides (the plain
// helpers always send the allowlisted origin).
func rawGet(t *testing.T, url, origin, host, token string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if host != "" {
		req.Host = host
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res, string(body)
}

// Task 1.1: Origin allowlist — missing or unlisted origins are 403 before any
// route or auth runs; the allowlisted origin proceeds to auth as before.
func TestTokenModeOriginAllowlist(t *testing.T) {
	dir := fixtureStateCopy(t)
	srv, _ := startServerAt(t, dir, func(cfg *Config) {
		cfg.AuthMode = AuthModeToken
		cfg.AllowedOrigins = []string{testOrigin, "https://other.test"}
	})
	token := tokenAuth(t, dir)
	url := "http://" + srv.MainAddr() + "/state?clientId=origin"

	if res, body := rawGet(t, url, "", "", token); res.StatusCode != http.StatusForbidden {
		t.Fatalf("no Origin = %d (%s), want 403", res.StatusCode, body)
	}
	if res, body := rawGet(t, url, "http://evil.test", "", token); res.StatusCode != http.StatusForbidden {
		t.Fatalf("unlisted Origin = %d (%s), want 403", res.StatusCode, body)
	}
	// A 403 must not execute the route: an unauthenticated-but-allowed-origin
	// request still reaches auth (401), proving the guard order.
	if res, _ := rawGet(t, url, testOrigin, "", ""); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("allowed origin without token = %d, want 401", res.StatusCode)
	}
	if res, _ := rawGet(t, url, testOrigin, "", token); res.StatusCode != http.StatusOK {
		t.Fatalf("allowed origin with token = %d, want 200", res.StatusCode)
	}
	// The CORS response echoes the exact origin, never a wildcard.
	res, _ := rawGet(t, url, testOrigin, "", token)
	if res.Header.Get("Access-Control-Allow-Origin") != testOrigin {
		t.Fatalf("ACAO = %q, want %q", res.Header.Get("Access-Control-Allow-Origin"), testOrigin)
	}
	if !strings.Contains(strings.ToLower(res.Header.Get("Vary")), "origin") {
		t.Fatalf("Vary = %q, must include Origin", res.Header.Get("Vary"))
	}
	if res.Header.Get("Access-Control-Allow-Credentials") != "" {
		t.Fatal("credentials must never be enabled")
	}
}

// Task 1.2: Host pinning blocks DNS rebinding; UA mode is untouched.
func TestTokenModeHostCheck(t *testing.T) {
	dir := fixtureStateCopy(t)
	srv, uaToken := startServerAt(t, dir, func(cfg *Config) { cfg.AuthMode = AuthModeToken })
	token := tokenAuth(t, dir)
	url := "http://" + srv.MainAddr() + "/state?clientId=host"

	if res, body := rawGet(t, url, testOrigin, "evil.test", token); res.StatusCode != http.StatusForbidden {
		t.Fatalf("rebinding Host = %d (%s), want 403", res.StatusCode, body)
	}
	// Loopback with any port is fine (that's how the core is addressed).
	if res, _ := rawGet(t, url, testOrigin, "localhost:"+strconv.Itoa(19047), token); res.StatusCode == http.StatusForbidden {
		t.Fatal("localhost Host rejected")
	}
	// UA mode keeps the frozen contract: no origin/host guards.
	srvUA, _ := startServerAt(t, dir, nil)
	req, err := http.NewRequest(http.MethodGet, "http://"+srvUA.MainAddr()+"/state?clientId=host-ua", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "evil.test"
	req.Header.Set("User-Agent", coreproc.UserAgent(uaToken))
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("UA mode with foreign Host = %d, want 200 (parity)", res.StatusCode)
	}
}

// Task 1.3: CORS + Private Network Access preflight for allowlisted origins.
func TestTokenModeCORSPreflight(t *testing.T) {
	dir := fixtureStateCopy(t)
	srv, _ := startServerAt(t, dir, func(cfg *Config) { cfg.AuthMode = AuthModeToken })
	url := "http://" + srv.MainAddr() + "/action"

	pre := func(origin, pna string) *http.Response {
		req, err := http.NewRequest(http.MethodOptions, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", "POST")
		req.Header.Set("Access-Control-Request-Headers", "Authorization, Content-Type")
		if pna != "" {
			req.Header.Set("Access-Control-Request-Private-Network", pna)
		}
		res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		return res
	}

	res := pre(testOrigin, "true")
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("PNA preflight = %d, want 204", res.StatusCode)
	}
	if got := res.Header.Get("Vary"); !strings.Contains(strings.ToLower(got), "origin") {
		t.Fatalf("Vary = %q, must include Origin", got)
	}
	if got := res.Header.Get("Access-Control-Allow-Origin"); got != testOrigin {
		t.Fatalf("ACAO = %q, want exact origin", got)
	}
	if got := res.Header.Get("Access-Control-Allow-Headers"); got == "" {
		t.Fatal("missing Access-Control-Allow-Headers")
	}
	if got := res.Header.Get("Access-Control-Allow-Private-Network"); got != "true" {
		t.Fatalf("ACAPN = %q, want true", got)
	}
	if got := res.Header.Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("Allow-Credentials = %q, want absent", got)
	}
	if res2 := pre("http://evil.test", "true"); res2.StatusCode != http.StatusForbidden {
		t.Fatalf("preflight from unlisted origin = %d, want 403", res2.StatusCode)
	}
}

// Task 1.4: more than 10 invalid tokens in a minute on one listener -> 429
// with Retry-After for subsequent unauthenticated requests; a valid token
// still works while the budget is spent.
func TestTokenModeRateLimit(t *testing.T) {
	dir := fixtureStateCopy(t)
	srv, _ := startServerAt(t, dir, func(cfg *Config) { cfg.AuthMode = AuthModeToken })
	token := tokenAuth(t, dir)
	url := "http://" + srv.MainAddr() + "/state?clientId=rate"

	for i := 0; i < 10; i++ {
		if res, _ := rawGet(t, url, testOrigin, "", "wrong"); res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d, want 401", i+1, res.StatusCode)
		}
	}
	res, body := rawGet(t, url, testOrigin, "", "wrong")
	if res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("11th bad token = %d (%s), want 429", res.StatusCode, body)
	}
	if res.Header.Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
	if res, _ := rawGet(t, url, testOrigin, "", token); res.StatusCode != http.StatusOK {
		t.Fatalf("valid token while rate-limited = %d, want 200", res.StatusCode)
	}
}

func TestFailLimiterWindow(t *testing.T) {
	var l failLimiter
	for i := 0; i < tokenFailLimit; i++ {
		if blocked, _ := l.recordFail(); blocked {
			t.Fatalf("blocked after %d fails, limit is %d", i+1, tokenFailLimit)
		}
	}
	blocked, retry := l.recordFail()
	if !blocked || retry < 1 || retry > 60 {
		t.Fatalf("blocked=%v retry=%d, want blocked with 1..60", blocked, retry)
	}
	l.start = time.Now().Add(-2 * tokenFailWindow)
	if blocked, _ := l.recordFail(); blocked {
		t.Fatal("stale window must reset on the next fail")
	}
}

func TestParseAllowedOrigins(t *testing.T) {
	got := parseAllowedOrigins(" https://A.test/ , ,http://b.test, C.test")
	if len(got) != 3 || got[0] != "https://a.test" || got[1] != "http://b.test" || got[2] != "https://c.test" {
		t.Fatalf("parsed = %v", got)
	}
	// "null" (sandboxed iframes) and non-http schemes must never be allowlisted.
	if got := parseAllowedOrigins("null, ftp://x.test, https://ok.test"); len(got) != 1 || got[0] != "https://ok.test" {
		t.Fatalf("non-http origins = %v", got)
	}
	t.Setenv(AllowedOriginsEnv, "x.test/")
	if got := DefaultConfig().AllowedOrigins; len(got) != 1 || got[0] != "https://x.test" {
		t.Fatalf("DefaultConfig allowlist = %v", got)
	}
	// Nothing configured (env unset or empty): the hosted web UI is allowed.
	t.Setenv(AllowedOriginsEnv, "")
	if got := DefaultConfig().AllowedOrigins; len(got) != 1 || got[0] != DefaultAllowedOrigin {
		t.Fatalf("DefaultConfig default allowlist = %v, want [%s]", got, DefaultAllowedOrigin)
	}
}

func TestParseAllowedOriginsFlag(t *testing.T) {
	got, err := ParseAllowedOrigins("localhost:5173, https://EnvK.example.com/some/path/")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"https://localhost:5173", "https://envk.example.com"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("parsed = %v, want %v", got, want)
	}
	for _, bad := range []string{"null", "ftp://x.test", "https://user@x.test", "not a url"} {
		if _, err := ParseAllowedOrigins(bad); err == nil {
			t.Fatalf("ParseAllowedOrigins(%q) must fail", bad)
		}
	}
}

// Task 1.5: rotate-token invalidates the previous token immediately and the
// freshly derived one authenticates (authenticators reload per request).
func TestTokenModeRotatePairingToken(t *testing.T) {
	dir := fixtureStateCopy(t)
	srv, _ := startServerAt(t, dir, func(cfg *Config) { cfg.AuthMode = AuthModeToken })
	oldToken := tokenAuth(t, dir)
	url := "http://" + srv.MainAddr() + "/state?clientId=rotate"

	if res, _ := rawGet(t, url, testOrigin, "", oldToken); res.StatusCode != http.StatusOK {
		t.Fatalf("pre-rotation token = %d, want 200", res.StatusCode)
	}
	secret, err := state.RotatePairingSecret(dir, emptyKeyring{})
	if err != nil {
		t.Fatal(err)
	}
	if res, body := rawGet(t, url, testOrigin, "", oldToken); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old token after rotation = %d (%s), want 401", res.StatusCode, body)
	}
	newToken, err := coreproc.EncryptedAuthToken(secret)
	if err != nil {
		t.Fatal(err)
	}
	if res, body := rawGet(t, url, testOrigin, "", newToken); res.StatusCode != http.StatusOK {
		t.Fatalf("new token = %d (%s), want 200", res.StatusCode, body)
	}
	// The rotated secret is what PairingSecret now reports.
	if s, err := state.PairingSecret(dir, emptyKeyring{}); err != nil || s != secret {
		t.Fatalf("PairingSecret = %q, %v", s, err)
	}
	// And the refusal keeps the documented body shape.
	res, body := rawGet(t, url, testOrigin, "", oldToken)
	var parsed map[string]any
	if err := json.Unmarshal([]byte(body), &parsed); err != nil || parsed["error"] != "Unauthorized" {
		t.Fatalf("rotate refusal body = %q (%d)", body, res.StatusCode)
	}
}
