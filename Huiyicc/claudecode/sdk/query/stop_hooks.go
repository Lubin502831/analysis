package query

import (
	"context"
	"strings"

	"github.com/Huiyicc/claudecode/sdk/hooks"
	"github.com/Huiyicc/claudecode/sdk/message"
)

// stopHookMessages retains lifecycle diagnostics even when no hook blocks.
// Only block feedback causes another model request; continue:false ends it.
func stopHookMessages(ctx context.Context, executor *hooks.Executor, assistant []message.Message, active bool) (prevent, blocked bool, records []message.Message) {
	event, match := hooks.EventStop, ""
	if executor != nil && executor.AgentID != "" {
		event, match = hooks.EventSubagentStop, executor.AgentType
	}
	if !executor.Has(event) {
		return false, false, nil
	}
	results := executor.StopResults(ctx, active, stopAssistantText(assistant))
	if ctx.Err() != nil {
		return false, false, nil
	}
	for _, result := range results {
		if attachment := hooks.LifecycleAttachment(result, event, match); attachment != nil {
			records = append(records, *attachment)
		}
		if (result.Outcome == hooks.OutcomeBlocking || result.Outcome == hooks.OutcomeSuccess) && result.BlockingError != "" {
			blocked = true
			if feedback := hooks.StopBlockedMessage(result.BlockingError); feedback != nil {
				records = append(records, *feedback)
			}
		}
		if result.PreventContinuation {
			prevent = true
			records = append(records, *hooks.StoppedContinuation(event, result.Hook.Command, result.StopReason))
		}
	}
	return prevent, blocked, records
}

func stopAssistantText(messages []message.Message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Type != message.TypeAssistant {
			continue
		}
		api, err := messages[i].AssistantAPI()
		if err != nil || api == nil {
			return ""
		}
		var parts []string
		for _, block := range api.Content {
			if block.Type == message.BlockText && block.Text != nil {
				parts = append(parts, *block.Text)
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	}
	return ""
}
