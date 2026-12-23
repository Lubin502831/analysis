// Package tools defines the tool interface and registry consumed by the
// query loop, mirroring src/Tool.ts and src/tools.ts.
package tools

import (
	"context"
	"encoding/json"
	"sort"
	"sync"

	"github.com/Huiyicc/claudecode/sdk/background"
	"github.com/Huiyicc/claudecode/sdk/instructions"
	"github.com/Huiyicc/claudecode/sdk/llm"
	"github.com/Huiyicc/claudecode/sdk/message"
	"github.com/Huiyicc/claudecode/sdk/permission"
	"github.com/Huiyicc/claudecode/sdk/plan"
	"github.com/Huiyicc/claudecode/sdk/runtimeenv"
	"github.com/Huiyicc/claudecode/sdk/sandbox"
	"github.com/Huiyicc/claudecode/sdk/storage"
	"github.com/Huiyicc/claudecode/sdk/tasks"
)

// ModelCaller abstracts the LLM client for tool-driven side queries
// (queryHaiku / queryModelWithStreaming).
type ModelCaller interface {
	CallStream(ctx context.Context, req *llm.Request) (<-chan llm.Event, <-chan error)
}

// Result is the outcome of one tool invocation (ToolResult<T> in Tool.ts).
type Result struct {
	Data any
	// RetrievedTaskID identifies a terminal TaskOutput result. Query records
	// its receipt with the message before marking the background result read.
	RetrievedTaskID string
	// ReadPaths records successfully read files for lazy instruction loading.
	ReadPaths []string
	// ContentBlocks preserves image/document results through transcript and API
	// serialization. Data remains the concise summary used by the terminal.
	ContentBlocks []message.ContentBlock
	ContextMods   []func(*Context)
	// NewMessages are appended after the tool_result message
	// (ToolResult.newMessages, e.g. Skill content injection).
	NewMessages []*message.Message
}

// SubagentRequest is one Task-tool spawn (AgentToolInput resolved).
type SubagentRequest struct {
	AgentType       string
	Prompt          string
	Model           string
	MaxTurns        int
	Description     string
	RunInBackground bool
}

// SubagentResult is the finalized sidechain outcome (AgentToolResult).
type SubagentResult struct {
	IsAsync         bool
	TaskID          string
	OutputPath      string
	AgentID         string
	AgentType       string
	Content         []string
	TotalTokens     int64
	TotalToolUseCnt int
	TotalDurationMs int64
}

// SubagentRunner executes subagent sidechains; wired by the entrypoint
// (runAgent). A nil Subagents on the Context disables the Task tool.
type SubagentRunner interface {
	// ToolDescription renders the Agent tool description from the active
	// agent definitions (getPrompt).
	ToolDescription() string
	// ValidateSubagentType resolves one subagent_type against the active
	// definitions and permission deny rules; the returned error carries the
	// TS-exact validation text.
	ValidateSubagentType(agentType string) error
	// Run returns the final report, or a task handle for a background agent.
	Run(ctx context.Context, req SubagentRequest, callCtx *CallContext) (*SubagentResult, error)
}

// SkillOutcome is one expanded skill invocation (processPromptSlashCommand
// result: prompt messages plus turn-scoped tool/model settings).
type SkillOutcome struct {
	Messages     []*message.Message
	AllowedTools []string
	Model        string
}

// SkillRunner expands Skill-tool invocations; wired by the entrypoint. A nil
// Skills on the Context disables the Skill tool.
type SkillRunner interface {
	// ToolDescription is the static Skill tool description (getPrompt).
	ToolDescription() string
	// ValidateSkill resolves a skill name; the returned error carries the
	// TS-exact validation text (validateInput).
	ValidateSkill(name string) error
	// SkillPermissionInfo reports whether the named skill exists and
	// whether it carries properties beyond the safe allowlist
	// (skillHasOnlySafeProperties).
	SkillPermissionInfo(name string) (exists bool, unsafe bool)
	// Invoke expands the skill body with arguments.
	Invoke(ctx context.Context, skill, args string, callCtx *CallContext) (*SkillOutcome, error)
}

