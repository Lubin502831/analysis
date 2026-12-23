package message

import (
	"encoding/json"
	"strings"
)

// NormalizeMessagesForAPI converts the transcript message list into the
// user/assistant alternation the Messages API requires, mirroring
// src/utils/messages.ts normalizeMessagesForAPI (external-build path:
// beta-gated steps like tool_reference handling are not ported).
func NormalizeMessagesForAPI(messages []Message, toolNames map[string]bool) []Message {
	reordered := reorderAttachmentsForAPI(RemoveTombstoned(messages))

	var result []Message
	for i := range reordered {
		msg := reordered[i]
		if (msg.Type == TypeUser || msg.Type == TypeAssistant) && msg.IsVirtual != nil && *msg.IsVirtual {
			continue
		}
		if msg.IsSyntheticAPIErrorMessage() {
			continue
		}
		switch msg.Type {
		case TypeSystem:
			if msg.Subtype == nil || *msg.Subtype != "local_command" {
				continue
			}
			user, err := CreateUserMessage(msg.SystemText(), &UserMessageOptions{
				UUID: derefString(msg.UUID), Timestamp: derefString(msg.Timestamp),
			})
			if err != nil {
				continue
			}
			appendOrMergeUser(&result, user)

		case TypeUser:
			clone := cloneUserMessage(&msg)
			appendOrMergeUser(&result, &clone)

		case TypeAssistant:
			normalized := cloneAssistantMessage(&msg)
			// Tool inputs pass through unchanged; canonical tool names and
			// API-side field stripping arrive with the tool layer.
			mergeAssistantByID(&result, &normalized)

		case TypeAttachment:
			user, err := attachmentAsUserMessage(&msg)
			if err != nil || user == nil {
				continue
			}
			appendOrMergeUser(&result, user)
		}
	}

	result = filterOrphanedThinkingOnlyMessages(result)
	result = filterTrailingThinkingFromLastAssistant(result)
	result = filterWhitespaceOnlyAssistantMessages(result)
	result = ensureNonEmptyAssistantContent(result)
	result = sanitizeErrorToolResultContent(result)
	return result
}

// RemoveTombstoned applies the TS retry tombstone to durable transcripts too.
// A retry may have emitted a complete block before the stream failed. Its
// envelope must not become an orphaned tool_use on the next turn or resume.
func RemoveTombstoned(messages []Message) []Message {
	deleted := map[string]bool{}
	for _, msg := range messages {
		if msg.Type != TypeTombstone {
			continue
		}
		var target Message
		if json.Unmarshal(msg.Payload, &target) == nil && target.UUID != nil {
			deleted[*target.UUID] = true
		}
		if id, ok := msg.Additional()["targetUUID"].(string); ok {
			deleted[id] = true
		}
	}
	out := make([]Message, 0, len(messages))
	for _, msg := range messages {
		if msg.Type == TypeTombstone || msg.Type == TypeAssistant && msg.UUID != nil && deleted[*msg.UUID] {
			continue
		}
		out = append(out, msg)
	}
	return out
}

// reorderAttachmentsForAPI bubbles attachment messages up (towards older
// messages) until they pass an assistant message or a tool_result user
// message.
func reorderAttachmentsForAPI(messages []Message) []Message {
	var result []Message
	var pending []Message

	for i := len(messages) - 1; i >= 0; i-- {
		msg := messages[i]
		if msg.Type == TypeAttachment {
			pending = append(pending, msg)
			continue
		}
		isStoppingPoint := msg.Type == TypeAssistant || isToolResultMessage(&msg)
		if isStoppingPoint && len(pending) > 0 {
			result = append(result, pending...)
			pending = nil
			result = append(result, msg)
			continue
		}
		result = append(result, msg)
	}
	result = append(result, pending...)

	for i, j := 0, len(result)-1; i < j; i, j = i+1, j-1 {
		result[i], result[j] = result[j], result[i]
	}
	return result
}

// isThinkingBlock matches thinking and redacted_thinking blocks
// (messages.ts isThinkingBlock).
func isThinkingBlock(block ContentBlock) bool {
	return block.Type == BlockThinking || block.Type == "redacted_thinking"
}

func isToolResultMessage(msg *Message) bool {
	if msg.Type != TypeUser {
		return false
	}
	content, err := msg.UserContent()
	if err != nil {
		return false
	}
	// The reorder stopping point requires the tool_result as the first
	// block (messages.ts checks content[0]).
	if len(content.Blocks) == 0 || content.Blocks[0].Type != BlockToolResult {
		return false
	}
	return true
}

