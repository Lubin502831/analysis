package llm

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	goai "github.com/zendev-sh/goai"
	"github.com/zendev-sh/goai/provider"

	"github.com/Huiyicc/claudecode/sdk/message"
)

// streamAssembler rebuilds Anthropic raw SSE events from goai's normalized
// chunks and emits one assistant message per completed content block.
type streamAssembler struct {
	model     string
	messageID string

	openType   string // "", "text", "thinking", "tool"
	openIndex  int
	blockCount int
	// serverTool marks the open tool block as an API-executed tool; the
	// distinction only arrives with the paired result block.
	serverTool bool

	blocks    []message.ContentBlock
	textBuf   strings.Builder
	thinkBuf  strings.Builder
	signature strings.Builder
	toolID    string
	toolName  string
	toolInput strings.Builder

	stopReason   *string
	usage        *message.Usage
	contentBytes int
	err          error
}

func newStreamAssembler(model string) *streamAssembler {
	return &streamAssembler{model: model}
}

// consumeStream drains one goai stream, mapping chunks to events.
func consumeStream(ctx context.Context, model string, chunks <-chan provider.StreamChunk, events chan<- Event) error {
	return consumeStreamWithMeter(ctx, model, chunks, events, nil)
}

func consumeStreamWithMeter(ctx context.Context, model string, chunks <-chan provider.StreamChunk, events chan<- Event, meter *requestMeter) error {
	assembler := newStreamAssembler(model)
	for {
		var chunk provider.StreamChunk
		var ok bool
		select {
		case <-ctx.Done():
			return ctx.Err()
		case chunk, ok = <-chunks:
		}
		if !ok {
			break
		}
		if chunk.Type == provider.ChunkError {
			return convertGoAIError(chunk.Error)
		}
		if err := assembler.handle(ctx, chunk, events); err != nil {
			return err
		}
	}
	if meter != nil {
		if err := meter.responseError(); err != nil {
			return err
		}
		model, usage, _, _ := meter.snapshot()
		if !meter.streamStopped() {
			return &APIError{Message: "API stream ended before message_stop", IsConnection: true}
		}
		assembler.model, assembler.usage = model, usage
	}
	return assembler.finish(ctx, events)
}

// convertGoAIError maps goai error values onto the internal APIError.
func convertGoAIError(err error) error {
	if err == nil {
		return nil
	}
	var apiErr *goai.APIError
	if errors.As(err, &apiErr) {
		return &APIError{
			Message:      apiErr.Message,
			StatusCode:   apiErr.StatusCode,
			Headers:      apiErr.ResponseHeaders,
			ResponseBody: apiErr.ResponseBody,
		}
	}
	var overflow *goai.ContextOverflowError
	if errors.As(err, &overflow) {
		return &APIError{Message: overflow.Message, StatusCode: 400, ResponseBody: overflow.ResponseBody}
	}
	return &APIError{Message: err.Error(), IsConnection: isConnectionError(err)}
}

func (a *streamAssembler) handle(ctx context.Context, chunk provider.StreamChunk, events chan<- Event) error {
	if err := a.checkChunk(chunk); err != nil {
		return err
	}
	switch chunk.Type {
	case provider.ChunkText:
		if !a.ensureBlock(ctx, "text", events) {
			return a.err
		}
		a.textBuf.WriteString(chunk.Text)
		a.emitDelta(ctx, events, map[string]any{"type": "text_delta", "text": chunk.Text})
	case provider.ChunkReasoning:
		if data, ok := chunk.Metadata["redactedData"].(string); ok {
			if !a.openRedactedBlock(ctx, data, events) {
				return a.err
			}
			return nil
		}
		if sig, ok := chunk.Metadata["signature"].(string); ok && sig != "" && chunk.Text == "" {
			a.signature.WriteString(sig)
			a.emitDelta(ctx, events, map[string]any{"type": "signature_delta", "signature": sig})
			return nil
		}
		if !a.ensureBlock(ctx, "thinking", events) {
			return a.err
		}
		a.thinkBuf.WriteString(chunk.Text)
		a.emitDelta(ctx, events, map[string]any{"type": "thinking_delta", "thinking": chunk.Text})
	case provider.ChunkToolCallStreamStart:
		// Every tool_use block is its own content block; never append to an
		// open one.
		if !a.openBlock(ctx, "tool", events) {
			return a.err
		}
		a.toolID = chunk.ToolCallID
		a.toolName = chunk.ToolName
	case provider.ChunkToolCallDelta:
		if !a.ensureBlock(ctx, "tool", events) {
			return a.err
		}
		a.toolInput.WriteString(chunk.ToolInput)
		a.emitDelta(ctx, events, map[string]any{"type": "input_json_delta", "partial_json": chunk.ToolInput})
	case provider.ChunkToolCall:
		// Complete calls duplicate the streamed StreamStart/Delta pair;
		// only API-executed tools carry the paired result block.
		resultBlock, _ := chunk.Metadata["resultBlock"].(map[string]any)
		if resultBlock == nil {
			return nil
		}
		if a.openType != "tool" || a.toolID != chunk.ToolCallID {
			return nil
		}
		a.serverTool = true
		a.closeBlock(ctx, events)
		a.appendResultBlock(ctx, resultBlock, events)
	case provider.ChunkStepFinish:
		// goai carries the finish reason on the step finish, not the final
		// chunk.
		if chunk.FinishReason != "" {
			reason := mapStopReason(chunk.FinishReason)
			a.stopReason = &reason
		}
		a.captureUsage(chunk)
	case provider.ChunkFinish:
		a.captureUsage(chunk)
		if chunk.Response.ID != "" {
			a.messageID = chunk.Response.ID
		}
		if chunk.Response.Model != "" {
			a.model = chunk.Response.Model
		}
	}
	return a.err
}

