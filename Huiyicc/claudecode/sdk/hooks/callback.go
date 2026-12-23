package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
	"unicode"
)

// CallbackExchange is supplied only by the SDK host, never by settings JSON.
type CallbackExchange func(context.Context, string, Input) (json.RawMessage, error)

// Callbacks is shared by the session and copied agent Executors. Published
// configurations are immutable; taking a snapshot never holds a lock over I/O.
type Callbacks struct {
	mu       sync.RWMutex
	config   Config
	exchange CallbackExchange
}

func NewCallbacks(exchange CallbackExchange) *Callbacks { return &Callbacks{exchange: exchange} }

func (c *Callbacks) Register(config Config) {
	if c == nil {
		return
	}
	copy := Config{}
	for event, matchers := range config {
		for _, matcher := range matchers {
			matcher.Hooks = append([]Hook(nil), matcher.Hooks...)
			copy[event] = append(copy[event], matcher)
		}
	}
	c.mu.Lock()
	c.config = copy
	c.mu.Unlock()
}

func (c *Callbacks) count(event string) int {
	if c == nil {
		return 0
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.exchange == nil {
		return 0
	}
	return c.config.Count(event)
}

func (c *Callbacks) matching(event, query string) []Hook {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.exchange == nil {
		return nil
	}
	return c.config.MatchingHooks(event, query)
}

// ParseCallbacks validates a complete SDK initialize.hooks batch before it is
// published. Unsupported events must not silently register without a firing site.
func ParseCallbacks(raw json.RawMessage) (Config, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if len(raw) > 1<<20 {
		return nil, fmt.Errorf("initialize hooks exceeds 1 MiB")
	}
	var events map[string][]json.RawMessage
	if json.Unmarshal(raw, &events) != nil || events == nil {
		return nil, fmt.Errorf("initialize hooks must be an object of matcher arrays")
	}
	config := Config{}
	totalMatchers, totalCallbacks := 0, 0
	for event, matchers := range events {
		switch event {
		case EventPreToolUse, EventPostToolUse, EventPostToolUseFail, EventPermissionDenied,
			EventUserPromptSubmit, EventSessionStart, EventStop, EventPreCompact,
			EventPostCompact, EventTaskCreated, EventTaskCompleted, EventInstructionsLoaded,
			EventSubagentStart, EventSubagentStop, EventSessionEnd, EventPermissionRequest:
		default:
			return nil, fmt.Errorf("SDK hook event %q is not supported yet", event)
		}
		if matchers == nil {
			return nil, fmt.Errorf("SDK hook %s requires a matcher array", event)
		}
		for _, raw := range matchers {
			var value struct {
				Matcher *string   `json:"matcher"`
				IDs     []*string `json:"hookCallbackIds"`
				Timeout *float64  `json:"timeout"`
			}
			if json.Unmarshal(raw, &value) != nil || value.IDs == nil {
				return nil, fmt.Errorf("SDK hook %s requires matcher objects with hookCallbackIds arrays", event)
			}
			var fields map[string]json.RawMessage
			_ = json.Unmarshal(raw, &fields)
			if string(fields["matcher"]) == "null" || string(fields["timeout"]) == "null" {
				return nil, fmt.Errorf("SDK hook matcher and timeout cannot be null")
			}
			totalMatchers++
			totalCallbacks += len(value.IDs)
			if totalMatchers > 128 || totalCallbacks > 256 {
				return nil, fmt.Errorf("SDK hooks exceed 128 matchers or 256 callback references")
			}
			matcher := Matcher{}
			if value.Matcher != nil {
				matcher.Matcher = *value.Matcher
			}
			if len(matcher.Matcher) > 8192 {
				return nil, fmt.Errorf("SDK hook matcher exceeds 8192 bytes")
			}
			timeout := time.Duration(defaultTimeoutMS) * time.Millisecond
			if value.Timeout != nil {
				seconds := *value.Timeout
				if seconds < 0 || seconds > float64(math.MaxInt64/int64(time.Second)) {
					return nil, fmt.Errorf("SDK hook timeout is outside Go duration range")
				}
				if seconds > 0 {
					timeout = time.Duration(seconds * float64(time.Second))
					if timeout == 0 {
						return nil, fmt.Errorf("SDK hook timeout must be at least one nanosecond")
					}
				}
			}
			for _, id := range value.IDs {
				if id == nil || strings.TrimSpace(*id) == "" || len(*id) > 256 || strings.IndexFunc(*id, unicode.IsControl) >= 0 {
					return nil, fmt.Errorf("SDK hook callback ID must contain 1 to 256 bytes without control characters")
				}
				matcher.Hooks = append(matcher.Hooks, Hook{Type: "callback", Command: "callback:" + *id, callbackID: *id, callbackTimeout: timeout})
			}
			config[event] = append(config[event], matcher)
		}
	}
	return config, nil
}

func (c *Callbacks) run(ctx context.Context, hook Hook, input Input, overrideMS int) Result {
	timeout := hook.callbackTimeout
	if overrideMS > 0 && time.Duration(overrideMS)*time.Millisecond < timeout {
		timeout = time.Duration(overrideMS) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	raw, err := c.exchange(ctx, hook.callbackID, input)
	if ctx.Err() != nil {
		return Result{Hook: hook, Outcome: OutcomeCancelled, Output: "Hook cancelled"}
	}
	if err == nil {
		raw, err = parseCallbackOutput(raw, input.HookEventName)
	}
	if err != nil {
		return Result{Hook: hook, Outcome: OutcomeNonBlockingError, Output: err.Error(), BlockingError: err.Error()}
	}
	var envelope struct {
		Async bool `json:"async"`
	}
	_ = json.Unmarshal(raw, &envelope)
	if envelope.Async {
		// The SDK callback owns its background work, just as in the reference.
		// A later result is not a second response to this completed request.
		return Result{Hook: hook, Outcome: OutcomeSuccess}
	}
	result := evaluate(hook, execOutput{Stdout: string(raw)}, input.HookEventName)
	result.Output = "" // Callback JSON is not command stdout or compact instructions.
	return result
}

func validateCallbackOutput(raw json.RawMessage, event string) error {
	_, err := parseCallbackOutput(raw, event)
	return err
}

// Only fields belonging to the event's output schema reach the common executor.
// Unknown fields are stripped as in the reference Zod object schemas.
func parseCallbackOutput(raw json.RawMessage, event string) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if len(raw) > 8<<20 || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, fmt.Errorf("SDK hook response must be an object of at most 8 MiB")
	}
	check := func(values map[string]json.RawMessage, name string, target any) error {
		value, ok := values[name]
		if !ok {
			return nil
		}
		if string(value) == "null" || json.Unmarshal(value, target) != nil {
			return fmt.Errorf("invalid SDK hook response field %s", name)
		}
		return nil
	}
	var async bool
	if err := check(fields, "async", &async); err != nil {
		return nil, err
	}
	if async {
		var timeout float64
		return json.RawMessage(`{"async":true}`), check(fields, "asyncTimeout", &timeout)
	}
	retained := map[string]bool{"continue": true, "suppressOutput": true, "stopReason": true, "decision": true, "reason": true, "systemMessage": true, "hookSpecificOutput": true}
	for name := range fields {
		if !retained[name] {
			delete(fields, name)
		}
	}
	for _, key := range []string{"continue", "suppressOutput"} {
		var flag bool
		if err := check(fields, key, &flag); err != nil {
			return nil, err
		}
	}
	for _, key := range []string{"stopReason", "decision", "reason", "systemMessage"} {
		var text string
		if err := check(fields, key, &text); err != nil {
			return nil, err
		}
	}
	if specific, exists := fields["hookSpecificOutput"]; exists {
		var values map[string]json.RawMessage
		if json.Unmarshal(specific, &values) != nil || values == nil {
			return nil, fmt.Errorf("invalid SDK hookSpecificOutput")
		}
		var name string
		if json.Unmarshal(values["hookEventName"], &name) != nil || name != event {
			return nil, fmt.Errorf("SDK hook response event does not match %s", event)
		}
		allowed := map[string]bool{"hookEventName": true}
		unsupported := ""
		switch event {
		case EventPermissionRequest:
			allowed["decision"] = true
		case EventPreToolUse:
			for _, key := range []string{"permissionDecision", "permissionDecisionReason", "updatedInput", "additionalContext"} {
				allowed[key] = true
			}
		case EventSessionStart:
			allowed["initialUserMessage"], allowed["additionalContext"] = true, true
			unsupported = "watchPaths"
		case EventPostToolUse:
			allowed["additionalContext"], allowed["updatedMCPToolOutput"] = true, true
		case EventPostToolUseFail, EventUserPromptSubmit, EventSubagentStart:
			allowed["additionalContext"] = true
		case EventPermissionDenied:
			unsupported = "retry"
		default:
			return nil, fmt.Errorf("hookSpecificOutput is not supported for %s", event)
		}
		if _, exists := values[unsupported]; unsupported != "" && exists {
			return nil, fmt.Errorf("SDK hook output %s is not supported yet", unsupported)
		}
		for name := range values {
			if !allowed[name] {
				delete(values, name)
			}
		}
		for _, key := range []string{"permissionDecision", "permissionDecisionReason", "additionalContext", "initialUserMessage"} {
			var text string
			if err := check(values, key, &text); err != nil {
				return nil, err
			}
		}
		var input map[string]any
		if err := check(values, "updatedInput", &input); err != nil {
			return nil, err
		}
		fields["hookSpecificOutput"], _ = json.Marshal(values)
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	var output JSONOutput
	if err := json.Unmarshal(raw, &output); err != nil {
		return nil, err
	}
	return raw, validateJSONOutput(&output)
}
