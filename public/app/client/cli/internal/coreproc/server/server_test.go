package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/state"
	"github.com/gorilla/websocket"
	"golang.org/x/crypto/nacl/secretbox"
)

// emptyKeyring forces the TS conf-file keystore path on every OS: the
// committed testdata/state snapshot is a Linux conf fallback file.
type emptyKeyring struct{}

func (emptyKeyring) Get(string, string) (string, error) {
	return "", errors.New("no keyring entry in tests")
}

// testOrigin is the allowlisted web origin token-mode test servers get.
const testOrigin = "http://core.test"

const fixtureDir = "../../../testdata/state"

// fixtureStateCopy copies the committed TS-CLI snapshot into a temp dir: the
// server now persists state, and tests must never rewrite the fixture.
func fixtureStateCopy(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	entries, err := os.ReadDir(fixtureDir)
	if err != nil {
		t.Fatalf("reading testdata state: %v", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(fixtureDir, entry.Name()))
		if err != nil {
			t.Fatalf("reading %s: %v", entry.Name(), err)
		}
		if err := os.WriteFile(filepath.Join(dir, entry.Name()), raw, 0o644); err != nil {
			t.Fatalf("writing %s: %v", entry.Name(), err)
		}
	}
	return dir
}

func startTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	return startServerAt(t, fixtureStateCopy(t), nil)
}

// startServerAt starts a server on an existing config dir. mutate applies
// test-specific Config fields (auth mode, log file, error-report seam).
func startServerAt(t *testing.T, dir string, mutate func(*Config)) (*Server, string) {
	t.Helper()
	dk, err := state.LoadDeviceKey(dir, emptyKeyring{})
	if err != nil {
		t.Fatalf("loading testdata device key: %v", err)
	}
	token, err := coreproc.EncryptedAuthToken(dk.Auth)
	if err != nil {
		t.Fatalf("deriving UA token: %v", err)
	}
	cfg := Config{
		ConfigDir: dir,
		Keyring:   emptyKeyring{},
		Version:   coreproc.CLIVersion,
		// Pin the legacy contract for the existing UA-mode tests; token is
		// the production default and is exercised explicitly in
		// authmode_test.go.
		AuthMode: AuthModeUA,
		Logf:     func(string, ...any) {},
	}
	if mutate != nil {
		mutate(&cfg)
	}
	// Token-mode tests run against one allowlisted origin by default (the
	// bearer helpers send it); browser_test.go covers the deny paths.
	if cfg.AuthMode == AuthModeToken && cfg.AllowedOrigins == nil {
		cfg.AllowedOrigins = []string{testOrigin}
	}
	srv, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	// Existing server tests use the recorded fixture host, which is not a
	// reachable org socket endpoint. Their local-socket assertions cover the
	// action push path only; orgsockets_test.go owns the remote-socket tests.
	srv.orgSockets.closeAll()
	srv.orgSockets = nil
	t.Cleanup(srv.Shutdown)
	return srv, token
}

func get(t *testing.T, url, ua string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(body)
}

func post(t *testing.T, url, ua, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(raw)
}

func TestMainAlive(t *testing.T) {
	srv, _ := startTestServer(t)
	status, body := get(t, "http://"+srv.MainAddr()+"/alive", "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	if want := `{"cliVersion":"2.5.0"}`; body != want {
		t.Fatalf("body = %q, want %q", body, want)
	}
}

