package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/state"
	"github.com/gorilla/websocket"
)

func tokenAuth(t *testing.T, dir string) string {
	t.Helper()
	dk, err := state.LoadDeviceKey(dir, emptyKeyring{})
	if err != nil {
		t.Fatal(err)
	}
	token, err := coreproc.EncryptedAuthToken(dk.Auth)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func requestWithBearer(t *testing.T, method, url, token string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Origin", testOrigin)
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(raw)
}

func TestTokenModeRequestMatrix(t *testing.T) {
	dir := fixtureStateCopy(t)
	srv, _ := startServerAt(t, dir, func(cfg *Config) { cfg.AuthMode = AuthModeToken })
	token := tokenAuth(t, dir)
	base := "http://" + srv.MainAddr()
	statusBase := "http://" + srv.StatusAddr()

	// /alive stays open on every listener.
	for _, url := range []string{base + "/alive", statusBase + "/alive"} {
		if status, body := requestWithBearer(t, http.MethodGet, url, ""); status != 200 {
			t.Fatalf("%s without credentials = %d (%s), want 200", url, status, body)
		}
	}

	// Protected routes: missing and wrong tokens are 401. /action is POST
	// (an unregistered method is 405 before auth, as in express routing).
	posts := map[string]bool{"/action": true, "/log": true, "/report-error": true}
	for _, path := range []string{"/state?clientId=token-mode", "/action", "/stop", "/log", "/report-error"} {
		method := http.MethodGet
		if posts[path] {
			method = http.MethodPost
		}
		if status, body := requestWithBearer(t, method, base+path, ""); status != http.StatusUnauthorized {
			t.Fatalf("%s %s without token = %d (%s), want 401", method, path, status, body)
		}
		if status, body := requestWithBearer(t, method, base+path, "wrong-token"); status != http.StatusUnauthorized {
			t.Fatalf("%s %s with wrong token = %d (%s), want 401", method, path, status, body)
		}
	}
	// The status listener's non-liveness routes are protected too.
	for _, path := range []string{"/v1-alive", "/v1-upgrade-status"} {
		if status, _ := requestWithBearer(t, http.MethodGet, statusBase+path, ""); status != http.StatusUnauthorized {
			t.Fatalf("status %s without token = %d, want 401", path, status)
		}
		if status, _ := requestWithBearer(t, http.MethodGet, statusBase+path, token); status != 200 {
			t.Fatalf("status %s with token = %d, want 200", path, status)
		}
	}

	if status, body := requestWithBearer(t, http.MethodGet, base+"/state?clientId=token-mode", token); status != 200 {
		t.Fatalf("/state with token = %d (%s)", status, body)
	}
	if status, body := requestWithBearer(t, http.MethodGet, statusBase+"/v1-alive", token); status != 200 {
		t.Fatalf("/v1-alive with token = %d (%s)", status, body)
	}

	// WS handshake: query token works, missing/wrong is a 401 refusal.
	// Browsers always send Origin on the handshake; gorilla doesn't for
	// ws:// URLs, so the tests set the allowlisted one explicitly.
	url := "ws://" + srv.WSAddr() + "/"
	wsHdr := http.Header{"Origin": []string{testOrigin}}
	conn, _, err := websocket.DefaultDialer.Dial(url+"?token="+token, wsHdr)
	if err != nil {
		t.Fatalf("token-mode WS dial: %v", err)
	}
	defer conn.Close()
	if _, res, err := websocket.DefaultDialer.Dial(url, wsHdr); err == nil || res == nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("WS without token = %v/%v, want 401", err, res)
	}
	if _, res, err := websocket.DefaultDialer.Dial(url+"?token=wrong", wsHdr); err == nil || res == nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("WS with wrong token = %v/%v, want 401", err, res)
	}

	// /stop is refused without the token while the core keeps running; with
	// the token it answers and shuts down. (Reset the failed-token budget
	// first — the matrix above spent it and would answer 429 instead.)
	srv.mainFails.reset()
	if status, _ := requestWithBearer(t, http.MethodGet, base+"/stop", ""); status != http.StatusUnauthorized {
		t.Fatalf("/stop without token = %d, want 401", status)
	}
	if status, _ := requestWithBearer(t, http.MethodGet, base+"/alive", ""); status != 200 {
		t.Fatal("core stopped after an unauthenticated /stop")
	}
	if status, body := requestWithBearer(t, http.MethodGet, base+"/stop", token); status != 200 || body != "Stopping local server..." {
		t.Fatalf("/stop with token = %d %q", status, body)
	}
	select {
	case <-srv.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("server did not shut down after authenticated /stop")
	}
}

