package server

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/coreproc"
)

type reportCall struct {
	Message string
	User    string
	Email   string
}

func TestSupportRoutesTokenMode(t *testing.T) {
	dir := fixtureStateCopy(t)
	logPath := filepath.Join(t.TempDir(), "logs", "core.log")
	var calls []reportCall
	srv, _ := startServerAt(t, dir, func(cfg *Config) {
		cfg.AuthMode = AuthModeToken
		cfg.LogFilePath = logPath
		cfg.RunErrorReport = func(message, user, email string) error {
			calls = append(calls, reportCall{Message: message, User: user, Email: email})
			return nil
		}
	})
	token := tokenAuth(t, dir)
	base := "http://" + srv.MainAddr()

	// No credentials: refused with no side effects.
	logBody := `[{"msg":"hello from ui","obj":[{"level":"warn"}]}]`
	if status, _ := postBearer(t, base+"/log", "", logBody); status != 401 {
		t.Fatalf("/log without token = %d, want 401", status)
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("unauthenticated /log created %s", logPath)
	}
	reportBody := `{"message":"boom","userId":"user-1","email":"a@b.test"}`
	if status, _ := postBearer(t, base+"/report-error", "", reportBody); status != 401 {
		t.Fatalf("/report-error without token = %d, want 401", status)
	}
	if len(calls) != 0 {
		t.Fatalf("unauthenticated /report-error invoked the runner: %v", calls)
	}

	// Authenticated: accepted, appended, invoked.
	if status, body := postBearer(t, base+"/log", token, logBody); status != 200 {
		t.Fatalf("/log with token = %d (%s)", status, body)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "[ui-console] hello from ui") {
		t.Fatalf("log file = %q", raw)
	}
	if status, body := postBearer(t, base+"/report-error", token, reportBody); status != 200 {
		t.Fatalf("/report-error with token = %d (%s)", status, body)
	}
	if len(calls) != 1 || calls[0].Message != "boom" || calls[0].User != "user-1" || calls[0].Email != "a@b.test" {
		t.Fatalf("runner calls = %v", calls)
	}

	// The error-report argument mapping mirrors the TS bridge.
	want := []string{"core", "report-error", "--message", "boom", "--user", "user-1", "--email", "a@b.test"}
	if got := errorReportArgs("boom", "user-1", "a@b.test"); strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("args = %v, want %v", got, want)
	}
}

func TestSupportRoutesUAModeUsesUserAgent(t *testing.T) {
	dir := fixtureStateCopy(t)
	logPath := filepath.Join(t.TempDir(), "core.log")
	var called bool
	srv, token := startServerAt(t, dir, func(cfg *Config) {
		cfg.LogFilePath = logPath
		cfg.RunErrorReport = func(string, string, string) error { called = true; return nil }
	})
	ua := coreproc.UserAgent(token)
	status, body := post(t, "http://"+srv.MainAddr()+"/report-error", ua, `{"message":"via ua"}`)
	if status != 200 || !called {
		t.Fatalf("/report-error via UA = %d (%s), called=%v", status, body, called)
	}
}

func postBearer(t *testing.T, url, token, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", testOrigin)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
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
