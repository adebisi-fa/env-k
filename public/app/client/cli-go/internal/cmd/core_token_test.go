package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli-go/internal/coreproc/server"
	"github.com/envkey/envkey/public/app/client/cli-go/internal/state"
)

// `envk core token` prints the pairing token: a fresh value derived from the
// device key's auth field, never the device key. Token mode accepts it and
// rejects anything else.
func TestCoreTokenPrintsWorkingPairingToken(t *testing.T) {
	dir := fixtureConfigDir(t)
	stdout, stderr, code := runCLI(t, Options{ConfigDir: dir, Keyring: notFound}, "core", "token")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	token := strings.TrimSpace(stdout)
	if token == "" || strings.Contains(token, "\n") {
		t.Fatalf("token output = %q", stdout)
	}

	dk, err := state.LoadDeviceKey(dir, notFound)
	if err != nil {
		t.Fatal(err)
	}
	if !server.VerifyToken(token, dk.Auth) {
		t.Fatal("printed token does not verify against the device key")
	}
	if strings.Contains(token, dk.Key) || strings.Contains(token, dk.Auth) {
		t.Fatal("token output leaks device key material")
	}
	if server.VerifyToken(token, "someotherdeviceauth123") {
		t.Fatal("token verifies against the wrong device key")
	}
}

func TestCoreTokenAutoModeJSON(t *testing.T) {
	dir := fixtureConfigDir(t)
	stdout, stderr, code := runCLI(t, Options{ConfigDir: dir, Keyring: notFound}, "core", "token", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		t.Fatalf("output = %q: %v", stdout, err)
	}
	if parsed["ok"] != true {
		t.Fatalf("ok = %v", parsed["ok"])
	}
	if token, _ := parsed["token"].(string); token == "" {
		t.Fatalf("token missing: %q", stdout)
	}
}

// The token command fails (like whoami) when no device key exists.
func TestCoreTokenWithoutKeystore(t *testing.T) {
	stdout, stderr, code := runCLI(t, Options{ConfigDir: t.TempDir(), Keyring: notFound}, "core", "token")
	if code != 1 || stdout != "" {
		t.Fatalf("exit %d stdout %q", code, stdout)
	}
	if !strings.Contains(stderr, "no EnvKey device key found") {
		t.Fatalf("stderr: %s", stderr)
	}
}

// A fresh token from a second derivation authenticates too (each derivation
// carries a new nonce); a corrupted one does not.
func TestCoreTokenFreshDerivations(t *testing.T) {
	auth := "abcdefghijklmnopqrstuv"
	first, err := coreproc.EncryptedAuthToken(auth)
	if err != nil {
		t.Fatal(err)
	}
	second, err := coreproc.EncryptedAuthToken(auth)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("two derivations produced the same token (nonce reuse)")
	}
	for _, token := range []string{first, second} {
		if !server.VerifyToken(token, auth) {
			t.Fatal("fresh token failed to verify")
		}
	}
	if server.VerifyToken(first[:len(first)-4]+"AAAA", auth) {
		t.Fatal("corrupted token verified")
	}
}