func (a *streamAssembler) checkChunk(chunk provider.StreamChunk) error {
	for _, value := range []string{chunk.ToolCallID, chunk.ToolName, chunk.Response.ID, chunk.Response.Model} {
		if len(value) > maxResponseIdentifierBytes {
			return &ResponseLimitError{"identifier bytes", maxResponseIdentifierBytes}
		}
	}
	added := len(chunk.Text)
	if chunk.Type == provider.ChunkToolCallDelta {
		added += len(chunk.ToolInput)
	}
	for _, key := range []string{"signature", "redactedData"} {
		if value, ok := chunk.Metadata[key].(string); ok {
			added += len(value)
		}
	}
	if result, ok := chunk.Metadata["resultBlock"]; ok {
		encoded, err := json.Marshal(result)
		if err != nil {
			return err
		}
		added += len(encoded)
	}
	if added > MaxAPIResponseBytes-a.contentBytes {
		return &ResponseLimitError{"content bytes", MaxAPIResponseBytes}
	}
	a.contentBytes += added
	return nil
}

func (a *streamAssembler) reserveBlock() bool {
	if a.blockCount >= MaxResponseBlocks {
		a.err = &ResponseLimitError{"content blocks", MaxResponseBlocks}
		return false
	}
	return true
}

func (a *streamAssembler) captureUsage(chunk provider.StreamChunk) {
	u := chunk.Usage
	if u.InputTokens == 0 && u.OutputTokens == 0 &&
		u.CacheReadTokens == 0 && u.CacheWriteTokens == 0 {
		return
	}
	// goai reports partial usage snapshots (step finish, message finish);
	// keep the last non-zero value per field so the final snapshot is whole.
	if a.usage == nil {
		a.usage = &message.Usage{}
	}
	if u.InputTokens != 0 {
		a.usage.InputTokens = int64(u.InputTokens)
	}
	if u.OutputTokens != 0 {
		a.usage.OutputTokens = int64(u.OutputTokens)
	}
	if u.CacheWriteTokens != 0 {
		a.usage.CacheCreationInputTokens = int64(u.CacheWriteTokens)
	}
	if u.CacheReadTokens != 0 {
		a.usage.CacheReadInputTokens = int64(u.CacheReadTokens)
	}
}

// ensureBlock opens the block type if it is not already open, closing the
// previous one first. Returns false once the context is cancelled.
func (a *streamAssembler) ensureBlock(ctx context.Context, blockType string, events chan<- Event) bool {
	if a.openType == blockType {
		return true
	}
	return a.openBlock(ctx, blockType, events)
}

// openBlock closes any open block and opens a fresh one of blockType.
func (a *streamAssembler) openBlock(ctx context.Context, blockType string, events chan<- Event) bool {
	if !a.reserveBlock() {
		return false
	}
	if a.openType != "" {
		a.closeBlock(ctx, events)
	}
	a.openType = blockType
	a.openIndex = a.blockCount
	a.blockCount++

	var contentBlock map[string]any
	switch blockType {
	case "text":
		contentBlock = map[string]any{"type": "text", "text": ""}
	case "thinking":
		contentBlock = map[string]any{"type": "thinking", "thinking": "", "signature": ""}
	case "tool":
		contentBlock = map[string]any{"type": "tool_use", "id": "", "name": "", "input": map[string]any{}}
	}
	return a.emitRaw(ctx, events, map[string]any{
		"type":          "content_block_start",
		"index":         a.openIndex,
		"content_block": contentBlock,
	})
}

// openRedactedBlock records a self-contained redacted_thinking block; it
// has no deltas, so it opens and closes immediately.
func (a *streamAssembler) openRedactedBlock(ctx context.Context, data string, events chan<- Event) bool {
	if !a.reserveBlock() {
		return false
	}
	if a.openType != "" {
		a.closeBlock(ctx, events)
	}
	index := a.blockCount
	a.blockCount++
	if !a.emitRaw(ctx, events, map[string]any{
		"type":          "content_block_start",
		"index":         index,
		"content_block": map[string]any{"type": "redacted_thinking", "data": data},
	}) {
		return false
	}
	block := message.ContentBlock{Type: "redacted_thinking"}
	block.SetAdditional("data", data)
	a.blocks = append(a.blocks, block)
	return a.emitRaw(ctx, events, map[string]any{"type": "content_block_stop", "index": index})
}

