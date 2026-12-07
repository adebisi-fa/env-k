package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/state"
	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
	"github.com/zalando/go-keyring"
)

const fixtureDir = "../../testdata/state"

type fakeKeyring struct {
	value string
	err   error
}

func (f fakeKeyring) Get(string, string) (string, error) { return f.value, f.err }

var notFound = fakeKeyring{err: keyring.ErrNotFound}

// TestMain clears CLI_ENVKEY so an ambient automation environment cannot turn
// human-output assertions into auto-mode JSON. Tests that need it set it with
// t.Setenv.
func TestMain(m *testing.M) {
	os.Unsetenv("CLI_ENVKEY")
	os.Exit(m.Run())
}

// fixtureConfigDir copies the committed TS-CLI state snapshot into a fresh
// directory that stands in for ~/.config/envkey.
func fixtureConfigDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "envkey")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{state.FileStoreFileName, state.FallbackFileName} {
		data, err := os.ReadFile(filepath.Join(fixtureDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func runCLI(t *testing.T, opts Options, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	opts.Out = &out
	opts.Err = &errOut
	code = Run(opts, args)
	return out.String(), errOut.String(), code
}

func TestWhoamiHumanAgainstTSSnapshot(t *testing.T) {
	stdout, stderr, code := runCLI(t, Options{ConfigDir: fixtureConfigDir(t), Keyring: notFound}, "whoami")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	want := "Org: Parity Org\n" +
		"Email: parity-admin@parity.local\n" +
		"Device: parity-device\n" +
		"Host: localdev-community.envkey.com:2999\n" +
		"Status: signed in\n"
	if stdout != want {
		t.Fatalf("stdout:\n%s\nwant:\n%s", stdout, want)
	}
	if stderr != "" {
		t.Fatalf("unexpected stderr: %s", stderr)
	}
}

func TestWhoamiJSONShapeAgainstTSSnapshot(t *testing.T) {
	stdout, stderr, code := runCLI(t, Options{ConfigDir: fixtureConfigDir(t), Keyring: notFound}, "whoami", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if !strings.HasPrefix(stdout, `{"ok":true,"userId":`) {
		t.Fatalf("JSON field order/shape changed: %s", stdout)
	}
	if strings.Count(stdout, "\n") != 1 || !strings.HasSuffix(stdout, "\n") {
		t.Fatalf("want exactly one line, got %q", stdout)
	}

	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	if got["ok"] != true || got["signedIn"] != true {
		t.Errorf("ok/signedIn: %v", got)
	}
	if got["email"] != "parity-admin@parity.local" || got["deviceName"] != "parity-device" {
		t.Errorf("identity: %v", got)
	}
	for _, key := range []string{"userId", "orgId", "orgName", "deviceId", "hostUrl"} {
		if s, _ := got[key].(string); s == "" {
			t.Errorf("missing %s: %v", key, got)
		}
	}

	// Cross-check the four identity fields the TS CLI itself reported when it
	// created the snapshot (`accounts list --json`).
	expectedRaw, err := os.ReadFile(filepath.Join(fixtureDir, "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var expected struct {
		OK       bool `json:"ok"`
		Accounts []struct {
			UserID  string `json:"userId"`
			OrgID   string `json:"orgId"`
			OrgName string `json:"orgName"`
			HostURL string `json:"hostUrl"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(expectedRaw, &expected); err != nil {
		t.Fatal(err)
	}
	if !expected.OK || len(expected.Accounts) != 1 {
		t.Fatalf("unexpected expected.json: %+v", expected)
	}
	ts := expected.Accounts[0]
	if got["userId"] != ts.UserID || got["orgId"] != ts.OrgID ||
		got["orgName"] != ts.OrgName || got["hostUrl"] != ts.HostURL {
		t.Errorf("Go %v does not match TS accounts list %+v", got, ts)
	}
}

func TestWhoamiJSONPathAndPretty(t *testing.T) {
	opts := Options{ConfigDir: fixtureConfigDir(t), Keyring: notFound}

	stdout, _, code := runCLI(t, opts, "whoami", "--json", "--json-path", "email")
	if code != 0 || stdout != "parity-admin@parity.local\n" {
		t.Fatalf("json-path: exit %d, %q", code, stdout)
	}

	stdout, _, code = runCLI(t, opts, "whoami", "--json-pretty")
	if code != 0 {
		t.Fatalf("pretty exit %d", code)
	}
	if !strings.HasPrefix(stdout, "{\n  \"ok\": true,") {
		t.Fatalf("pretty output shape: %s", stdout)
	}
	if !strings.Contains(stdout, "\n  \"email\": \"parity-admin@parity.local\",") {
		t.Fatalf("pretty output missing email: %s", stdout)
	}
}

func TestWhoamiKeyringSource(t *testing.T) {
	dir := fixtureConfigDir(t)
	dk, err := state.LoadDeviceKey(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(dk)
	if err != nil {
		t.Fatal(err)
	}

	// No fallback file this time: the device key must come from the injected
	// keyring, mirroring keytar on darwin/win32.
	if err := os.Remove(filepath.Join(dir, state.FallbackFileName)); err != nil {
		t.Fatal(err)
	}
	opts := Options{ConfigDir: dir, Keyring: fakeKeyring{value: string(raw)}}
	stdout, stderr, code := runCLI(t, opts, "whoami")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if !strings.Contains(stdout, "Email: parity-admin@parity.local\n") {
		t.Fatalf("stdout: %s", stdout)
	}
}

func TestCLIKeyFlagAndEnvRejected(t *testing.T) {
	// Controller ruling: CLI-key auth is not ported, so the flag/env must
	// fail loudly before any command work instead of silently enabling auto
	// mode. Auto mode is on (the flag enables it), so the error is the JSON
	// object on stdout.
	stdout, stderr, code := runCLI(t, Options{ConfigDir: fixtureConfigDir(t), Keyring: notFound},
		"whoami", "--cli-envkey=synthetic-cli-key")
	if code != 1 || stderr != "" {
		t.Fatalf("flag: exit %d stderr %q", code, stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil || got["ok"] != false ||
		got["error"] != errCLIKeyUnsupported {
		t.Fatalf("flag not rejected loudly: %v %q", err, stdout)
	}

	t.Setenv("CLI_ENVKEY", "synthetic-cli-key")
	stdout, stderr, code = runCLI(t, Options{ConfigDir: fixtureConfigDir(t), Keyring: notFound}, "whoami")
	if code != 1 || stderr != "" {
		t.Fatalf("env: exit %d stderr %q", code, stderr)
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil || got["error"] != errCLIKeyUnsupported {
		t.Fatalf("env not rejected loudly: %v %q", err, stdout)
	}
}

func TestWhoamiMissingState(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "envkey")

	stdout, stderr, code := runCLI(t, Options{ConfigDir: dir, Keyring: notFound}, "whoami")
	if code != 1 || stdout != "" {
		t.Fatalf("exit %d, stdout %q", code, stdout)
	}
	if !strings.Contains(stderr, "no EnvKey device key found") {
		t.Fatalf("stderr: %s", stderr)
	}

	stdout, stderr, code = runCLI(t, Options{ConfigDir: dir, Keyring: notFound}, "whoami", "--json")
	if code != 1 || stderr != "" {
		t.Fatalf("auto error: exit %d, stderr %q", code, stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("auto error is not JSON: %v %q", err, stdout)
	}
	if got["ok"] != false || !strings.Contains(got["error"].(string), "no EnvKey device key found") {
		t.Fatalf("auto error shape: %v", got)
	}
}

func TestWhoamiAccountSelection(t *testing.T) {
	dir := t.TempDir()
	key := "abcdefghij012345678901"
	writeSyntheticState(t, dir, key, `{
		"orgUserAccounts": {
			"u1": {"type":"clientUserAuth","userId":"u1","orgId":"o1","orgName":"One","email":"one@example.com","deviceId":"d1","deviceName":"dev","hostUrl":"h1","token":"t"},
			"u2": {"type":"clientUserAuth","userId":"u2","orgId":"o2","orgName":"Two","email":"two@example.com","deviceId":"d1","deviceName":"dev","hostUrl":"h2","token":"t"}
		},
		"defaultAccountId": "u1"
	}`)
	opts := Options{ConfigDir: dir, Keyring: fakeKeyring{value: `{"auth":"abcdefghij0123456789","key":"` + key + `"}`}}

	stdout, _, code := runCLI(t, opts, "whoami", "--json")
	if code != 0 || !strings.Contains(stdout, `"userId":"u1"`) {
		t.Fatalf("default account: exit %d, %q", code, stdout)
	}

	stdout, _, code = runCLI(t, opts, "whoami", "--json", "--account", "TWO@example.com")
	if code != 0 || !strings.Contains(stdout, `"userId":"u2"`) {
		t.Fatalf("--account: exit %d, %q", code, stdout)
	}

	// Two accounts, no default: the TS CLI would prompt; auto mode must fail
	// rather than guess.
	writeSyntheticState(t, dir, key, `{"orgUserAccounts":{
		"u1":{"userId":"u1","email":"one@example.com"},
		"u2":{"userId":"u2","email":"two@example.com"}
	}}`)
	_, stderr, code := runCLI(t, opts, "whoami")
	if code != 1 || !strings.Contains(stderr, "multiple accounts are stored") {
		t.Fatalf("ambiguous account: exit %d, stderr %q", code, stderr)
	}

	// A two-account state with one signed-in account (the SIGN_OUT shape)
	// resolves to that account, matching TS authenticate().
	writeSyntheticState(t, dir, key, `{"orgUserAccounts":{
		"u1":{"userId":"u1","orgName":"One","email":"one@example.com","token":"t"},
		"u2":{"userId":"u2","orgName":"Two","email":"two@example.com"}
	}}`)
	stdout, _, code = runCLI(t, opts, "whoami", "--json")
	if code != 0 || !strings.Contains(stdout, `"userId":"u1"`) || !strings.Contains(stdout, `"signedIn":true`) {
		t.Fatalf("only signed-in account: exit %d, %q", code, stdout)
	}

	// Duplicate emails across orgs: --org disambiguates (authFromEmail).
	writeSyntheticState(t, dir, key, `{"orgUserAccounts":{
		"u1":{"userId":"u1","orgName":"One","email":"shared@example.com"},
		"u2":{"userId":"u2","orgName":"Two","email":"shared@example.com"}
	}}`)
	stdout, _, code = runCLI(t, opts, "whoami", "--json",
		"--account", "shared@example.com", "--org", "two")
	if code != 0 || !strings.Contains(stdout, `"userId":"u2"`) {
		t.Fatalf("--org: exit %d, %q", code, stdout)
	}
	_, stderr, code = runCLI(t, opts, "whoami", "--account", "shared@example.com")
	if code != 1 || !strings.Contains(stderr, "multiple accounts match") {
		t.Fatalf("duplicate email without --org: exit %d, stderr %q", code, stderr)
	}
}

func writeSyntheticState(t *testing.T, dir, key, stateJSON string) {
	t.Helper()
	encrypted := crypto.EncryptSymmetric([]byte(stateJSON), []byte(key))
	blob, err := json.Marshal(map[string]any{"local-state": encrypted})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, state.FileStoreFileName), blob, 0o600); err != nil {
		t.Fatal(err)
	}
}
