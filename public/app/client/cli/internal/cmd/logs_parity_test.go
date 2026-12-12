package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

type logsRecordedAction struct {
	Type    string
	Payload map[string]any
}

// recordingCore records dispatched actions and answers every action with a
// successful result so the logs command reaches its display/exit paths.
func recordingCore(t *testing.T, state map[string]any, actions *[]logsRecordedAction) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/alive":
			w.Header().Set("Content-Type", "application/json")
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
			mu.Lock()
			*actions = append(*actions, logsRecordedAction{Type: body.Action.Type, Payload: body.Action.Payload})
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"success":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func logsCommandForTest() *cobra.Command {
	a := newApp(Options{Out: io.Discard, Err: io.Discard})
	for _, c := range a.root.Commands() {
		if c.Name() == "logs" {
			return c
		}
	}
	return nil
}

func TestLogsAliasesRegistered(t *testing.T) {
	cmd := logsCommandForTest()
	if cmd == nil {
		t.Fatal("logs command not registered")
	}
	for _, name := range []string{
		"error", "start-time", "end-time", "locals", "ip",
		"errors", "from", "until", "local-overrides", "ips",
	} {
		if cmd.Flags().Lookup(name) == nil {
			t.Fatalf("missing logs flag --%s", name)
		}
	}
}

func TestLogsConflictValidation(t *testing.T) {
	cases := []struct {
		name string
		opts logsOptions
		want string
	}{
		{"errors", logsOptions{errorsOnly: true, noErrors: true}, "--no-errors"},
		{"host-auth", logsOptions{host: true, auth: true}, "--auth"},
		{"host-updates", logsOptions{host: true, updates: true}, "--updates"},
		{"host-access", logsOptions{host: true, access: true}, "--access"},
		{"host-envkey-access", logsOptions{host: true, envkeyAccess: true}, "--envkey-access"},
		{"host-client-access", logsOptions{host: true, clientAccess: true}, "--client-access"},
		{"host-server-access", logsOptions{host: true, serverAccess: true}, "--server-access"},
		{"host-local-access", logsOptions{host: true, localAccess: true}, "--local-access"},
		{"envkey-client", logsOptions{envkeyAccess: true, clientAccess: true}, "--client-access"},
		{"server-local", logsOptions{serverAccess: true, localAccess: true}, "--local-access"},
		{"person-app", logsOptions{person: "a@b.c", app: "a1"}, "--app"},
		{"person-block", logsOptions{person: "a@b.c", block: "b1"}, "--block"},
		{"person-env", logsOptions{person: "a@b.c", environment: "prod"}, "--environment"},
		{"desc-asc", logsOptions{desc: true, asc: true}, "--asc"},
		{"app-block", logsOptions{app: "a1", block: "b1"}, "--block"},
		{"envkey-person", logsOptions{envkeyShort: "abc", person: "a@b.c"}, "--person"},
		{"envkey-locals", logsOptions{envkeyShort: "abc", localOverrides: "a@b.c"}, "--local-overrides"},
		{"envkey-ips", logsOptions{envkeyShort: "abc", ips: "1.2.3.4"}, "--ips"},
	}
	for _, tc := range cases {
		err := validateLogsOptions(tc.opts)
		if err == nil {
			t.Fatalf("%s: expected conflict error", tc.name)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: error = %q, want mention of %s", tc.name, err, tc.want)
		}
	}
	if err := validateLogsOptions(logsOptions{auth: true, envUpdates: true}); err != nil {
		t.Fatalf("non-conflicting flags: %v", err)
	}
}

func TestLogsPageSizeUsesTerminalRows(t *testing.T) {
	old := logTerminalRows
	logTerminalRows = func() int { return 40 }
	t.Cleanup(func() { logTerminalRows = old })

	if got := logsPageSize(false); got != 10 {
		t.Fatalf("text page size = %d, want floor(40/2/2)=10", got)
	}
	if got := logsPageSize(true); got != 100 {
		t.Fatalf("auto page size = %d, want 100", got)
	}
}

