//go:build darwin

package state

import (
	"fmt"
	"os"
	"os/exec"
	"testing"
)

// TestKeychainReadsSecurityEntry proves the Go reader sees a generic-password
// item written by a separate OS tool with service/account attributes, the same
// shape keytar uses. Opt-in; the CI macOS runner sets ENVK_KEYCHAIN_READ_TEST.
func TestKeychainReadsSecurityEntry(t *testing.T) {
	if os.Getenv("ENVK_KEYCHAIN_READ_TEST") != "1" {
		t.Skip("set ENVK_KEYCHAIN_READ_TEST=1 to exercise a security(1)-written item")
	}
	service := fmt.Sprintf("com.envkey.cli-go.security.%d", os.Getpid())
	account := "selftest"
	secret := "keytar-shaped-secret"

	add := exec.Command("security", "add-generic-password", "-A", "-s", service, "-a", account, "-w", secret)
	if out, err := add.CombinedOutput(); err != nil {
		t.Fatalf("security add-generic-password: %v (%s)", err, out)
	}
	defer exec.Command("security", "delete-generic-password", "-s", service, "-a", account).Run()

	kr := DefaultKeyring()
	if kr == nil {
		t.Fatal("DefaultKeyring() is nil on darwin")
	}
	got, err := kr.Get(service, account)
	if err != nil {
		t.Fatalf("reading security(1) item: %v", err)
	}
	if got != secret {
		t.Fatalf("security item mismatch: %q", got)
	}
}
