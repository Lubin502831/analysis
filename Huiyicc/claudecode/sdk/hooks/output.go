package hooks

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Huiyicc/claudecode/sdk/permission"
)

// Outcomes of one hook execution (HookResult.outcome).
const (
	OutcomeSuccess          = "success"
	OutcomeBlocking         = "blocking"
	OutcomeNonBlockingError = "non_blocking_error"
	OutcomeCancelled        = "cancelled"
)

// Permission behaviors a hook can force (PermissionResult behavior names).
const (
	BehaviorAllow       = "allow"
	BehaviorAsk         = "ask"
	BehaviorDeny        = "deny"
	BehaviorPassthrough = "passthrough"
)

// Result is the consumed form of one hook's outcome (HookResult).
type Result struct {
	Hook    Hook
	Outcome string

	BlockingError string
	// Stdout carries plain-text success output (exit 0, non-JSON).
	Stdout string
	// Output is the display form outside the REPL
	// (executeHooksOutsideREPL): stdout on exit 0, stderr otherwise.
	Output string

	SystemMessage            string
	PreventContinuation      bool
	StopReason               string
	PermissionBehavior       string
	PermissionDecisionReason string
	AdditionalContext        string
	InitialUserMessage       string
	UpdatedInput             map[string]any
	UpdatedMCPToolOutput     json.RawMessage
	Retry                    bool
	PermissionRequest        *permission.PromptAnswer
}

// JSONOutput is the parsed stdout protocol (syncHookResponseSchema).
type JSONOutput struct {
	Continue           *bool  `json:"continue"`
	SuppressOutput     bool   `json:"suppressOutput"`
	StopReason         string `json:"stopReason"`
	Decision           string `json:"decision"`
	Reason             string `json:"reason"`
	SystemMessage      string `json:"systemMessage"`
	HookSpecificOutput *struct {
		HookEventName            string          `json:"hookEventName"`
		PermissionDecision       string          `json:"permissionDecision"`
		PermissionDecisionReason string          `json:"permissionDecisionReason"`
		UpdatedInput             map[string]any  `json:"updatedInput"`
		AdditionalContext        string          `json:"additionalContext"`
		InitialUserMessage       string          `json:"initialUserMessage"`
		Retry                    *bool           `json:"retry"`
		Decision                 json.RawMessage `json:"decision"`
		UpdatedMCPToolOutput     json.RawMessage `json:"updatedMCPToolOutput"`
	} `json:"hookSpecificOutput"`
}

// parseStdout implements parseHookOutput: only stdout is JSON-parsed; output
// not starting with '{' is plain text; invalid hook JSON validates as a
// non-blocking error.
func parseStdout(stdout string) (parsed *JSONOutput, plainText bool, validationError string) {
	trimmed := strings.TrimSpace(stdout)
	if !strings.HasPrefix(trimmed, "{") {
		return nil, true, ""
	}
	var out JSONOutput
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
		return nil, true, ""
	}
	if err := validateJSONOutput(&out); err != nil {
		return nil, true, err.Error()
	}
	return &out, false, ""
}

// validateJSONOutput enforces the discriminated-union members the Go struct
// cannot express (decision and permissionDecision enums).
func validateJSONOutput(out *JSONOutput) error {
	switch out.Decision {
	case "", "approve", "block":
	default:
		return fmt.Errorf("hook JSON output validation failed: unknown decision %q", out.Decision)
	}
	if out.HookSpecificOutput != nil {
		if out.HookSpecificOutput.HookEventName == EventPermissionRequest {
			if _, err := parsePermissionRequestDecision(out.HookSpecificOutput.Decision); err != nil {
				return err
			}
		}
		switch out.HookSpecificOutput.PermissionDecision {
		case "", "allow", "deny", "ask":
		default:
			return fmt.Errorf("hook JSON output validation failed: unknown permissionDecision %q",
				out.HookSpecificOutput.PermissionDecision)
		}
	}
	return nil
}

