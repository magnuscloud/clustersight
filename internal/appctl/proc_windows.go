//go:build windows

package appctl

import (
	"os/exec"
	"syscall"
)

// createNoWindow keeps git, node and the new binary from opening a console
// window when K-Vista runs in the background.
const createNoWindow = 0x08000000

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}
