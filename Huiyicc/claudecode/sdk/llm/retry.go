package llm

import (
	"context"
	"errors"
	"math"
	"math/rand"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Huiyicc/claudecode/sdk/runtimeenv"
)

// Retry constants (src/services/api/withRetry.ts).
const (
	DefaultMaxRetries = 10
	FloorOutputTokens = 3000
	Max529Retries     = 3
	BaseDelayMS       = 500
	retryMaxDelayMS   = 32_000
)

const repeated529ErrorMessage = "Repeated 529 Overloaded errors"

var overflowRegex = regexp.MustCompile(`input length and ` + "`max_tokens`" + ` exceed context limit: (\d+) \+ (\d+) > (\d+)`)

// foreground529RetrySources lists query sources the user blocks on; other
// sources bail immediately on 529 to avoid amplifying capacity cascades.
var foreground529RetrySources = map[string]bool{
	"repl_main_thread": true,
	"sdk":              true,
	"agent:custom":     true,
	"agent:default":    true,
	"agent:builtin":    true,
	"compact":          true,
	"hook_agent":       true,
	"hook_prompt":      true,
	"side_question":    true,
	"auto_mode":        true,
}

func shouldRetry529(querySource string) bool {
	return querySource == "" || foreground529RetrySources[querySource]
}

// FallbackTriggeredError signals the caller to switch to the fallback model
// after repeated 529s.
type FallbackTriggeredError struct {
	FromModel string
	ToModel   string
}

func (e *FallbackTriggeredError) Error() string {
	return "fallback triggered: switching from " + e.FromModel + " to " + e.ToModel
}

// CannotRetryError wraps the terminal failure of the retry loop.
type CannotRetryError struct {
	Err error
}

func (e *CannotRetryError) Error() string {
	return e.Err.Error()
}

func (e *CannotRetryError) Unwrap() error {
	return e.Err
}

// RetryContext carries mutable per-loop state, mirroring the TS RetryContext.
type RetryContext struct {
	MaxTokensOverride int
}

// OverflowData holds parsed values from a max_tokens context overflow error.
type OverflowData struct {
	InputTokens  int64
	MaxTokens    int64
	ContextLimit int64
}

// ParseMaxTokensContextOverflowError extracts token counts from the API's
// overflow message.
func ParseMaxTokensContextOverflowError(err error) *OverflowData {
	apiErr, ok := err.(*APIError)
	if !ok || apiErr.StatusCode != 400 || apiErr.Message == "" {
		return nil
	}
	m := overflowRegex.FindStringSubmatch(apiErr.Message)
	if m == nil {
		return nil
	}
	input, err1 := strconv.ParseInt(m[1], 10, 64)
	maxTokens, err2 := strconv.ParseInt(m[2], 10, 64)
	limit, err3 := strconv.ParseInt(m[3], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return nil
	}
	return &OverflowData{InputTokens: input, MaxTokens: maxTokens, ContextLimit: limit}
}

// is529 matches status 529 or an overloaded_error body regardless of where
// the marker text appears (message or raw body — goai classifies mid-stream
// overloads with status 0).
func is529(err error) bool {
	apiErr, ok := err.(*APIError)
	if !ok {
		return false
	}
	if apiErr.StatusCode == 529 {
		return true
	}
	return strings.Contains(apiErr.Message, `"type":"overloaded_error"`) ||
		strings.Contains(apiErr.ResponseBody, `"type":"overloaded_error"`)
}

// isNonCustomOpusModel gates 529 fallback counting (withRetry.ts: only
// non-custom Opus primaries count unless FALLBACK_FOR_ALL_PRIMARY_MODELS).
func isNonCustomOpusModel(model string) bool {
	switch NormalizeModelStringForAPI(model) {
	case ModelOpus46, ModelOpus45, ModelOpus41, ModelOpus40:
		return true
	}
	return false
}

func isConnectionError(err error) bool {
	if err == nil {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "broken pipe")
}

// ShouldRetry decides retryability for one error
// (withRetry.ts shouldRetry).
func ShouldRetry(err error) bool {
	apiErr, ok := err.(*APIError)
	if !ok {
		return isConnectionError(err)
	}
	if apiErr.IsConnection {
		return true
	}
	if strings.Contains(apiErr.Message, `"type":"overloaded_error"`) ||
		strings.Contains(apiErr.ResponseBody, `"type":"overloaded_error"`) {
		return true
	}
	if ParseMaxTokensContextOverflowError(err) != nil {
		return true
	}
	if header, ok := apiErr.header("x-should-retry"); ok {
		if header == "true" {
			return true
		}
		if header == "false" {
			return false
		}
	}
	if apiErr.StatusCode == 0 {
		return false
	}
	switch apiErr.StatusCode {
	case 408, 409, 429, 401:
		return true
	}
	return apiErr.StatusCode >= 500
}

