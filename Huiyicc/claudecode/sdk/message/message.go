// Package message holds the conversation message types shared by the query
// loop, tools, session transcripts, and SDK output, mirroring
// src/types/message.ts and the Anthropic Messages API wire shapes.
package message

import (
	"encoding/json"
	"strings"
)

// collectAdditional decodes members of raw that are not in known into a map,
// so unknown fields survive JSON round-trips.
func collectAdditional(data []byte, known map[string]bool) (map[string]any, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	var additional map[string]any
	for key, value := range raw {
		if known[key] {
			continue
		}
		var v any
		if err := json.Unmarshal(value, &v); err != nil {
			return nil, err
		}
		if additional == nil {
			additional = map[string]any{}
		}
		additional[key] = v
	}
	return additional, nil
}

// mergeAdditional writes extra members into obj without overwriting known
// keys.
func mergeAdditional(obj map[string]any, additional map[string]any) {
	for key, value := range additional {
		obj[key] = value
	}
}

// Message is the transcript-level envelope. The TS original is a
// discriminated union with an open index signature; the Type field
// discriminates and unknown members survive JSON round-trips.
type Message struct {
	Type             string
	UUID             *string
	ParentUUID       *string
	Timestamp        *string
	IsMeta           *bool
	IsVirtual        *bool
	IsCompactSummary *bool
	ToolUseResult    any
	Payload          json.RawMessage
	Content          *string
	Subtype          *string
	Level            *string
	Path             *string
	Progress         json.RawMessage

	additional map[string]any
}

const (
	TypeUser        = "user"
	TypeAssistant   = "assistant"
	TypeProgress    = "progress"
	TypeSystem      = "system"
	TypeAttachment  = "attachment"
	TypeHookResult  = "hook_result"
	TypeToolSummary = "tool_use_summary"
	TypeTombstone   = "tombstone"
	TypeGrouped     = "grouped_tool_use"
)

