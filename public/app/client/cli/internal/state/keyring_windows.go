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

// Set implements KeyringSetter (fork-owned entries such as the pairing
// secret; the TS device key is never written from Go).
func (windowsKeyring) Set(service, account, value string) error {
	cred := wincred.NewGenericCredential(wincredTarget(service, account))
	cred.CredentialBlob = []byte(value)
	return cred.Write()
}

// Delete implements KeyringDeleter for synthetic runtime checks.
func (windowsKeyring) Delete(service, account string) error {
	cred := wincred.NewGenericCredential(wincredTarget(service, account))
	return cred.Delete()
}

// platformKeyring returns the keytar-compatible Windows credential store.
func platformKeyring() Keyring {
	return windowsKeyring{}
}
