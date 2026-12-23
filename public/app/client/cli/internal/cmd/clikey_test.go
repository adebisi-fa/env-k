package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// cliKeyCore is a fake core process that serves CLI-key state and handles
// AUTHENTICATE_CLI_KEY by publishing the account under sha256(key).
func cliKeyCore(t *testing.T, key string, cached bool) *httptest.Server {
	t.Helper()
	hash := cliKeyHash(key)
	auth := map[string]any{
		"type":    "clientCliAuth",
		"userId":  "cli-user",
		"orgId":   "org-1",
		"hostUrl": "example.com",
	}
	state := map[string]any{
		"orgUserAccounts": map[string]any{},
		"cliKeyAccounts":  map[string]any{},
		"graph":           map[string]any{},
	}
	if cached {
		state["cliKeyAccounts"] = map[string]any{hash: auth}
		state["graphUpdatedAt"] = 10
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/alive":
			_, _ = w.Write([]byte(`{"cliVersion":"2.5.0"}`))
		case "/state":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(state)
		case "/action":
			var body struct {
				Action struct {
					Type    string         `json:"type"`
					Payload map[string]any `json:"payload"`
				} `json:"action"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Action.Type != "envkey/client/AUTHENTICATE_CLI_KEY" {
				http.Error(w, "unexpected action", http.StatusBadRequest)
				return
			}
			if body.Action.Payload["cliKey"] != key {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"success": false,
					"resultAction": map[string]any{
						"payload": map[string]any{"error": map[string]any{"message": "CLI key verification failed"}},
					},
				})
				return
			}
			state["cliKeyAccounts"] = map[string]any{hash: auth}
			state["graphUpdatedAt"] = 10
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCLIKeyAuthCached(t *testing.T) {
	key := "cliid-encryptionkey-example.test"
	srv := cliKeyCore(t, key, true)
	stdout, stderr, code := runCLI(t, Options{
		ConfigDir: tempConfig(t), CoreURL: srv.URL,
	}, "apps", "list", "--json", "--cli-envkey="+key)
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, `"ok":true`) {
		t.Fatalf("stdout = %s", stdout)
	}
}

func TestCLIKeyAuthDispatchAndEnvFallback(t *testing.T) {
	key := "cliid-encryptionkey-example.test"
	srv := cliKeyCore(t, key, false)
	t.Setenv("CLI_ENVKEY", key)
	stdout, stderr, code := runCLI(t, Options{
		ConfigDir: tempConfig(t), CoreURL: srv.URL,
	}, "apps", "list", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d stderr %q stdout %q", code, stderr, stdout)
	}
	if !strings.Contains(stdout, `"ok":true`) {
		t.Fatalf("stdout = %s", stdout)
	}
}

func TestCLIKeyInvalid(t *testing.T) {
	key := "cliid-encryptionkey-example.test"
	srv := cliKeyCore(t, "other-key", false)
	stdout, stderr, code := runCLI(t, Options{
		ConfigDir: tempConfig(t), CoreURL: srv.URL,
	}, "apps", "list", "--json", "--cli-envkey="+key)
	if code != 1 || stderr != "" {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "CLI key verification failed") {
		t.Fatalf("stdout = %s", stdout)
	}
}

func TestCLIKeyConflictsWithAccount(t *testing.T) {
	stdout, stderr, code := runCLI(t, Options{ConfigDir: fixtureConfigDir(t), Keyring: notFound},
		"apps", "list", "--cli-envkey=key", "--account=user@example.com")
	if code != 1 || stderr != "" {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("stdout not JSON: %v %q", err, stdout)
	}
	message, _ := got["message"].(string)
	if !strings.Contains(message, "mutually exclusive") || got["error"] != nil {
		t.Fatalf("error shape = %v, want message and no error", got)
	}
}
