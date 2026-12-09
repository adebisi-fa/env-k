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
		if out.String() != "EnvKey core process is running.\n" {
			t.Fatalf("%v stdout = %q", args, out.String())
		}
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
