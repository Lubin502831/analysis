// Package background supervises durable, session-owned shell and agent tasks.
package background

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Huiyicc/claudecode/sdk/runtimeenv"
	"github.com/Huiyicc/claudecode/sdk/sandbox"
	"github.com/Huiyicc/claudecode/sdk/shell"
	"github.com/google/uuid"
)

const maxTasks = 128

type Usage struct {
	TotalTokens int64 `json:"total_tokens"`
	ToolUses    int   `json:"tool_uses"`
	DurationMS  int64 `json:"duration_ms"`
}

type Info struct {
	ID          string     `json:"task_id"`
	Type        string     `json:"task_type"`
	Description string     `json:"description"`
	Status      string     `json:"status"`
	OutputPath  string     `json:"output_file"`
	Output      string     `json:"output,omitempty"`
	ExitCode    *int       `json:"exitCode,omitempty"`
	Error       string     `json:"error,omitempty"`
	Truncated   bool       `json:"truncated,omitempty"`
	Retrieved   bool       `json:"retrieved,omitempty"`
	AgentID     string     `json:"agent_id,omitempty"`
	ToolUseID   string     `json:"tool_use_id,omitempty"`
	Summary     string     `json:"summary,omitempty"`
	Usage       *Usage     `json:"usage,omitempty"`
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
}

type Spec struct {
	Type, Description, AgentID, ToolUseID string
	Timeout                               time.Duration
}

type Completion struct {
	Summary  string
	Usage    *Usage
	ExitCode *int
}

// Job must return after cancellation, including joining any child goroutines.
// Its context is independent of the foreground turn, and owned by the session.
type Job func(context.Context, io.Writer) (Completion, error)

type task struct {
	info          Info
	cancel        context.CancelFunc
	done          chan struct{}
	acknowledged  bool
	stopRequested bool
}

type Manager struct {
	mu      sync.Mutex
	dir     string
	tasks   map[string]*task
	closed  bool
	err     error
	wake    chan struct{}
	sandbox *sandbox.Executor
}

func (m *Manager) SetSandbox(boundary *sandbox.Executor) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sandbox = boundary
}

// New retains the original convenience API. Open lets callers fail startup
// immediately on corrupt or inaccessible state. New exposes such errors via Err.
func New(dir string) *Manager {
	m := &Manager{dir: dir, tasks: map[string]*task{}, wake: make(chan struct{}, 1)}
	m.err = m.restore()
	return m
}

func Open(dir string) (*Manager, error) {
	m := New(dir)
	if m.err != nil {
		return nil, m.err
	}
	return m, nil
}

func (m *Manager) Start(ctx context.Context, command, cwd string, env []string, timeout time.Duration) (Info, error) {
	return m.StartShell(ctx, command, cwd, env, timeout, "")
}

func (m *Manager) StartShell(ctx context.Context, command, cwd string, env []string, timeout time.Duration, toolUseID string) (Info, error) {
	return m.StartJob(ctx, Spec{Type: "local_bash", Description: command, ToolUseID: toolUseID, Timeout: timeout}, func(runCtx context.Context, out io.Writer) (Completion, error) {
		m.mu.Lock()
		boundary := m.sandbox
		m.mu.Unlock()
		cmd, err := shell.Command(runCtx, command)
		if err != nil {
			return Completion{}, err
		}
		cmd.Dir, cmd.Env = cwd, env
		cmd.Stdout, cmd.Stderr = out, out
		err = shell.Run(cmd, boundary)
		code := 0
		if err != nil {
			code = -1
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				code = exit.ExitCode()
			}
		}
		return Completion{ExitCode: &code}, err
	})
}

