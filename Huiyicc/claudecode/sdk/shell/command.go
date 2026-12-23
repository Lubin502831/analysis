// Package shell selects the platform shell consistently for tools, hooks,
// skill preprocessing and credential helpers.
package shell

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Huiyicc/claudecode/sdk/runtimeenv"
)

func Resolve(envs ...*runtimeenv.Environment) (string, error) {
	return resolve("", runtimeenv.Optional(envs...))
}

func resolve(cwd string, env *runtimeenv.Environment) (string, error) {
	if runtime.GOOS != "windows" {
		return env.LookPath("bash", cwd)
	}
	if override := env.Get("CLAUDE_CODE_GIT_BASH_PATH"); override != "" {
		if !filepath.IsAbs(override) || isWSLLauncher(override) {
			return "", fmt.Errorf("CLAUDE_CODE_GIT_BASH_PATH must be an absolute Git Bash executable path")
		}
		if info, err := os.Stat(override); err != nil || info.IsDir() {
			return "", fmt.Errorf("cannot find Git Bash at CLAUDE_CODE_GIT_BASH_PATH")
		}
		return override, nil
	}
	var candidates []string
	if git, err := env.LookPath("git", cwd); err == nil {
		dir := filepath.Dir(git)
		for i := 0; i < 3; i++ {
			candidates = append(candidates, filepath.Join(dir, "bin", "bash.exe"), filepath.Join(dir, "usr", "bin", "bash.exe"))
			dir = filepath.Dir(dir)
		}
	}
	for _, root := range []string{env.Get("ProgramFiles"), env.Get("ProgramFiles(x86)"), filepath.Join(env.Get("LOCALAPPDATA"), "Programs")} {
		if root != "" {
			candidates = append(candidates, filepath.Join(root, "Git", "bin", "bash.exe"))
		}
	}
	for _, dir := range filepath.SplitList(env.Get("PATH")) {
		if filepath.IsAbs(dir) {
			candidates = append(candidates, filepath.Join(dir, "bash.exe"))
		}
	}
	for _, candidate := range candidates {
		if !filepath.IsAbs(candidate) || isWSLLauncher(candidate) {
			continue
		}
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("Git Bash is required on Windows; install Git for Windows or set CLAUDE_CODE_GIT_BASH_PATH")
}

func isWSLLauncher(path string) bool {
	p := strings.ToLower(filepath.ToSlash(path))
	return strings.Contains(p, "/windows/system32/") || strings.Contains(p, "/windows/sysnative/") || strings.Contains(p, "/windowsapps/")
}

func Command(ctx context.Context, script string) (*exec.Cmd, error) {
	path, err := resolve(runtimeenv.WorkingDirectory(ctx), runtimeenv.FromContext(ctx))
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, "-c", script)
	cmd.Env = runtimeenv.FromContext(ctx).Environ()
	cmd.Dir = runtimeenv.WorkingDirectory(ctx)
	cmd.WaitDelay = 2 * time.Second
	configureProcess(cmd)
	return cmd, nil
}
