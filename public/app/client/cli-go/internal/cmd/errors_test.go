package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/coreproc"
)

func tempConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join("..", "..", "testdata", "state", "envkey-keystore-fallback.json")
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read device-key fixture: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "envkey"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "envkey", "envkey-keystore-fallback.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "envkey")
}

func fakeCore(t *testing.T, state map[string]any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/alive":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"cliVersion":"2.5.0"}`))
		case "/state":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(state)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func fakeCoreAction(t *testing.T, state map[string]any, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/alive":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"cliVersion":"2.5.0"}`))
		case "/state":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(state)
		case "/action":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runWithFakeCore(t *testing.T, coreURL, configDir string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	t.Setenv("CLI_ENVKEY", "")
	var out, errBuf bytes.Buffer
	code = Run(Options{
		ConfigDir: configDir,
		CoreURL:   coreURL,
		Out:       &out,
		Err:       &errBuf,
	}, args)
	return out.String(), errBuf.String(), code
}

func signedInState() map[string]any {
	return map[string]any{
		"locked":           false,
		"defaultAccountId": "u1",
		"orgUserAccounts": map[string]any{
			"u1": map[string]any{
				"type": "clientUserAuth", "token": "session", "userId": "u1",
				"orgId": "o1", "orgName": "Parity Org", "email": "a@b.c",
				"deviceName": "parity-device", "hostUrl": "localhost",
				"privkey": map[string]any{"keys": map[string]any{}},
			},
		},
		"graphUpdatedAt": 1,
		"graph": map[string]any{
			"u1":  map[string]any{"type": "orgUser", "id": "u1", "orgRoleId": "r1", "email": "a@b.c"},
			"r1":  map[string]any{"type": "orgRole", "id": "r1", "name": "Org Owner", "isDefault": true, "defaultName": "Org Owner", "autoAppRoleId": "ar1"},
			"ar1": map[string]any{"type": "appRole", "id": "ar1", "name": "Org Owner"},
			"a1":  map[string]any{"type": "app", "id": "a1", "name": "parity-app"},
			"o1":  map[string]any{"type": "org", "id": "o1", "name": "Parity Org", "settings": map[string]any{}},
		},
	}
}

func TestNotSignedInExits1(t *testing.T) {
	cfg := tempConfig(t)
	srv := fakeCore(t, map[string]any{
		"locked":          false,
		"orgUserAccounts": map[string]any{},
		"graph":           map[string]any{},
	})
	stdout, stderr, code := runWithFakeCore(t, srv.URL, cfg, "apps", "list", "--json")
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (stdout %q stderr %q)", code, stdout, stderr)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(stdout), &obj); err != nil {
		t.Fatalf("auto-mode error is not JSON: %v (%q)", err, stdout)
	}
	if obj["ok"] != false || obj["error"] == nil {
		t.Fatalf("unexpected auto-mode error object: %v", obj)
	}
	if stderr != "" {
		t.Fatalf("auto mode wrote stderr: %q", stderr)
	}
}

func TestUnknownAppExits1(t *testing.T) {
	cfg := tempConfig(t)
	srv := fakeCore(t, signedInState())
	stdout, _, code := runWithFakeCore(t, srv.URL, cfg, "apps", "collaborators", "no-such-app", "--json")
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (stdout %q)", code, stdout)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(stdout), &obj); err != nil {
		t.Fatalf("auto-mode error is not JSON: %v (%q)", err, stdout)
	}
	if obj["ok"] != false {
		t.Fatalf("unexpected object: %v", obj)
	}
}

func TestHTTPActionFailureUsesActionRenderer(t *testing.T) {
	cfg := tempConfig(t)
	cases := []struct {
		status int
		body   string
		want   string
	}{
		{500, `{"type":"error","errorReason":"boom"}`, "There was a problem exporting the org archive.\nboom"},
		{401, `{"error":"Unauthorized"}`, "There was a problem exporting the org archive.\n401"},
	}
	for _, tc := range cases {
		srv := fakeCoreAction(t, signedInState(), tc.status, tc.body)
		stdout, stderr, code := runWithFakeCore(t, srv.URL, cfg, "archives", "export", "/tmp", "--json")
		if code != 1 {
			t.Fatalf("status %d: exit = %d, want 1 (stdout %q stderr %q)", tc.status, code, stdout, stderr)
		}
		var obj struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(stdout), &obj); err != nil {
			t.Fatalf("status %d: not JSON: %v (%q)", tc.status, err, stdout)
		}
		if obj.OK || obj.Error != tc.want {
			t.Fatalf("status %d: got ok=%v error=%q, want error=%q", tc.status, obj.OK, obj.Error, tc.want)
		}
		if stderr != "" {
			t.Fatalf("status %d: auto mode wrote stderr %q", tc.status, stderr)
		}
	}
}

func TestActionFailureRendering(t *testing.T) {
	res := &coreproc.DispatchResult{
		ResultAction: json.RawMessage(`{"payload":{"errorReason":"Invalid payload"}}`),
	}
	if got := actionFailure(res, "Error fetching logs.").Error(); got != "Error fetching logs.\nInvalid payload" {
		t.Fatalf("error rendering = %q", got)
	}
	res = &coreproc.DispatchResult{Status: 401}
	if got := actionFailure(res, "Failed").Error(); got != "Failed\n401" {
		t.Fatalf("401 rendering = %q", got)
	}
	if got := actionFailure(&coreproc.DispatchResult{}, "Failed").Error(); got != "Failed" {
		t.Fatalf("plain rendering = %q", got)
	}
}