func (m *Manager) StartJob(ctx context.Context, spec Spec, job Job) (Info, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Info{}, err
	}
	if m.closed {
		return Info{}, fmt.Errorf("session is closing")
	}
	if m.err != nil {
		return Info{}, m.err
	}
	if len(m.tasks) >= maxTasks {
		return Info{}, fmt.Errorf("background task limit reached (%d per session)", maxTasks)
	}
	if job == nil || (spec.Type != "local_bash" && spec.Type != "local_agent") {
		return Info{}, fmt.Errorf("invalid background task")
	}
	if len(spec.Description) > 64<<10 || len(spec.AgentID) > 256 || len(spec.ToolUseID) > 256 || spec.Timeout < 0 {
		return Info{}, fmt.Errorf("invalid background task metadata")
	}
	if err := os.MkdirAll(m.dir, 0700); err != nil {
		return Info{}, err
	}
	prefix := "bash_"
	if spec.Type == "local_agent" {
		prefix = "agent_"
	}
	id := prefix + uuid.NewString()
	path := filepath.Join(m.dir, id+".output")
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return Info{}, err
	}
	life := runtimeenv.WithContext(context.Background(), runtimeenv.FromContext(ctx))
	life = runtimeenv.WithWorkingDirectory(life, runtimeenv.WorkingDirectory(ctx))
	runCtx, cancel := context.WithCancel(life)
	if spec.Timeout > 0 {
		cancel()
		runCtx, cancel = context.WithTimeout(life, spec.Timeout)
	}
	t := &task{info: Info{ID: id, Type: spec.Type, Description: spec.Description, Status: "running", OutputPath: path, AgentID: spec.AgentID, ToolUseID: spec.ToolUseID, StartedAt: time.Now().UTC()}, cancel: cancel, done: make(chan struct{})}
	if err := m.save(t); err != nil {
		cancel()
		out.Close()
		os.Remove(path)
		return Info{}, err
	}
	m.tasks[id] = t
	m.signal()
	go m.run(t, runCtx, out, job)
	return cloneInfo(t.info), nil
}

func (m *Manager) run(t *task, ctx context.Context, out *os.File, job Job) {
	writer := &cappedWriter{out: out, remaining: 16 << 20}
	result, err := job(ctx, writer)
	err = errors.Join(err, out.Sync(), out.Close())
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	t.info.FinishedAt = &now
	t.info.Status = "completed"
	if err != nil {
		t.info.Status, t.info.Error = "failed", bounded(err.Error(), 16<<10)
	}
	if ctx.Err() == context.DeadlineExceeded {
		t.info.Status, t.info.Error = "timed_out", "task timed out"
	}
	if t.stopRequested {
		t.info.Status = "stopped"
	}
	t.info.ExitCode = result.ExitCode
	t.info.Summary = bounded(result.Summary, 16<<10)
	t.info.Usage = result.Usage
	t.info.Truncated = writer.truncated
	t.info = cloneInfo(t.info)
	if err := m.save(t); err != nil {
		m.err = fmt.Errorf("saving background task %s: %w", t.info.ID, err)
		t.info.Status = "failed"
		t.info.Error = bounded(t.info.Error+"; "+m.err.Error(), 16<<10)
	}
	t.cancel()
	close(t.done)
	m.signal()
}

func (m *Manager) Output(ctx context.Context, id string, block bool, timeout time.Duration) (Info, error) {
	m.mu.Lock()
	t := m.tasks[id]
	m.mu.Unlock()
	if t == nil {
		return Info{}, fmt.Errorf("background task %q not found in this session", id)
	}
	if block {
		wait, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		select {
		case <-t.done:
		case <-wait.Done():
		}
	}
	if err := ctx.Err(); err != nil {
		return Info{}, err
	}
	m.mu.Lock()
	info := cloneInfo(t.info)
	m.mu.Unlock()
	f, err := os.OpenInRoot(m.dir, id+".output")
	if err != nil {
		return info, err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return info, err
	}
	if !stat.Mode().IsRegular() {
		return info, fmt.Errorf("task output is not a regular file")
	}
	const limit = 64 << 10
	if stat.Size() > limit {
		_, err = f.Seek(-limit, io.SeekEnd)
		info.Truncated = true
	}
	if err != nil {
		return info, err
	}
	data, err := io.ReadAll(io.LimitReader(f, limit))
	info.Output = string(data)
	return info, err
}

