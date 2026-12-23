package message

import "encoding/json"

// SDK wire messages for -p --output-format json/stream-json, mirroring
// src/entrypoints/sdk/coreSchemas.ts. Field names are part of the public
// protocol and must not change.

// SDKUserMessage is emitted for user inputs and tool results.
type SDKUserMessage struct {
	Type            string          `json:"type"`
	Message         json.RawMessage `json:"message"`
	ParentToolUseID *string         `json:"parent_tool_use_id"`
	IsSynthetic     *bool           `json:"isSynthetic,omitempty"`
	ToolUseResult   any             `json:"tool_use_result,omitempty"`
	Priority        string          `json:"priority,omitempty"`
	Timestamp       string          `json:"timestamp,omitempty"`
	SessionID       string          `json:"session_id"`
	UUID            string          `json:"uuid"`
}

// SDKAssistantMessage is emitted for each assistant API message.
type SDKAssistantMessage struct {
	Type            string     `json:"type"`
	Message         APIMessage `json:"message"`
	ParentToolUseID *string    `json:"parent_tool_use_id"`
	Error           any        `json:"error,omitempty"`
	SessionID       string     `json:"session_id"`
	UUID            string     `json:"uuid"`
}

// SDKStreamEventMessage wraps a raw streaming event when
// --include-partial-messages is set.
type SDKStreamEventMessage struct {
	Type            string          `json:"type"`
	Event           json.RawMessage `json:"event"`
	ParentToolUseID *string         `json:"parent_tool_use_id"`
	SessionID       string          `json:"session_id"`
	UUID            string          `json:"uuid"`
}

// SDKMCPServerStatus is one entry of the init message server list.
type SDKMCPServerStatus struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

// SDKPluginInfo is one entry of the init message plugin list.
type SDKPluginInfo struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Source string `json:"source,omitempty"`
}

// API key source values for the init message.
const (
	APIKeySourceUser      = "user"
	APIKeySourceProject   = "project"
	APIKeySourceOrg       = "org"
	APIKeySourceTemporary = "temporary"
	APIKeySourceOAuth     = "oauth"
)

// SDKSystemInitMessage is the first message on a stream-json session.
type SDKSystemInitMessage struct {
	Type              string               `json:"type"`
	Subtype           string               `json:"subtype"`
	Agents            []string             `json:"agents,omitempty"`
	APIKeySource      string               `json:"apiKeySource,omitempty"`
	Betas             []string             `json:"betas,omitempty"`
	ClaudeCodeVersion string               `json:"claude_code_version"`
	CWD               string               `json:"cwd"`
	Tools             []string             `json:"tools"`
	MCPServers        []SDKMCPServerStatus `json:"mcp_servers"`
	Model             string               `json:"model"`
	PermissionMode    string               `json:"permissionMode"`
	SlashCommands     []string             `json:"slash_commands"`
	OutputStyle       string               `json:"output_style"`
	Skills            []string             `json:"skills"`
	Plugins           []SDKPluginInfo      `json:"plugins"`
	FastModeState     any                  `json:"fast_mode_state,omitempty"`
	SessionID         string               `json:"session_id"`
	UUID              string               `json:"uuid"`
}

// SDKModelUsage accumulates per-model token and cost totals for the result
// message.
type SDKModelUsage struct {
	InputTokens              int64   `json:"inputTokens"`
	OutputTokens             int64   `json:"outputTokens"`
	CacheReadInputTokens     int64   `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int64   `json:"cacheCreationInputTokens"`
	WebSearchRequests        int64   `json:"webSearchRequests"`
	CostUSD                  float64 `json:"costUSD"`
	ContextWindow            int64   `json:"contextWindow"`
	MaxOutputTokens          int64   `json:"maxOutputTokens"`
}

// SDKPermissionDenial records a denied tool call for the result message.
type SDKPermissionDenial struct {
	ToolName  string         `json:"tool_name"`
	ToolUseID string         `json:"tool_use_id"`
	ToolInput map[string]any `json:"tool_input"`
}

// Result subtypes for SDKResultMessage.
const (
	ResultSuccess                = "success"
	ResultErrorExecution         = "error_during_execution"
	ResultErrorMaxTurns          = "error_max_turns"
	ResultErrorMaxBudgetUSD      = "error_max_budget_usd"
	ResultErrorStructuredRetries = "error_max_structured_output_retries"
)

// SDKResultMessage is the final message of a turn.
type SDKResultMessage struct {
	Type              string                   `json:"type"`
	Subtype           string                   `json:"subtype"`
	DurationMS        int64                    `json:"duration_ms"`
	DurationAPIMS     int64                    `json:"duration_api_ms"`
	IsError           bool                     `json:"is_error"`
	NumTurns          int                      `json:"num_turns"`
	Result            string                   `json:"result,omitempty"`
	StopReason        *string                  `json:"stop_reason"`
	TotalCostUSD      float64                  `json:"total_cost_usd"`
	Usage             Usage                    `json:"usage"`
	ModelUsage        map[string]SDKModelUsage `json:"modelUsage"`
	PermissionDenials []SDKPermissionDenial    `json:"permission_denials"`
	StructuredOutput  any                      `json:"structured_output,omitempty"`
	FastModeState     any                      `json:"fast_mode_state,omitempty"`
	Errors            []string                 `json:"errors,omitempty"`
	SessionID         string                   `json:"session_id"`
	UUID              string                   `json:"uuid"`
}

// SDKAnyMessage decodes any stream-json line by its type discriminator.
type SDKAnyMessage struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"-"`
}

func (a *SDKAnyMessage) UnmarshalJSON(data []byte) error {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return err
	}
	a.Type = head.Type
	a.Payload = data
	return nil
}
