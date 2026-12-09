package state

// wincredTarget is the Windows credential target name keytar writes:
// `service + "/" + account` (node_modules/keytar/src/keytar_win.cc SetPassword /
// GetPassword). go-keyring's Windows backend uses `service + ":" + account`,
// which cannot read a TS-created entry, so the Windows reader builds this name
// itself. Kept platform-neutral so the naming contract is testable on Linux.
func wincredTarget(service, account string) string {
	return service + "/" + account
}