func TestV1UpgradeStatusLifecycle(t *testing.T) {
	srv, token := startTestServer(t)
	url := "http://" + srv.MainAddr() + "/v1-upgrade-status"

	srv.store.proc["v1UpgradeStatus"] = "loading"
	if status, body := get(t, url, coreproc.UserAgent(token)); status != 200 || body != `{"upgradeStatus":"loading"}` {
		t.Fatalf("loading = %d %s", status, body)
	}

	srv.store.proc["v1UpgradeStatus"] = "finished"
	srv.store.proc["v1UpgradeInviteTokensById"] = map[string]any{"u1": map[string]any{"identityHash": "h"}}
	if status, _ := get(t, url, ""); status != http.StatusUnauthorized {
		t.Fatalf("finished without auth = %d, want 401", status)
	}
	delete(srv.store.proc, "v1UpgradeInviteTokensById")

	if status, body := get(t, url, coreproc.UserAgent(token)); status != 200 || body != `{"upgradeStatus":"finished"}` {
		t.Fatalf("finished = %d %s", status, body)
	}
	if srv.store.proc["v1UpgradeStatus"] != nil {
		t.Fatal("finished status was not cleared")
	}

	srv.store.proc["v1UpgradeStatus"] = "canceled"
	if status, body := get(t, url, coreproc.UserAgent(token)); status != 200 || body != `{"upgradeStatus":"canceled"}` {
		t.Fatalf("canceled = %d %s", status, body)
	}
	if srv.store.proc["v1UpgradeStatus"] != nil {
		t.Fatal("canceled status was not cleared")
	}
}

func TestCaptureV1InviteTokens(t *testing.T) {
	f := newTestFixture(t)
	f.store.ensureClient("c1")["generatedInvites"] = []any{
		map[string]any{
			"user":          map[string]any{"importId": "imp-1"},
			"identityHash":  "hash-1",
			"encryptionKey": "key-1",
		},
	}
	f.store.captureV1InviteTokens("c1")
	tokens := asMap(f.store.proc["v1UpgradeInviteTokensById"])
	entry := asMap(tokens["imp-1"])
	if asString(entry["identityHash"]) != "hash-1" || asString(entry["encryptionKey"]) != "key-1" {
		t.Fatalf("tokens = %v", tokens)
	}
}

func TestStatusPortEndpoints(t *testing.T) {
	srv, _ := startTestServer(t)
	base := "http://" + srv.StatusAddr()
	cases := []struct{ path, want string }{
		{"/alive", `{"cliVersion":"2.5.0"}`},
		{"/v1-alive", `{"cliVersion":"2.5.0"}`},
		{"/v1-upgrade-status", `{}`},
	}
	for _, tc := range cases {
		status, body := get(t, base+tc.path, "")
		if status != http.StatusOK {
			t.Errorf("%s status = %d, want 200", tc.path, status)
		}
		if body != tc.want {
			t.Errorf("%s body = %q, want %q", tc.path, body, tc.want)
		}
	}
}

func TestUAAuthAcceptAndReject(t *testing.T) {
	srv, token := startTestServer(t)
	dk, err := state.LoadDeviceKey(fixtureDir, emptyKeyring{})
	if err != nil {
		t.Fatal(err)
	}
	wrongToken, err := coreproc.EncryptedAuthToken("someotherdeviceauth123")
	if err != nil {
		t.Fatal(err)
	}
	paddedToken := paddedPlaintextToken(t, dk.Auth)

	valid := []string{
		"EnvKey-Client|Node|" + token,
		"EnvKey-Client|envk|" + token, // platform tag ignored
		"EnvKey-Client|Node|" + strings.TrimRight(token, "="),
		"EnvKey-Client|Node|" + paddedToken,
	}
	invalid := []string{
		"",
		"EnvKey-Client|Node",
		"EnvKey-Client|Node|garbage",
		"EnvKeyCoreProc|Node|" + token,
		"EnvKey-Client|Node|" + wrongToken,
	}

	stateURL := "http://" + srv.MainAddr() + "/state?clientId=test"
	for _, ua := range valid {
		status, body := get(t, stateURL, ua)
		if status != http.StatusOK {
			t.Errorf("valid UA %q status = %d, want 200 (body %s)", ua, status, body)
		}
	}
	for _, ua := range invalid {
		status, body := get(t, stateURL, ua)
		if status != http.StatusUnauthorized {
			t.Errorf("invalid UA %q status = %d, want 401", ua, status)
		}
		if body != `{"error":"Unauthorized"}` {
			t.Errorf("invalid UA %q body = %q", ua, body)
		}
	}
}

