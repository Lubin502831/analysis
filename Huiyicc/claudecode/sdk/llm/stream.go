package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Huiyicc/claudecode/sdk/message"
	"github.com/Huiyicc/claudecode/sdk/runtimeenv"
	"github.com/zendev-sh/goai/provider"
)

// ThinkingConfig selects the extended-thinking mode for a request.
type ThinkingConfig struct {
	Type         string // "disabled", "enabled", or "adaptive"
	BudgetTokens int
}

const (
	ThinkingDisabled = "disabled"
	ThinkingEnabled  = "enabled"
	ThinkingAdaptive = "adaptive"
)

// ToolDef is one tool schema sent with the request.
type ToolDef struct {
	Name        string
	Description string
	InputSchema json.RawMessage
}

// Request describes one Messages API call.
type Request struct {
	Model string
	// CapabilityModel is internal bookkeeping for a mapped deployment ID.
	CapabilityModel        string
	Messages               []message.Message
	SystemPrompt           []string
	Tools                  []ToolDef
	Thinking               ThinkingConfig
	MaxOutputTokens        int
	Temperature            *float64
	FallbackModel          string
	EnablePromptCaching    bool
	SkipCacheWrite         bool
	Betas                  []string
	Metadata               map[string]any
	DisableParallelToolUse bool
	QuerySource            string
	MaxRetries             int
	// ServerTools are API-executed tool schemas (e.g. web_search_20250305)
	// appended verbatim to the request's tools array; they are never
	// client-callable.
	ServerTools []map[string]any
}

// Event types emitted by CallStream.
type EventType string

const (
	// EventRequestStart is emitted once per API attempt.
	EventRequestStart EventType = "request_start"
	// EventStream carries a synthesized raw SSE event for passthrough.
	EventStream EventType = "stream_event"
	// EventAssistant carries one completed content block.
	EventAssistant EventType = "assistant"
	// EventRetryNotice carries a scheduled-retry notice.
	EventRetryNotice EventType = "retry_notice"
)

// Event is one item on the CallStream output channel.
type Event struct {
	Type      EventType
	Raw       json.RawMessage
	Assistant *message.APIMessage
	Notice    *RetryNotice
}

// RetryNotice is the user-facing retry notification.
type RetryNotice struct {
	Status     int
	Message    string
	DelayMS    int64
	Attempt    int
	MaxRetries int
}

// CallStream executes the request with retry semantics and streams events
// until the turn completes. The event channel closes when the stream ends;
// the error channel then carries the terminal result (nil on success,
// FallbackTriggeredError / CannotRetryError / ctx.Err() otherwise).
// Context cancellation aborts promptly.
func (c *Client) CallStream(ctx context.Context, req *Request) (<-chan Event, <-chan error) {
	ctx = runtimeenv.WithContext(ctx, c.opts.Environment)
	events := make(chan Event, 64)
	errs := make(chan error, 1)

	go func() {
		defer close(events)
		start := time.Now()
		err := c.callStream(ctx, req, events)
		c.apiDurationMS.Add(int64(time.Since(start) / time.Millisecond))
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		errs <- err
	}()
	return events, errs
}

// TotalAPIDurationMS reports the cumulative wall time spent in API calls
// (getTotalAPIDuration).
func (c *Client) TotalAPIDurationMS() int64 {
	return c.apiDurationMS.Load()
}