// Tool is the interface every tool implements. Defaults live in Base so
// implementations embed it and override selectively, mirroring buildTool's
// TOOL_DEFAULTS.
type Tool interface {
	Name() string
	Aliases() []string
	// Description is the tool description sent to the API.
	Description(ctx *Context) string
	// Prompt is the tool's system-prompt section.
	Prompt(ctx *Context) string
	// InputSchema is the JSON Schema for the tool's input.
	InputSchema() json.RawMessage
	// ValidateInput rejects malformed input before permissions run.
	ValidateInput(input map[string]any) error
	// IsConcurrencySafe reports whether the call may run in parallel with
	// its neighbors.
	IsConcurrencySafe(input map[string]any) bool
	// IsReadOnly reports whether the call only reads state.
	IsReadOnly(input map[string]any) bool
	// CheckPermissions applies tool-specific rules on top of the engine.
	CheckPermissions(input map[string]any, ctx *Context) permission.Decision
	// MaxResultSizeChars caps the serialized result; results beyond it are
	// persisted externally. 0 means unbounded.
	MaxResultSizeChars() int
	// Call executes the tool.
	Call(ctx context.Context, input map[string]any, callCtx *CallContext) (*Result, error)
}

// UserInteractionTool needs an actual answer or approval on every invocation.
// A hook or an allow rule cannot supply it on the user's behalf.
type UserInteractionTool interface {
	RequiresUserInteraction() bool
}

// Base supplies the fail-closed defaults of TOOL_DEFAULTS. Tool authors
// embed it and override what they use.
type Base struct{}

func (Base) Aliases() []string                     { return nil }
func (Base) Description(*Context) string           { return "" }
func (Base) Prompt(*Context) string                { return "" }
func (Base) InputSchema() json.RawMessage          { return nil }
func (Base) ValidateInput(map[string]any) error    { return nil }
func (Base) IsConcurrencySafe(map[string]any) bool { return false }
func (Base) IsReadOnly(map[string]any) bool        { return false }
func (Base) CheckPermissions(map[string]any, *Context) permission.Decision {
	return permission.Passthrough("")
}
func (Base) MaxResultSizeChars() int { return 0 }
func (Base) Call(context.Context, map[string]any, *CallContext) (*Result, error) {
	return nil, nil
}

// Context is the per-query context threaded through tools
// (ToolUseContext.options plus ambient state).
type Context struct {
	Environment *runtimeenv.Environment
	HomeDir     string
	// Sandbox is the OS process boundary for command-like tools. A nil value
	// means sandboxing is disabled for this session.
	Sandbox *sandbox.Executor
	// FileUpdates receives transactional before/after records for Write, Edit
	// and NotebookEdit. It never observes arbitrary Bash/MCP changes.
	FileUpdates FileUpdateObserver
	// CheckpointTurn is the originating user message, inherited by agents.
	CheckpointTurn string
	IsMemoryPath   func(string) bool
	MemoryEnabled  func() bool
	MemoryUpdate   func(context.Context, string, int64, func([]byte, *storage.FileVersion) ([]byte, error)) (*storage.FileVersion, error)
	// Catalog is read only at a model-request boundary, after all tools from
	// the preceding response have joined. Each agent gets its own filtered view.
	Catalog        func(context.Context) (CatalogSnapshot, error)
	CatalogVersion uint64
	CatalogContext string
	// RequestContext bounds permission dialogs as well as tool execution.
	RequestContext context.Context
	// AskPermission belongs to the current foreground turn. Agent snapshots
	// inherit it synchronously; background agents must clear it before launch.
	AskPermission permission.AskPermissionFn
	// CWD is the session working directory.
	CWD string
	// Tools is the active tool pool.
	Tools []Tool
	// MainLoopModel is the resolved model for this query.
	MainLoopModel string
	UserContext   map[string]string
	Instructions  *instructions.State
	// Thinking selects the extended-thinking mode.
	Thinking             string
	ThinkingBudgetTokens int
	// IsNonInteractiveSession marks -p/SDK runs.
	IsNonInteractiveSession bool
	// PermissionMode is the active permission mode.
	PermissionMode string
	// Permissions is the shared permission-engine context; tools consult it
	// in CheckPermissions.
	Permissions *permission.ToolContext
	// Plan owns the main session's plan file and durable approval state.
	Plan            *plan.State
	TaskStore       *tasks.Store
	Background      *background.Manager
	TasksChanged    func(tasks.Snapshot)
	CheckTaskChange func(context.Context, string, tasks.Task) error
	// AgentID is set for subagent sidechains.
	AgentID string
	// Subagents runs Task-tool sidechains; nil disables subagent spawning.
	Subagents SubagentRunner
	// Skills expands Skill-tool invocations; nil disables the Skill tool.
	Skills SkillRunner
	// ReadFileState tracks files the model has read (Edit/Write gating).
	ReadFileState *ReadFileState
	// InProgressToolUseIDs tracks running tool calls for interruption.
	InProgressToolUseIDs *sync.Map
	// Shell carries the persistent shell state (cwd, env) between Bash
	// calls.
	Shell *ShellState
	// Model runs tool-driven side queries (WebFetch summarization,
	// WebSearch server-tool rounds); nil disables those paths.
	Model ModelCaller
	// Version is the CLI version for outbound user agents.
	Version string
	// SessionDir is the transcript directory for persisted tool results.
	SessionDir string
	// SkipWebFetchPreflight disables the WebFetch domain blocklist check
	// (settings.skipWebFetchPreflight).
	SkipWebFetchPreflight bool
	// NormalizeToolInputForAPI strips fields normalizeToolInput injected.
	NormalizeToolInputForAPI func(tool Tool, input map[string]any) map[string]any
}

