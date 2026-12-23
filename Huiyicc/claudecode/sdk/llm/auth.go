package llm

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Huiyicc/claudecode/sdk/auth"
	"github.com/Huiyicc/claudecode/sdk/runtimeenv"
	shellrunner "github.com/Huiyicc/claudecode/sdk/shell"
)

// apiKeyHelperTTL matches DEFAULT_API_KEY_HELPER_TTL (5 minutes); the
// CLAUDE_CODE_API_KEY_HELPER_TTL_MS env var overrides it.
const apiKeyHelperDefaultTTL = 5 * time.Minute

const apiKeyHelperTimeout = 10 * time.Minute

// APIKeyHelper executes the settings apiKeyHelper script and caches its
// stdout with the stale-while-revalidate/epoch semantics of utils/auth.ts.
type APIKeyHelper struct {
	environment *runtimeenv.Environment
	cwd         string
	script      string
	mu          sync.Mutex
	value       string
	at          time.Time
	generation  uint64
	running     *helperRun
	lastError   error
}

type helperRun struct {
	done       chan struct{}
	cancel     context.CancelFunc
	waiters    int
	generation uint64
	value      string
	err        error
	background bool
}

func NewAPIKeyHelper(script string) *APIKeyHelper {
	return NewSessionAPIKeyHelper(script, "", nil)
}

func NewSessionAPIKeyHelper(script, cwd string, env *runtimeenv.Environment) *APIKeyHelper {
	return &APIKeyHelper{script: script, cwd: cwd, environment: env}
}

func (h *APIKeyHelper) ttl() time.Duration {
	if v := h.environment.Get("CLAUDE_CODE_API_KEY_HELPER_TTL_MS"); v != "" {
		if parsed, err := time.ParseDuration(v + "ms"); err == nil && parsed >= 0 {
			return parsed
		}
	}
	return apiKeyHelperDefaultTTL
}

// Get returns the cached key, refreshing when stale. Empty script returns
// "". A failed execution returns the error; the cache is left untouched.
func (h *APIKeyHelper) Get(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if h == nil || h.script == "" {
		return "", nil
	}
	h.mu.Lock()
	fresh := !h.at.IsZero() && time.Since(h.at) < h.ttl()
	if fresh {
		value, err := h.value, h.lastError
		if value != "" {
			err = nil
		}
		h.mu.Unlock()
		return value, err
	}
	run := h.running
	if run == nil {
		runCtx, cancel := context.WithTimeout(context.Background(), apiKeyHelperTimeout)
		run = &helperRun{done: make(chan struct{}), cancel: cancel, generation: h.generation, background: h.value != ""}
		h.running = run
		go h.refresh(runCtx, run)
	}
	if h.value != "" {
		value := h.value
		h.mu.Unlock()
		return value, nil
	}
	run.waiters++
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		run.waiters--
		if run.waiters == 0 && !run.background {
			run.cancel()
			if h.running == run {
				h.running = nil
			}
		}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-run.done:
		return run.value, run.err
	}
}

func (h *APIKeyHelper) refresh(ctx context.Context, run *helperRun) {
	defer run.cancel()
	value, err := h.execute(ctx)
	h.mu.Lock()
	defer h.mu.Unlock()
	if run.generation == h.generation && h.running == run {
		h.lastError, h.at = err, time.Now()
		if err == nil {
			h.value = value
		}
	}
	run.value, run.err = value, err
	if h.running == run {
		h.running = nil
	}
	close(run.done)
}

// Clear drops the cache; called after a 401 so the next request re-runs the
// helper.
func (h *APIKeyHelper) Clear() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.value = ""
	h.at = time.Time{}
	h.lastError = nil
	h.generation++
	if h.running != nil {
		h.running.cancel()
		h.running = nil
	}
	h.mu.Unlock()
}

func (h *APIKeyHelper) execute(ctx context.Context) (string, error) {
	runCtx, cancel := context.WithTimeout(runtimeenv.WithWorkingDirectory(runtimeenv.WithContext(ctx, h.environment), h.cwd), apiKeyHelperTimeout)
	defer cancel()
	cmd, err := shellrunner.Command(runCtx, h.script)
	if err != nil {
		return "", err
	}
	cmd.Dir, cmd.Env = h.cwd, h.environment.Environ()
	output := &helperOutput{cancel: cancel}
	cmd.Stdout, cmd.Stderr = output, io.Discard
	err = shellrunner.Run(cmd)
	if output.overflow {
		return "", fmt.Errorf("apiKeyHelper output exceeds 8192 bytes")
	}
	if runCtx.Err() == context.DeadlineExceeded {
		return "", &APIError{Message: "apiKeyHelper timed out (10 minutes)"}
	}
	if err != nil {
		if runCtx.Err() != nil {
			return "", runCtx.Err()
		}
		return "", &APIError{Message: "apiKeyHelper failed; helper output is withheld because it may contain credentials"}
	}
	value := strings.TrimSpace(output.String())
	if err := auth.ValidateSecret(auth.Bearer, value); err != nil {
		return "", fmt.Errorf("apiKeyHelper returned an invalid credential")
	}
	return value, nil
}

// Cached is the sync cache reader used for the API-key header in client.ts.
func (h *APIKeyHelper) Cached() string {
	if h == nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.value
}

type helperOutput struct {
	bytes.Buffer
	overflow bool
	cancel   context.CancelFunc
}

func (b *helperOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > auth.MaxSecretBytes+2 {
		b.overflow = true
		b.cancel()
		return len(p), nil
	}
	return b.Buffer.Write(p)
}

func isWindows() bool {
	return os.PathSeparator == '\\'
}

// APIError is the internal error type carrying HTTP status and response
// headers for retry classification.
type APIError struct {
	Message      string
	StatusCode   int
	Headers      map[string]string
	ResponseBody string
	// IsConnection marks transport-level failures (timeouts, resets), which
	// are retryable regardless of status.
	IsConnection bool
}

func (e *APIError) Error() string {
	return e.Message
}

func (e *APIError) header(name string) (string, bool) {
	if e.Headers == nil {
		return "", false
	}
	value, ok := e.Headers[name]
	return value, ok
}