// appendOrMergeUser appends a user message, merging with the previous user
// message when one is last (the API requires alternating roles).
func appendOrMergeUser(result *[]Message, user *Message) {
	if len(*result) > 0 && (*result)[len(*result)-1].Type == TypeUser {
		last := &(*result)[len(*result)-1]
		*last = mergeUserMessages(last, user)
		return
	}
	*result = append(*result, *user)
}

// mergeUserMessages concatenates two user messages, hoisting tool_result
// blocks to the front and joining text blocks with a newline seam.
func mergeUserMessages(a *Message, b *Message) Message {
	merged := *a
	aContent := normalizeUserContentToBlocks(a)
	bContent := normalizeUserContentToBlocks(b)
	blocks := joinTextAtSeam(aContent, bContent)
	blocks = hoistToolResults(blocks)

	encoded, err := json.Marshal(blocks)
	if err == nil {
		merged.Payload = json.RawMessage(`{"role":"user","content":` + string(encoded) + `}`)
	}
	if a.IsMeta != nil && *a.IsMeta && b.UUID != nil {
		merged.UUID = b.UUID
	}
	return merged
}

func normalizeUserContentToBlocks(m *Message) []ContentBlock {
	content, err := m.UserContent()
	if err != nil {
		return nil
	}
	if content.Text != nil {
		return []ContentBlock{{Type: BlockText, Text: content.Text}}
	}
	return content.Blocks
}

// hoistToolResults moves tool_result blocks to the front of the content
// array ("tool result must follow tool use" ordering).
func hoistToolResults(content []ContentBlock) []ContentBlock {
	var toolResults, others []ContentBlock
	for _, block := range content {
		if block.Type == BlockToolResult {
			toolResults = append(toolResults, block)
		} else {
			others = append(others, block)
		}
	}
	if len(toolResults) == 0 {
		return others
	}
	return append(toolResults, others...)
}

// joinTextAtSeam appends a newline to a's last text block when both seams
// are text, preventing words from fusing.
func joinTextAtSeam(a []ContentBlock, b []ContentBlock) []ContentBlock {
	if len(a) == 0 || len(b) == 0 {
		return append(append([]ContentBlock{}, a...), b...)
	}
	lastA, firstB := a[len(a)-1], b[0]
	if lastA.Type == BlockText && firstB.Type == BlockText && lastA.Text != nil && firstB.Text != nil {
		joined := *lastA.Text + "\n"
		out := make([]ContentBlock, 0, len(a)+len(b))
		out = append(out, a[:len(a)-1]...)
		out = append(out, ContentBlock{Type: BlockText, Text: &joined})
		out = append(out, b...)
		return out
	}
	return append(append([]ContentBlock{}, a...), b...)
}

// mergeAssistantByID merges a streaming-split assistant message into the
// earlier message with the same API response id.
func mergeAssistantByID(result *[]Message, assistant *Message) {
	id := assistant.APIMessageID()
	if id != "" {
		for i := len(*result) - 1; i >= 0; i-- {
			candidate := &(*result)[i]
			if candidate.Type != TypeAssistant && !isToolResultMessage(candidate) {
				break
			}
			if candidate.Type == TypeAssistant {
				if candidate.APIMessageID() == id {
					merged, err := mergeAssistantMessages(candidate, assistant)
					if err == nil {
						(*result)[i] = merged
						return
					}
					break
				}
			}
		}
	}
	*result = append(*result, *assistant)
}

func mergeAssistantMessages(a *Message, b *Message) (Message, error) {
	apiA, errA := a.AssistantAPI()
	apiB, errB := b.AssistantAPI()
	if errA != nil || errB != nil || apiA == nil || apiB == nil {
		return *a, errA
	}
	merged := *a
	mergedAPI := *apiA
	mergedAPI.Content = append(append([]ContentBlock{}, apiA.Content...), apiB.Content...)
	encoded, err := mergedAPI.MarshalJSON()
	if err != nil {
		return *a, err
	}
	merged.Payload = encoded
	return merged, nil
}

