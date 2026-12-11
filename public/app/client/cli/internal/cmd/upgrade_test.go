package cmd

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUpgradeCheck(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("2.7.1\n"))
	}))
	defer ts.Close()
	t.Setenv("ENVKEY_CLI_VERSION_URL", ts.URL)

	var out, errOut bytes.Buffer
	if code := Run(Options{Out: &out, Err: &errOut}, []string{"upgrade", "--check"}); code != 0 {
		t.Fatalf("exit = %d, stderr = %q", code, errOut.String())
	}
	for _, want := range []string{"2.5.0", "cli-v2.7.1", "Upgrade now?"} {
		contains := strings.Contains(out.String(), want)
		if want == "Upgrade now?" && contains {
			t.Fatalf("--check must not prompt:\n%s", out.String())
		}
		if want != "Upgrade now?" && !contains {
			t.Fatalf("output missing %q:\n%s", want, out.String())
		}
	}
}
