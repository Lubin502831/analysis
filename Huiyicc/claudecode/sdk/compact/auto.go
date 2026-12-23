package compact

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Huiyicc/claudecode/sdk/llm"
	"github.com/Huiyicc/claudecode/sdk/message"
	"github.com/Huiyicc/claudecode/sdk/runtimeenv"
)

// Threshold buffers (autoCompact.ts).
const (
	autocompactBufferTokens        = 13_000
	manualCompactBufferTokens      = 3_000
	maxOutputTokensForSummary      = 20_000
	maxConsecutiveAutocompactFails = 3
)

// EffectiveContextWindowSize returns the context window minus the reserved
// summary output budget (getEffectiveContextWindowSize).
// CLAUDE_CODE_AUTO_COMPACT_WINDOW can lower the window.
func EffectiveContextWindowSize(model string, envs ...*runtimeenv.Environment) int {
	reserved := llm.MaxOutputTokensForModel(model, envs...)
	if reserved > maxOutputTokensForSummary {
		reserved = maxOutputTokensForSummary
	}
	if reserved < 0 {
		reserved = 0
	}
	window := llm.ContextWindowForModel(model, envs...)
	if parsed, ok := lenientInt(runtimeenv.Optional(envs...).Get("CLAUDE_CODE_AUTO_COMPACT_WINDOW")); ok && parsed > 0 && parsed < window {
		window = parsed
	}
	return window - reserved
}

// AutoCompactThreshold is the token count that triggers auto-compaction
// (getAutoCompactThreshold); CLAUDE_AUTOCOMPACT_PCT_OVERRIDE (1-100)
// switches to a percentage-of-window threshold, capped by the default.
func AutoCompactThreshold(model string, envs ...*runtimeenv.Environment) int {
	effectiveWindow := EffectiveContextWindowSize(model, envs...)
	threshold := effectiveWindow - autocompactBufferTokens
	if parsed, ok := lenientFloat(runtimeenv.Optional(envs...).Get("CLAUDE_AUTOCOMPACT_PCT_OVERRIDE")); ok && parsed > 0 && parsed <= 100 {
		percentageThreshold := int(float64(effectiveWindow) * parsed / 100)
		if percentageThreshold < threshold {
			return percentageThreshold
		}
	}
	return threshold
}

// BlockingLimit is the local prompt-too-long preempt threshold
// (calculateTokenWarningState's isAtBlockingLimit): the effective window
// minus the manual-compact buffer; CLAUDE_CODE_BLOCKING_LIMIT_OVERRIDE
// replaces it when positive.
func BlockingLimit(model string, envs ...*runtimeenv.Environment) int {
	if parsed, ok := lenientInt(runtimeenv.Optional(envs...).Get("CLAUDE_CODE_BLOCKING_LIMIT_OVERRIDE")); ok && parsed > 0 {
		return parsed
	}
	return EffectiveContextWindowSize(model, envs...) - manualCompactBufferTokens
}

// IsAutoCompactEnabled honors DISABLE_COMPACT / DISABLE_AUTO_COMPACT and
// the ~/.claude.json autoCompactEnabled flag (default true).
func IsAutoCompactEnabled(homeDir string, envs ...*runtimeenv.Environment) bool {
	if isEnvTruthy(runtimeenv.Optional(envs...).Get("DISABLE_COMPACT")) {
		return false
	}
	if isEnvTruthy(runtimeenv.Optional(envs...).Get("DISABLE_AUTO_COMPACT")) {
		return false
	}
	var parsed struct {
		AutoCompactEnabled *bool `json:"autoCompactEnabled"`
	}
	data, err := os.ReadFile(filepath.Join(homeDir, ".claude.json"))
	if err == nil {
		_ = json.Unmarshal(data, &parsed)
	}
	if parsed.AutoCompactEnabled != nil {
		return *parsed.AutoCompactEnabled
	}
	return true
}

// ShouldAutoCompact reports whether the estimated context has crossed the
// auto-compact threshold (shouldAutoCompact).
func ShouldAutoCompact(messages []message.Message, model, homeDir string, envs ...*runtimeenv.Environment) bool {
	if !IsAutoCompactEnabled(homeDir, envs...) {
		return false
	}
	tokens := EstimateMessages(messages)
	return tokens >= AutoCompactThreshold(model, envs...)
}

// isEnvTruthy matches the TS env helper for "1"/"true"/"yes" (case-insensitive).
func isEnvTruthy(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes":
		return true
	}
	return false
}

// lenientInt parses a leading integer like JS parseInt ("150000junk" →
// 150000); ok is false when no digits lead the string.
func lenientInt(value string) (int, bool) {
	digits := leadingNumber(value, false)
	if digits == "" {
		return 0, false
	}
	parsed, err := strconv.Atoi(digits)
	if err != nil {
		return 0, false
	}
	return parsed, true
}

// lenientFloat parses a leading float like JS parseFloat ("1.5x" → 1.5).
func lenientFloat(value string) (float64, bool) {
	digits := leadingNumber(value, true)
	if digits == "" {
		return 0, false
	}
	parsed, err := strconv.ParseFloat(digits, 64)
	if err != nil {
		return 0, false
	}
	return parsed, true
}

func leadingNumber(value string, decimal bool) string {
	end := 0
	for end < len(value) {
		c := value[end]
		switch {
		case c >= '0' && c <= '9':
		case (c == '+' || c == '-') && end == 0:
		case c == '.' && decimal && !strings.Contains(value[:end], "."):
		default:
			return digitsOnly(value[:end])
		}
		end++
	}
	return digitsOnly(value[:end])
}

// digitsOnly rejects sign/dot-only prefixes that carry no digits (NaN).
func digitsOnly(prefix string) string {
	if strings.Trim(prefix, "+-.") == "" {
		return ""
	}
	return prefix
}