// attachmentAsUserMessage renders an attachment message as the user text
// the API sees. Hook attachments render their documented texts; everything
// else falls back to the raw payload wrapped in a system reminder.
func attachmentAsUserMessage(msg *Message) (*Message, error) {
	raw, _ := json.Marshal(msg.Additional()["attachment"])
	var hook struct {
		Type          string `json:"type"`
		HookName      string `json:"hookName"`
		HookEvent     string `json:"hookEvent"`
		Content       any    `json:"content"`
		BlockingError *struct {
			BlockingError string `json:"blockingError"`
			Command       string `json:"command"`
		} `json:"blockingError"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &hook); err == nil {
		switch hook.Type {
		case "hook_blocking_error":
			if hook.BlockingError != nil {
				text := "<system-reminder>\n" + hook.HookName +
					` hook blocking error from command: "` + hook.BlockingError.Command +
					`": ` + hook.BlockingError.BlockingError + "\n</system-reminder>"
				return CreateUserMessage([]ContentBlock{{Type: BlockText, Text: &text}}, nil)
			}
		case "hook_success":
			// Only session-scoped events surface their stdout; tool-event
			// success output stays internal, and empty content (JSON-output
			// hooks) suppresses the message entirely.
			if hook.HookEvent != "SessionStart" && hook.HookEvent != "UserPromptSubmit" {
				return nil, nil
			}
			if contentText(hook.Content) == "" {
				return nil, nil
			}
			text := "<system-reminder>\n" + hook.HookName + " hook success: " + contentText(hook.Content) + "\n</system-reminder>"
			return CreateUserMessage([]ContentBlock{{Type: BlockText, Text: &text}}, nil)
		case "hook_additional_context":
			joined := contentText(hook.Content)
			if joined == "" {
				return nil, nil
			}
			text := "<system-reminder>\n" + hook.HookName + " hook additional context: " + joined + "\n</system-reminder>"
			return CreateUserMessage([]ContentBlock{{Type: BlockText, Text: &text}}, nil)
		case "hook_stopped_continuation":
			text := "<system-reminder>\n" + hook.HookName + " hook stopped continuation: " + hook.Message + "\n</system-reminder>"
			return CreateUserMessage([]ContentBlock{{Type: BlockText, Text: &text}}, nil)
		case "hook_non_blocking_error", "hook_cancelled", "hook_permission_decision":
			return nil, nil
		}
	}
	text := "<system-reminder>\n" + string(raw) + "\n</system-reminder>"
	return CreateUserMessage([]ContentBlock{{Type: BlockText, Text: &text}}, nil)
}

