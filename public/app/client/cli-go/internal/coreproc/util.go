package coreproc

import (
	"bytes"
	"io"
	"os"
	"strings"
)

func homeDir() (string, error) { return os.UserHomeDir() }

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
