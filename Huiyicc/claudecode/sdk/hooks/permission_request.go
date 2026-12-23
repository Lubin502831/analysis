package hooks

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Huiyicc/claudecode/sdk/permission"
)

// PermissionRequest returns the first explicit decision in execution order.
// Generic approve/block/continue output is not a PermissionRequest decision.
func (e *Executor) PermissionRequest(ctx context.Context, request permission.PromptRequest) permission.PromptAnswer {
	var input map[string]any
	if json.Unmarshal(request.Input, &input) != nil {
		return permission.PromptAnswer{}
	}
	facts := Input{ToolName: request.ToolName, ToolInput: input, ToolUseID: request.ToolUseID,
		PermissionSuggestions: permission.WireSuggestions(request.Decision.Suggestions)}
	var answer permission.PromptAnswer
	e.executeUntil(ctx, EventPermissionRequest, facts, 0, func(result Result) bool {
		if ctx.Err() != nil {
			return false
		}
		if result.Outcome == OutcomeSuccess && result.PermissionRequest != nil {
			answer = *result.PermissionRequest
			return false
		}
		if result.Hook.Type != "callback" && result.Outcome != OutcomeSuccess && e.Diagnostic != nil {
			e.Diagnostic(result.Hook.Command + ": " + firstNonEmpty(result.Output, result.BlockingError))
		}
		return true
	})
	if ctx.Err() != nil {
		return permission.PromptAnswer{}
	}
	return answer
}

func parsePermissionRequestDecision(raw json.RawMessage) (permission.PromptAnswer, error) {
	answer := permission.PromptAnswer{Source: "PermissionRequest hook"}
	var fields map[string]json.RawMessage
	if len(raw) > 8<<20 || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return answer, fmt.Errorf("PermissionRequest decision must be an object within 8 MiB")
	}
	check := func(key string, target any) error {
		if value, exists := fields[key]; exists {
			if string(value) == "null" || json.Unmarshal(value, target) != nil {
				return fmt.Errorf("invalid PermissionRequest decision.%s", key)
			}
		}
		return nil
	}
	if err := check("behavior", &answer.Decision.Behavior); err != nil {
		return answer, err
	}
	answer.Decision.Reason = permission.ReasonHook
	switch answer.Decision.Behavior {
	case permission.BehaviorAllow:
		if err := check("updatedInput", &answer.Decision.UpdatedInput); err != nil {
			return answer, err
		}
		if updates, exists := fields["updatedPermissions"]; exists {
			var err error
			answer.Updates, err = permission.ParseUpdates(updates)
			if err != nil {
				return answer, err
			}
		}
	case permission.BehaviorDeny:
		if err := check("message", &answer.Decision.Message); err != nil {
			return answer, err
		}
		if err := check("interrupt", &answer.Interrupt); err != nil {
			return answer, err
		}
		if answer.Decision.Message == "" {
			answer.Decision.Message = "Permission denied by PermissionRequest hook"
		}
	default:
		return answer, fmt.Errorf("PermissionRequest decision.behavior must be allow or deny")
	}
	return answer, nil
}
