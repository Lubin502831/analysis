package message

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Canonical text constants (src/utils/messages.ts, src/constants/messages.ts).
const (
	NoContentMessage               = "(no content)"
	SyntheticModel                 = "<synthetic>"
	InterruptMessage               = "[Request interrupted by user]"
	InterruptMessageForToolUse     = "[Request interrupted by user for tool use]"
	CancelMessage                  = "The user doesn't want to take this action right now. STOP what you are doing and wait for the user to tell you how to proceed."
	RejectMessage                  = "The user doesn't want to proceed with this tool use. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). STOP what you are doing and wait for the user to tell you how to proceed."
	NoResponseRequested            = "No response requested."
	SyntheticToolResultPlaceholder = "[Tool result missing due to internal error]"
)

// DenialWorkaroundGuidance is appended to permission-denial tool results.
const DenialWorkaroundGuidance = "IMPORTANT: You *may* attempt to accomplish this action using other tools that might naturally be used to accomplish this goal, " +
	"e.g. using head instead of cat. But you *should not* attempt to work around this denial in malicious ways, " +
	"e.g. do not use your ability to run tests to execute non-test actions. " +
	"You should only try to work around this restriction in reasonable ways that do not attempt to bypass the intent behind this denial. " +
	"If you believe this capability is essential to complete the user's request, STOP and explain to the user " +
	"what you were trying to do and why you need this permission. Let the user decide how to proceed."

// AutoRejectMessage builds the tool_result text for a denied tool call.
func AutoRejectMessage(toolName string) string {
	return "Permission to use " + toolName + " has been denied. " + DenialWorkaroundGuidance
}

// UserMessageOptions carries the optional members of CreateUserMessage.
type UserMessageOptions struct {
	IsMeta                    bool
	IsVisibleInTranscriptOnly bool
	IsVirtual                 bool
	IsCompactSummary          bool
	ToolUseResult             any
	UUID                      string
	Timestamp                 string
	SourceToolAssistantUUID   string
}

// CreateUserMessage builds a user message with a generated uuid and
// timestamp; empty content is replaced with NoContentMessage.
func CreateUserMessage(content any, opts *UserMessageOptions) (*Message, error) {
	if opts == nil {
		opts = &UserMessageOptions{}
	}
	var payload json.RawMessage
	switch value := content.(type) {
	case nil:
		payload = json.RawMessage(jsonString(NoContentMessage))
	case string:
		if value == "" {
			payload = json.RawMessage(jsonString(NoContentMessage))
		} else {
			payload = json.RawMessage(jsonString(value))
		}
	case ContentValue:
		if value.IsEmpty() {
			payload = json.RawMessage(jsonString(NoContentMessage))
		} else {
			encoded, err := value.MarshalJSON()
			if err != nil {
				return nil, err
			}
			payload = encoded
		}
	case []ContentBlock:
		if len(value) == 0 {
			payload = json.RawMessage(jsonString(NoContentMessage))
		} else {
			encoded, err := json.Marshal(value)
			if err != nil {
				return nil, err
			}
			payload = encoded
		}
	default:
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		payload = encoded
	}

	id := opts.UUID
	if id == "" {
		id = uuid.NewString()
	}
	ts := opts.Timestamp
	if ts == "" {
		ts = time.Now().UTC().Format(time.RFC3339Nano)
	}
	msg := &Message{
		Type:      TypeUser,
		UUID:      &id,
		Timestamp: &ts,
		Payload:   json.RawMessage(`{"role":"user","content":` + string(payload) + `}`),
	}
	if opts.IsMeta {
		v := true
		msg.IsMeta = &v
	}
	if opts.IsVisibleInTranscriptOnly {
		msg.SetAdditional("isVisibleInTranscriptOnly", true)
	}
	if opts.IsVirtual {
		v := true
		msg.IsVirtual = &v
	}
	if opts.IsCompactSummary {
		v := true
		msg.IsCompactSummary = &v
	}
	if opts.ToolUseResult != nil {
		msg.ToolUseResult = opts.ToolUseResult
	}
	if opts.SourceToolAssistantUUID != "" {
		msg.SetAdditional("sourceToolAssistantUUID", opts.SourceToolAssistantUUID)
	}
	return msg, nil
}

