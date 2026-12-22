package state

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// PairingAccount is the keyring account (and conf-file basename) for the
// rotated core-process pairing secret. The device key stays read-only to the
// Go CLI — it doubles as the client-store encryption key — so rotation gets
// its own entry; until one exists, the device key's auth field is the
// pairing secret (the pre-rotation behavior).
const PairingAccount = "envkey-core-pairing"

// KeyringSetter is the write half of a credential store. The read-only Keyring
// seam mirrors the TS-created store; the pairing secret is fork-owned, so
// stores that can write do.
type KeyringSetter interface {
	Set(service, account, value string) error
}

// KeyringDeleter is the cleanup half used by runtime self-checks.
type KeyringDeleter interface {
	Delete(service, account string) error
}

// PairingSecret returns the secret token-mode credentials are verified
// against: the rotated pairing secret when one exists, otherwise the device
// key's auth field.
func PairingSecret(dir string, keyring Keyring) (string, error) {
	if s, err := loadPairingSecret(dir, keyring); err == nil && s != "" {
		return s, nil
	}
	dk, err := LoadDeviceKey(dir, keyring)
	if err != nil {
		return "", err
	}
	return dk.Auth, nil
}

// RotatePairingSecret replaces the pairing secret with a fresh random one and
// returns it; requests presenting tokens derived from the previous secret are
// rejected from then on (authenticators reload per request, no cache).
func RotatePairingSecret(dir string, keyring Keyring) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generating pairing secret: %w", err)
	}
	secret := base64.StdEncoding.EncodeToString(buf)
	if setter, ok := keyring.(KeyringSetter); ok {
		if err := setter.Set(KeyringService, PairingAccount, secret); err == nil {
			return secret, nil
		}
	}
	path := filepath.Join(dir, PairingAccount)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("creating %s: %w", dir, err)
	}
	if err := os.WriteFile(path, []byte(secret), 0o600); err != nil {
		return "", fmt.Errorf("writing pairing secret to %s: %w", path, err)
	}
	return secret, nil
}

func loadPairingSecret(dir string, keyring Keyring) (string, error) {
	if keyring != nil {
		if s, err := keyring.Get(KeyringService, PairingAccount); err == nil && s != "" {
			return s, nil
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, PairingAccount))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}
