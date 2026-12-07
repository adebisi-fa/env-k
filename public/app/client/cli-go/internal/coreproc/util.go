package coreproc

import (
	"bytes"
	"io"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/state"
)

// homeDir uses the passwd fallback: the desktop shell clears the environment
// when it spawns the sidecar (src-tauri/src/core_proc.rs env_clear), so $HOME
// may be absent.
func homeDir() (string, error) { return state.HomeDir() }

func equalFold(a, b string) bool { return strings.EqualFold(a, b) }

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func bytesReader(raw []byte) io.Reader { return bytes.NewReader(raw) }
