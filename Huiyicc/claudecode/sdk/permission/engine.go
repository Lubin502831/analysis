package permission

import "github.com/Huiyicc/claudecode/sdk/message"

// HasPermissionsToUseTool runs the layered permission pipeline
// (hasPermissionsToUseTool, public-build subset). checkPermissions is the
// tool's own permission hook; nil skips it. The returned decision is final:
// ask is resolved against the mode and prompt-avoidance settings.
func HasPermissionsToUseTool(c *ToolContext, toolName string, input map[string]any, checkPermissions func(map[string]any) Decision) Decision {
	result := hasPermissionsToUseToolInner(c, toolName, input, checkPermissions)
	if result.Behavior == BehaviorAllow {
		return result
	}
	if result.Behavior == BehaviorAsk {
		if c.CurrentMode() == ModeDontAsk {
			return Decision{
				Behavior: BehaviorDeny,
				Reason:   ReasonMode,
				Message:  "Permission to use " + toolName + " has been denied because Claude Code is running in don't ask mode. " + message.DenialWorkaroundGuidance,
			}
		}
		if c.ShouldAvoidPermissionPrompts {
			return Decision{
				Behavior: BehaviorDeny,
				Reason:   ReasonAsyncAgent,
				Message:  message.AutoRejectMessage(toolName),
			}
		}
	}
	return result
}

func hasPermissionsToUseToolInner(c *ToolContext, toolName string, input map[string]any, checkPermissions func(map[string]any) Decision) Decision {
	// 1a. Entire tool denied by rule.
	if denyRule := c.RuleForTool(toolName, BehaviorDeny); denyRule != nil {
		return Decision{
			Behavior: BehaviorDeny,
			Message:  "Permission to use " + toolName + " has been denied.",
			Reason:   ReasonRule,
			Rule:     denyRule,
		}
	}
	// 1b. Entire tool under an ask rule.
	if askRule := c.RuleForTool(toolName, BehaviorAsk); askRule != nil {
		return Decision{
			Behavior: BehaviorAsk,
			Message:  CreatePermissionRequestMessage(toolName, nil),
			Reason:   ReasonRule,
			Rule:     askRule,
		}
	}
	// 1c. Tool-specific permission check.
	toolResult := Passthrough(CreatePermissionRequestMessage(toolName, nil))
	if checkPermissions != nil {
		toolResult = checkPermissions(input)
	}
	// 1d. Tool implementation denied.
	if toolResult.Behavior == BehaviorDeny {
		return toolResult
	}
	if toolResult.Reason == ReasonUserInteraction {
		return toolResult
	}
	// 1f. Content-specific ask rules bypass every mode.
	if toolResult.IsAskFromAskRule() {
		return toolResult
	}
	// 1g. Safety checks are bypass-immune.
	if toolResult.IsSafetyCheck() {
		return toolResult
	}
	// 2a. Bypass mode allows everything that reached this point.
	shouldBypass := c.CurrentMode() == ModeBypassPermissions ||
		(c.CurrentMode() == ModePlan && c.IsBypassPermissionsModeAvailable)
	if shouldBypass {
		return Decision{Behavior: BehaviorAllow, UpdatedInput: toolResult.UpdatedInput, Reason: ReasonMode}
	}
	// 2b. Entire tool allowed by rule.
	if allowRule := c.RuleForTool(toolName, BehaviorAllow); allowRule != nil {
		return Decision{Behavior: BehaviorAllow, UpdatedInput: toolResult.UpdatedInput, Reason: ReasonRule, Rule: allowRule}
	}
	// 3. Passthrough becomes ask.
	if toolResult.Behavior == BehaviorPassthrough {
		reason := &Decision{Reason: toolResult.Reason, Rule: toolResult.Rule, Message: toolResult.Message}
		return Decision{
			Behavior:    BehaviorAsk,
			Message:     CreatePermissionRequestMessage(toolName, reason),
			Reason:      toolResult.Reason,
			Rule:        toolResult.Rule,
			Suggestions: toolResult.Suggestions,
		}
	}
	return toolResult
}