func (c *Client) callStream(ctx context.Context, req *Request, events chan<- Event) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if err := ValidateModelID(req.Model); err != nil {
		return err
	}
	copy := *req
	copy.Model = ResolveModel(req.Model, c.opts.ModelOverrides, c.opts.Environment)
	copy.CapabilityModel = CapabilityModel(copy.Model, c.opts.ModelOverrides, c.opts.Environment)
	req = &copy
	if req.MaxOutputTokens < 0 {
		return fmt.Errorf("max output tokens must not be negative")
	}
	errorToolUseIDs := collectErrorToolResults(req.Messages)
	structuredResults := collectStructuredToolResults(req.Messages)
	apiModel := NormalizeModelStringForAPI(req.Model)
	usedAuth := &resolvedAuth{}

	err := retryLoop(ctx, req.MaxRetries, apiModel, req.FallbackModel,
		req.Thinking.BudgetTokens, 0, req.QuerySource,
		func(ctx context.Context, attempt int, retryCtx *RetryContext) error {
			if err := c.CheckBudget(); err != nil {
				return err
			}
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			meter := &requestMeter{model: apiModel}
			ctx = context.WithValue(ctx, requestMeterKey{}, meter)
			ctx = context.WithValue(ctx, resolvedAuthKey{}, usedAuth)
			model, err := c.newModel(ctx, apiModel, errorToolUseIDs, req.ServerTools, structuredResults)
			if err != nil {
				return err
			}
			params, err := buildGenerateParams(req, retryCtx, c.opts.Environment)
			if err != nil {
				return err
			}
			emit(ctx, events, Event{Type: EventRequestStart})
			result, err := model.DoStream(ctx, params)
			if err != nil {
				err = convertGoAIError(err)
			} else {
				err = consumeStreamWithMeter(ctx, req.Model, result.Stream, events, meter)
			}
			if limitErr := meter.responseError(); limitErr != nil {
				err = limitErr
			}
			modelName, usage, started, complete := meter.finish()
			if started {
				c.recordUsage(modelName, req.Model, usage, !complete)
			}
			if budgetErr := c.CheckBudget(); budgetErr != nil {
				return budgetErr
			}
			return redactAuthError(err, usedAuth)
		},
		func(notice retryNotice) {
			emitNotice(ctx, events, &RetryNotice{
				Status: notice.Status, Message: notice.Message,
				DelayMS: notice.DelayMS, Attempt: notice.Attempt, MaxRetries: notice.MaxRetries,
			})
		},
		func() {
			if c.opts.APIKeyHelper != nil {
				c.opts.APIKeyHelper.Clear()
			}
		},
	)
	return err
}

// Providers/proxies sometimes echo the rejected key in an error body. Those
// messages become transcript records, so redact the actual credentials used.
func redactAuthError(err error, used *resolvedAuth) error {
	if err == nil {
		return nil
	}
	redact := func(text string) string {
		for _, secret := range []string{used.APIKey, used.Bearer} {
			if secret != "" {
				text = strings.ReplaceAll(text, secret, "[redacted]")
			}
		}
		return text
	}
	if api, ok := err.(*APIError); ok {
		copy := *api
		copy.Message = redact(copy.Message)
		copy.ResponseBody = redact(copy.ResponseBody)
		return &copy
	}
	if text := redact(err.Error()); text != err.Error() {
		return fmt.Errorf("%s", text)
	}
	return err
}

