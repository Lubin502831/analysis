//go:build windows

package shell

import (
	"fmt"
	"golang.org/x/sys/windows"
	"os/exec"
	"unsafe"
)

type processGroup struct{ job windows.Handle }

func newProcessGroup(cmd *exec.Cmd, resource ResourceLimits) (*processGroup, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if resource.MemoryBytes > 0 {
		limits.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_JOB_MEMORY
		limits.JobMemoryLimit = uintptr(resource.MemoryBytes)
	}
	if resource.Processes > 0 {
		limits.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS
		limits.BasicLimitInformation.ActiveProcessLimit = resource.Processes
	}
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	if err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	if resource.CPUPercent > 0 {
		if resource.CPUPercent > 100 {
			windows.CloseHandle(job)
			return nil, fmt.Errorf("CPU percent must be 1–100")
		}
		// JOBOBJECT_CPU_RATE_CONTROL_INFORMATION uses ENABLE | HARD_CAP.
		cpu := struct{ Flags, Rate uint32 }{Flags: 0x1 | 0x4, Rate: resource.CPUPercent * 100}
		_, err = windows.SetInformationJobObject(job, 15, uintptr(unsafe.Pointer(&cpu)), uint32(unsafe.Sizeof(cpu)))
		if err != nil {
			windows.CloseHandle(job)
			return nil, err
		}
	}
	configureProcess(cmd)
	// Suspend the primary thread until the job owns the process. Otherwise a
	// fast command can spawn descendants before AssignProcessToJobObject.
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
	return &processGroup{job: job}, nil
}
func (g *processGroup) attach(cmd *exec.Cmd) error {
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if err := windows.AssignProcessToJobObject(g.job, h); err != nil {
		return err
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	for err = windows.Thread32First(snapshot, &entry); err == nil; err = windows.Thread32Next(snapshot, &entry) {
		if entry.OwnerProcessID != uint32(cmd.Process.Pid) {
			continue
		}
		thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
		if err != nil {
			return err
		}
		_, err = windows.ResumeThread(thread)
		windows.CloseHandle(thread)
		return err
	}
	return fmt.Errorf("cannot find suspended thread for process %d: %w", cmd.Process.Pid, err)
}
func (g *processGroup) stop() error { return windows.TerminateJobObject(g.job, 1) }
func (g *processGroup) close()      { _ = windows.CloseHandle(g.job) }
