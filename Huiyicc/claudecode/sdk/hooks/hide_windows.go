package hooks

import (
	"os/exec"
	"syscall"
)

// hideWindow prevents a console flash for hook subprocesses on Windows.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