// contentText renders a hook attachment content member (string or string
// list joined by newlines).
func contentText(content any) string {
	switch value := content.(type) {
	case string:
		return value
	case []any:
		parts := make([]string, 0, len(value))
		for _, item := range value {
			if s, ok := item.(string); ok {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

// FilterOrphanedThinking exposes the orphaned-thinking filter for session
// replay.
func FilterOrphanedThinking(messages []Message) []Message {
	return filterOrphanedThinkingOnlyMessages(messages)
}

// FilterWhitespaceOnly exposes the whitespace-only-assistant filter for
// session replay.
func FilterWhitespaceOnly(messages []Message) []Message {
	return filterWhitespaceOnlyAssistantMessages(messages)
}

func filterOrphanedThinkingOnlyMessages(messages []Message) []Message {
	idsWithContent := map[string]bool{}
	for i := range messages {
		msg := &messages[i]
		if msg.Type != TypeAssistant {
			continue
		}
		api, err := msg.AssistantAPI()
		if err != nil || api == nil {
			continue
		}
		for _, block := range api.Content {
			if !isThinkingBlock(block) {
				idsWithContent[api.ID] = true
				break
			}
		}
	}

	var out []Message
	for i := range messages {
		msg := messages[i]
		if msg.Type != TypeAssistant {
			out = append(out, msg)
			continue
		}
		api, err := msg.AssistantAPI()
		if err != nil || api == nil || len(api.Content) == 0 {
			out = append(out, msg)
			continue
		}
		allThinking := true
		for _, block := range api.Content {
			if !isThinkingBlock(block) {
				allThinking = false
				break
			}
		}
		if allThinking && api.ID != "" && !idsWithContent[api.ID] {
			continue
		}
		out = append(out, msg)
	}
	return out
}

func filterTrailingThinkingFromLastAssistant(messages []Message) []Message {
	if len(messages) == 0 {
		return messages
	}
	last := &messages[len(messages)-1]
	if last.Type != TypeAssistant {
		return messages
	}
	api, err := last.AssistantAPI()
	if err != nil || api == nil || len(api.Content) == 0 {
		return messages
	}
	if !isThinkingBlock(api.Content[len(api.Content)-1]) {
		return messages
	}
	lastValid := len(api.Content) - 1
	for lastValid >= 0 && isThinkingBlock(api.Content[lastValid]) {
		lastValid--
	}
	if lastValid < 0 {
		placeholder := "[No message content]"
		api.Content = []ContentBlock{{Type: BlockText, Text: &placeholder}}
	} else {
		api.Content = api.Content[:lastValid+1]
	}
	encoded, err := api.MarshalJSON()
	if err != nil {
		return messages
	}
	last.Payload = encoded
	return messages
}

func filterWhitespaceOnlyAssistantMessages(messages []Message) []Message {
	var filtered []Message
	changed := false
	for i := range messages {
		msg := messages[i]
		if msg.Type != TypeAssistant {
			filtered = append(filtered, msg)
			continue
		}
		api, err := msg.AssistantAPI()
		if err != nil || api == nil || len(api.Content) == 0 {
			filtered = append(filtered, msg)
			continue
		}
		whitespaceOnly := len(api.Content) > 0
		for _, block := range api.Content {
			if block.Type != BlockText {
				whitespaceOnly = false
				break
			}
			if block.Text != nil && trimSpace(*block.Text) != "" {
				whitespaceOnly = false
				break
			}
		}
		if whitespaceOnly {
			changed = true
			continue
		}
		filtered = append(filtered, msg)
	}
	if !changed {
		return messages
	}

	var merged []Message
	for i := range filtered {
		msg := filtered[i]
		if msg.Type == TypeUser && len(merged) > 0 && merged[len(merged)-1].Type == TypeUser {
			last := &merged[len(merged)-1]
			*last = mergeUserMessages(last, &msg)
			continue
		}
		merged = append(merged, msg)
	}
	return merged
}

func ensureNonEmptyAssistantContent(messages []Message) []Message {
	for i := range messages {
		if messages[i].Type != TypeAssistant || i == len(messages)-1 {
			continue
		}
		msg := &messages[i]
		api, err := msg.AssistantAPI()
		if err != nil || api == nil || len(api.Content) != 0 {
			continue
		}
		placeholder := NoContentMessage
		api.Content = []ContentBlock{{Type: BlockText, Text: &placeholder}}
		if encoded, err := api.MarshalJSON(); err == nil {
			msg.Payload = encoded
		}
	}
	return messages
}

// sanitizeErrorToolResultContent reduces is_error tool_result content to
// text blocks only; image/document content in failed results is rejected by
// the API.
func sanitizeErrorToolResultContent(messages []Message) []Message {
	for i := range messages {
		msg := &messages[i]
		if msg.Type != TypeUser {
			continue
		}
		content, err := msg.UserContent()
		if err != nil || content.Blocks == nil {
			continue
		}
		changed := false
		blocks := make([]ContentBlock, len(content.Blocks))
		copy(blocks, content.Blocks)
		for j := range blocks {
			block := &blocks[j]
			if block.Type != BlockToolResult || block.IsError == nil || !*block.IsError || block.Content == nil {
				continue
			}
			if block.Content.Text != nil || len(block.Content.Blocks) == 0 {
				continue
			}
			allText := true
			var texts []string
			for _, inner := range block.Content.Blocks {
				if inner.Type != BlockText {
					allText = false
					break
				}
				if inner.Text != nil {
					texts = append(texts, *inner.Text)
				}
			}
			if allText {
				continue
			}
			changed = true
			joined := ""
			for k, text := range texts {
				if k > 0 {
					joined += "\n\n"
				}
				joined += text
			}
			if len(texts) == 0 {
				block.Content = &ContentValue{Blocks: []ContentBlock{}}
			} else {
				block.Content = &ContentValue{Blocks: []ContentBlock{{Type: BlockText, Text: &joined}}}
			}
		}
		if !changed {
			continue
		}
		encoded, err := json.Marshal(ContentValue{Blocks: blocks})
		if err != nil {
			continue
		}
		msg.Payload = json.RawMessage(`{"role":"user","content":` + string(encoded) + `}`)
	}
	return messages
}

func cloneUserMessage(msg *Message) Message {
	clone := *msg
	if clone.additional != nil {
		clone.additional = make(map[string]any, len(clone.additional))
		for k, v := range clone.additional {
			clone.additional[k] = v
		}
	}
	return clone
}

func cloneAssistantMessage(msg *Message) Message {
	return cloneUserMessage(msg)
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func trimSpace(s string) string {
	start := 0
	for start < len(s) && isSpace(s[start]) {
		start++
	}
	end := len(s)
	for end > start && isSpace(s[end-1]) {
		end--
	}
	return s[start:end]
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
}
