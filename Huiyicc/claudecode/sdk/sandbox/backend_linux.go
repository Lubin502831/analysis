//go:build linux

package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/Huiyicc/claudecode/sdk/storage"
)

func probe() (Capability, string) {
	c := Capability{Platform: "linux", Backend: "bwrap+seccomp"}
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		c.Reason = "seccomp requires amd64 or arm64"
		return c, ""
	}
	path, err := exec.LookPath("bwrap")
	if err != nil {
		c.Reason = "bubblewrap (bwrap) is not installed"
		return c, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--unshare-user", "--unshare-pid", "--unshare-net", "--ro-bind", "/", "/", "--proc", "/proc", "--dev", "/dev", "--", "/bin/true")
	if err := cmd.Run(); err != nil {
		c.Reason = "bubblewrap user/network namespace probe failed: " + err.Error()
		return c, path
	}
	c.Available = true
	return c, path
}

func literalPath(path, cwd string) (string, error) {
	if strings.ContainsAny(path, "*?[\x00") {
		return "", fmt.Errorf("sandbox paths currently require literal paths, not globs: %q", path)
	}
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, path[2:])
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	return storage.CanonicalPath(path)
}
func inside(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

func (e *Executor) apply(cmd *exec.Cmd) (cleanup func(), err error) {
	if len(cmd.ExtraFiles) > 0 {
		return nil, fmt.Errorf("sandbox refuses unclassified inherited file descriptors")
	}
	cwd := cmd.Dir
	if cwd == "" {
		cwd = e.policy.CWD
	}
	cwd, err = literalPath(cwd, e.policy.CWD)
	if err != nil {
		return nil, err
	}
	worker, err := os.Executable()
	if err != nil {
		return nil, err
	}
	worker, err = filepath.EvalSymlinks(worker)
	if err != nil {
		return nil, err
	}
	argv := []string{"--die-with-parent", "--new-session", "--unshare-user", "--unshare-pid", "--unshare-net", "--unshare-ipc", "--unshare-uts", "--cap-drop", "ALL", "--ro-bind", "/", "/", "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--tmpfs", "/run"}
	// Write roots are mounted shallow-first. Explicit denies are mounted last;
	// conflicting read/write exceptions are rejected rather than weakening deny.
	writes := append([]string{e.policy.CWD}, e.policy.WritePaths...)
	for i, p := range writes {
		writes[i], err = literalPath(p, e.policy.CWD)
		if err != nil {
			return nil, err
		}
	}
	if err := e.checkHardlinks(writes); err != nil {
		return nil, err
	}
	sort.Slice(writes, func(i, j int) bool { return len(writes[i]) < len(writes[j]) })
	for _, p := range writes {
		if p == "/" || p == "/proc" || p == "/dev" || p == "/run" {
			return nil, fmt.Errorf("unsafe sandbox write root %s", p)
		}
		if info, err := os.Stat(p); err != nil || !info.IsDir() {
			return nil, fmt.Errorf("sandbox write root must be an existing directory: %s", p)
		}
		argv = append(argv, "--bind", p, p)
	}
	for _, p := range e.policy.ReadPaths {
		p, err = literalPath(p, e.policy.CWD)
		if err != nil {
			return nil, err
		}
		if _, err = os.Stat(p); err != nil {
			return nil, err
		}
		argv = append(argv, "--ro-bind", p, p)
	}
	for _, p := range e.policy.DenyWrite {
		p, err = literalPath(p, e.policy.CWD)
		if err != nil {
			return nil, err
		}
		if _, err = os.Stat(p); err != nil {
			return nil, fmt.Errorf("cannot enforce sandbox denyWrite %s: %w", p, err)
		}
		argv = append(argv, "--ro-bind", p, p)
	}
	for _, p := range e.policy.DenyRead {
		p, err = literalPath(p, e.policy.CWD)
		if err != nil {
			return nil, err
		}
		if p == "/" || inside(cwd, p) {
			return nil, fmt.Errorf("sandbox denyRead masks the working directory: %s", p)
		}
		info, err := os.Stat(p)
		if err != nil {
			return nil, fmt.Errorf("cannot enforce sandbox denyRead %s: %w", p, err)
		}
		if info.IsDir() {
			argv = append(argv, "--tmpfs", p, "--remount-ro", p)
		} else {
			argv = append(argv, "--ro-bind", "/dev/null", p)
		}
	}
	// Protect executable code used for the second-stage boundary. /run is a
	// private tmpfs, so creating this mount never creates a host placeholder.
	argv = append(argv, "--ro-bind", worker, "/run/claude-worker")
	cleanups := []func(){}
	cleanup = func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	}
	defer func() {
		if err != nil {
			cleanup()
		}
	}()
	proxySocket := ""
	cmd.Env = filterEnv(cmd.Env, e.policy.Environment)
	if len(e.policy.AllowedDomains) > 0 {
		dir, makeErr := os.MkdirTemp("", "claude-proxy-*")
		if makeErr != nil {
			return cleanup, makeErr
		}
		cleanups = append(cleanups, func() { os.RemoveAll(dir) })
		hostSocket := filepath.Join(dir, "proxy.sock")
		stop, startErr := e.startProxy("unix", hostSocket)
		if startErr != nil {
			return cleanup, startErr
		}
		cleanups = append(cleanups, stop)
		proxySocket = "/run/claude-proxy.sock"
		argv = append(argv, "--ro-bind", hostSocket, proxySocket)
		cmd.Env = append(cmd.Env, "HTTP_PROXY=http://127.0.0.1:3128", "HTTPS_PROXY=http://127.0.0.1:3128", "http_proxy=http://127.0.0.1:3128", "https_proxy=http://127.0.0.1:3128", "NO_PROXY=", "no_proxy=")
	}
	bind := "0"
	if e.policy.AllowLocalBinding {
		bind = "1"
	}
	argv = append(argv, "--chdir", cwd, "--", "/run/claude-worker", "--internal-sandbox-exec", bind, proxySocket, cmd.Path)
	argv = append(argv, cmd.Args[1:]...)
	cmd.Path = e.backend
	cmd.Args = append([]string{e.backend}, argv...)
	cmd.Dir = cwd
	return cleanup, nil
}

