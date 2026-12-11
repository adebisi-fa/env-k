package selfupdate

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsNewer(t *testing.T) {
	for _, tc := range []struct {
		current, latest string
		want            bool
	}{
		{"2.7.0", "2.7.1", true},
		{"2.7.1", "2.7.0", false},
		{"2.7.0", "2.7.0", false},
		{"2.7", "2.7.0", false},
		{"2.7.0", "2.7", false},
		{"UNVERSIONED", "2.4.6", true},
	} {
		if got := IsNewer(tc.current, tc.latest); got != tc.want {
			t.Fatalf("IsNewer(%q,%q) = %v, want %v", tc.current, tc.latest, got, tc.want)
		}
	}
}

func versionServer(t *testing.T, version string) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/version":
			_, _ = w.Write([]byte(version + "\n"))
		case "/install.sh":
			_, _ = w.Write([]byte("#!/bin/sh\nprintf '%s|%s' \"$ENVKEY_CLI_VERSION\" \"$ENVKEY_CLI_INSTALL_DIR\" > \"$SELFUPDATE_TEST_OUT\"\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestRunCheck(t *testing.T) {
	ts := versionServer(t, "2.7.1")
	t.Setenv("TEST_VERSION_URL", ts.URL+"/version")
	var out, errOut bytes.Buffer
	err := Run(context.Background(), Options{
		Component:      "envk CLI",
		TagPrefix:      "cli-v",
		CurrentVersion: "2.7.0",
		VersionURLEnv:  "TEST_VERSION_URL",
		InstallerURL:   ts.URL + "/install.sh",
		Check:          true,
		Out:            &out,
		Err:            &errOut,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"2.7.0", "cli-v2.7.1", "releases/tag/cli-v2.7.1"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("output missing %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "Upgrade now?") {
		t.Fatalf("check must not prompt:\n%s", out.String())
	}
}

func TestRunInstallsPinnedVersion(t *testing.T) {
	ts := versionServer(t, "2.7.1")
	outFile := filepath.Join(t.TempDir(), "installed-version")
	t.Setenv("TEST_VERSION_URL", ts.URL+"/version")
	t.Setenv("SELFUPDATE_TEST_OUT", outFile)
	var out, errOut bytes.Buffer
	err := Run(context.Background(), Options{
		Component:      "envk CLI",
		TagPrefix:      "cli-v",
		CurrentVersion: "2.7.0",
		VersionURLEnv:  "TEST_VERSION_URL",
		VersionEnv:     "ENVKEY_CLI_VERSION",
		InstallDirEnv:  "ENVKEY_CLI_INSTALL_DIR",
		InstallDir:     "/tmp/envk-test-bin",
		InstallerURL:   ts.URL + "/install.sh",
		Yes:            true,
		Out:            &out,
		Err:            &errOut,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "2.7.1|/tmp/envk-test-bin" {
		t.Fatalf("installer received %q, want version and install dir", got)
	}
}

func TestRunCancelled(t *testing.T) {
	ts := versionServer(t, "2.7.1")
	t.Setenv("TEST_VERSION_URL", ts.URL+"/version")
	var out, errOut bytes.Buffer
	err := Run(context.Background(), Options{
		Component:      "envk CLI",
		TagPrefix:      "cli-v",
		CurrentVersion: "2.7.0",
		VersionURLEnv:  "TEST_VERSION_URL",
		VersionEnv:     "ENVKEY_CLI_VERSION",
		InstallerURL:   ts.URL + "/install.sh",
		In:             strings.NewReader("n\n"),
		Out:            &out,
		Err:            &errOut,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Upgrade cancelled.") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestRunAutoRequiresYes(t *testing.T) {
	ts := versionServer(t, "2.7.1")
	t.Setenv("TEST_VERSION_URL", ts.URL+"/version")
	var out, errOut bytes.Buffer
	err := Run(context.Background(), Options{
		Component:      "envk CLI",
		TagPrefix:      "cli-v",
		CurrentVersion: "2.7.0",
		VersionURLEnv:  "TEST_VERSION_URL",
		InstallerURL:   ts.URL + "/install.sh",
		Auto:           true,
		Out:            &out,
		Err:            &errOut,
	})
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("auto mode error = %v", err)
	}
}
