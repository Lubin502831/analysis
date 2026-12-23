package shell

import (
	"bytes"
	"errors"
	"github.com/Huiyicc/claudecode/sdk/sandbox"
	"os/exec"
	"sync"
)

const maxCapturedStdout = 8 << 20
const maxCapturedStderr = 1 << 20

var ErrOutputLimit = errors.New("command output exceeds capture limit (stdout 8 MiB, stderr 1 MiB)")

type captureBuffer struct {
	buffer   bytes.Buffer
	limit    int
	exceeded bool
	onLimit  func()
}

func (b *captureBuffer) Write(p []byte) (int, error) {
	n := min(len(p), b.limit-b.buffer.Len())
	_, _ = b.buffer.Write(p[:n])
	if n < len(p) {
		b.exceeded = true
		b.onLimit()
		return n, ErrOutputLimit
	}
	return n, nil
}

// Capture retains bounded stdout/stderr and stops the entire process tree if
// either limit is reached. Partial stdout is not returned as a usable result.
func Capture(cmd *exec.Cmd, boundary ...*sandbox.Executor) ([]byte, []byte, error) {
	return capture(cmd, true, boundary...)
}

func capture(cmd *exec.Cmd, captureStderr bool, boundary ...*sandbox.Executor) ([]byte, []byte, error) {
	if cmd.Stdout != nil || (captureStderr && cmd.Stderr != nil) {
		return nil, nil, errors.New("command capture requires unassigned output streams")
	}
	overflow := make(chan struct{})
	var once sync.Once
	onLimit := func() { once.Do(func() { close(overflow) }) }
	stdout := &captureBuffer{limit: maxCapturedStdout, onLimit: onLimit}
	stderr := &captureBuffer{limit: maxCapturedStderr, onLimit: onLimit}
	cmd.Stdout = stdout
	if captureStderr {
		cmd.Stderr = stderr
	}
	process, err := Start(cmd, boundary...)
	if err != nil {
		return nil, nil, err
	}
	done := make(chan error, 1)
	go func() { done <- process.Wait() }()
	select {
	case err = <-done:
	case <-overflow:
		_ = process.Stop()
		err = <-done
	}
	if stdout.exceeded || stderr.exceeded {
		return nil, stderr.buffer.Bytes(), errors.Join(ErrOutputLimit, err)
	}
	return stdout.buffer.Bytes(), stderr.buffer.Bytes(), err
}
