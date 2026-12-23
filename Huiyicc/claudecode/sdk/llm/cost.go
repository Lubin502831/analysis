package llm

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/Huiyicc/claudecode/sdk/message"
)

// ModelCosts are USD prices per million tokens (src/utils/modelCost.ts).
type ModelCosts struct {
	InputTokens       float64
	OutputTokens      float64
	PromptCacheWrite  float64
	PromptCacheRead   float64
	WebSearchRequests float64
}

var costTier315 = ModelCosts{InputTokens: 3, OutputTokens: 15, PromptCacheWrite: 3.75, PromptCacheRead: 0.3, WebSearchRequests: 0.01}
var costTier1575 = ModelCosts{InputTokens: 15, OutputTokens: 75, PromptCacheWrite: 18.75, PromptCacheRead: 1.5, WebSearchRequests: 0.01}
var costTier525 = ModelCosts{InputTokens: 5, OutputTokens: 25, PromptCacheWrite: 6.25, PromptCacheRead: 0.5, WebSearchRequests: 0.01}
var costHaiku35 = ModelCosts{InputTokens: 0.8, OutputTokens: 4, PromptCacheWrite: 1, PromptCacheRead: 0.08, WebSearchRequests: 0.01}
var costHaiku45 = ModelCosts{InputTokens: 1, OutputTokens: 5, PromptCacheWrite: 1.25, PromptCacheRead: 0.1, WebSearchRequests: 0.01}

var defaultUnknownModelCost = costTier525

var modelCosts = map[string]ModelCosts{
	"claude-3-5-haiku":  costHaiku35,
	"claude-haiku-4-5":  costHaiku45,
	"claude-3-5-sonnet": costTier315,
	"claude-3-7-sonnet": costTier315,
	"claude-sonnet-4":   costTier315,
	"claude-sonnet-4-5": costTier315,
	"claude-sonnet-4-6": costTier315,
	"claude-opus-4":     costTier1575,
	"claude-opus-4-1":   costTier1575,
	"claude-opus-4-5":   costTier525,
	"claude-opus-4-6":   costTier525,
}

// GetModelCosts resolves the cost tier for a model.
func GetModelCosts(model string) ModelCosts {
	if costs, ok := knownModelCosts(model); ok {
		return costs
	}
	if costs, ok := modelCosts[CanonicalName(ParseUserSpecifiedModel(DefaultMainLoopModel()))]; ok {
		return costs
	}
	return defaultUnknownModelCost
}

var priceModelSuffix = regexp.MustCompile(`(?:[-@][0-9]{8})?(?:-v[0-9]+:[0-9]+)?$`)

func knownModelCosts(model string) (ModelCosts, bool) {
	model = strings.ToLower(NormalizeModelStringForAPI(model))
	for _, prefix := range []string{"us.", "eu.", "apac.", "global.", "anthropic."} {
		model = strings.TrimPrefix(model, prefix)
	}
	// Avoid treating future or custom versions as a known cheaper model.
	model = priceModelSuffix.ReplaceAllString(model, "")
	costs, ok := modelCosts[model]
	return costs, ok
}

// CalculateUSDCost computes the dollar cost of one response's usage.
func CalculateUSDCost(model string, usage *message.Usage) float64 {
	if usage == nil {
		return 0
	}
	costs := GetModelCosts(model)
	if CanonicalName(model) == "claude-opus-4-6" && usage.Additional()["speed"] == "fast" {
		costs = ModelCosts{InputTokens: 30, OutputTokens: 150, PromptCacheWrite: 37.5, PromptCacheRead: 3, WebSearchRequests: 0.01}
	}
	// The aggregate cache count includes 5-minute and 1-hour writes. The
	// latter cost 2x base input, instead of the 5-minute 1.25x rate.
	cacheHour := min(usage.CacheCreationInputTokens, usageCount(usage, "cache_creation", "ephemeral_1h_input_tokens"))
	return float64(usage.InputTokens)/1_000_000*costs.InputTokens +
		float64(usage.OutputTokens)/1_000_000*costs.OutputTokens +
		float64(usage.CacheReadInputTokens)/1_000_000*costs.PromptCacheRead +
		float64(usage.CacheCreationInputTokens-cacheHour)/1_000_000*costs.PromptCacheWrite +
		float64(cacheHour)/1_000_000*costs.InputTokens*2 +
		float64(usageCount(usage, "server_tool_use", "web_search_requests"))*costs.WebSearchRequests
}

func usageCount(usage *message.Usage, group, field string) int64 {
	if usage == nil {
		return 0
	}
	m, _ := usage.Additional()[group].(map[string]any)
	switch n := m[field].(type) {
	case int64:
		return max(0, n)
	case int:
		return max(0, int64(n))
	case float64:
		if n >= 0 && n < 1<<63 {
			return int64(n)
		}
	case json.Number:
		v, _ := n.Int64()
		return max(0, v)
	}
	return 0
}

// CalculateCostFromTokens computes cost from token totals without a full
// usage object.
func CalculateCostFromTokens(model string, input, output, cacheRead, cacheCreation int64) float64 {
	costs := GetModelCosts(model)
	return float64(input)/1_000_000*costs.InputTokens +
		float64(output)/1_000_000*costs.OutputTokens +
		float64(cacheRead)/1_000_000*costs.PromptCacheRead +
		float64(cacheCreation)/1_000_000*costs.PromptCacheWrite
}
