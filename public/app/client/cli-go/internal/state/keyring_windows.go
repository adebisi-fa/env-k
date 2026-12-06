//go:build windows

package state

import "github.com/danieljoos/wincred"

// windowsKeyring reads generic credentials the way keytar 7.7.0 writes them on
// Windows. wincred matches on TargetName, so the keytar target format is the
// only compatibility-critical piece (see wincredTarget).
type windowsKeyring struct{}

// Get implements Keyring.
func (windowsKeyring) Get(service, account string) (string, error) {
	cred, err := wincred.GetGenericCredential(wincredTarget(service, account))
	if err != nil {
		return "", err
	}
	return string(cred.CredentialBlob), nil
}

// platformKeyring returns the keytar-compatible Windows credential store.
func platformKeyring() Keyring {
	return windowsKeyring{}
}