// GetRetryDelay computes the backoff delay honoring Retry-After
// (withRetry.ts getRetryDelay).
func GetRetryDelay(attempt int, retryAfter string, maxDelayMS int64) int64 {
	if retryAfter != "" {
		if seconds, err := strconv.ParseInt(strings.TrimSpace(retryAfter), 10, 64); err == nil {
			return seconds * 1000
		}
	}
	base := int64(math.Min(float64(BaseDelayMS)*math.Pow(2, float64(attempt-1)), float64(maxDelayMS)))
	jitter := rand.Float64() * 0.25 * float64(base)
	return base + int64(jitter)
}

func retryAfterHeader(err error) string {
	apiErr, ok := err.(*APIError)
	if !ok {
		return ""
	}
	if v, ok := apiErr.header("retry-after"); ok {
		return v
	}
	return ""
}

// retryNotice describes one scheduled retry, surfaced to the UI as a system
// message.
type retryNotice struct {
	Status     int
	Message    string
	DelayMS    int64
	Attempt    int
	MaxRetries int
}

// retryLoop drives attempts with exponential backoff. onAttempt executes one
// API attempt; notices for upcoming waits are emitted through onNotice
// before sleeping. onUnauthorized runs after a 401 so callers can refresh
// credentials. model gates 529 fallback counting; thinkingBudgetTokens is
// the enabled-thinking budget used for overflow adjustment.
func retryLoop(
	ctx context.Context,
	maxRetries int,
	model string,
	fallbackModel string,
	thinkingBudgetTokens int,
	initial529 int,
	querySource string,
	onAttempt func(ctx context.Context, attempt int, retryCtx *RetryContext) error,
	onNotice func(retryNotice),
	onUnauthorized func(),
) error {
	if maxRetries <= 0 {
		maxRetries = EnvMaxRetries(runtimeenv.FromContext(ctx))
	}
	fallbackForAll := runtimeenv.FromContext(ctx).Get("FALLBACK_FOR_ALL_PRIMARY_MODELS") != ""
	count529 := fallbackForAll || (!hasOAuthSubscriber() && isNonCustomOpusModel(model))
	retryCtx := &RetryContext{}
	consecutive529 := initial529
	var lastError error

	for attempt := 1; attempt <= maxRetries+1; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := onAttempt(ctx, attempt, retryCtx)
		if err == nil {
			return nil
		}
		lastError = err

		if apiErr, ok := err.(*APIError); ok && apiErr.StatusCode == 401 && onUnauthorized != nil {
			onUnauthorized()
		}

		if is529(err) && !shouldRetry529(querySource) {
			return &CannotRetryError{Err: err}
		}

		if is529(err) && count529 {
			consecutive529++
			if consecutive529 >= Max529Retries {
				if fallbackModel != "" {
					return &FallbackTriggeredError{ToModel: fallbackModel}
				}
				return &CannotRetryError{Err: &APIError{Message: repeated529ErrorMessage, StatusCode: 529}}
			}
		}

		if attempt > maxRetries {
			return &CannotRetryError{Err: err}
		}

		if !ShouldRetry(err) {
			return &CannotRetryError{Err: err}
		}

		if overflow := ParseMaxTokensContextOverflowError(err); overflow != nil {
			available := overflow.ContextLimit - overflow.InputTokens - 1000
			if available < FloorOutputTokens {
				return &CannotRetryError{Err: err}
			}
			minRequired := int64(1)
			if thinkingBudgetTokens > 0 {
				minRequired = int64(thinkingBudgetTokens) + 1
			}
			adjusted := available
			if adjusted < minRequired {
				adjusted = minRequired
			}
			retryCtx.MaxTokensOverride = int(adjusted)
			continue
		}

		delayMS := GetRetryDelay(attempt, retryAfterHeader(err), retryMaxDelayMS)
		status := 0
		if apiErr, ok := err.(*APIError); ok {
			status = apiErr.StatusCode
		}
		onNotice(retryNotice{Status: status, Message: err.Error(), DelayMS: delayMS, Attempt: attempt, MaxRetries: maxRetries})

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(delayMS) * time.Millisecond):
		}
	}

	return &CannotRetryError{Err: lastError}
}

// hasOAuthSubscriber reports claude.ai subscriber auth; the port supports
// API-key auth only, so this is always false (matches the TS gate
// !isClaudeAISubscriber()).
func hasOAuthSubscriber() bool { return false }

// EnvMaxRetries reads CLAUDE_CODE_MAX_RETRIES or the built-in default.
func EnvMaxRetries(envs ...*runtimeenv.Environment) int {
	if v := runtimeenv.Optional(envs...).Get("CLAUDE_CODE_MAX_RETRIES"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed >= 0 {
			return parsed
		}
	}
	return DefaultMaxRetries
}
