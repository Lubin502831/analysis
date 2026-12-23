package llm

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/Huiyicc/claudecode/sdk/runtimeenv"
)

// First-party model IDs (src/utils/model/configs.ts).
const (
	ModelOpus46     = "claude-opus-4-6"
	ModelOpus45     = "claude-opus-4-5-20251101"
	ModelOpus41     = "claude-opus-4-1-20250805"
	ModelOpus40     = "claude-opus-4-20250514"
	ModelSonnet46   = "claude-sonnet-4-6"
	ModelSonnet45   = "claude-sonnet-4-5-20250929"
	ModelSonnet4    = "claude-sonnet-4-20250514"
	ModelHaiku45    = "claude-haiku-4-5-20251001"
	ModelSonnet37   = "claude-3-7-sonnet-20250219"
	ModelSonnet35V2 = "claude-3-5-sonnet-20241022"
	ModelHaiku35    = "claude-3-5-haiku-20241022"
)

// Context window and output token constants (src/utils/context.ts).
const (
	ModelContextWindowDefault = 200_000
	ContextWindow1M           = 1_000_000
	CompactMaxOutputTokens    = 20_000
	MaxOutputTokensDefault    = 32_000
	MaxOutputTokensUpperLimit = 64_000
	CappedDefaultMaxTokens    = 8_000
	EscalatedMaxTokens        = 64_000
)

var oneMSuffix = regexp.MustCompile(`(?i)\[(1|2)m]`)
var trailingOneMSuffix = regexp.MustCompile(`(?i)\[(1|2)m]$`)

// NormalizeModelStringForAPI strips the [1m]/[2m] context suffix before the
// model string is sent to the API.
func NormalizeModelStringForAPI(model string) string {
	return oneMSuffix.ReplaceAllString(model, "")
}

// Has1MContext reports whether the model string carries the [1m] suffix.
func Has1MContext(model string, envs ...*runtimeenv.Environment) bool {
	if IsEnvTruthy(runtimeenv.Optional(envs...).Get("CLAUDE_CODE_DISABLE_1M_CONTEXT")) {
		return false
	}
	return oneMSuffix.MatchString(model)
}

// ModelSupports1M reports whether the model family supports the 1M context
// beta.
func ModelSupports1M(model string, envs ...*runtimeenv.Environment) bool {
	if Has1MContext(model, envs...) {
		return true
	}
	canonical := CanonicalName(model)
	return strings.Contains(canonical, "claude-sonnet-4") || strings.Contains(canonical, "opus-4-6")
}

// ContextWindowForModel returns the context window used for local decisions
// (auto-compact thresholds, warnings).
func ContextWindowForModel(model string, envs ...*runtimeenv.Environment) int {
	if Has1MContext(model, envs...) {
		return ContextWindow1M
	}
	return ModelContextWindowDefault
}

// CanonicalName maps a first-party model ID to its canonical short name by
// stripping date and provider suffixes (src/utils/model/model.ts
// firstPartyNameToCanonical).
func CanonicalName(name string) string {
	lower := strings.ToLower(name)
	checks := []struct{ fragment, canonical string }{
		{"claude-opus-4-6", "claude-opus-4-6"},
		{"claude-opus-4-5", "claude-opus-4-5"},
		{"claude-opus-4-1", "claude-opus-4-1"},
		{"claude-opus-4", "claude-opus-4"},
		{"claude-sonnet-4-6", "claude-sonnet-4-6"},
		{"claude-sonnet-4-5", "claude-sonnet-4-5"},
		{"claude-sonnet-4", "claude-sonnet-4"},
		{"claude-haiku-4-5", "claude-haiku-4-5"},
		{"claude-3-7-sonnet", "claude-3-7-sonnet"},
		{"claude-3-5-sonnet", "claude-3-5-sonnet"},
		{"claude-3-5-haiku", "claude-3-5-haiku"},
		{"claude-3-opus", "claude-3-opus"},
		{"claude-3-sonnet", "claude-3-sonnet"},
		{"claude-3-haiku", "claude-3-haiku"},
	}
	for _, check := range checks {
		if strings.Contains(lower, check.fragment) {
			return check.canonical
		}
	}
	return strings.TrimSuffix(lower, "[1m]")
}

// DefaultMainLoopModel returns the built-in default for external users.
func DefaultMainLoopModel() string {
	return ModelSonnet46
}

// DefaultOpusModel / DefaultSonnetModel / DefaultHaikuModel honor the
// ANTHROPIC_DEFAULT_*_MODEL overrides.
func DefaultOpusModel(envs ...*runtimeenv.Environment) string {
	if v := runtimeenv.Optional(envs...).Get("ANTHROPIC_DEFAULT_OPUS_MODEL"); v != "" {
		return v
	}
	return ModelOpus46
}

func DefaultSonnetModel(envs ...*runtimeenv.Environment) string {
	if v := runtimeenv.Optional(envs...).Get("ANTHROPIC_DEFAULT_SONNET_MODEL"); v != "" {
		return v
	}
	return ModelSonnet46
}

func DefaultHaikuModel(envs ...*runtimeenv.Environment) string {
	if v := runtimeenv.Optional(envs...).Get("ANTHROPIC_DEFAULT_HAIKU_MODEL"); v != "" {
		return v
	}
	return ModelHaiku45
}