// buildGenerateParams converts the request into goai parameters.
func buildGenerateParams(req *Request, retryCtx *RetryContext, envs ...*runtimeenv.Environment) (provider.GenerateParams, error) {
	capabilityModel := req.CapabilityModel
	if capabilityModel == "" {
		capabilityModel = req.Model
	}
	cacheMarkerIndex := len(req.Messages) - 1
	if req.SkipCacheWrite && len(req.Messages) >= 2 {
		cacheMarkerIndex = len(req.Messages) - 2
	}
	messages, err := toProviderMessages(req.Messages, cacheMarkerIndex, req.EnablePromptCaching)
	if err != nil {
		return provider.GenerateParams{}, err
	}

	maxTokens := req.MaxOutputTokens
	if maxTokens == 0 {
		maxTokens = MaxOutputTokensForModel(capabilityModel, envs...)
	}
	if retryCtx.MaxTokensOverride > 0 {
		maxTokens = retryCtx.MaxTokensOverride
	}

	providerOptions := map[string]any{}
	if req.Metadata != nil {
		providerOptions["metadata"] = req.Metadata
	}
	if req.DisableParallelToolUse {
		providerOptions["disableParallelToolUse"] = true
	}
	// services/api/claude.ts resolves thinking at the request boundary, so
	// agents and auxiliary calls do not inherit an incompatible parent mode.
	thinkingConfig := req.Thinking
	if !ModelSupportsThinking(capabilityModel) || IsEnvTruthy(runtimeenv.Optional(envs...).Get("CLAUDE_CODE_DISABLE_THINKING")) {
		thinkingConfig.Type = ThinkingDisabled
	} else if thinkingConfig.Type != "" && thinkingConfig.Type != ThinkingDisabled {
		if ModelSupportsAdaptiveThinking(capabilityModel) && !IsEnvTruthy(runtimeenv.Optional(envs...).Get("CLAUDE_CODE_DISABLE_ADAPTIVE_THINKING")) {
			thinkingConfig.Type = ThinkingAdaptive
		} else {
			if thinkingConfig.Type != ThinkingEnabled || thinkingConfig.BudgetTokens == 0 {
				_, upper := GetModelMaxOutputTokens(capabilityModel)
				thinkingConfig.BudgetTokens = upper - 1
			}
			thinkingConfig.Type = ThinkingEnabled
			thinkingConfig.BudgetTokens = min(thinkingConfig.BudgetTokens, maxTokens-1)
		}
	}
	switch thinkingConfig.Type {
	case ThinkingAdaptive:
		providerOptions["thinking"] = map[string]any{"type": "adaptive"}
	case ThinkingEnabled:
		thinking := map[string]any{"type": "enabled"}
		if thinkingConfig.BudgetTokens > 0 {
			// goai reads the camelCase key from ProviderOptions before
			// writing budget_tokens to the wire body.
			thinking["budgetTokens"] = thinkingConfig.BudgetTokens
		}
		providerOptions["thinking"] = thinking
	}

	tools := make([]provider.ToolDefinition, 0, len(req.Tools))
	for _, tool := range req.Tools {
		schema := tool.InputSchema
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		tools = append(tools, provider.ToolDefinition{
			Name:        tool.Name,
			Description: tool.Description,
			InputSchema: schema,
		})
	}

	params := provider.GenerateParams{
		Messages:        messages,
		System:          strings.Join(req.SystemPrompt, "\n\n"),
		Tools:           tools,
		MaxOutputTokens: maxTokens,
		Temperature:     req.Temperature,
		ProviderOptions: providerOptions,
	}
	if len(req.Betas) > 0 {
		// Betas travel on the anthropic-beta header, not the request body.
		headers := map[string]string{"anthropic-beta": strings.Join(req.Betas, ",")}
		params.Headers = headers
	}
	if req.EnablePromptCaching {
		params.PromptCaching = true
	}
	return params, nil
}

// toProviderMessages converts transcript messages to goai messages, placing
// the single message-level cache_control marker.
func toProviderMessages(msgs []message.Message, cacheMarkerIndex int, caching bool) ([]provider.Message, error) {
	out := make([]provider.Message, 0, len(msgs))
	for i, msg := range msgs {
		switch msg.Type {
		case message.TypeUser:
			content, err := msg.UserContent()
			if err != nil {
				return nil, fmt.Errorf("message %d: %w", i, err)
			}
			parts := userContentToParts(content)
			if caching && i == cacheMarkerIndex && len(parts) > 0 {
				last := len(parts) - 1
				parts[last].CacheControl = "ephemeral"
			}
			out = append(out, provider.Message{Role: provider.RoleUser, Content: parts})
		case message.TypeAssistant:
			api, err := msg.AssistantAPI()
			if err != nil {
				return nil, fmt.Errorf("message %d: %w", i, err)
			}
			if api == nil {
				continue
			}
			parts := assistantContentToParts(api.Content)
			if caching && i == cacheMarkerIndex && len(parts) > 0 {
				last := len(parts) - 1
				parts[last].CacheControl = "ephemeral"
			}
			out = append(out, provider.Message{Role: provider.RoleAssistant, Content: parts})
		default:
			return nil, fmt.Errorf("message %d: unsupported role %q", i, msg.Type)
		}
	}
	return out, nil
}