// TestVerifyUserAgentAcceptsTSNodeToken proves cross-implementation auth: the
// fixture token was produced by the TS crypto stack (tweetnacl) under the
// synthetic fixture auth, the same bytes src-tauri's Rust port consumes.
func TestVerifyUserAgentAcceptsTSNodeToken(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../../src-tauri/tests/fixtures/node-token.txt")
	if err != nil {
		t.Skipf("TS token fixture unavailable: %v", err)
	}
	token := strings.TrimSpace(string(raw))
	if !VerifyUserAgent("EnvKey-Client|Node|"+token, "fixtureauth0123456789ab") {
		t.Fatal("TS node token rejected")
	}
	if VerifyUserAgent("EnvKey-Client|Node|"+token, "wrong-fixture-auth") {
		t.Fatal("TS node token accepted under the wrong device auth")
	}
}

func TestStateAndActionSurface(t *testing.T) {
	srv, token := startTestServer(t)
	ua := coreproc.UserAgent(token)

	status, body := get(t, "http://"+srv.MainAddr()+"/state?clientId=abc", ua)
	if status != http.StatusOK {
		t.Fatalf("/state status = %d, want 200", status)
	}
	var stateBody map[string]any
	if err := json.Unmarshal([]byte(body), &stateBody); err != nil {
		t.Fatalf("/state body is not JSON: %v", err)
	}
	if locked, _ := stateBody["locked"].(bool); locked {
		t.Fatal("/state unexpectedly locked")
	}
	accounts, _ := stateBody["orgUserAccounts"].(map[string]any)
	if len(accounts) != 1 {
		t.Fatalf("/state accounts = %d, want 1", len(accounts))
	}
	for _, account := range accounts {
		auth := account.(map[string]any)
		if auth["token"] == "" || auth["privkey"] == nil {
			t.Fatal("/state account missing persisted auth fields")
		}
	}
	if _, ok := stateBody["graph"]; !ok {
		t.Fatal("/state missing default account slice (graph)")
	}

	status, body = get(t, "http://"+srv.MainAddr()+"/state", ua)
	if status != http.StatusBadRequest {
		t.Fatalf("/state without clientId status = %d, want 400", status)
	}
	if want := `{"error":"Error: Missing clientId query parameter"}`; body != want {
		t.Fatalf("/state without clientId body = %q, want %q", body, want)
	}

	status, body = post(t, "http://"+srv.MainAddr()+"/action", ua, `{"action":{"type":"X"},"context":{}}`)
	if status != http.StatusNotImplemented {
		t.Fatalf("/action unknown status = %d, want 501", status)
	}
	if want := `{"code":"not_implemented","error":"Not implemented: action X is outside the recorded UI-session subset."}`; body != want {
		t.Fatalf("/action unknown body = %q, want %q", body, want)
	}

	status, body = post(t, "http://"+srv.MainAddr()+"/action", ua, `{"action":{"type":"X"}}`)
	if status != http.StatusBadRequest {
		t.Fatalf("/action missing context status = %d, want 400", status)
	}
	if want := `{"error":"Bad request. Requires 'action' and 'context' in post body."}`; body != want {
		t.Fatalf("/action missing context body = %q, want %q", body, want)
	}
}

func TestRecordedClientActions(t *testing.T) {
	srv, token := startTestServer(t)
	ua := coreproc.UserAgent(token)
	action := `{"action":{"type":"envkey/client/SET_UI_LAST_SELECTED_URL","payload":{"url":"/org/abc/apps/def"}},"context":{"client":{"clientName":"app","clientVersion":"3.0.0"},"accountIdOrCliKey":"531f8de8-8fa6-4fa3-8df0-de4e06714ef6","clientId":"test-client"},"returnFullState":false}`
	status, body := post(t, "http://"+srv.MainAddr()+"/action", ua, action)
	if status != http.StatusOK {
		t.Fatalf("SET_UI_LAST_SELECTED_URL status = %d, want 200 (%s)", status, body)
	}
	var res map[string]any
	if err := json.Unmarshal([]byte(body), &res); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	if success, _ := res["success"].(bool); !success {
		t.Fatalf("response success = false: %s", body)
	}
	if diffs, _ := res["diffs"].([]any); len(diffs) == 0 {
		t.Fatalf("response has no diffs: %s", body)
	}

	// The next /state must reflect the proc-state write.
	_, stateBody := get(t, "http://"+srv.MainAddr()+"/state?clientId=test-client", ua)
	if !strings.Contains(stateBody, `"uiLastSelectedUrl":"/org/abc/apps/def"`) {
		t.Fatalf("/state does not reflect uiLastSelectedUrl: %s", stateBody)
	}
}

