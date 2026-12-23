// Package permission holds the tool-permission decision types shared by the
// tool interface and the permission engine (src/types/permissions.ts).
package permission

import (
	"context"
	"encoding/json"
)

// Behaviors for a permission decision.
const (
	BehaviorAllow       = "allow"
	BehaviorAsk         = "ask"
	BehaviorDeny        = "deny"
	BehaviorPassthrough = "passthrough"
)

// Decision reason types (PermissionDecisionReason.type).
const (
	ReasonRule        = "rule"
	ReasonMode        = "mode"
	ReasonSubcommands = "subcommandResults"
	ReasonHook        = "hook"
	ReasonOther       = "other"
	ReasonWorkingDir  = "workingDir"
	ReasonSafetyCheck = "safetyCheck"
	ReasonAsyncAgent  = "asyncAgent"
)

// Decision is the outcome of checking one tool call.
type Decision struct {
	Behavior string
	// UpdatedInput replaces the tool input when allowed.
	UpdatedInput map[string]any
	// Message accompanies ask/deny decisions.
	Message string
	// DenyUpdateAll marks a rejection that applies to every pending call.
	DenyUpdateAll bool
	// Reason classifies the decision for bypass-immunity checks.
	Reason string
	// Rule is the matched rule when Reason is ReasonRule.
	Rule *Rule
	// Suggestions are permission updates the UI may offer.
	Suggestions []Update
}

// Allow approves the call as-is.
func Allow() Decision { return Decision{Behavior: BehaviorAllow} }

// AllowWithInput approves a call with rewritten input.
func AllowWithInput(input map[string]any) Decision {
	return Decision{Behavior: BehaviorAllow, UpdatedInput: input}
}

// Ask defers the decision to the user.
func Ask(message string) Decision {
	return Decision{Behavior: BehaviorAsk, Message: message}
}

// Deny rejects the call; the message reaches the model as an error tool
// result.
func Deny(message string) Decision {
	return Decision{Behavior: BehaviorDeny, Message: message}
}

// Passthrough defers to the enclosing engine pipeline (PermissionResult
// passthrough variant).
func Passthrough(message string) Decision {
	return Decision{Behavior: BehaviorPassthrough, Message: message}
}

// IsAskFromAskRule reports an ask produced by an explicit ask rule, which
// bypassPermissions must respect (engine step 1f).
func (d Decision) IsAskFromAskRule() bool {
	return d.Behavior == BehaviorAsk && d.Reason == ReasonRule &&
		d.Rule != nil && d.Rule.Behavior == BehaviorAsk
}

// IsSafetyCheck reports a bypass-immune safety ask (engine step 1g).
func (d Decision) IsSafetyCheck() bool {
	return d.Behavior == BehaviorAsk && d.Reason == ReasonSafetyCheck
}

// CanUseToolFn evaluates a tool against the current permission policy.
// Query routes unresolved asks through the owning context's AskPermissionFn.
type CanUseToolFn func(toolName string, input json.RawMessage, toolUseID string) Decision

// PromptRequest carries an engine or hook ask with its actual query owner.
// Policy may be an independent agent snapshot, not the main session policy.
type PromptRequest struct {
	ToolName  string
	Input     json.RawMessage
	ToolUseID string
	AgentID   string
	AgentType string
	Decision  Decision
	Policy    *ToolContext
}

type AskPermissionFn func(context.Context, PromptRequest) Decision

// User interaction cannot be supplied by an allow rule or bypass mode.
const ReasonUserInteraction = "user_interaction"

// Permission modes (EXTERNAL_PERMISSION_MODES).
const (
	ModeDefault           = "default"
	ModeAcceptEdits       = "acceptEdits"
	ModePlan              = "plan"
	ModeDontAsk           = "dontAsk"
	ModeBypassPermissions = "bypassPermissions"
)
