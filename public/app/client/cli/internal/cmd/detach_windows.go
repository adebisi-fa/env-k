//go:build windows

package cmd

import (
	"os/exec"
	"syscall"
)

// detachProcess starts the core daemon without a console window, mirroring
// the TS spawn's detached + windowsHide cluster settings.
func detachProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x00000008, // DETACHED_PROCESS
	}
}