// execOutput is the raw result of one hook subprocess run.
type execOutput struct {
	Stdout  string
	Stderr  string
	Status  int
	Aborted bool
}

// evaluate maps one executed hook onto its consumed result (executeHooks
// output branches: cancellation wins, then JSON wins over exit code; exit 2 blocks; other non-zero
// exit codes are non-blocking errors). event names the firing event so
// hookSpecificOutput mismatches surface as non-blocking errors.
func evaluate(hook Hook, out execOutput, event string) Result {
	result := Result{Hook: hook}
	if out.Aborted {
		result.Outcome = OutcomeCancelled
		result.Output = "Hook cancelled"
		return result
	} else if out.Status == 0 {
		result.Output = out.Stdout
	} else {
		result.Output = out.Stderr
	}

	if parsed, _, validationError := parseStdout(out.Stdout); validationError != "" {
		result.Outcome = OutcomeNonBlockingError
		result.BlockingError = "JSON validation failed: " + validationError
		result.Output = validationError
		return result
	} else if parsed != nil {
		if parsed.HookSpecificOutput != nil && parsed.HookSpecificOutput.HookEventName != event {
			result.Outcome = OutcomeNonBlockingError
			result.BlockingError = fmt.Sprintf(
				"Hook returned incorrect event name: expected '%s' but got '%s'. Full stdout: %s",
				event, parsed.HookSpecificOutput.HookEventName, strings.TrimSpace(out.Stdout))
			return result
		}
		result.Outcome = OutcomeSuccess
		applyJSONOutput(&result, parsed, hook)
		return result
	}

	switch {
	case out.Status == 0:
		result.Outcome = OutcomeSuccess
		result.Stdout = strings.TrimSpace(out.Stdout)
	case out.Status == 2:
		result.Outcome = OutcomeBlocking
		stderr := out.Stderr
		if strings.TrimSpace(stderr) == "" {
			stderr = "No stderr output"
		}
		result.BlockingError = fmt.Sprintf("[%s]: %s", hook.Command, stderr)
	default:
		result.Outcome = OutcomeNonBlockingError
		stderr := strings.TrimSpace(out.Stderr)
		if stderr == "" {
			stderr = "No stderr output"
		}
		result.BlockingError = fmt.Sprintf("Failed with non-blocking status code: %s", stderr)
	}
	return result
}