func userContentToParts(content message.ContentValue) []provider.Part {
	if content.Text != nil {
		return []provider.Part{{Type: provider.PartText, Text: *content.Text}}
	}
	parts := make([]provider.Part, 0, len(content.Blocks))
	for _, block := range content.Blocks {
		switch block.Type {
		case message.BlockText:
			text := ""
			if block.Text != nil {
				text = *block.Text
			}
			parts = append(parts, provider.Part{Type: provider.PartText, Text: text})
		case message.BlockToolResult:
			output := ""
			if block.Content != nil {
				if block.Content.Text != nil {
					output = *block.Content.Text
				} else if len(block.Content.Blocks) > 0 {
					encoded, _ := json.Marshal(block.Content.Blocks)
					output = string(encoded)
				}
			}
			id := ""
			if block.ToolUseID != nil {
				id = *block.ToolUseID
			}
			parts = append(parts, provider.Part{
				Type:       provider.PartToolResult,
				ToolCallID: id,
				ToolOutput: output,
			})
		case message.BlockImage, message.BlockDocument:
			source, _ := block.Additional()["source"].(map[string]any)
			url, _ := source["url"].(string)
			if url != "" {
				url = mediaURLPlaceholder(block.Type, url)
			}
			if data, ok := source["data"].(string); ok {
				if media, ok := source["media_type"].(string); ok {
					url = "data:" + media + ";base64," + data
				}
			}
			kind := provider.PartImage
			if block.Type == message.BlockDocument {
				kind = provider.PartFile
			}
			parts = append(parts, provider.Part{Type: kind, URL: url})
		default:
			if block.Text != nil {
				parts = append(parts, provider.Part{Type: provider.PartText, Text: *block.Text})
			}
		}
	}
	return parts
}

func collectStructuredToolResults(msgs []message.Message) map[string][]message.ContentBlock {
	result := map[string][]message.ContentBlock{}
	for _, msg := range msgs {
		if msg.Type != message.TypeUser {
			continue
		}
		content, err := msg.UserContent()
		if err != nil {
			continue
		}
		for _, block := range content.Blocks {
			if block.Type == message.BlockToolResult && block.ToolUseID != nil && block.Content != nil && len(block.Content.Blocks) > 0 {
				result[*block.ToolUseID] = block.Content.Blocks
			}
		}
	}
	return result
}

// consumeStream is defined in consume.go; it maps goai chunks to raw events
// and per-block assistant messages.

func assistantContentToParts(blocks []message.ContentBlock) []provider.Part {
	parts := make([]provider.Part, 0, len(blocks))
	for _, block := range blocks {
		switch block.Type {
		case message.BlockText:
			text := ""
			if block.Text != nil {
				text = *block.Text
			}
			parts = append(parts, provider.Part{Type: provider.PartText, Text: text})
		case message.BlockThinking:
			thinking := ""
			if block.Thinking != nil {
				thinking = *block.Thinking
			}
			signature := ""
			if block.Signature != nil {
				signature = *block.Signature
			}
			parts = append(parts, provider.Part{
				Type:            provider.PartReasoning,
				Text:            thinking,
				ProviderOptions: map[string]any{"signature": signature},
			})
		case message.BlockToolUse:
			id, name := "", ""
			if block.ID != nil {
				id = *block.ID
			}
			if block.Name != nil {
				name = *block.Name
			}
			input := block.Input
			if len(input) == 0 {
				input = json.RawMessage(`{}`)
			}
			parts = append(parts, provider.Part{
				Type:       provider.PartToolCall,
				ToolCallID: id,
				ToolName:   name,
				ToolInput:  input,
			})
		}
	}
	return parts
}

// collectErrorToolResults maps tool_use_id → is_error from user tool_result
// blocks.
func collectErrorToolResults(msgs []message.Message) map[string]bool {
	out := map[string]bool{}
	for _, msg := range msgs {
		if msg.Type != message.TypeUser {
			continue
		}
		content, err := msg.UserContent()
		if err != nil {
			continue
		}
		for _, block := range content.Blocks {
			if block.Type != message.BlockToolResult || block.IsError == nil || !*block.IsError {
				continue
			}
			if block.ToolUseID != nil {
				out[*block.ToolUseID] = true
			}
		}
	}
	return out
}

func emit(ctx context.Context, events chan<- Event, ev Event) bool {
	select {
	case events <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}

func emitNotice(ctx context.Context, events chan<- Event, notice *RetryNotice) bool {
	return emit(ctx, events, Event{Type: EventRetryNotice, Notice: notice})
}
