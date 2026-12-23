package hooks

import "encoding/json"

// Input is the JSON payload written to a hook's stdin. BaseHookInput fields
// plus per-event members; zero members are omitted exactly as the TS schemas
// do (BaseHookInputSchema + <Event>HookInputSchema).
type Input struct {
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	CWD            string `json:"cwd"`
	PermissionMode string `json:"permission_mode,omitempty"`
	AgentID        string `json:"agent_id,omitempty"`
	AgentType      string `json:"agent_type,omitempty"`

	HookEventName   string `json:"hook_event_name"`
	TaskID          string `json:"task_id,omitempty"`
	TaskSubject     string `json:"task_subject,omitempty"`
	TaskDescription string `json:"task_description,omitempty"`

	// Tool events (PreToolUse/PostToolUse/PostToolUseFailure/Permission*).
	ToolName              string           `json:"tool_name,omitempty"`
	ToolInput             any              `json:"tool_input,omitempty"`
	ToolUseID             string           `json:"tool_use_id,omitempty"`
	ToolResponse          any              `json:"tool_response,omitempty"`
	Error                 string           `json:"error,omitempty"`
	IsInterrupt           bool             `json:"is_interrupt,omitempty"`
	Reason                string           `json:"reason,omitempty"`
	PermissionSuggestions []map[string]any `json:"permission_suggestions,omitempty"`

	// Notification.
	Message          string `json:"message,omitempty"`
	Title            string `json:"title,omitempty"`
	NotificationType string `json:"notification_type,omitempty"`

	// UserPromptSubmit.
	Prompt string `json:"prompt,omitempty"`

	// InstructionsLoaded (observability only).
	FilePath        string   `json:"file_path,omitempty"`
	MemoryType      string   `json:"memory_type,omitempty"`
	LoadReason      string   `json:"load_reason,omitempty"`
	Globs           []string `json:"globs,omitempty"`
	TriggerFilePath string   `json:"trigger_file_path,omitempty"`
	ParentFilePath  string   `json:"parent_file_path,omitempty"`

	// SessionStart / Setup / PreCompact / PostCompact / SessionEnd.
	Source             string `json:"source,omitempty"`
	Trigger            string `json:"trigger,omitempty"`
	Model              string `json:"model,omitempty"`
	CustomInstructions string `json:"custom_instructions,omitempty"`
	CompactSummary     string `json:"compact_summary,omitempty"`

	// Stop / SubagentStop.
	StopHookActive       *bool  `json:"stop_hook_active,omitempty"`
	LastAssistantMessage string `json:"last_assistant_message,omitempty"`
	AgentTranscriptPath  string `json:"agent_transcript_path,omitempty"`
}

func (i Input) MarshalJSON() ([]byte, error) {
	// PermissionRequest carries the correlation ID on the SDK callback
	// envelope, but its public hook input schema has no tool_use_id.
	type wire Input
	if i.HookEventName == EventPermissionRequest {
		i.ToolUseID = ""
	}
	return json.Marshal(wire(i))
}

// JSON renders the stdin payload.
func (i Input) JSON() string {
	encoded, err := json.Marshal(i)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}