func (m *Message) UnmarshalJSON(data []byte) error {
	var raw struct {
		Type             string          `json:"type"`
		UUID             *string         `json:"uuid"`
		ParentUUID       *string         `json:"parentUuid"`
		Timestamp        *string         `json:"timestamp"`
		IsMeta           *bool           `json:"isMeta"`
		IsVirtual        *bool           `json:"isVirtual"`
		IsCompactSummary *bool           `json:"isCompactSummary"`
		ToolUseResult    any             `json:"toolUseResult"`
		Payload          json.RawMessage `json:"message"`
		Content          *string         `json:"content"`
		Subtype          *string         `json:"subtype"`
		Level            *string         `json:"level"`
		Path             *string         `json:"path"`
		Progress         json.RawMessage `json:"progress"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	m.Type = raw.Type
	m.UUID = raw.UUID
	m.ParentUUID = raw.ParentUUID
	m.Timestamp = raw.Timestamp
	m.IsMeta = raw.IsMeta
	m.IsVirtual = raw.IsVirtual
	m.IsCompactSummary = raw.IsCompactSummary
	m.ToolUseResult = raw.ToolUseResult
	m.Payload = raw.Payload
	m.Content = raw.Content
	m.Subtype = raw.Subtype
	m.Level = raw.Level
	m.Path = raw.Path
	m.Progress = raw.Progress

	additional, err := collectAdditional(data, map[string]bool{
		"type": true, "uuid": true, "parentUuid": true, "timestamp": true,
		"isMeta": true, "isVirtual": true, "isCompactSummary": true,
		"toolUseResult": true, "message": true, "subtype": true,
		"level": true, "path": true, "progress": true, "content": true,
	})
	if err != nil {
		return err
	}
	m.additional = additional
	return nil
}

func (m Message) MarshalJSON() ([]byte, error) {
	obj := map[string]any{"type": m.Type}
	if m.UUID != nil {
		obj["uuid"] = *m.UUID
	}
	if m.ParentUUID != nil {
		obj["parentUuid"] = *m.ParentUUID
	}
	if m.Timestamp != nil {
		obj["timestamp"] = *m.Timestamp
	}
	if m.IsMeta != nil {
		obj["isMeta"] = *m.IsMeta
	}
	if m.IsVirtual != nil {
		obj["isVirtual"] = *m.IsVirtual
	}
	if m.IsCompactSummary != nil {
		obj["isCompactSummary"] = *m.IsCompactSummary
	}
	if m.ToolUseResult != nil {
		obj["toolUseResult"] = m.ToolUseResult
	}
	if len(m.Payload) > 0 {
		obj["message"] = m.Payload
	}
	if m.Content != nil {
		obj["content"] = *m.Content
	}
	if m.Subtype != nil {
		obj["subtype"] = *m.Subtype
	}
	if m.Level != nil {
		obj["level"] = *m.Level
	}
	if m.Path != nil {
		obj["path"] = *m.Path
	}
	if len(m.Progress) > 0 {
		obj["progress"] = m.Progress
	}
	mergeAdditional(obj, m.additional)
	return json.Marshal(obj)
}

// Additional returns members not covered by the typed fields.
func (m *Message) Additional() map[string]any {
	return m.additional
}

// SetAdditional stores an unrecognized member for later serialization.
func (m *Message) SetAdditional(key string, value any) {
	if m.additional == nil {
		m.additional = map[string]any{}
	}
	m.additional[key] = value
}

// AdditionalField returns one additional member.
func (m *Message) AdditionalField(key string) (any, bool) {
	v, ok := m.additional[key]
	return v, ok
}

// UserContent decodes the message payload of a user message: either the
// API shape {"role":"user","content": string|blocks} or a bare
// string/blocks value.
func (m *Message) UserContent() (ContentValue, error) {
	var cv ContentValue
	if len(m.Payload) == 0 {
		return cv, nil
	}
	var wrapper struct {
		Content ContentValue `json:"content"`
	}
	if err := json.Unmarshal(m.Payload, &wrapper); err == nil &&
		(!wrapper.Content.IsEmpty() || strings.HasPrefix(strings.TrimSpace(string(m.Payload)), `{"role"`)) {
		return wrapper.Content, nil
	}
	err := json.Unmarshal(m.Payload, &cv)
	return cv, err
}

// AssistantAPI decodes the payload of an assistant message into the API
// message shape.
func (m *Message) AssistantAPI() (*APIMessage, error) {
	if len(m.Payload) == 0 {
		return nil, nil
	}
	var api APIMessage
	if err := json.Unmarshal(m.Payload, &api); err != nil {
		return nil, err
	}
	return &api, nil
}

// SystemText returns the text payload of a system message; informational
// messages carry it in content, others in message.
func (m *Message) SystemText() string {
	if m.Content != nil {
		return *m.Content
	}
	if len(m.Payload) == 0 {
		return ""
	}
	var text string
	if err := json.Unmarshal(m.Payload, &text); err != nil {
		return ""
	}
	return text
}

// ContentValue is a content member that is either a plain string or an
// array of content blocks (user message content, tool_result content).
type ContentValue struct {
	Text   *string
	Blocks []ContentBlock
}

func (c *ContentValue) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err == nil {
		c.Text = &text
		c.Blocks = nil
		return nil
	}
	return json.Unmarshal(data, &c.Blocks)
}

func (c ContentValue) MarshalJSON() ([]byte, error) {
	if c.Text != nil {
		return json.Marshal(*c.Text)
	}
	if c.Blocks == nil {
		return []byte(`""`), nil
	}
	return json.Marshal(c.Blocks)
}

// IsEmpty reports whether the content carries no text and no blocks.
func (c ContentValue) IsEmpty() bool {
	return c.Text == nil && len(c.Blocks) == 0
}

// ContentBlock is one entry of an API message content array. The union is
// discriminated by Type; unused members stay nil.
type ContentBlock struct {
	Type         string
	Text         *string
	Thinking     *string
	Signature    *string
	ID           *string
	Name         *string
	Input        json.RawMessage
	ToolUseID    *string
	Content      *ContentValue
	IsError      *bool
	CacheControl *CacheControl

	additional map[string]any
}

const (
	BlockText             = "text"
	BlockThinking         = "thinking"
	BlockRedactedThinking = "redacted_thinking"
	BlockToolUse          = "tool_use"
	BlockToolResult       = "tool_result"
	BlockImage            = "image"
	BlockDocument         = "document"
)

func (b *ContentBlock) UnmarshalJSON(data []byte) error {
	var raw struct {
		Type         string          `json:"type"`
		Text         *string         `json:"text"`
		Thinking     *string         `json:"thinking"`
		Signature    *string         `json:"signature"`
		ID           *string         `json:"id"`
		Name         *string         `json:"name"`
		Input        json.RawMessage `json:"input"`
		ToolUseID    *string         `json:"tool_use_id"`
		Content      *ContentValue   `json:"content"`
		IsError      *bool           `json:"is_error"`
		CacheControl *CacheControl   `json:"cache_control"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	b.Type = raw.Type
	b.Text = raw.Text
	b.Thinking = raw.Thinking
	b.Signature = raw.Signature
	b.ID = raw.ID
	b.Name = raw.Name
	b.Input = raw.Input
	b.ToolUseID = raw.ToolUseID
	b.Content = raw.Content
	b.IsError = raw.IsError
	b.CacheControl = raw.CacheControl

	additional, err := collectAdditional(data, map[string]bool{
		"type": true, "text": true, "thinking": true, "signature": true,
		"id": true, "name": true, "input": true, "tool_use_id": true,
		"content": true, "is_error": true, "cache_control": true,
	})
	if err != nil {
		return err
	}
	b.additional = additional
	return nil
}

func (b ContentBlock) MarshalJSON() ([]byte, error) {
	obj := map[string]any{"type": b.Type}
	if b.Text != nil {
		obj["text"] = *b.Text
	}
	if b.Thinking != nil {
		obj["thinking"] = *b.Thinking
	}
	if b.Signature != nil {
		obj["signature"] = *b.Signature
	}
	if b.ID != nil {
		obj["id"] = *b.ID
	}
	if b.Name != nil {
		obj["name"] = *b.Name
	}
	if len(b.Input) > 0 {
		obj["input"] = b.Input
	}
	if b.ToolUseID != nil {
		obj["tool_use_id"] = *b.ToolUseID
	}
	if b.Content != nil {
		obj["content"] = b.Content
	}
	if b.IsError != nil {
		obj["is_error"] = *b.IsError
	}
	if b.CacheControl != nil {
		obj["cache_control"] = b.CacheControl
	}
	mergeAdditional(obj, b.additional)
	return json.Marshal(obj)
}

// SetAdditional stores an unrecognized member for later serialization.
func (b *ContentBlock) SetAdditional(key string, value any) {
	if b.additional == nil {
		b.additional = map[string]any{}
	}
	b.additional[key] = value
}

// Additional returns members not covered by the typed fields.
func (b *ContentBlock) Additional() map[string]any {
	return b.additional
}

// CacheControl is the prompt-caching annotation placed on cache breakpoint
// blocks.
type CacheControl struct {
	Type string `json:"type"`
}

// APIMessage is the Anthropic Messages API message stored in assistant
// transcript entries and SDK output.
type APIMessage struct {
	ID           string
	Type         string
	Role         string
	Model        string
	Content      []ContentBlock
	StopReason   *string
	StopSequence *string
	Usage        *Usage

	additional map[string]any
}

func (a *APIMessage) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID           string         `json:"id"`
		Type         string         `json:"type"`
		Role         string         `json:"role"`
		Model        string         `json:"model"`
		Content      []ContentBlock `json:"content"`
		StopReason   *string        `json:"stop_reason"`
		StopSequence *string        `json:"stop_sequence"`
		Usage        *Usage         `json:"usage"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	a.ID = raw.ID
	a.Type = raw.Type
	a.Role = raw.Role
	a.Model = raw.Model
	a.Content = raw.Content
	a.StopReason = raw.StopReason
	a.StopSequence = raw.StopSequence
	a.Usage = raw.Usage

	additional, err := collectAdditional(data, map[string]bool{
		"id": true, "type": true, "role": true, "model": true,
		"content": true, "stop_reason": true, "stop_sequence": true,
		"usage": true,
	})
	if err != nil {
		return err
	}
	a.additional = additional
	return nil
}

func (a APIMessage) MarshalJSON() ([]byte, error) {
	obj := map[string]any{}
	if a.ID != "" {
		obj["id"] = a.ID
	}
	if a.Type != "" {
		obj["type"] = a.Type
	}
	if a.Role != "" {
		obj["role"] = a.Role
	}
	if a.Model != "" {
		obj["model"] = a.Model
	}
	if len(a.Content) > 0 {
		obj["content"] = a.Content
	}
	if a.StopReason != nil {
		obj["stop_reason"] = *a.StopReason
	}
	if a.StopSequence != nil {
		obj["stop_sequence"] = *a.StopSequence
	}
	if a.Usage != nil {
		obj["usage"] = a.Usage
	}
	mergeAdditional(obj, a.additional)
	return json.Marshal(obj)
}

// Additional returns the unrecognized members preserved on this message.
func (a *APIMessage) Additional() map[string]any {
	return a.additional
}

// SetAdditional stores an unrecognized member for later serialization.
func (a *APIMessage) SetAdditional(key string, value any) {
	if a.additional == nil {
		a.additional = map[string]any{}
	}
	a.additional[key] = value
}

// Usage carries the token accounting reported by the API.
type Usage struct {
	InputTokens              int64
	OutputTokens             int64
	CacheCreationInputTokens int64
	CacheReadInputTokens     int64

	additional map[string]any
}

func (u *Usage) UnmarshalJSON(data []byte) error {
	var raw struct {
		InputTokens              int64 `json:"input_tokens"`
		OutputTokens             int64 `json:"output_tokens"`
		CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	u.InputTokens = raw.InputTokens
	u.OutputTokens = raw.OutputTokens
	u.CacheCreationInputTokens = raw.CacheCreationInputTokens
	u.CacheReadInputTokens = raw.CacheReadInputTokens

	additional, err := collectAdditional(data, map[string]bool{
		"input_tokens": true, "output_tokens": true,
		"cache_creation_input_tokens": true, "cache_read_input_tokens": true,
	})
	if err != nil {
		return err
	}
	u.additional = additional
	return nil
}

func (u Usage) MarshalJSON() ([]byte, error) {
	obj := map[string]any{}
	if u.InputTokens != 0 {
		obj["input_tokens"] = u.InputTokens
	}
	if u.OutputTokens != 0 {
		obj["output_tokens"] = u.OutputTokens
	}
	if u.CacheCreationInputTokens != 0 {
		obj["cache_creation_input_tokens"] = u.CacheCreationInputTokens
	}
	if u.CacheReadInputTokens != 0 {
		obj["cache_read_input_tokens"] = u.CacheReadInputTokens
	}
	mergeAdditional(obj, u.additional)
	return json.Marshal(obj)
}

// Add records an unrecognized usage member.
func (u *Usage) Add(key string, value any) {
	if u.additional == nil {
		u.additional = map[string]any{}
	}
	u.additional[key] = value
}

// Additional returns provider-specific usage fields, including server tool
// charges and cache TTL breakdowns.
func (u *Usage) Additional() map[string]any { return u.additional }
