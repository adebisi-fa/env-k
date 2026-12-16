package cmd

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVersionFlagPrintsBareVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	code := Run(Options{Out: &out, Err: &errOut}, []string{"--version"})
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %q", code, errOut.String())
	}
	if out.String() != "2.5.0\n" {
		t.Fatalf("--version output = %q, want %q (the desktop shell parses this line)", out.String(), "2.5.0\n")
	}
}

// fakeAlive serves /alive on a real loopback port and points the CLI's core
// ports at it, exercising the env override used by sandbox tests.
func fakeAlive(t *testing.T, version string) {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/alive" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"cliVersion":"` + version + `"}`))
	}))
	t.Cleanup(ts.Close)
	_, port, err := net.SplitHostPort(strings.TrimPrefix(ts.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENVK_CORE_PROC_STATUS_PORT", port)
	t.Setenv("ENVK_CORE_PROC_MAIN_PORT", "1") // nothing there; status answers first
}

func TestCoreStatusUsesStatusPort(t *testing.T) {
	fakeAlive(t, "2.5.0")
	// TS registers status as ["status", "$0"]: both forms must work.
	for _, args := range [][]string{{"core", "status"}, {"core"}} {
		var out, errOut bytes.Buffer
		if code := Run(Options{Out: &out, Err: &errOut}, args); code != 0 {
			t.Fatalf("%v exit = %d, stderr = %q", args, code, errOut.String())
		}
		if out.String() != "EnvKey core process is running.\nCore version: 2.5.0\n" {
			t.Fatalf("%v stdout = %q", args, out.String())
		}
	}
}

func TestResolveAllowedOrigins(t *testing.T) {
	got, err := resolveAllowedOrigins("")
	if err != nil || got != nil {
		t.Fatalf("empty flag = %v, %v (env must stay in charge)", got, err)
	}
	got, err = resolveAllowedOrigins("localhost:3000,https://X.test/")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "https://localhost:3000" || got[1] != "https://x.test" {
		t.Fatalf("parsed = %v", got)
	}
	if _, err := resolveAllowedOrigins("ftp://x.test"); err == nil {
		t.Fatal("non-http scheme must fail")
	}
}

func TestCoreServeArgs(t *testing.T) {
	got := coreServeArgs("token", []string{"https://a.test", "http://b.test"})
	want := []string{"core", "serve", "--auth-mode", "token", "--allowed-origins", "https://a.test,http://b.test"}
	if len(got) != len(want) {
		t.Fatalf("args = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("args = %v, want %v", got, want)
		}
	}
	if got := coreServeArgs("", nil); len(got) != 2 || got[0] != "core" || got[1] != "serve" {
		t.Fatalf("bare args = %v", got)
	}
}

func TestCoreStartRejectsInvalidAllowedOrigins(t *testing.T) {
	fakeAlive(t, "2.5.0")
	var out, errOut bytes.Buffer
	if code := Run(Options{Out: &out, Err: &errOut}, []string{"core", "start", "--allowed-origins", "ftp://x.test"}); code == 0 {
		t.Fatal("invalid origin must exit non-zero")
	}
	if !strings.Contains(errOut.String(), "invalid origin") {
		t.Fatalf("stderr = %q, want an invalid-origin error", errOut.String())
	}
}

func TestCoreStopReportsFailure(t *testing.T) {
	fakeAlive(t, "2.5.0")
	var out, errOut bytes.Buffer
	if code := Run(Options{Out: &out, Err: &errOut}, []string{"core", "stop"}); code == 0 {
		t.Fatalf("core stop must fail when /stop is unreachable; stdout = %q", out.String())
	}
	if !strings.Contains(errOut.String(), "Couldn't stop EnvKey core process") {
		t.Fatalf("stderr = %q", errOut.String())
	}
	if strings.Contains(errOut.String(), "Core process stopped") {
		t.Fatalf("must not claim success: %q", errOut.String())
	}
}

func TestCoreStartAdoptsCompatibleProcess(t *testing.T) {
	fakeAlive(t, "2.5.0")
	var out, errOut bytes.Buffer
	if code := Run(Options{Out: &out, Err: &errOut}, []string{"core", "start"}); code != 0 {
		t.Fatalf("exit = %d, stderr = %q", code, errOut.String())
	}
	if out.String() != "EnvKey core process is already running.\n" {
		t.Fatalf("stdout = %q (must adopt, not spawn)", out.String())
	}
}
