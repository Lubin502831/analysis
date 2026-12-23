package shell

import (
	"errors"
	"github.com/Huiyicc/claudecode/sdk/sandbox"
	"os/exec"
	"sync"
)

// Process owns a command and its descendants for its entire lifetime.
type Process struct {
	cmd     *exec.Cmd
	mu      sync.Mutex
	group   *processGroup
	cleanup func()
}

func Start(cmd *exec.Cmd, boundary ...*sandbox.Executor) (*Process, error) {
	return start(cmd, ResourceLimits{}, boundary...)
}

func start(cmd *exec.Cmd, limits ResourceLimits, boundary ...*sandbox.Executor) (*Process, error) {
	cleanup := func() {}
	if len(boundary) > 0 {
		var err error
		cleanup, err = boundary[0].Apply(cmd)
		if err != nil {
			return nil, err
		}
	}
	group, err := newProcessGroup(cmd, limits)
	if err != nil {
		cleanup()
		return nil, err
	}
	p := &Process{cmd: cmd, group: group, cleanup: cleanup}
	if cmd.Cancel != nil {
		cmd.Cancel = p.Stop
	}
	p.mu.Lock()
	if err := cmd.Start(); err != nil {
		cleanup()
		group.close()
		p.group = nil
		p.mu.Unlock()
		return nil, err
	}
	if err := group.attach(cmd); err != nil {
		cleanup()
		group.close()
		p.group = nil
		p.mu.Unlock()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, err
	}
	p.mu.Unlock()
	return p, nil
}

func (p *Process) Stop() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.group == nil {
		return nil
	}
	return p.group.stop()
}

func (p *Process) Wait() error {
	err := p.cmd.Wait()
	p.cleanup()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.group != nil {
		p.group.close()
		p.group = nil
	}
	return err
}

func Run(cmd *exec.Cmd, boundary ...*sandbox.Executor) error {
	p, err := Start(cmd, boundary...)
	if err != nil {
		return err
	}
	return p.Wait()
}

func Output(cmd *exec.Cmd, boundary ...*sandbox.Executor) ([]byte, error) {
	captureError := cmd.Stderr == nil
	output, stderr, err := capture(cmd, captureError, boundary...)
	var exit *exec.ExitError
	if captureError && errors.As(err, &exit) {
		exit.Stderr = stderr
	}
	return output, err
}