// applyJSONOutput ports processHookJSONOutput.
func applyJSONOutput(result *Result, json *JSONOutput, hook Hook) {
	if json.Continue != nil && !*json.Continue {
		result.PreventContinuation = true
		if json.StopReason != "" {
			result.StopReason = json.StopReason
		}
	}

	switch json.Decision {
	case "approve":
		result.PermissionBehavior = BehaviorAllow
	case "block":
		result.PermissionBehavior = BehaviorDeny
		result.BlockingError = json.Reason
		if result.BlockingError == "" {
			result.BlockingError = "Blocked by hook"
		}
	}

	if json.SystemMessage != "" {
		result.SystemMessage = json.SystemMessage
	}

	specific := json.HookSpecificOutput
	if specific == nil {
		return
	}
	if specific.HookEventName == EventPermissionRequest {
		answer, err := parsePermissionRequestDecision(specific.Decision)
		if err == nil {
			result.PermissionRequest = &answer
		}
		return
	}

	// The generic decision leaves the reason on the deny; the specific
	// output re-derives everything with its own precedence.
	if specific.PermissionDecision != "" {
		switch specific.PermissionDecision {
		case "allow":
			result.PermissionBehavior = BehaviorAllow
		case "deny":
			result.PermissionBehavior = BehaviorDeny
			result.BlockingError = firstNonEmpty(
				specific.PermissionDecisionReason, json.Reason, "Blocked by hook")
		case "ask":
			result.PermissionBehavior = BehaviorAsk
		}
	}
	if specific.PermissionDecisionReason != "" || specific.PermissionDecision != "" {
		result.PermissionDecisionReason = specific.PermissionDecisionReason
	}
	if specific.UpdatedInput != nil &&
		(result.PermissionBehavior == BehaviorAllow || result.PermissionBehavior == BehaviorAsk ||
			result.PermissionBehavior == "") {
		result.UpdatedInput = specific.UpdatedInput
	}
	if specific.AdditionalContext != "" {
		result.AdditionalContext = specific.AdditionalContext
	}
	if specific.InitialUserMessage != "" {
		result.InitialUserMessage = specific.InitialUserMessage
	}
	if specific.Retry != nil {
		result.Retry = *specific.Retry
	}
	if specific.HookEventName == EventPostToolUse {
		result.UpdatedMCPToolOutput = specific.UpdatedMCPToolOutput
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// Aggregate reduces multiple same-event results (executeHooks aggregation:
// deny > ask > allow for permission behavior; any blocking wins; contexts
// concatenate in order).
func Aggregate(results []Result) AggregateResult {
	var agg AggregateResult
	for _, r := range results {
		if r.Outcome == OutcomeSuccess && r.BlockingError != "" {
			agg.Blocked, agg.BlockingError = true, r.BlockingError
		}
		switch {
		case r.Outcome == OutcomeBlocking:
			agg.Blocked = true
			if r.BlockingError != "" {
				agg.BlockingError = r.BlockingError
			}
		case r.Outcome == OutcomeNonBlockingError:
			agg.HasError = true
			if r.BlockingError != "" {
				agg.Errors = append(agg.Errors, r.BlockingError)
			}
		}
		if r.SystemMessage != "" {
			agg.SystemMessage = r.SystemMessage
		}
		if r.PreventContinuation {
			agg.PreventContinuation = true
			if r.StopReason != "" {
				agg.StopReason = r.StopReason
			}
		}
		switch r.PermissionBehavior {
		case BehaviorDeny:
			agg.PermissionBehavior = BehaviorDeny
			if r.PermissionDecisionReason != "" {
				agg.PermissionDecisionReason = r.PermissionDecisionReason
			}
		case BehaviorAsk:
			if agg.PermissionBehavior != BehaviorDeny {
				agg.PermissionBehavior = BehaviorAsk
				if r.UpdatedInput != nil {
					agg.UpdatedInput = r.UpdatedInput
				}
				if r.PermissionDecisionReason != "" {
					agg.PermissionDecisionReason = r.PermissionDecisionReason
				}
			}
		case BehaviorAllow:
			if agg.PermissionBehavior == "" || agg.PermissionBehavior == BehaviorPassthrough {
				agg.PermissionBehavior = BehaviorAllow
				if r.UpdatedInput != nil {
					agg.UpdatedInput = r.UpdatedInput
				}
				if r.PermissionDecisionReason != "" {
					agg.PermissionDecisionReason = r.PermissionDecisionReason
				}
			}
		}
		if r.AdditionalContext != "" {
			agg.AdditionalContexts = append(agg.AdditionalContexts, r.AdditionalContext)
		}
		if r.InitialUserMessage != "" {
			agg.InitialUserMessage = r.InitialUserMessage
		}
		if r.Retry {
			agg.Retry = true
		}
		if r.UpdatedInput != nil && r.PermissionBehavior == "" && agg.PermissionBehavior != BehaviorDeny {
			agg.UpdatedInput = r.UpdatedInput
		}
		if r.Outcome == OutcomeSuccess && r.Stdout != "" {
			agg.Stdouts = append(agg.Stdouts, r.Stdout)
		}
	}
	return agg
}

// AggregateResult is the reduced form consumed by call sites
// (AggregatedHookResult).
type AggregateResult struct {
	Blocked                  bool
	BlockingError            string
	HasError                 bool
	Errors                   []string
	SystemMessage            string
	PreventContinuation      bool
	StopReason               string
	PermissionBehavior       string
	PermissionDecisionReason string
	UpdatedInput             map[string]any
	AdditionalContexts       []string
	InitialUserMessage       string
	Retry                    bool
	Stdouts                  []string
}
