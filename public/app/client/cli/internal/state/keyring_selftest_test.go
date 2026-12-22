package state

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"testing"
)

// TestPlatformKeyringRoundTrip proves the host credential store used by
// DefaultKeyring works, without touching EnvKey's real entries. Opt-in: it
// writes and deletes a random synthetic value under a unique service name.
//
//	ENVK_KEYRING_SELFTEST=1 go test ./internal/state -run TestPlatformKeyringRoundTrip -v
//
// On Windows this exercises windowsKeyring's keytar target name; on macOS it
// exercises the same SecKeychain generic-password attributes keytar writes.
func TestPlatformKeyringRoundTrip(t *testing.T) {
	if os.Getenv("ENVK_KEYRING_SELFTEST") != "1" {
		t.Skip("set ENVK_KEYRING_SELFTEST=1 to exercise the OS keyring")
	}
	kr := DefaultKeyring()
	if kr == nil {
		t.Skip("no OS keyring on this platform")
	}
	setter, ok := kr.(KeyringSetter)
	if !ok {
		t.Skip("platform keyring is read-only")
	}
	deleter, ok := kr.(KeyringDeleter)
	if !ok {
		t.Skip("platform keyring cannot delete self-test entries")
	}

	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	service := fmt.Sprintf("com.envkey.cli-go.selftest.%d", os.Getpid())
	account := "selftest"
	secret := hex.EncodeToString(random)

	if err := setter.Set(service, account, secret); err != nil {
		t.Fatalf("keyring.Set: %v", err)
	}
	defer func() {
		if err := deleter.Delete(service, account); err != nil {
			t.Errorf("keyring.Delete: %v", err)
		}
	}()

	got, err := kr.Get(service, account)
	if err != nil {
		t.Fatalf("keyring.Get: %v", err)
	}
	if got != secret {
		t.Fatalf("keyring round-trip mismatch")
	}
}
