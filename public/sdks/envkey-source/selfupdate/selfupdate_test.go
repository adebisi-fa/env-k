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
	t.Setenv("ENVKEY_CLI_INSTALL_DIR", "/tmp/envk-test-bin")
	t.Setenv("SELFUPDATE_TEST_OUT", outFile)
	var out, errOut bytes.Buffer
	err := Run(context.Background(), Options{
		Component:      "envk CLI",
		TagPrefix:      "cli-v",
		CurrentVersion: "2.7.0",
		VersionURLEnv:  "TEST_VERSION_URL",
		VersionEnv:     "ENVKEY_CLI_VERSION",
		InstallDirEnv:  "ENVKEY_CLI_INSTALL_DIR",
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
		t.Fatalf("installer received %q, want version and configured install dir", got)
	}
}

// installStubServer serves a fake installer that writes envk + envkey into
// $ENVKEY_CLI_INSTALL_DIR (or $HOME/.local/bin when unset) and records the
// directory it used in $SELFUPDATE_TEST_OUT.
func installStubServer(t *testing.T) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/version":
			_, _ = w.Write([]byte("2.7.1\n"))
		case "/install.sh":
			_, _ = w.Write([]byte(`#!/bin/sh
set -eu
dir="${ENVKEY_CLI_INSTALL_DIR:-$HOME/.local/bin}"
mkdir -p "$dir"
printf 'new binary' > "$dir/envk"
chmod 0755 "$dir/envk"
ln -sfn envk "$dir/envkey"
printf '%s' "$dir" > "$SELFUPDATE_TEST_OUT"
`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

// An upgrade installs into the configured/default directory and removes the
// copy the user was running from when it lived elsewhere.
func TestRunRealignsToDefaultAndCleansLegacy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ENVKEY_CLI_INSTALL_DIR", "")
	ts := installStubServer(t)
	outFile := filepath.Join(t.TempDir(), "installed-dir")
	t.Setenv("TEST_VERSION_URL", ts.URL+"/version")
	t.Setenv("SELFUPDATE_TEST_OUT", outFile)

	legacy := filepath.Join(t.TempDir(), "old-bin")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	oldBinary := filepath.Join(legacy, "envk")
	if err := os.WriteFile(oldBinary, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("envk", filepath.Join(legacy, "envkey")); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	err := Run(context.Background(), Options{
		Component:      "envk CLI",
		TagPrefix:      "cli-v",
		CurrentVersion: "2.7.0",
		VersionURLEnv:  "TEST_VERSION_URL",
		VersionEnv:     "ENVKEY_CLI_VERSION",
		InstallDirEnv:  "ENVKEY_CLI_INSTALL_DIR",
		LegacyDir:      legacy,
		BinaryName:     "envk",
		AliasName:      "envkey",
		InstallerURL:   ts.URL + "/install.sh",
		Yes:            true,
		Out:            &out,
		Err:            &errOut,
	})
	if err != nil {
		t.Fatal(err)
	}
	installedDir, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".local", "bin")
	if string(installedDir) != want {
		t.Fatalf("installer wrote to %q, want default %q", installedDir, want)
	}
	for _, gone := range []string{oldBinary, filepath.Join(legacy, "envkey")} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Fatalf("legacy file %s still present: %v", gone, err)
		}
	}
	if _, err := os.Stat(filepath.Join(want, "envk")); err != nil {
		t.Fatalf("new binary missing: %v", err)
	}
	if !strings.Contains(out.String(), "Removed the legacy install at "+oldBinary) {
		t.Fatalf("output missing removal notice:\n%s", out.String())
	}
}

// When the running binary already lives in the target directory, nothing is
// removed.
func TestRunKeepsFilesWhenLegacyIsTarget(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ENVKEY_CLI_INSTALL_DIR", dir)
	ts := installStubServer(t)
	outFile := filepath.Join(t.TempDir(), "installed-dir")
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
		LegacyDir:      dir,
		BinaryName:     "envk",
		AliasName:      "envkey",
		InstallerURL:   ts.URL + "/install.sh",
		Yes:            true,
		Out:            &out,
		Err:            &errOut,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "envk")); err != nil {
		t.Fatalf("installed binary removed: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "envkey")); err != nil {
		t.Fatalf("installed alias removed: %v", err)
	}
	if strings.Contains(out.String(), "Removed the legacy install") {
		t.Fatalf("unexpected removal notice:\n%s", out.String())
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

func TestNewestVersionIgnoresReleaseListOrder(t *testing.T) {
	tags := []string{
		"cli-v2.9.9", "cli-v2.9.8", "cli-v2.9.7", "cli-v2.9.11", "cli-v2.9.10",
		"source-v2.5.4", "web-ui-v1.0.10",
	}
	if got := newestVersion(tags, "cli-v"); got != "2.9.11" {
		t.Fatalf("newest cli = %q, want 2.9.11", got)
	}
	if got := newestVersion(tags, "source-v"); got != "2.5.4" {
		t.Fatalf("newest source = %q, want 2.5.4", got)
	}
	if got := newestVersion(tags, "server-v"); got != "" {
		t.Fatalf("newest server = %q, want none", got)
	}
}

func TestLatestVersionPrefersPointer(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cli/version.txt" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("2.9.12\n"))
	}))
	t.Cleanup(ts.Close)

	version, err := latestVersion(context.Background(), Options{
		TagPrefix:  "cli-v",
		VersionURL: ts.URL + "/cli/version.txt",
	})
	if err != nil {
		t.Fatal(err)
	}
	if version != "2.9.12" {
		t.Fatalf("latestVersion = %q, want the pointer's 2.9.12", version)
	}
}
