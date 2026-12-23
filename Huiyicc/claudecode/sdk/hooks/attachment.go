package hooks

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/Huiyicc/claudecode/sdk/message"
)

// Attachment payload kinds recorded on the transcript (createAttachmentMessage
// hook family).
const (
	AttachmentSuccess       = "hook_success"
	AttachmentBlockingError = "hook_blocking_error"
	AttachmentNonBlocking   = "hook_non_blocking_error"
	AttachmentCancelled     = "hook_cancelled"
	AttachmentAdditional    = "hook_additional_context"
	AttachmentStopped       = "hook_stopped_continuation"
)

type attachmentPayload struct {
	Type          string `json:"type"`
	HookName      string `json:"hookName"`
	HookEvent     string `json:"hookEvent,omitempty"`
	Content       any    `json:"content,omitempty"`
	Message       string `json:"message,omitempty"`
	Stdout        string `json:"stdout,omitempty"`
	Stderr        string `json:"stderr,omitempty"`
	ExitCode      int    `json:"exitCode,omitempty"`
	Command       string `json:"command,omitempty"`
	DurationMS    int64  `json:"durationMs,omitempty"`
	BlockingError *struct {
		BlockingError string `json:"blockingError"`
		Command       string `json:"command"`
	} `json:"blockingError,omitempty"`
}

func newAttachment(payload attachmentPayload) *message.Message {
	id := uuid.NewString()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	encoded, _ := json.Marshal(payload)
	msg := &message.Message{
		Type:      message.TypeAttachment,
		UUID:      &id,
		Timestamp: &now,
	}
	msg.SetAdditional("attachment", json.RawMessage(encoded))
	return msg
}

// AttachmentsFor converts one hook result into its transcript attachment
// messages (executeHooks message branches): the lifecycle record plus an
// additional-context record when the hook contributed context. matchQuery is
// the event's matcher query (tool name for tool events), forming the
// "<event>:<query>" hook name.
func AttachmentsFor(result Result, event string, matchQuery string) []*message.Message {
	var out []*message.Message
	if attachment := LifecycleAttachment(result, event, matchQuery); attachment != nil {
		out = append(out, attachment)
	}
	if result.AdditionalContext != "" {
		out = append(out, AdditionalContextAttachment(hookDisplayName(event, matchQuery), []string{result.AdditionalContext}))
	}
	return out
}

// LifecycleAttachment builds the outcome record (hook_success /
// hook_blocking_error / hook_non_blocking_error / hook_cancelled), or nil
// when the outcome carries none.
func LifecycleAttachment(result Result, event string, matchQuery string) *message.Message {
	payload := attachmentPayload{
		HookName:  hookDisplayName(event, matchQuery),
		HookEvent: event,
		Stdout:    result.Stdout,
		ExitCode:  exitCodeOf(result),
		Command:   result.Hook.Command,
	}
	switch result.Outcome {
	case OutcomeSuccess:
		if result.BlockingError != "" {
			result.Outcome = OutcomeBlocking
			return LifecycleAttachment(result, event, matchQuery)
		}
		payload.Type, payload.Content = AttachmentSuccess, result.Stdout
	case OutcomeBlocking:
		payload.Type = AttachmentBlockingError
		payload.BlockingError = &struct {
			BlockingError string `json:"blockingError"`
			Command       string `json:"command"`
		}{BlockingError: result.BlockingError, Command: result.Hook.Command}
	case OutcomeNonBlockingError:
		payload.Type = AttachmentNonBlocking
		payload.Stderr = result.BlockingError
	case OutcomeCancelled:
		payload.Type = AttachmentCancelled
	default:
		return nil
	}
	return newAttachment(payload)
}

// AdditionalContextAttachment records context contributions under one hook
// name (sessionStart context merge joins every hook's context).
func AdditionalContextAttachment(hookName string, contexts []string) *message.Message {
	return newAttachment(attachmentPayload{
		Type:     AttachmentAdditional,
		HookName: hookName,
		Content:  contexts,
	})
}

func hookDisplayName(event, matchQuery string) string {
	if matchQuery != "" {
		return event + ":" + matchQuery
	}
	return event
}

func exitCodeOf(result Result) int {
	switch result.Outcome {
	case OutcomeBlocking:
		return 2
	case OutcomeNonBlockingError:
		return 1
	}
	return 0
}

// StoppedContinuation records a continue:false hook (hook_stopped_continuation
// carries the stop reason on the message member).
func StoppedContinuation(event string, hookCommand string, stopReason string) *message.Message {
	return newAttachment(attachmentPayload{
		Type:      AttachmentStopped,
		HookName:  event,
		HookEvent: event,
		Command:   hookCommand,
		Message:   stopReason,
	})
}

// StopBlockedMessage builds the isMeta user message fed back to the model
// when a Stop hook blocks (getStopHookMessage).
func StopBlockedMessage(blockingError string) *message.Message {
	text := "Stop hook feedback:\n" + blockingError
	msg, err := message.CreateUserMessage(text, &message.UserMessageOptions{IsMeta: true})
	if err != nil {
		return nil
	}
	return msg
}
