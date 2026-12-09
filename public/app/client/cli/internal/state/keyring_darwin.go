//go:build darwin

package state

// platformKeyring returns the macOS keytar-compatible credential store.
// keytar's macOS backend uses SecKeychain{Add,Find}GenericPassword with
// service and account as separate keychain attributes
// (node_modules/keytar/src/keytar_mac.cc), which is exactly what go-keyring's
// darwin backend reads. No target-name concatenation is involved.
func platformKeyring() Keyring {
	return SystemKeyring{}
}