// appendResultBlock records an API-executed tool's result block verbatim
// (e.g. web_search_tool_result), emitting its raw envelope.
func (a *streamAssembler) appendResultBlock(ctx context.Context, resultBlock map[string]any, events chan<- Event) {
	if !a.reserveBlock() {
		return
	}
	index := a.blockCount
	a.blockCount++
	if !a.emitRaw(ctx, events, map[string]any{
		"type":          "content_block_start",
		"index":         index,
		"content_block": resultBlock,
	}) {
		return
	}
	blockType, _ := resultBlock["type"].(string)
	block := message.ContentBlock{Type: blockType}
	if id, ok := resultBlock["tool_use_id"].(string); ok {
		block.SetAdditional("tool_use_id", id)
	}
	if content, ok := resultBlock["content"]; ok {
		block.SetAdditional("content", content)
	}
	a.blocks = append(a.blocks, block)
	a.emitRaw(ctx, events, map[string]any{"type": "content_block_stop", "index": index})
}

// closeBlock seals the open block, recording it and emitting its stop event.
func (a *streamAssembler) closeBlock(ctx context.Context, events chan<- Event) {
	if a.openType == "" {
		return
	}
	var block message.ContentBlock
	switch a.openType {
	case "text":
		text := a.textBuf.String()
		block = message.ContentBlock{Type: message.BlockText, Text: &text}
	case "thinking":
		thinking := a.thinkBuf.String()
		signature := a.signature.String()
		block = message.ContentBlock{
			Type:      message.BlockThinking,
			Thinking:  &thinking,
			Signature: &signature,
		}
	case "tool":
		input := json.RawMessage(a.toolInput.String())
		if len(input) == 0 {
			input = json.RawMessage("{}")
		}
		id, name := a.toolID, a.toolName
		blockType := message.BlockToolUse
		if a.serverTool {
			blockType = "server_tool_use"
		}
		block = message.ContentBlock{
			Type:  blockType,
			ID:    &id,
			Name:  &name,
			Input: input,
		}
	}
	a.blocks = append(a.blocks, block)
	a.emitRaw(ctx, events, map[string]any{"type": "content_block_stop", "index": a.openIndex})

	a.openType = ""
	a.serverTool = false
	a.textBuf.Reset()
	a.thinkBuf.Reset()
	a.signature.Reset()
	a.toolID = ""
	a.toolName = ""
	a.toolInput.Reset()
}

// finish closes the open block, then emits per-block assistant messages and
// the message-level wrap-up events.
func (a *streamAssembler) finish(ctx context.Context, events chan<- Event) error {
	if a.err != nil {
		return a.err
	}
	a.closeBlock(ctx, events)

	for i := range a.blocks {
		api := &message.APIMessage{
			ID:      a.messageID,
			Type:    "message",
			Role:    "assistant",
			Model:   a.model,
			Content: []message.ContentBlock{a.blocks[i]},
		}
		if i == len(a.blocks)-1 {
			api.StopReason = a.stopReason
			api.Usage = a.usage
		}
		if !emit(ctx, events, Event{Type: EventAssistant, Assistant: api}) {
			return nil
		}
	}

	stopReason := any(nil)
	if a.stopReason != nil {
		stopReason = *a.stopReason
	}
	messageDelta := map[string]any{
		"type":  "message_delta",
		"delta": map[string]any{"stop_reason": stopReason},
	}
	if a.usage != nil {
		messageDelta["usage"] = a.usage
	}
	a.emitRaw(ctx, events, messageDelta)
	a.emitRaw(ctx, events, map[string]any{"type": "message_stop"})
	return nil
}

func (a *streamAssembler) emitDelta(ctx context.Context, events chan<- Event, delta map[string]any) {
	a.emitRaw(ctx, events, map[string]any{
		"type":  "content_block_delta",
		"index": a.openIndex,
		"delta": delta,
	})
}

func (a *streamAssembler) emitRaw(ctx context.Context, events chan<- Event, event map[string]any) bool {
	encoded, err := json.Marshal(event)
	if err != nil {
		return false
	}
	return emit(ctx, events, Event{Type: EventStream, Raw: encoded})
}

// mapStopReason converts goai finish reasons to Anthropic stop reasons.
func mapStopReason(reason provider.FinishReason) string {
	switch reason {
	case provider.FinishStop:
		return "end_turn"
	case provider.FinishToolCalls:
		return "tool_use"
	case provider.FinishLength:
		return "max_tokens"
	case provider.FinishContentFilter:
		return "refusal"
	default:
		return "end_turn"
	}
}