func TestBindAddressIsLoopbackOnly(t *testing.T) {
	srv, _ := startTestServer(t)
	for name, addr := range map[string]string{
		"main": srv.MainAddr(), "status": srv.StatusAddr(), "websocket": srv.WSAddr(),
	} {
		if !strings.HasPrefix(addr, "127.0.0.1:") {
			t.Errorf("%s listener bound %q, want 127.0.0.1 only", name, addr)
		}
	}
}

func TestStopAnswersThenShutsDown(t *testing.T) {
	srv, _ := startTestServer(t)
	status, body := get(t, "http://"+srv.MainAddr()+"/stop", "")
	if status != http.StatusOK || body != "Stopping local server..." {
		t.Fatalf("/stop = %d %q", status, body)
	}
	select {
	case <-srv.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("server did not shut down after /stop")
	}
	if _, err := http.Get("http://" + srv.MainAddr() + "/alive"); err == nil {
		t.Fatal("main listener still accepting after /stop")
	}
}

func TestWebSocketAuthAndPush(t *testing.T) {
	srv, token := startTestServer(t)
	url := "ws://" + srv.WSAddr() + "/"
	ua := coreproc.UserAgent(token)

	header := http.Header{"User-Agent": []string{ua}}
	conn, _, err := websocket.DefaultDialer.Dial(url, header)
	if err != nil {
		t.Fatalf("authenticated dial: %v", err)
	}
	defer conn.Close()

	// A CLI-named action publishes its final diffs to local-socket clients
	// (server.ts shouldSendSocketUpdate: clientName "cli").
	action := `{"action":{"type":"envkey/client/SET_UI_LAST_SELECTED_URL","payload":{"url":"/org/abc/apps/def"}},"context":{"client":{"clientName":"cli","clientVersion":"2.5.0"},"accountIdOrCliKey":"531f8de8-8fa6-4fa3-8df0-de4e06714ef6","clientId":"test-client"},"returnFullState":false}`
	if status, body := post(t, "http://"+srv.MainAddr()+"/action", ua, action); status != http.StatusOK {
		t.Fatalf("action status = %d, want 200 (%s)", status, body)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("reading pushed diffs: %v", err)
	}
	var msg struct {
		Type  string           `json:"type"`
		Diffs []map[string]any `json:"diffs"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatalf("pushed frame is not JSON: %v (%s)", err, raw)
	}
	if msg.Type != wsTypeDiffs || len(msg.Diffs) == 0 {
		t.Fatalf("pushed frame = %s, want type diffs with a patch", raw)
	}
	if !strings.Contains(string(raw), "uiLastSelectedUrl") {
		t.Fatalf("pushed diffs do not carry the state change: %s", raw)
	}

	// The acting app client gets its diffs from the HTTP response; the TS
	// sends a pre-dispatch "start" patch for async actions, but Go has no
	// separate start state and must not duplicate the final patch. Use a
	// separate connection so the "no frame" read timeout cannot poison conn's
	// read state.
	noPushConn, _, err := websocket.DefaultDialer.Dial(url, header)
	if err != nil {
		t.Fatalf("second authenticated dial: %v", err)
	}
	appAction := strings.Replace(action, `"clientName":"cli"`, `"clientName":"app"`, 1)
	appAction = strings.Replace(appAction, `apps/def`, `apps/ghi`, 1)
	if status, body := post(t, "http://"+srv.MainAddr()+"/action", ua, appAction); status != http.StatusOK {
		t.Fatalf("app action status = %d, want 200 (%s)", status, body)
	}
	_ = noPushConn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if _, raw, err := noPushConn.ReadMessage(); err == nil {
		t.Fatalf("app action unexpectedly pushed a frame: %s", raw)
	}
	noPushConn.Close()

	_, res, err := websocket.DefaultDialer.Dial(url, http.Header{"User-Agent": []string{"EnvKey-Client|Node|bad"}})
	if err == nil {
		t.Fatal("unauthenticated dial succeeded")
	}
	if res == nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated handshake response = %v, want 401", res)
	}

	// Shutdown sends the TS "closing" frame before closing the socket.
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	go func() {
		res, err := http.Get("http://" + srv.MainAddr() + "/stop")
		if err == nil {
			res.Body.Close()
		}
	}()
	_, raw, err = conn.ReadMessage()
	if err != nil {
		t.Fatalf("reading closing frame: %v", err)
	}
	if string(raw) != `{"type":"closing"}` {
		t.Fatalf("shutdown frame = %s, want closing", raw)
	}
}

// The acting desktop UI must not receive its own async action's final diffs a
// second time: the HTTP response already carries them, and replaying the same
// patch (e.g. `add /-`) is not idempotent.
func TestWebSocketAppAsyncActionDoesNotPush(t *testing.T) {
	srv, token := startTestServer(t)
	ua := coreproc.UserAgent(token)
	conn, _, err := websocket.DefaultDialer.Dial(
		"ws://"+srv.WSAddr()+"/", http.Header{"User-Agent": []string{ua}})
	if err != nil {
		t.Fatalf("authenticated dial: %v", err)
	}
	defer conn.Close()

	// No pending envs: COMMIT_ENVS is a successful no-op async action.
	action := `{"action":{"type":"envkey/client/COMMIT_ENVS","payload":{"message":"noop"}},"context":{"client":{"clientName":"app","clientVersion":"3.0.0"},"accountIdOrCliKey":"531f8de8-8fa6-4fa3-8df0-de4e06714ef6","clientId":"test-client"},"returnFullState":false}`
	status, body := post(t, "http://"+srv.MainAddr()+"/action", ua, action)
	if status != http.StatusOK || !strings.Contains(body, `"success":true`) {
		t.Fatalf("app COMMIT_ENVS = %d %s, want 200 success", status, body)
	}
	_ = conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if _, raw, err := conn.ReadMessage(); err == nil {
		t.Fatalf("app async action pushed its final diffs: %s", raw)
	}
}

func TestShouldPushFinalDiffs(t *testing.T) {
	cases := []struct {
		action string
		client string
		want   bool
	}{
		{"envkey/client/COMMIT_ENVS", "app", false},
		{"envkey/client/FETCH_ENVS", "app", false},
		{"envkey/client/REFRESH_SESSION", "app", false},
		{"envkey/client/SET_UI_LAST_SELECTED_URL", "app", false},
		{"envkey/client/COMMIT_ENVS", "cli", true},
		{"envkey/client/UPDATE_ENTRY_VAL", "cli", true},
		{"envkey/client/FETCH_ENVS", "v1", true},
	}
	for _, tc := range cases {
		t.Run(tc.action+"|"+tc.client, func(t *testing.T) {
			if got := shouldPushFinalDiffs(tc.client); got != tc.want {
				t.Fatalf("shouldPushFinalDiffs(%q) = %v, want %v", tc.client, got, tc.want)
			}
		})
	}
}

// paddedPlaintextToken builds a token whose JSON is NOT space-padded, so its
// base64 carries "=" padding. The server must accept both forms (docs quirk
// 10); the Go producer only emits the unpadded form.
func paddedPlaintextToken(t *testing.T, auth string) string {
	t.Helper()
	var nonce [24]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	key := sha256.Sum256([]byte(auth))
	sealed := secretbox.Seal(nil, []byte(coreproc.CoreProcAuthToken), &nonce, &key)
	raw, err := json.Marshal(struct {
		Nonce string `json:"nonce"`
		Data  string `json:"data"`
	}{
		Nonce: base64.StdEncoding.EncodeToString(nonce[:]),
		Data:  base64.StdEncoding.EncodeToString(sealed),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(raw)%3 == 0 {
		raw = append(raw, ' ') // force "=" in the base64
	}
	encoded := base64.StdEncoding.EncodeToString(raw)
	if !strings.Contains(encoded, "=") {
		t.Fatalf("test token %q has no base64 padding", encoded)
	}
	return encoded
}
