// Package hooks ports the settings-driven hook subsystem
// (src/utils/hooks.ts + src/schemas/hooks.ts): configuration parsing,
// matcher selection, command subprocess execution, and output protocol.
package hooks

import (
	"math"
	"regexp"
	"strings"
	"time"
)

// Hook events used by the ported surface (HOOK_EVENTS subset; the remainder
// exists in the wire protocol but has no firing site yet).
const (
	EventPreToolUse         = "PreToolUse"
	EventPostToolUse        = "PostToolUse"
	EventPostToolUseFail    = "PostToolUseFailure"
	EventNotification       = "Notification"
	EventUserPromptSubmit   = "UserPromptSubmit"
	EventSessionStart       = "SessionStart"
	EventSessionEnd         = "SessionEnd"
	EventStop               = "Stop"
	EventSubagentStart      = "SubagentStart"
	EventSubagentStop       = "SubagentStop"
	EventPreCompact         = "PreCompact"
	EventPostCompact        = "PostCompact"
	EventPermissionDenied   = "PermissionDenied"
	EventPermissionRequest  = "PermissionRequest"
	EventTaskCreated        = "TaskCreated"
	EventTaskCompleted      = "TaskCompleted"
	EventInstructionsLoaded = "InstructionsLoaded"
)

// Hook is one entry of a matcher's hook list. Only command hooks execute;
// prompt/http/agent hooks parse but are skipped with a recorded reason.
type Hook struct {
	Type            string `json:"type"`
	Command         string `json:"command"`
	If              string `json:"if,omitempty"`
	Shell           string `json:"shell,omitempty"`
	Timeout         int    `json:"timeout,omitempty"`
	callbackID      string
	callbackTimeout time.Duration
}

// Supported reports whether this hook type has a ported executor.
func (h Hook) Supported() bool {
	return h.Type == "command"
}

// TimeoutMs resolves the per-hook timeout (hook.timeout seconds, else the
// 10-minute default).
func (h Hook) TimeoutMs() int {
	if h.Timeout > 0 && int64(h.Timeout) <= math.MaxInt64/int64(time.Second) && h.Timeout <= math.MaxInt/1000 {
		return h.Timeout * 1000
	}
	return defaultTimeoutMS
}

// Matcher is one {matcher, hooks} entry of an event's list.
type Matcher struct {
	Matcher string `json:"matcher"`
	Hooks   []Hook `json:"hooks"`
}

// Config is the hooks section of settings (HooksSettings).
type Config map[string][]Matcher

// simpleMatcher matches the TS fast path: plain names and pipes only.
var simpleMatcher = regexp.MustCompile(`^[a-zA-Z0-9_|]+$`)

// LegacyToolAliases maps renamed tool names back to their canonical form for
// matcher comparison (LEGACY_TOOL_NAME_ALIASES; empty until tools rename).
var LegacyToolAliases = map[string]string{}

func normalizeLegacyToolName(name string) string {
	if alias, ok := LegacyToolAliases[name]; ok {
		return alias
	}
	return name
}

// MatchesPattern ports matchesPattern: empty or "*" matches everything; a
// matcher of plain names/pipes does exact comparison; anything else is a
// regular expression.
func MatchesPattern(matchQuery, matcher string) bool {
	if matcher == "" || matcher == "*" {
		return true
	}
	if simpleMatcher.MatchString(matcher) {
		if strings.Contains(matcher, "|") {
			for _, part := range strings.Split(matcher, "|") {
				if matchQuery == normalizeLegacyToolName(strings.TrimSpace(part)) {
					return true
				}
			}
			return false
		}
		return matchQuery == normalizeLegacyToolName(matcher)
	}
	re, err := regexp.Compile(matcher)
	if err != nil {
		return false
	}
	return re.MatchString(matchQuery)
}

// MatchQuery returns the value a matcher compares against for one event
// (getMatchingHooks's switch).
func MatchQuery(event string, input Input) string {
	switch event {
	case EventPreToolUse, EventPostToolUse, EventPostToolUseFail,
		EventPermissionRequest, EventPermissionDenied:
		return input.ToolName
	case EventSessionStart:
		return input.Source
	case EventPreCompact, EventPostCompact:
		return input.Trigger
	case EventNotification:
		return input.NotificationType
	case EventSessionEnd:
		return input.Reason
	case EventSubagentStart, EventSubagentStop:
		return input.AgentType
	case EventInstructionsLoaded:
		return input.LoadReason
	}
	return ""
}

// MatchingHooks selects the command hooks configured for an event whose
// matcher accepts the query (getMatchingHooks). Matchers with no query
// requirement match all entries.
func (c Config) MatchingHooks(event string, query string) []Hook {
	var matched []Hook
	for _, matcher := range c[event] {
		if query != "" && matcher.Matcher != "" && !MatchesPattern(query, matcher.Matcher) {
			continue
		}
		matched = append(matched, matcher.Hooks...)
	}
	return matched
}

// Count returns the number of configured hooks for an event, used for the
// cheap has-any-hooks pre-checks.
func (c Config) Count(event string) int {
	n := 0
	for _, matcher := range c[event] {
		n += len(matcher.Hooks)
	}
	return n
}