func TestLogsTextPageSizeAndClearOnExit(t *testing.T) {
	old := logTerminalRows
	logTerminalRows = func() int { return 40 }
	t.Cleanup(func() { logTerminalRows = old })

	state := signedInState()
	var actions []logsRecordedAction
	srv := recordingCore(t, state, &actions)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"logs", "--start-time", "1h", "--end-time", "2099-01-01",
		"--error", "--ip", "1.2.3.4")
	if code != 0 {
		t.Fatalf("exit = %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	var payload map[string]any
	for _, action := range actions {
		if action.Type == "envkey/api/FETCH_LOGS" && payload == nil {
			payload = action.Payload
		}
	}
	if payload["pageSize"] != float64(10) {
		t.Fatalf("FETCH_LOGS pageSize = %#v, want 10", payload["pageSize"])
	}
	if payload["error"] != true {
		t.Fatalf("--error alias did not set error: %#v", payload)
	}
	if ips, _ := payload["ips"].([]any); len(ips) != 1 || ips[0] != "1.2.3.4" {
		t.Fatalf("--ip alias did not set ips: %#v", payload["ips"])
	}
	if startsAt, _ := payload["startsAt"].(float64); startsAt <= 0 {
		t.Fatalf("--start-time alias did not set startsAt: %#v", payload["startsAt"])
	}
	if want := float64(time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()); payload["endsAt"] != want {
		t.Fatalf("--end-time alias endsAt = %#v, want %v", payload["endsAt"], want)
	}
	if !hasRecordedAction(actions, "envkey/client/CLEAR_LOGS") {
		t.Fatalf("CLEAR_LOGS was not dispatched on success: %#v", actions)
	}
}

func TestLogsClearsOnErrorExit(t *testing.T) {
	state := signedInState()
	var actions []logsRecordedAction
	srv := recordingCore(t, state, &actions)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "logs", "--person", "missing@example.com", "--json")
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (stdout %q stderr %q)", code, stdout, stderr)
	}
	if !hasRecordedAction(actions, "envkey/client/CLEAR_LOGS") {
		t.Fatalf("CLEAR_LOGS was not dispatched on error: %#v", actions)
	}
}

func hasRecordedAction(actions []logsRecordedAction, actionType string) bool {
	for _, action := range actions {
		if action.Type == actionType {
			return true
		}
	}
	return false
}

func TestParseLogTimeRelativeForms(t *testing.T) {
	base := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		value string
		want  time.Time
	}{
		{"1.5h", base.Add(-90 * time.Minute)},
		{"2hours", base.Add(-2 * time.Hour)},
		{"2HOURS", base.Add(-2 * time.Hour)},
		{"3hr", base.Add(-3 * time.Hour)},
		{"5m", base.Add(-5 * time.Minute)},
		{"5mins", base.Add(-5 * time.Minute)},
		{"5minutes", base.Add(-5 * time.Minute)},
		{"30s", base.Add(-30 * time.Second)},
		{"30secs", base.Add(-30 * time.Second)},
		{"30seconds", base.Add(-30 * time.Second)},
		{"2d", base.AddDate(0, 0, -2)},
		{"2days", base.AddDate(0, 0, -2)},
		{"1.5d", base.AddDate(0, 0, -2)}, // moment rounds decimal days
		{"1mo", base.AddDate(0, -1, 0)},
		{"1mon", base.AddDate(0, -1, 0)},
		{"1month", base.AddDate(0, -1, 0)},
		{"1months", base.AddDate(0, -1, 0)},
		{"1.5mo", base.AddDate(0, -2, 0)}, // moment rounds decimal months
		{"2026-01-02", time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)},
		{"2026-01-02 03:04:05", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)},
		{"2026-01-02T03:04:05+02:00", time.Date(2026, 1, 2, 1, 4, 5, 0, time.UTC)},
	}
	for _, tc := range cases {
		got := parseLogTimeAt(tc.value, base)
		if got == nil {
			t.Fatalf("%q did not parse", tc.value)
		}
		if *got != tc.want.UnixMilli() {
			t.Fatalf("%q = %s, want %s", tc.value, time.UnixMilli(*got).UTC(), tc.want)
		}
	}
	for _, value := range []string{"", "nope", "0h", "1 fortnight"} {
		if got := parseLogTimeAt(value, base); got != nil {
			t.Fatalf("%q = %s, want nil", value, time.UnixMilli(*got).UTC())
		}
	}
}