func (m *Manager) Stop(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.tasks[id]
	if t == nil {
		return fmt.Errorf("background task %q not found in this session", id)
	}
	if t.info.Status == "running" {
		t.stopRequested = true
		t.cancel()
	}
	return nil
}

func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	var tasks []*task
	for _, t := range m.tasks {
		if t.info.Status == "running" {
			t.stopRequested = true
			t.cancel()
		}
		tasks = append(tasks, t)
	}
	m.mu.Unlock()
	for _, t := range tasks {
		<-t.done
	}
}

func (m *Manager) List() []Info    { return m.list(false, false) }
func (m *Manager) Pending() []Info { return m.list(true, false) }

// ContextSnapshot includes running tasks and terminal results not explicitly
// retrieved. Notification acknowledgement alone does not consume the result.
func (m *Manager) ContextSnapshot() []Info { return m.list(false, true) }

// Activity observes completion and notification state under one lock so a
// scheduler cannot exit between a task finishing and its notification arriving.
func (m *Manager) Activity() (running, pending bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.tasks {
		if t.info.Status == "running" {
			running = true
		} else if !t.acknowledged {
			pending = true
		}
	}
	return
}
func (m *Manager) list(pending, restore bool) []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	var result []Info
	for _, t := range m.tasks {
		if restore && t.info.Retrieved {
			continue
		}
		if !pending || (t.info.Status != "running" && !t.acknowledged) {
			result = append(result, cloneInfo(t.info))
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].StartedAt.Equal(result[j].StartedAt) {
			return result[i].ID < result[j].ID
		}
		return result[i].StartedAt.Before(result[j].StartedAt)
	})
	return result
}

// Ack follows durable delivery into the main transcript, never precedes it.
func (m *Manager) Ack(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.tasks[id]
	if t == nil || t.info.Status == "running" {
		return fmt.Errorf("background task %q has no terminal notification", id)
	}
	if t.acknowledged {
		return nil
	}
	t.acknowledged = true
	if err := m.save(t); err != nil {
		t.acknowledged = false
		return err
	}
	return nil
}

// MarkRetrieved follows durable delivery of a successful TaskOutput result.
// It also suppresses the separate notification. Raw Output reads, task panels,
// automatic notifications, cancellation and unfinished polls do not call it.
func (m *Manager) MarkRetrieved(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.tasks[id]
	if t == nil || t.info.Status == "running" {
		return fmt.Errorf("background task %q has no terminal result", id)
	}
	if t.info.Retrieved && t.acknowledged {
		return nil
	}
	previous, acknowledged := t.info.Retrieved, t.acknowledged
	t.info.Retrieved, t.acknowledged = true, true
	if err := m.save(t); err != nil {
		t.info.Retrieved, t.acknowledged = previous, acknowledged
		return fmt.Errorf("saving retrieved background task %s: %w", id, err)
	}
	return nil
}

func (m *Manager) Err() error { m.mu.Lock(); defer m.mu.Unlock(); return m.err }

// Wake is a coalesced hint; callers must always inspect the current state.
func (m *Manager) Wake() <-chan struct{} { return m.wake }
func (m *Manager) signal() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func cloneInfo(info Info) Info {
	if info.ExitCode != nil {
		v := *info.ExitCode
		info.ExitCode = &v
	}
	if info.Usage != nil {
		v := *info.Usage
		info.Usage = &v
	}
	if info.FinishedAt != nil {
		v := *info.FinishedAt
		info.FinishedAt = &v
	}
	return info
}

func bounded(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

// Drain excess output while bounding disk usage and preserving pipe progress.
type cappedWriter struct {
	mu        sync.Mutex
	out       io.Writer
	remaining int
	truncated bool
}

func (w *cappedWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(data)
	keep := min(n, w.remaining)
	if keep < n {
		w.truncated = true
	}
	if keep > 0 {
		written, err := w.out.Write(data[:keep])
		w.remaining -= written
		if err != nil {
			return written, err
		}
		if written != keep {
			return written, io.ErrShortWrite
		}
	}
	return n, nil
}
