package state

import (
	"strings"
	"testing"
)

// TestWincredTargetMatchesKeytar pins the Windows credential target name to
// keytar 7.7.0 (node_modules/keytar/src/keytar_win.cc: service + "/" + account),
// not go-keyring's Windows backend (service + ":" + account).
func TestWincredTargetMatchesKeytar(t *testing.T) {
	got := wincredTarget(KeyringService, KeyringAccount)
	want := KeyringService + "/" + KeyringAccount
	if got != want {
		t.Fatalf("wincred target = %q, want %q", got, want)
	}
	if strings.Contains(got, ":") {
		t.Fatalf("wincred target must not use go-keyring's colon separator: %q", got)
	}
}