func TestUAModeKeepsParityOpenStop(t *testing.T) {
	srv, _ := startTestServer(t)
	status, body := get(t, "http://"+srv.MainAddr()+"/stop", "")
	if status != 200 || body != "Stopping local server..." {
		t.Fatalf("/stop in ua mode = %d %q", status, body)
	}
}

func TestDefaultConfigReadsAuthModeEnv(t *testing.T) {
	t.Setenv(AuthModeEnv, AuthModeUA)
	if got := DefaultConfig().AuthMode; got != AuthModeUA {
		t.Fatalf("DefaultConfig.AuthMode = %q, want %q", got, AuthModeUA)
	}
	t.Setenv(AuthModeEnv, "")
	if got := DefaultConfig().AuthMode; got != AuthModeToken {
		t.Fatalf("DefaultConfig.AuthMode = %q, want %q (token default)", got, AuthModeToken)
	}
}

// Default (no flag, no env) is token: the Web UI seam. The local CLI/desktop
// UA token is still accepted, and browsers cannot set User-Agent.
func TestDefaultModeIsTokenAndAcceptsCLIUserAgent(t *testing.T) {
	dir := fixtureStateCopy(t)
	srv, uaToken := startServerAt(t, dir, func(cfg *Config) {
		cfg.AuthMode = ""
		cfg.AllowedOrigins = []string{testOrigin}
	})
	base := "http://" + srv.MainAddr()
	if srv.cfg.AuthMode != AuthModeToken {
		t.Fatalf("default AuthMode = %q, want %q", srv.cfg.AuthMode, AuthModeToken)
	}
	// The CLI credential works without an Origin.
	req, err := http.NewRequest(http.MethodGet, base+"/state?clientId=default-token", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("User-Agent", coreproc.UserAgent(uaToken))
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("UA request in default mode = %d, want 200", res.StatusCode)
	}
	// /stop is authenticated in token mode. Without an Origin the browser
	// guard answers 403 first; an allowlisted-origin request without a token
	// is 401.
	if status, _ := get(t, base+"/stop", ""); status != http.StatusForbidden {
		t.Fatalf("/stop without credentials in default mode = %d, want 403", status)
	}
	if status, _ := requestWithBearer(t, http.MethodGet, base+"/stop", ""); status != http.StatusUnauthorized {
		t.Fatalf("/stop without token in default mode = %d, want 401", status)
	}
}

func TestInvalidAuthModeFailsClosed(t *testing.T) {
	_, err := New(Config{AuthMode: "bearer", Keyring: emptyKeyring{}, Logf: func(string, ...any) {}})
	if err == nil || !strings.Contains(err.Error(), "invalid core auth mode") {
		t.Fatalf("invalid auth mode error = %v", err)
	}
}

// Ensure the refusal body is the documented shape.
func TestTokenModeActionRejectedBody(t *testing.T) {
	dir := fixtureStateCopy(t)
	srv, _ := startServerAt(t, dir, func(cfg *Config) { cfg.AuthMode = AuthModeToken })
	status, body := requestWithBearer(t, http.MethodPost, "http://"+srv.MainAddr()+"/action", "")
	if status != http.StatusUnauthorized {
		t.Fatalf("status = %d", status)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(body), &parsed); err != nil || parsed["error"] != "Unauthorized" {
		t.Fatalf("body = %q", body)
	}
}
