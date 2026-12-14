package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc/server"
	"github.com/envkey/envkey/public/app/client/cli/internal/state"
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

// A fresh machine (no device key, no rotated secret) still gets a token: the
// pairing token is a localhost capability credential, independent of any
// account, so the command mints a pairing secret instead of failing.
func TestCoreTokenFreshInstallMintsPairingSecret(t *testing.T) {
	dir := t.TempDir()
	stdout, stderr, code := runCLI(t, Options{ConfigDir: dir, Keyring: notFound}, "core", "token")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	token := strings.TrimSpace(stdout)
	secret, err := state.PairingSecret(dir, notFound)
	if err != nil || secret == "" {
		t.Fatalf("fresh core token did not mint a pairing secret: %q, %v", secret, err)
	}
	if !server.VerifyToken(token, secret) {
		t.Fatal("fresh-machine token does not verify against the minted pairing secret")
	}

	// A second call reuses the secret; it must not rotate the pairing.
	stdout, stderr, code = runCLI(t, Options{ConfigDir: dir, Keyring: notFound}, "core", "token")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	again := strings.TrimSpace(stdout)
	same, err := state.PairingSecret(dir, notFound)
	if err != nil {
		t.Fatal(err)
	}
	if same != secret {
		t.Fatal("second core token call rotated the pairing secret")
	}
	if !server.VerifyToken(again, secret) {
		t.Fatal("second token does not verify against the same secret")
	}
}

// After `core rotate-token`, `core token` prints the token for the rotated
// secret (token mode verifies against it), not one derived from the device
// key that would be rejected.
func TestCoreTokenAfterRotationUsesRotatedSecret(t *testing.T) {
	dir := fixtureConfigDir(t)
	if _, stderr, code := runCLI(t, Options{ConfigDir: dir, Keyring: notFound}, "core", "rotate-token"); code != 0 {
		t.Fatalf("rotate-token exit %d, stderr: %s", code, stderr)
	}
	stdout, stderr, code := runCLI(t, Options{ConfigDir: dir, Keyring: notFound}, "core", "token")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	token := strings.TrimSpace(stdout)
	secret, err := state.PairingSecret(dir, notFound)
	if err != nil {
		t.Fatal(err)
	}
	if !server.VerifyToken(token, secret) {
		t.Fatal("token after rotation does not verify against the rotated secret")
	}
	dk, err := state.LoadDeviceKey(dir, notFound)
	if err != nil {
		t.Fatal(err)
	}
	if server.VerifyToken(token, dk.Auth) {
		t.Fatal("token after rotation still derives from the device key")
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
