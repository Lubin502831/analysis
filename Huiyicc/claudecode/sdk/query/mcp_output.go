package query

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Huiyicc/claudecode/sdk/hooks"
	"github.com/Huiyicc/claudecode/sdk/media"
	"github.com/Huiyicc/claudecode/sdk/message"
	"github.com/Huiyicc/claudecode/sdk/tools"
)

func isMCPTool(tool tools.Tool) bool {
	if strings.HasPrefix(tool.Name(), "mcp__") {
		return true
	}
	marked, ok := tool.(interface{ IsMCPTool() bool })
	return ok && marked.IsMCPTool()
}

// mcpToolResult holds the result until PostToolUse finishes, so SDK messages,
// the transcript and the next model request all see one final result.
func (p *Params) mcpToolResult(emit func(Output) bool, ctx context.Context, tool tools.Tool, input map[string]any, toolUseID, text string, blocks []message.ContentBlock) toolUpdate {
	original := message.ContentValue{Text: &text}
	if blocks != nil {
		original = message.ContentValue{Blocks: blocks}
	}
	output := original
	replaced := false
	var attachments []*message.Message
	if p.Deps.Hooks != nil {
		results := p.Deps.Hooks.PostToolUseResults(ctx, tool.Name(), input, original, toolUseID)
		for _, result := range results {
			if !result.PreventContinuation && result.Outcome == hooks.OutcomeSuccess && result.HasMCPToolOutput() {
				replacement, err := parseMCPOutput(result.UpdatedMCPToolOutput)
				if err != nil {
					diagnostic := hooks.Result{Hook: result.Hook, Outcome: hooks.OutcomeNonBlockingError,
						BlockingError: "Invalid updatedMCPToolOutput: " + err.Error()}
					attachments = append(attachments, hooks.LifecycleAttachment(diagnostic, hooks.EventPostToolUse, tool.Name()))
				} else {
					output = replacement
					replaced = true
				}
			}
			attachments = append(attachments, postToolAttachments(result, tool.Name())...)
		}
	}
	modelContent := output
	var prepareErr error
	if prepare, ok := tool.(interface {
		PrepareMCPOutput(context.Context, message.ContentValue) (message.ContentValue, error)
	}); ok && replaced {
		// A successful call needs its receipt even if the turn was interrupted
		// while waiting for a hook. This only commits bounded local output.
		modelContent, prepareErr = prepare.PrepareMCPOutput(context.WithoutCancel(ctx), output)
		if prepareErr != nil {
			modelContent = output
		}
	}
	if emptyMCPOutput(modelContent) {
		marker := fmt.Sprintf("(%s completed with no output)", tool.Name())
		modelContent = message.ContentValue{Text: &marker}
	}
	block := message.ToolResultBlock(toolUseID, "", false)
	block.Content = &modelContent
	msg, err := message.CreateUserMessage([]message.ContentBlock{block}, &message.UserMessageOptions{ToolUseResult: output})
	if err != nil {
		return toolUpdate{err: err}
	}
	if !emitMessage(emit, msg) {
		return toolUpdate{err: errors.New("MCP tool result could not be recorded")}
	}
	update := toolUpdate{msg: msg}
	for _, attachment := range attachments {
		if !emitMessage(emit, attachment) {
			update.err = errors.New("PostToolUse hook output could not be recorded")
			return update
		}
		update.extra = append(update.extra, attachment)
	}
	update.err = prepareErr
	return update
}

func parseMCPOutput(raw json.RawMessage) (message.ContentValue, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || (raw[0] != '"' && raw[0] != '[') {
		return message.ContentValue{}, errors.New("expected a string or an array of text, image or document blocks")
	}
	if len(raw) > 16<<20 {
		return message.ContentValue{}, errors.New("tool output exceeds 16 MiB")
	}
	var value message.ContentValue
	if err := json.Unmarshal(raw, &value); err != nil {
		return message.ContentValue{}, err
	}
	return media.NormalizeToolOutput(value)
}

func emptyMCPOutput(content message.ContentValue) bool {
	if content.Text != nil {
		return strings.TrimSpace(*content.Text) == ""
	}
	for _, block := range content.Blocks {
		if block.Type != message.BlockText || (block.Text != nil && strings.TrimSpace(*block.Text) != "") {
			return false
		}
	}
	return true
}

func postToolAttachments(result hooks.Result, name string) []*message.Message {
	if !result.PreventContinuation {
		return hooks.AttachmentsFor(result, hooks.EventPostToolUse, name)
	}
	var attachments []*message.Message
	if lifecycle := hooks.LifecycleAttachment(result, hooks.EventPostToolUse, name); lifecycle != nil {
		attachments = append(attachments, lifecycle)
	}
	reason := result.StopReason
	if reason == "" {
		reason = "Execution stopped by PostToolUse hook"
	}
	return append(attachments, hooks.StoppedContinuation(hooks.EventPostToolUse, result.Hook.Command, reason))
}
