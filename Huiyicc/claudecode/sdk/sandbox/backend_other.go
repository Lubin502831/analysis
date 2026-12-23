//go:build !linux

package sandbox

import (
	"os/exec"
	"runtime"
)

func probe() (Capability, string) {
	reason := "no verified native backend for this platform"
	if runtime.GOOS == "windows" {
		reason = "native Windows isolation is not implemented; sandbox-runtime's Windows helper is alpha and requires separate privileged provisioning. Use the Linux build inside WSL2 for the bwrap backend"
	}
	if runtime.GOOS == "darwin" {
		reason = "Seatbelt backend has not passed native platform validation"
	}
	return Capability{Platform: runtime.GOOS, Backend: "unavailable", Reason: reason}, ""
}
func (e *Executor) apply(*exec.Cmd) (func(), error) { return nil, ErrUnavailable }
func RunWorker(args []string) (bool, int)           { return false, 0 }