// CreateAssistantAPIErrorMessage builds a synthetic assistant error message
// (SYNTHETIC_MODEL, zero usage).
func CreateAssistantAPIErrorMessage(content string) (*Message, error) {
	if content == "" {
		content = NoContentMessage
	}
	text := content
	now := time.Now().UTC().Format(time.RFC3339Nano)
	id := uuid.NewString()
	msg := &Message{
		Type:      TypeAssistant,
		UUID:      &id,
		Timestamp: &now,
		Payload: json.RawMessage(`{"role":"assistant","model":"` + SyntheticModel + `","content":[{"type":"text","text":` +
			jsonString(text) + `}],"usage":{"input_tokens":0,"output_tokens":0,"cache_creation_input_tokens":0,"cache_read_input_tokens":0}}`),
	}
	msg.SetAdditional("isApiErrorMessage", true)
	return msg, nil
}

// CreateSystemMessage builds an informational system message.
func CreateSystemMessage(content string, level string) (*Message, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	id := uuid.NewString()
	subtype := "informational"
	isMeta := false
	text := content
	return &Message{
		Type:      TypeSystem,
		UUID:      &id,
		Timestamp: &now,
		Subtype:   &subtype,
		Level:     &level,
		Content:   &text,
		IsMeta:    &isMeta,
	}, nil
}

// CreateLocalCommandMessage records local-command transcript entries
// (createCommandInputMessage: system/local_command).
func CreateLocalCommandMessage(content string) *Message {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	id := uuid.NewString()
	subtype := "local_command"
	level := "info"
	isMeta := false
	text := content
	return &Message{
		Type:      TypeSystem,
		UUID:      &id,
		Timestamp: &now,
		Subtype:   &subtype,
		Level:     &level,
		Content:   &text,
		IsMeta:    &isMeta,
	}
}

// CreateSystemAPIErrorMessage builds the scheduled-retry notification
// (createSystemAPIErrorMessage); the retry fields ride as additional
// members for the api_retry SDK event.
func CreateSystemAPIErrorMessage(content string, level string, retryInMS int, retryAttempt int, maxRetries int, errorStatus int, errorMessage string) (*Message, error) {
	msg, err := CreateSystemMessage(content, level)
	if err != nil {
		return nil, err
	}
	subtype := "api_error"
	msg.Subtype = &subtype
	msg.SetAdditional("retryInMs", retryInMS)
	msg.SetAdditional("retryAttempt", retryAttempt)
	msg.SetAdditional("maxRetries", maxRetries)
	msg.SetAdditional("errorStatus", errorStatus)
	msg.SetAdditional("errorMessage", errorMessage)
	return msg, nil
}

// CreateUserInterruptionMessage builds the synthetic interruption user
// message emitted on aborts.
func CreateUserInterruptionMessage(toolUse bool) (*Message, error) {
	content := InterruptMessage
	if toolUse {
		content = InterruptMessageForToolUse
	}
	return CreateUserMessage([]ContentBlock{{Type: BlockText, Text: &content}}, nil)
}

// IsSyntheticAPIErrorMessage reports whether the message is a synthetic
// assistant error (never sent to the API).
func (m *Message) IsSyntheticAPIErrorMessage() bool {
	if m.Type != TypeAssistant {
		return false
	}
	flag, ok := m.Additional()["isApiErrorMessage"].(bool)
	if !ok || !flag {
		return false
	}
	api, err := m.AssistantAPI()
	return err == nil && api != nil && api.Model == SyntheticModel
}

// APIMessageID returns the API response id of an assistant message, or "".
func (m *Message) APIMessageID() string {
	api, err := m.AssistantAPI()
	if err != nil || api == nil {
		return ""
	}
	return api.ID
}

func jsonString(s string) string {
	encoded, _ := json.Marshal(s)
	return string(encoded)
}

// ToolResultBlock builds a tool_result content block for a call output.
func ToolResultBlock(toolUseID string, text string, isError bool) ContentBlock {
	content := ContentValue{Text: &text}
	block := ContentBlock{
		Type:      BlockToolResult,
		ToolUseID: &toolUseID,
		Content:   &content,
	}
	if isError {
		v := true
		block.IsError = &v
	}
	return block
}
