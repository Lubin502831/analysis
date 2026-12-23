package hooks

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Huiyicc/claudecode/sdk/runtimeenv"
)

// FromValue parses the merged settings "hooks" member (already
// concat-merged across sources by the settings loader).
func FromValue(value any) Config {
	if value == nil {
		return nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	var config Config
	if err := json.Unmarshal(encoded, &config); err != nil {
		return nil
	}
	if len(config) == 0 {
		return nil
	}
	return config
}

// Event-specific entry points (execute*Hooks). Each builds the event input,
// runs the hooks, and reduces the results.

// PreToolUseResults fires before the permission pipeline and returns the raw
// per-hook results (callers emit attachments before aggregating).
func (e *Executor) PreToolUseResults(ctx context.Context, toolName string, toolInput any, toolUseID string) []Result {
	input := Input{ToolName: toolName, ToolInput: toolInput, ToolUseID: toolUseID}
	return e.Execute(ctx, EventPreToolUse, input, 0)
}

// PostToolUseResults fires after a successful tool call; blocking is
// feedback only.
func (e *Executor) PostToolUseResults(ctx context.Context, toolName string, toolInput any, toolResponse any, toolUseID string) []Result {
	input := Input{ToolName: toolName, ToolInput: toolInput, ToolResponse: toolResponse, ToolUseID: toolUseID}
	var results []Result
	e.executeUntil(ctx, EventPostToolUse, input, 0, func(result Result) bool {
		results = append(results, result)
		return !result.PreventContinuation
	})
	return results
}

// PreToolUse fires before the permission pipeline; the aggregated permission
// behavior takes precedence over the engine when set.
func (e *Executor) PreToolUse(ctx context.Context, toolName string, toolInput any, toolUseID string) AggregateResult {
	return Aggregate(e.PreToolUseResults(ctx, toolName, toolInput, toolUseID))
}

// PostToolUse fires after a successful tool call; blocking is feedback only.
func (e *Executor) PostToolUse(ctx context.Context, toolName string, toolInput any, toolResponse any, toolUseID string) AggregateResult {
	return Aggregate(e.PostToolUseResults(ctx, toolName, toolInput, toolResponse, toolUseID))
}

// PermissionDeniedFire notifies hooks that a call was rejected
// (fire-and-forget).
func (e *Executor) PermissionDeniedFire(ctx context.Context, toolName string, toolInput any, toolUseID string, reason string) {
	input := Input{ToolName: toolName, ToolInput: toolInput, ToolUseID: toolUseID, Reason: reason}
	e.Execute(ctx, EventPermissionDenied, input, 0)
}

// PostToolUseFailureResults returns feedback for a failed call.
func (e *Executor) PostToolUseFailureResults(ctx context.Context, toolName string, toolInput any, toolUseID string, errorMessage string, interrupted bool) []Result {
	input := Input{ToolName: toolName, ToolInput: toolInput, ToolUseID: toolUseID, Error: errorMessage, IsInterrupt: interrupted}
	return e.Execute(ctx, EventPostToolUseFail, input, 0)
}

// PostToolUseFailureFire notifies hooks without consuming their feedback.
func (e *Executor) PostToolUseFailureFire(ctx context.Context, toolName string, toolInput any, toolUseID string, errorMessage string) {
	e.PostToolUseFailureResults(ctx, toolName, toolInput, toolUseID, errorMessage, ctx.Err() != nil)
}

// UserPromptSubmitResults fires before the prompt enters the query loop;
// blocking erases the prompt, additionalContext augments it.
func (e *Executor) UserPromptSubmitResults(ctx context.Context, prompt string) []Result {
	input := Input{Prompt: prompt}
	return e.Execute(ctx, EventUserPromptSubmit, input, 0)
}

// UserPromptSubmit reduces the raw results (see UserPromptSubmitResults).
func (e *Executor) UserPromptSubmit(ctx context.Context, prompt string) AggregateResult {
	return Aggregate(e.UserPromptSubmitResults(ctx, prompt))
}

// Stop fires when the model finishes without tool calls; a blocking result
// continues the conversation. stop_hook_active is always carried so hooks
// can detect re-entry (executeStopHooks).
func (e *Executor) Stop(ctx context.Context, stopHookActive bool, lastAssistantMessage string) AggregateResult {
	return Aggregate(e.StopResults(ctx, stopHookActive, lastAssistantMessage))
}

// StopResults selects the main or agent lifecycle from the executor's owner.
// Agent transcripts currently share the session JSONL and are keyed by agent_id.
func (e *Executor) StopResults(ctx context.Context, stopHookActive bool, lastAssistantMessage string) []Result {
	active := stopHookActive
	input := Input{StopHookActive: &active, LastAssistantMessage: lastAssistantMessage}
	event := EventStop
	if e != nil && e.AgentID != "" {
		event, input.AgentTranscriptPath = EventSubagentStop, e.TranscriptPath
	}
	return e.Execute(ctx, event, input, 0)
}

func (e *Executor) SubagentStartResults(ctx context.Context) []Result {
	return e.Execute(ctx, EventSubagentStart, Input{}, 0)
}

// SessionStartResults fires once per session startup; blocking is ignored.
func (e *Executor) SessionStartResults(ctx context.Context, source string, model string) []Result {
	input := Input{Source: source, Model: model}
	return e.Execute(ctx, EventSessionStart, input, 0)
}

// SessionStart reduces the raw results (see SessionStartResults).
func (e *Executor) SessionStart(ctx context.Context, source string, model string) AggregateResult {
	return Aggregate(e.SessionStartResults(ctx, source, model))
}

// SessionEnd fires at shutdown under a short bounded timeout.
func (e *Executor) SessionEnd(ctx context.Context, reason string) AggregateResult {
	return Aggregate(e.SessionEndResults(ctx, reason))
}

// SessionEndResults bounds the whole phase, including all command and SDK
// callbacks. Callers supply a fresh shutdown context after joining work.
func (e *Executor) SessionEndResults(ctx context.Context, reason string) []Result {
	var env *runtimeenv.Environment
	if e != nil {
		env = e.Environment
	}
	timeout := SessionEndTimeout(env)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	input := Input{Reason: reason}
	return e.Execute(ctx, EventSessionEnd, input, 0)
}

// Notification is fire-and-forget.
func (e *Executor) Notification(ctx context.Context, message string, notificationType string) AggregateResult {
	input := Input{Message: message, NotificationType: notificationType}
	return Aggregate(e.Execute(ctx, EventNotification, input, 0))
}

// PermissionDenied fires when a tool call was rejected.
func (e *Executor) PermissionDenied(ctx context.Context, toolName string, toolInput any, toolUseID string, reason string) AggregateResult {
	input := Input{ToolName: toolName, ToolInput: toolInput, ToolUseID: toolUseID, Reason: reason}
	return Aggregate(e.Execute(ctx, EventPermissionDenied, input, 0))
}

// PostToolUseFailure fires when a tool call errored.
func (e *Executor) PostToolUseFailure(ctx context.Context, toolName string, toolInput any, toolUseID string, errorMessage string) AggregateResult {
	input := Input{ToolName: toolName, ToolInput: toolInput, ToolUseID: toolUseID, Error: errorMessage}
	return Aggregate(e.Execute(ctx, EventPostToolUseFail, input, 0))
}

// sessionEndTimeoutMS mirrors SESSION_END_HOOK_TIMEOUT_MS_DEFAULT.
const sessionEndTimeoutMS = 1500

// SessionEndTimeout accepts positive integral milliseconds. Malformed or
// overflowing values retain the default instead of wrapping Go's duration.
func SessionEndTimeout(envs ...*runtimeenv.Environment) time.Duration {
	raw := strings.TrimSpace(runtimeenv.Optional(envs...).Get("CLAUDE_CODE_SESSIONEND_HOOKS_TIMEOUT_MS"))
	ms, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || ms <= 0 || ms > math.MaxInt64/int64(time.Millisecond) {
		return sessionEndTimeoutMS * time.Millisecond
	}
	return time.Duration(ms) * time.Millisecond
}
