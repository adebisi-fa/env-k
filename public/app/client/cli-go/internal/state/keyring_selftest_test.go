package state

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"testing"

	"github.com/zalando/go-keyring"
)

// TestKeyringBackendSelfTest proves the host secret-service backend works
// without touching EnvKey's real keyring entries. Opt-in: it writes (and
// deletes) a random synthetic value under a unique non-EnvKey service name.
//
//	ENVK_KEYRING_SELFTEST=1 go test ./internal/state -run TestKeyringBackendSelfTest -v
func TestKeyringBackendSelfTest(t *testing.T) {
	if os.Getenv("ENVK_KEYRING_SELFTEST") != "1" {
		t.Skip("set ENVK_KEYRING_SELFTEST=1 to exercise the OS keyring")
	}

	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	service := fmt.Sprintf("com.envkey.cli-go.selftest.%d", os.Getpid())
	account := "selftest"
	secret := hex.EncodeToString(random)

	if err := keyring.Set(service, account, secret); err != nil {
		t.Fatalf("keyring.Set: %v", err)
	}
	defer func() {
		if err := keyring.Delete(service, account); err != nil {
			t.Errorf("keyring.Delete: %v", err)
		}
	}()

	got, err := keyring.Get(service, account)
	if err != nil {
		t.Fatalf("keyring.Get: %v", err)
	}
	if got != secret {
		t.Fatalf("keyring round-trip mismatch")
	}
}
