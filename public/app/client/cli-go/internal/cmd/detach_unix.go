//go:build !windows

package cmd

import (
	"os/exec"
	"syscall"
)

// detachProcess puts the core daemon in its own session so it survives the
// CLI exit and is not killed by the terminal's process group.
func detachProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
