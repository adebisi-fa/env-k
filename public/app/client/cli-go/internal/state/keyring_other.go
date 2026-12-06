//go:build !darwin && !windows

package state

// platformKeyring returns nil on Linux/BSD: key_store.ts's `needsKeytar` is
// false there, so the TS CLI never writes the device key to a credential
// store; it uses envkey-keystore-fallback.json and the conf reader instead.
func platformKeyring() Keyring {
	return nil
}
