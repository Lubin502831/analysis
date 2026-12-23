//go:build !windows

package shell

import (
	"errors"
	"os/exec"
	"syscall"
)

type processGroup struct{ pid int }

func newProcessGroup(cmd *exec.Cmd, limits ResourceLimits) (*processGroup, error) {
	if limits != (ResourceLimits{}) {
		return nil, errors.New("native resource limits require Windows Job Objects; use the container backend on Linux")
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	return &processGroup{}, nil
}
func (g *processGroup) attach(cmd *exec.Cmd) error { g.pid = cmd.Process.Pid; return nil }
func (g *processGroup) stop() error {
	if g.pid == 0 {
		return nil
	}
	err := syscall.Kill(-g.pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
func (g *processGroup) close() { _ = g.stop() }
