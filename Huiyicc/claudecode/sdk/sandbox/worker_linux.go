//go:build linux

package sandbox

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// RunWorker runs only restriction/relay helpers. It grants no host privilege.
// The relay starts before seccomp: the workload cannot create Unix sockets,
// ptrace the relay, or use it to connect anywhere except the host HTTP proxy.
func RunWorker(args []string) (bool, int) {
	if len(args) == 0 {
		return false, 0
	}
	switch args[0] {
	case "--internal-sandbox-relay":
		if len(args) != 2 {
			return true, 2
		}
		if err := runRelay(args[1]); err != nil {
			fmt.Fprintln(os.Stderr, "sandbox relay:", err)
			return true, 1
		}
		return true, 0
	case "--internal-sandbox-exec":
		if len(args) < 4 || (args[1] != "0" && args[1] != "1") {
			return true, 2
		}
		if args[2] != "" {
			self, err := os.Executable()
			if err != nil {
				return true, 1
			}
			relay := exec.Command(self, "--internal-sandbox-relay", args[2])
			ready, err := relay.StdoutPipe()
			if err != nil {
				return true, 1
			}
			relay.Stderr = os.Stderr
			if err := relay.Start(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return true, 1
			}
			line, err := bufio.NewReader(ready).ReadString('\n')
			ready.Close()
			if err != nil || line != "ready\n" {
				relay.Process.Kill()
				relay.Wait()
				return true, 1
			}
		}
		runtime.LockOSThread()
		if err := installFilter(args[1] == "1"); err != nil {
			fmt.Fprintln(os.Stderr, "sandbox seccomp:", err)
			return true, 1
		}
		if err := unix.Exec(args[3], args[3:], os.Environ()); err != nil {
			fmt.Fprintln(os.Stderr, "sandbox exec:", err)
			return true, 126
		}
		return true, 0
	}
	return false, 0
}
func installFilter(allowBind bool) error {
	arch := uint32(unix.AUDIT_ARCH_X86_64)
	if runtime.GOARCH == "arm64" {
		arch = unix.AUDIT_ARCH_AARCH64
	}
	const load = unix.BPF_LD | unix.BPF_W | unix.BPF_ABS
	const eq = unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K
	const ret = unix.BPF_RET | unix.BPF_K
	deny := uint32(unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM))
	f := []unix.SockFilter{{Code: load, K: 4}, {Code: eq, K: arch, Jt: 1}, {Code: ret, K: unix.SECCOMP_RET_KILL_PROCESS}, {Code: load, K: 0}}
	if runtime.GOARCH == "amd64" {
		f = append(f, unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JGE | unix.BPF_K, K: 0x40000000, Jf: 1}, unix.SockFilter{Code: ret, K: unix.SECCOMP_RET_KILL_PROCESS})
	}
	for _, syscall := range []uint32{unix.SYS_PTRACE, unix.SYS_PROCESS_VM_WRITEV, unix.SYS_PROCESS_VM_READV, unix.SYS_PIDFD_GETFD, unix.SYS_IO_URING_SETUP, unix.SYS_IO_URING_REGISTER, unix.SYS_IO_URING_ENTER} {
		f = append(f, unix.SockFilter{Code: eq, K: syscall, Jf: 1}, unix.SockFilter{Code: ret, K: deny})
	}
	if !allowBind {
		f = append(f, unix.SockFilter{Code: eq, K: unix.SYS_BIND, Jf: 1}, unix.SockFilter{Code: ret, K: deny})
	}
	// Network namespaces isolate IP/netlink, but not every socket family
	// (notably host/hypervisor VSOCK). Allow only the isolated families.
	f = append(f, unix.SockFilter{Code: eq, K: unix.SYS_SOCKET, Jf: 8}, unix.SockFilter{Code: load, K: 16})
	for _, family := range []uint32{unix.AF_INET, unix.AF_INET6, unix.AF_NETLINK} {
		f = append(f, unix.SockFilter{Code: eq, K: family, Jf: 1}, unix.SockFilter{Code: ret, K: unix.SECCOMP_RET_ALLOW})
	}
	f = append(f, unix.SockFilter{Code: ret, K: deny}, unix.SockFilter{Code: ret, K: unix.SECCOMP_RET_ALLOW})
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	prog := unix.SockFprog{Len: uint16(len(f)), Filter: &f[0]}
	err := unix.Prctl(unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&prog)), 0, 0)
	runtime.KeepAlive(f)
	return err
}
func runRelay(socket string) error {
	// Same-UID workload processes must not be able to inspect this process's
	// descriptors or memory before their own seccomp filter is installed.
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:3128")
	if err != nil {
		return err
	}
	defer listener.Close()
	fmt.Fprintln(os.Stdout, "ready")
	active := make(chan struct{}, 64)
	for {
		client, err := listener.Accept()
		if err != nil {
			return err
		}
		select {
		case active <- struct{}{}:
		default:
			client.Close()
			continue
		}
		go func() {
			defer func() { <-active }()
			defer client.Close()
			upstream, err := net.DialTimeout("unix", socket, 10*time.Second)
			if err != nil {
				return
			}
			defer upstream.Close()
			deadline := time.Now().Add(10 * time.Minute)
			client.SetDeadline(deadline)
			upstream.SetDeadline(deadline)
			done := make(chan struct{})
			go func() { io.Copy(upstream, client); upstream.Close(); close(done) }()
			io.Copy(client, upstream)
			client.Close()
			<-done
		}()
	}
}