type FileUpdateObserver interface {
	Update(context.Context, string, int64, func([]byte, *storage.FileVersion) ([]byte, error), string, string, string) (*storage.FileVersion, error)
}

func UpdateFile(ctx context.Context, callCtx *CallContext, path string, limit int64, update func([]byte, *storage.FileVersion) ([]byte, error)) (*storage.FileVersion, error) {
	if callCtx == nil || callCtx.Query == nil {
		return storage.UpdateFile(ctx, path, limit, update)
	}
	q := callCtx.Query
	if q.IsMemoryPath != nil && q.IsMemoryPath(path) {
		if q.MemoryUpdate != nil {
			return q.MemoryUpdate(ctx, path, limit, update)
		}
		return storage.UpdateFile(ctx, path, limit, update)
	}
	if q.FileUpdates == nil {
		return storage.UpdateFile(ctx, path, limit, update)
	}
	return q.FileUpdates.Update(ctx, path, limit, update, q.CheckpointTurn, q.AgentID, callCtx.ToolUseID)
}

type CatalogSnapshot struct {
	Version uint64
	Tools   []Tool
	Context string
}

// ShellState is the per-session persistent shell (cwd and env survive
// between Bash calls).
type ShellState struct {
	mu  sync.Mutex
	cwd string
	env map[string]string
}

func NewShellState(cwd string) *ShellState {
	return &ShellState{cwd: cwd, env: map[string]string{}}
}

// Snapshot returns the current cwd plus env overlay.
func (s *ShellState) Snapshot() (string, map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	env := make(map[string]string, len(s.env))
	for k, v := range s.env {
		env[k] = v
	}
	return s.cwd, env
}

// Update applies a new cwd and env exports parsed from the shell.
func (s *ShellState) Update(cwd string, env map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cwd != "" {
		s.cwd = cwd
	}
	for k, v := range env {
		s.env[k] = v
	}
}

// ReadFileEntry records one Read result for dedup and Edit/Write gating.
type ReadFileEntry struct {
	Version   *storage.FileVersion // raw-byte digest and file identity, when available
	Content   string
	Timestamp int64 // mtime in ms at read time
	Offset    int
	Limit     int
	HasOffset bool
	HasLimit  bool
	// IsPartialView marks transformed/filtered content, not an ordinary Read
	// line range. Such views cannot authorize Edit/Write until a real Read.
	IsPartialView bool
}

// CallContext carries per-invocation state into Tool.Call.
type CallContext struct {
	Query     *Context
	ToolUseID string
	Parent    *message.Message
	// OnProgress reports progress messages to the UI.
	OnProgress func(text string)
}

// Registry resolves tools by wire name or alias (findToolByName).
type Registry struct {
	byName map[string]Tool
}

func NewRegistry(pool []Tool) *Registry {
	r := &Registry{byName: map[string]Tool{}}
	for _, tool := range pool {
		r.byName[tool.Name()] = tool
		for _, alias := range tool.Aliases() {
			if _, exists := r.byName[alias]; !exists {
				r.byName[alias] = tool
			}
		}
	}
	return r
}

func (r *Registry) Find(name string) Tool {
	return r.byName[name]
}

// Names returns the pool's canonical tool names sorted for prompt-cache
// stability.
func Names(pool []Tool) []string {
	names := make([]string, 0, len(pool))
	for _, tool := range pool {
		names = append(names, tool.Name())
	}
	sort.Strings(names)
	return names
}

// ParseInput decodes a tool_use input JSON object; a non-object or invalid
// JSON body yields an error result the caller surfaces to the model.
func ParseInput(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 {
		return map[string]any{}, nil
	}
	var input map[string]any
	if err := json.Unmarshal(raw, &input); err != nil {
		return nil, err
	}
	if input == nil {
		input = map[string]any{}
	}
	return input, nil
}
