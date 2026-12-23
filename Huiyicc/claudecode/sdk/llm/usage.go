package llm

import (
	"fmt"
	"math"
	"sort"

	"github.com/Huiyicc/claudecode/sdk/message"
)

// ModelUsage matches the SDK's per-model accounting. Costs are summed per
// request, since cache TTL and service tier may vary between requests.
type ModelUsage struct {
	InputTokens              int64   `json:"inputTokens"`
	OutputTokens             int64   `json:"outputTokens"`
	CacheReadInputTokens     int64   `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int64   `json:"cacheCreationInputTokens"`
	WebSearchRequests        int64   `json:"webSearchRequests"`
	CostUSD                  float64 `json:"costUSD"`
	ContextWindow            int     `json:"contextWindow"`
	MaxOutputTokens          int     `json:"maxOutputTokens"`
}

// CostEstimate describes the limits of local accounting. It is never a
// provider invoice: custom pricing and unreported usage cannot be inferred.
type CostEstimate struct {
	Pricing            string   `json:"pricing"`
	UnknownModels      []string `json:"unknown_models"`
	IncompleteRequests int64    `json:"incomplete_requests"`
}

type UsageSnapshot struct {
	TotalCostUSD  float64
	APIDurationMS int64
	Models        map[string]ModelUsage
	Estimate      CostEstimate
}

func (c *Client) recordUsage(model, requestedModel string, usage *message.Usage, incomplete bool) {
	c.usageMu.Lock()
	defer c.usageMu.Unlock()
	if incomplete {
		c.incompleteRequests++
	}
	if usage == nil || model == "" || model == message.SyntheticModel {
		return
	}
	if c.modelUsage == nil {
		c.modelUsage = map[string]ModelUsage{}
	}
	u := c.modelUsage[model]
	u.InputTokens += usage.InputTokens
	u.OutputTokens += usage.OutputTokens
	u.CacheReadInputTokens += usage.CacheReadInputTokens
	u.CacheCreationInputTokens += usage.CacheCreationInputTokens
	u.WebSearchRequests += usageCount(usage, "server_tool_use", "web_search_requests")
	capabilityModel := CapabilityModel(model, c.opts.ModelOverrides)
	u.CostUSD += CalculateUSDCost(capabilityModel, usage)
	u.ContextWindow = max(u.ContextWindow, ContextWindowForModel(CapabilityModel(requestedModel, c.opts.ModelOverrides, c.opts.Environment), c.opts.Environment))
	u.MaxOutputTokens, _ = GetModelMaxOutputTokens(capabilityModel)
	c.modelUsage[model] = u
}

// UsageSnapshot returns one consistent copy for /cost and SDK results. All
// calls made by this client (including retries and helpers) share the ledger.
// A new process starts a new ledger even when resuming a transcript.
func (c *Client) UsageSnapshot() UsageSnapshot {
	c.usageMu.Lock()
	defer c.usageMu.Unlock()
	s := UsageSnapshot{
		Models:        make(map[string]ModelUsage, len(c.modelUsage)),
		APIDurationMS: c.apiDurationMS.Load(),
		Estimate:      CostEstimate{Pricing: "bundled-anthropic-estimate", UnknownModels: []string{}, IncompleteRequests: c.incompleteRequests},
	}
	for model, u := range c.modelUsage {
		s.Models[model] = u
		s.TotalCostUSD += u.CostUSD
		if _, known := knownModelCosts(CapabilityModel(model, c.opts.ModelOverrides)); !known {
			s.Estimate.UnknownModels = append(s.Estimate.UnknownModels, model)
		}
	}
	sort.Strings(s.Estimate.UnknownModels)
	return s
}

func (c *Client) TotalModelUsage() map[string]ModelUsage { return c.UsageSnapshot().Models }
func (c *Client) TotalCostUSD() float64                  { return c.UsageSnapshot().TotalCostUSD }

// BudgetExceededError is terminal and must not trigger retries or fallback.
type BudgetExceededError struct {
	LimitUSD float64
	CostUSD  float64
}

func (e *BudgetExceededError) Error() string {
	return fmt.Sprintf("Reached maximum budget ($%g); recorded estimated cost $%g", e.LimitUSD, e.CostUSD)
}

// CheckBudget admits new work using settled requests. Concurrent work that
// has already started is allowed to finish and can overshoot the limit.
func (c *Client) CheckBudget() error {
	limit := c.opts.MaxBudgetUSD
	if limit == 0 {
		return nil
	}
	if limit < 0 || math.IsNaN(limit) || math.IsInf(limit, 0) {
		return fmt.Errorf("max budget USD must be finite and greater than zero")
	}
	cost := c.TotalCostUSD()
	if cost >= limit {
		return &BudgetExceededError{LimitUSD: limit, CostUSD: cost}
	}
	return nil
}
