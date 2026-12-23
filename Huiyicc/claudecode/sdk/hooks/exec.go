package hooks

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/Huiyicc/claudecode/sdk/runtimeenv"
	"github.com/Huiyicc/claudecode/sdk/sandbox"
	shellrunner "github.com/Huiyicc/claudecode/sdk/shell"
)

const defaultTimeoutMS = 10 * 60 * 1000

// Executor runs configured hooks for one session context (the settings
// snapshot plus the session facts every input carries).
type Executor struct {
	Environment    *runtimeenv.Environment
	Config         Config
	Callbacks      *Callbacks
	DisableAll     bool
	AgentID        string
	AgentType      string
	Diagnostic     func(string)
	SessionID      string
	TranscriptPath string
	CWD            string
	ProjectDir     string
	PermissionMode string
	// CurrentPermissionMode tracks changes made by tools or session commands.
	CurrentPermissionMode func() string
	Sandbox               *sandbox.Executor
}

// Disabled reports whether hooks must not run at all
// (shouldDisableAllHooksIncludingManaged + CLAUDE_CODE_SIMPLE guard).
func (e *Executor) Disabled() bool {
	if e == nil || e.DisableAll {
		return true
	}
	if e.Environment.Get("CLAUDE_CODE_SIMPLE") != "" && e.Environment.Get("CLAUDE_CODE_SIMPLE") != "0" &&
		e.Environment.Get("CLAUDE_CODE_SIMPLE") != "false" {
		return true
	}
	return e.Config == nil && e.Callbacks == nil
}

func (e *Executor) Has(event string) bool {
	return !e.Disabled() && (e.Config.Count(event) > 0 || e.Callbacks.count(event) > 0)
}

// Execute runs every matching hook for the event sequentially and returns
// the per-hook results in configuration order (executeHooks). ctx bounds
// each subprocess alongside the per-hook timeout.
func (e *Executor) Execute(ctx context.Context, event string, input Input, timeoutOverrideMS int) []Result {
	var results []Result
	e.executeUntil(ctx, event, input, timeoutOverrideMS, func(result Result) bool {
		results = append(results, result)
		return true
	})
	return results
}

// executeUntil permits decision events to stop as soon as a hook decides.
// Other events collect every result through Execute.
func (e *Executor) executeUntil(ctx context.Context, event string, input Input, timeoutOverrideMS int, visit func(Result) bool) {
	if e.Disabled() {
		return
	}
	ctx = runtimeenv.WithContext(ctx, e.Environment)
	ctx = runtimeenv.WithWorkingDirectory(ctx, e.CWD)
	input.SessionID = e.SessionID
	input.TranscriptPath = e.TranscriptPath
	input.CWD = e.CWD
	input.AgentID, input.AgentType = e.AgentID, e.AgentType
	if input.PermissionMode == "" {
		input.PermissionMode = e.PermissionMode
		if e.CurrentPermissionMode != nil {
			input.PermissionMode = e.CurrentPermissionMode()
		}
	}
	input.HookEventName = event

	matched := e.Config.MatchingHooks(event, MatchQuery(event, input))
	matched = dedupHooks(matched)

	for _, hook := range matched {
		if ctx.Err() != nil {
			break
		}
		if !hook.Supported() {
			continue
		}
		out := runHookCommand(ctx, e, hook, input.JSON(), timeoutOverrideMS)
		if !visit(evaluate(hook, out, event)) {
			return
		}
	}
	for _, hook := range e.Callbacks.matching(event, MatchQuery(event, input)) {
		if ctx.Err() != nil {
			break
		}
		result := e.Callbacks.run(ctx, hook, input, timeoutOverrideMS)
		if e.Diagnostic != nil && result.Outcome == OutcomeNonBlockingError {
			e.Diagnostic(hook.Command + ": " + result.Output)
		}
		if !visit(result) {
			return
		}
	}
}

// dedupHooks drops repeat (shell, command, if) triples, last one winning
// (hookDedupKey semantics for settings-sourced hooks).
func dedupHooks(hooks []Hook) []Hook {
	seen := make(map[string]int, len(hooks))
	out := make([]Hook, 0, len(hooks))
	for _, hook := range hooks {
		key := hook.Shell + "\x00" + hook.Command + "\x00" + hook.If
		if idx, ok := seen[key]; ok {
			out[idx] = hook
			continue
		}
		seen[key] = len(out)
		out = append(out, hook)
	}
	return out
}

// runHookCommand spawns one hook (execCommandHook public subset): bash (Git
// Bash on Windows) or pwsh, CLAUDE_PROJECT_DIR set, JSON on stdin, bounded
// by the hook timeout.
func runHookCommand(ctx context.Context, e *Executor, hook Hook, jsonInput string, timeoutOverrideMS int) execOutput {
	command := hook.Command
	if runtime.GOOS == "windows" && hook.Shell != "powershell" &&
		hasShSuffix(command) && !strings.HasPrefix(command, "bash ") {
		command = "bash " + command
	}

	timeoutMS := hook.TimeoutMs()
	if timeoutOverrideMS > 0 && timeoutOverrideMS < timeoutMS {
		timeoutMS = timeoutOverrideMS
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMS)*time.Millisecond)
	defer cancel()

	var cmd *exec.Cmd
	if hook.Shell == "powershell" {
		pwsh, err := e.Environment.LookPath("pwsh", e.CWD)
		if err != nil {
			pwsh, err = e.Environment.LookPath("powershell", e.CWD)
			if err != nil {
				return execOutput{Stderr: "no PowerShell executable found", Status: 127}
			}
		}
		cmd = exec.CommandContext(ctx, pwsh, "-NoProfile", "-NonInteractive", "-Command", command)
	} else {
		var err error
		cmd, err = shellrunner.Command(ctx, command)
		if err != nil {
			return execOutput{Stderr: err.Error(), Status: 127}
		}
	}
	cmd.Dir = e.CWD
	cmd.Env = append(e.Environment.Environ(), "CLAUDE_PROJECT_DIR="+toHookPath(e.ProjectDir))

	cmd.Stdin = strings.NewReader(jsonInput + "\n")
	hideWindow(cmd)

	stdout, stderr, err := shellrunner.Capture(cmd, e.Sandbox)
	status := 0
	aborted := false
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded || ctx.Err() == context.Canceled {
			aborted = true
		}
		if exitErr, ok := err.(*exec.ExitError); ok {
			status = exitErr.ExitCode()
		} else {
			status = 1
		}
	}
	if errors.Is(err, shellrunner.ErrOutputLimit) {
		stderr = append(stderr, []byte("\n"+err.Error())...)
	}
	return execOutput{Stdout: string(stdout), Stderr: string(stderr), Status: status, Aborted: aborted}
}

// hasShSuffix matches .sh commands Windows cannot execute directly.
func hasShSuffix(command string) bool {
	if strings.HasSuffix(command, ".sh") {
		return true
	}
	for _, field := range strings.Fields(command) {
		if strings.HasSuffix(field, `.sh"`) || strings.HasSuffix(field, ".sh'") {
			return true
		}
	}
	return false
}

// toHookPath converts Windows paths to POSIX form for Git Bash env vars
// (windowsPathToPosixPath: C:\Users\a -> /c/Users/a).
func toHookPath(path string) string {
	if runtime.GOOS != "windows" || path == "" {
		return path
	}
	path = strings.ReplaceAll(path, `\`, `/`)
	if len(path) >= 2 && path[1] == ':' {
		drive := strings.ToLower(string(path[0]))
		return "/" + drive + path[2:]
	}
	return path
}
