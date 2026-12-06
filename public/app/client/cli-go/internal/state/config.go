// Package state reads the on-disk state written by the TS CLI (2.5.0).
//
// Two files hold everything `envk whoami` needs:
//
//   - <config dir>/envkey-file-store.json — npm `conf` store with one key,
//     "local-state", whose value is a Crypto.EncryptedData
//     ({nonce,data}, NaCl secretbox under sha256(deviceKey.key)).
//   - <config dir>/envkey-keystore-fallback.json — npm `conf` store used by
//     key_store.ts on Linux (keytar is only used on darwin/win32), holding
//     "root-device-key" -> DeviceKey JSON inside a conf-encrypted file.
//
// The TS device key can also live in the OS credential store (service
// "com.envkey.local-server.root-device-key", account "root-device-key"); the
// Go reader checks that first and falls back to the conf file.
package state

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

const (
	// ProjectName is conf's projectName option in file_store.ts/key_store.ts.
	ProjectName = "envkey"

	// FileStoreName is conf's configName in file_store.ts.
	FileStoreName = "envkey-file-store"
	// FallbackStoreName is conf's configName in key_store.ts.
	FallbackStoreName = "envkey-keystore-fallback"

	// FileStoreFileName / FallbackFileName are the resulting file names.
	FileStoreFileName = FileStoreName + ".json"
	FallbackFileName  = FallbackStoreName + ".json"

	// LocalStateKey is the single persisted key in file_store.ts.
	LocalStateKey = "local-state"
)

// ConfigDir returns the TS CLI's config directory: conf with
// projectName "envkey" and projectSuffix "" resolved through env-paths.
func ConfigDir() (string, error) {
	switch runtime.GOOS {
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "Library", "Preferences", ProjectName), nil
	case "windows":
		appData := os.Getenv("APPDATA")
		if appData == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			appData = filepath.Join(home, "AppData", "Roaming")
		}
		return filepath.Join(appData, ProjectName, "Config"), nil
	default:
		base := os.Getenv("XDG_CONFIG_HOME")
		if base == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			base = filepath.Join(home, ".config")
		}
		return filepath.Join(base, ProjectName), nil
	}
}

// Dir returns an explicitly supplied config directory, or the environment's.
func Dir(explicit string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	return ConfigDir()
}

// FileStorePath is <dir>/envkey-file-store.json.
func FileStorePath(dir string) string {
	return filepath.Join(dir, FileStoreFileName)
}

// FallbackPath is <dir>/envkey-keystore-fallback.json.
func FallbackPath(dir string) string {
	return filepath.Join(dir, FallbackFileName)
}

// DeviceKeyNames are the keyring service/account copied verbatim from
// key_store.ts (keytar on darwin/win32).
const (
	KeyringService = "com.envkey.local-server.root-device-key"
	KeyringAccount = "root-device-key"
)

// ErrNoState means no TS CLI state exists for this user.
var ErrNoState = fmt.Errorf("no EnvKey account state on this device (missing %s)", FileStoreFileName)