// SmallFastModel returns the model used for side queries.
func SmallFastModel(envs ...*runtimeenv.Environment) string {
	if v := runtimeenv.Optional(envs...).Get("ANTHROPIC_SMALL_FAST_MODEL"); v != "" {
		return v
	}
	return DefaultHaikuModel(envs...)
}

var legacyOpusFirstParty = map[string]bool{
	"claude-opus-4-20250514":   true,
	"claude-opus-4-1-20250805": true,
	"claude-opus-4-0":          true,
	"claude-opus-4-1":          true,
}

// ParseUserSpecifiedModel resolves user-facing aliases and the [1m] suffix
// (src/utils/model/model.ts parseUserSpecifiedModel).
func ParseUserSpecifiedModel(modelInput string, envs ...*runtimeenv.Environment) string {
	trimmed := strings.TrimSpace(modelInput)
	normalized := strings.ToLower(trimmed)

	has1M := Has1MContext(normalized, envs...)
	modelString := trimmed
	if has1M {
		modelString = strings.TrimSpace(trailingOneMSuffix.ReplaceAllString(normalized, ""))
	} else {
		modelString = normalized
	}

	switch modelString {
	case "opusplan":
		return DefaultSonnetModel(envs...) + oneMSuffixFor(has1M)
	case "sonnet":
		return DefaultSonnetModel(envs...) + oneMSuffixFor(has1M)
	case "haiku":
		return DefaultHaikuModel(envs...) + oneMSuffixFor(has1M)
	case "opus":
		return DefaultOpusModel(envs...) + oneMSuffixFor(has1M)
	case "best":
		return DefaultOpusModel(envs...)
	}

	if legacyOpusFirstParty[modelString] && !IsEnvTruthy(runtimeenv.Optional(envs...).Get("CLAUDE_CODE_DISABLE_LEGACY_MODEL_REMAP")) {
		return DefaultOpusModel(envs...) + oneMSuffixFor(has1M)
	}

	if has1M {
		return strings.TrimSpace(trailingOneMSuffix.ReplaceAllString(trimmed, "")) + "[1m]"
	}
	return trimmed
}

func oneMSuffixFor(has bool) string {
	if has {
		return "[1m]"
	}
	return ""
}

// MainLoopModel resolves the effective main-loop model. Priority: session
// override (--model, /model) > ANTHROPIC_MODEL > settings model > default.
func MainLoopModel(override *string, settingsModel *string, availableModels []string, envs ...*runtimeenv.Environment) string {
	specified := ""
	if override != nil && *override != "" {
		specified = *override
	} else if v := runtimeenv.Optional(envs...).Get("ANTHROPIC_MODEL"); v != "" {
		specified = v
	} else if settingsModel != nil && *settingsModel != "" {
		specified = *settingsModel
	}
	if specified != "" {
		if !ModelAllowed(specified, availableModels, envs...) {
			specified = ""
		}
	}
	if specified == "" {
		return ParseUserSpecifiedModel(DefaultMainLoopModel(), envs...)
	}
	return ParseUserSpecifiedModel(specified, envs...)
}

// GetModelMaxOutputTokens returns the default and upper limit for max output
// tokens (src/utils/context.ts getModelMaxOutputTokens).
func GetModelMaxOutputTokens(model string) (def int, upper int) {
	m := CanonicalName(model)
	switch {
	case strings.Contains(m, "opus-4-6"):
		def, upper = 64_000, 128_000
	case strings.Contains(m, "sonnet-4-6"):
		def, upper = 32_000, 128_000
	case strings.Contains(m, "opus-4-5"), strings.Contains(m, "sonnet-4"), strings.Contains(m, "haiku-4"):
		def, upper = 32_000, 64_000
	case strings.Contains(m, "opus-4-1"), strings.Contains(m, "opus-4"):
		def, upper = 32_000, 32_000
	case strings.Contains(m, "claude-3-opus"):
		def, upper = 4_096, 4_096
	case strings.Contains(m, "claude-3-sonnet"):
		def, upper = 8_192, 8_192
	case strings.Contains(m, "claude-3-haiku"):
		def, upper = 4_096, 4_096
	case strings.Contains(m, "3-5-sonnet"), strings.Contains(m, "3-5-haiku"):
		def, upper = 8_192, 8_192
	case strings.Contains(m, "3-7-sonnet"):
		def, upper = 32_000, 64_000
	default:
		def, upper = MaxOutputTokensDefault, MaxOutputTokensUpperLimit
	}
	return def, upper
}

// MaxOutputTokensForModel applies the slot-reservation cap (off by default;
// enabled with CLAUDE_CODE_ENABLE_TOKENS_CAP) and the
// CLAUDE_CODE_MAX_OUTPUT_TOKENS env override.
func MaxOutputTokensForModel(model string, envs ...*runtimeenv.Environment) int {
	def, upper := GetModelMaxOutputTokens(model)
	effective := def
	if IsEnvTruthy(runtimeenv.Optional(envs...).Get("CLAUDE_CODE_ENABLE_TOKENS_CAP")) && def > CappedDefaultMaxTokens {
		effective = CappedDefaultMaxTokens
	}
	if v := runtimeenv.Optional(envs...).Get("CLAUDE_CODE_MAX_OUTPUT_TOKENS"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			if parsed > upper {
				return upper
			}
			return parsed
		}
	}
	return effective
}

// IsEnvTruthy mirrors config.IsEnvTruthy without an import cycle.
func IsEnvTruthy(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
