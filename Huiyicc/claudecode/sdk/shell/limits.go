package shell

import (
	"github.com/Huiyicc/claudecode/sdk/sandbox"
	"os/exec"
)

// ResourceLimits bounds a Windows native job before its first thread runs.
// Linux workers use their container/cgroup backend for hard resource limits.
type ResourceLimits struct {
	MemoryBytes uint64
	Processes   uint32
	// CPUPercent is a hard cap in percent of available CPU capacity, 1–100.
	CPUPercent uint32
}

func StartWithLimits(cmd *exec.Cmd, limits ResourceLimits, boundary ...*sandbox.Executor) (*Process, error) {
	return start(cmd, limits, boundary...)
}

func RunWithLimits(cmd *exec.Cmd, limits ResourceLimits) error {
	p, err := start(cmd, limits)
	if err != nil {
		return err
	}
	return p.Wait()
}