// A bind mount masks paths, not other pre-existing names for the same inode.
// Refuse protected hardlinks and write roots containing aliases outside their
// allowed tree. Cross-mount hardlinks created by the workload fail with EXDEV.
func (e *Executor) checkHardlinks(roots []string) error {
	type identity struct{ dev, ino uint64 }
	type aliases struct {
		want, seen uint64
		path       string
	}
	links := map[identity]aliases{}
	visited := map[string]bool{}
	count := 0
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return fmt.Errorf("sandbox cannot inspect writable tree %s: %w", path, err)
			}
			if visited[path] {
				if entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			visited[path] = true
			count++
			if count > 1000000 {
				return fmt.Errorf("sandbox writable tree exceeds one million entries")
			}
			if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return nil
			}
			stat, ok := info.Sys().(*syscall.Stat_t)
			if !ok {
				return fmt.Errorf("sandbox cannot inspect file link count")
			}
			if stat.Nlink > 1 && e.CheckPath(path, true) == nil {
				key := identity{uint64(stat.Dev), stat.Ino}
				v := links[key]
				v.want = uint64(stat.Nlink)
				v.seen++
				v.path = path
				links[key] = v
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	for _, v := range links {
		if v.want != v.seen {
			return fmt.Errorf("sandbox cannot isolate a hardlink outside the writable tree: %s", v.path)
		}
	}
	for _, root := range e.policy.DenyRead {
		root, err := literalPath(root, e.policy.CWD)
		if err != nil {
			return err
		}
		if err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			count++
			if count > 1000000 {
				return fmt.Errorf("sandbox protected tree exceeds inspection limit")
			}
			if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if stat, ok := info.Sys().(*syscall.Stat_t); ok && info.Mode().IsRegular() && stat.Nlink > 1 {
				return fmt.Errorf("sandbox denyRead has a hardlink alias: %s", path)
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}
