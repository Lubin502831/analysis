package compact

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/Huiyicc/claudecode/sdk/hooks"
	"github.com/Huiyicc/claudecode/sdk/llm"
	"github.com/Huiyicc/claudecode/sdk/message"
	"github.com/Huiyicc/claudecode/sdk/runtimeenv"
	"github.com/google/uuid"
)

// Error texts (compact.ts / the /compact command).
const (
	ErrorMessageNotEnoughMessages = "Not enough messages to compact."
	ErrorMessagePromptTooLong     = "Conversation too long. Press esc twice to go up a few messages and try again."
	ErrorMessageNoSummary         = "Failed to generate conversation summary - response did not contain valid text content"
	NoMessagesToCompact           = "No messages to compact"
	CanceledText                  = "Compaction canceled."
	ptlRetryMarker                = "[earlier conversation truncated for compaction retry]"
	maxPTLRetries                 = 3
)

func newUUID() string { return uuid.NewString() }

// ModelCaller abstracts the LLM client so tests can script responses.
type ModelCaller interface {
	CallStream(ctx context.Context, req *llm.Request) (<-chan llm.Event, <-chan error)
}

// RequestContext provides the current main-conversation configuration for a
// one-request summary fork. Build must preserve the parent's cache-key inputs
// while accepting a new message chain on prompt-too-long retries.
type RequestContext struct {
	Model string
	Build func([]message.Message) (*llm.Request, error)
	// OnCommitted is set after successful preparation. The query invokes it
	// only after every replacement message has been durably accepted.
	OnCommitted func()
}

// Restoration stages context without changing the live conversation's caches.
type Restoration struct {
	Messages []*message.Message
	Publish  func(boundary string)
}

// Deps are the session collaborators the engine reuses.
type Deps struct {
	Environment     *runtimeenv.Environment
	Client          ModelCaller
	Hooks           *hooks.Executor
	TranscriptPath  string
	HomeDir         string
	Restore         func(context.Context, []message.Message) (*Restoration, error)
	RestoreWithKept func(context.Context, []message.Message, []message.Message) (*Restoration, error)
	// OnCompacted invalidates the owning conversation's context caches after
	// the caller commits the replacement. Subagents must not invalidate main state.
	OnCompacted func()
}

// Result is the compaction outcome (CompactionResult): the replacement
// message array plus reporting metadata.
type Result struct {
	Boundary               *message.Message
	SummaryMessages        []*message.Message
	RestoredMessages       []*message.Message
	HookAttachments        []*message.Message
	KeptMessages           []message.Message
	Direction              Direction
	UserDisplayMessage     string
	PreCompactTokenCount   int
	CompactionOutputTokens int
	commit                 func()
}

// Commit publishes prepared state once. Call only after saving all Messages.
func (r *Result) Commit() {
	if r != nil && r.commit != nil {
		r.commit()
	}
}

// Messages assembles the post-compact replacement array
// (buildPostCompactMessages).
func (r *Result) Messages() []message.Message {
	out := []message.Message{*r.Boundary}
	if r.Direction == From {
		out = append(out, r.KeptMessages...)
	}
	for _, msg := range r.SummaryMessages {
		out = append(out, *msg)
	}
	if r.Direction == UpTo {
		out = append(out, r.KeptMessages...)
	}
	for _, msg := range r.RestoredMessages {
		out = append(out, *msg)
	}
	for _, msg := range r.HookAttachments {
		out = append(out, *msg)
	}
	return out
}

// CompactConversation summarizes the conversation and builds the compact
// replacement messages (compactConversation). isAuto selects the trigger
// hook value and the follow-up-question suppression.
func (d *Deps) CompactConversation(ctx context.Context, messages []message.Message, model, customInstructions string, isAuto bool, request *RequestContext) (*Result, error) {
	return d.compactConversation(ctx, messages, model, customInstructions, isAuto, request, nil)
}

func (d *Deps) compactConversation(ctx context.Context, messages []message.Message, model, customInstructions string, isAuto bool, request *RequestContext, partial *partialPlan) (*Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, errors.New(ErrorMessageNotEnoughMessages)
	}
	preCompactTokens := EstimateMessages(messages)

	trigger := "manual"
	if isAuto {
		trigger = "auto"
	}
	instructions := customInstructions
	displayParts := []string{}
	if d.Hooks.Has(hooks.EventPreCompact) {
		pre := d.preCompactResults(ctx, trigger, customInstructions)
		if joined := joinNonEmpty(pre.newInstructions, "\n\n"); joined != "" {
			if instructions == "" {
				instructions = joined
			} else {
				instructions = instructions + "\n\n" + joined
			}
		}
		displayParts = append(displayParts, pre.displayMessages...)
	}

	prompt := GetCompactPrompt(instructions)
	if partial != nil {
		prompt = partial.prompt(instructions)
	}
	summaryRequest, err := message.CreateUserMessage(prompt, nil)
	if err != nil {
		return nil, err
	}

	messagesToSummarize := messages
	if partial != nil && partial.direction == UpTo {
		messagesToSummarize = messages[:partial.pivot]
	}
	var summary string
	for attempt := 0; ; attempt++ {
		text, callErr := d.callSummaryModel(ctx, messagesToSummarize, summaryRequest, model, request)
		if callErr == nil && (strings.HasPrefix(text, "Prompt is too long") || strings.HasPrefix(text, "API Error") || strings.HasPrefix(text, "Please run /login · API Error")) {
			callErr = errors.New(text)
		}
		if callErr != nil {
			if isPromptTooLong(callErr) {
				if attempt >= maxPTLRetries {
					return nil, errors.New(ErrorMessagePromptTooLong)
				}
				truncated := TruncateHeadForPTLRetry(messagesToSummarize, callErr)
				if truncated == nil {
					return nil, errors.New(ErrorMessagePromptTooLong)
				}
				messagesToSummarize = truncated
				continue
			}
			return nil, callErr
		}
		if strings.TrimSpace(text) == "" {
			return nil, errors.New(ErrorMessageNoSummary)
		}
		summary = text
		break
	}

	var lastUUID string
	if last := messages[len(messages)-1]; last.UUID != nil {
		lastUUID = *last.UUID
	}
	boundary, err := CreateCompactBoundaryMessage(trigger, preCompactTokens, lastUUID)
	if err != nil {
		return nil, err
	}

	summaryText := GetCompactUserSummaryMessage(summary, isAuto, d.TranscriptPath)
	if partial != nil {
		summaryText = partial.summaryText(summary, d.TranscriptPath)
	}
	summaryMsg, err := message.CreateUserMessage(
		summaryText,
		&message.UserMessageOptions{
			IsCompactSummary:          true,
			IsVisibleInTranscriptOnly: partial == nil || len(partial.kept) == 0,
		})
	if err != nil {
		return nil, err
	}
	if partial != nil {
		partial.annotate(boundary, summaryMsg, customInstructions)
	}

	var restoration *Restoration
	if partial != nil && d.RestoreWithKept != nil {
		restoration, err = d.RestoreWithKept(ctx, messages, partial.kept)
		if err != nil {
			return nil, err
		}
	} else if d.Restore != nil {
		restoration, err = d.Restore(ctx, messages)
		if err != nil {
			return nil, err
		}
	}
	var hookAttachments []*message.Message
	if d.Hooks.Has(hooks.EventPostCompact) {
		for _, result := range d.Hooks.SessionStartResults(ctx, "compact", model) {
			if attachment := hooks.LifecycleAttachment(result, hooks.EventSessionStart, "compact"); attachment != nil {
				hookAttachments = append(hookAttachments, attachment)
			}
		}
		post := d.postCompactResults(ctx, trigger, summary)
		displayParts = append(displayParts, post...)
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	result := &Result{
		Boundary:               boundary,
		SummaryMessages:        []*message.Message{summaryMsg},
		HookAttachments:        hookAttachments,
		UserDisplayMessage:     joinNonEmpty(displayParts, "\n"),
		PreCompactTokenCount:   preCompactTokens,
		CompactionOutputTokens: RoughTokens(summary, 4),
	}
	if partial != nil {
		result.KeptMessages, result.Direction = partial.kept, partial.direction
	}
	if restoration != nil {
		result.RestoredMessages = restoration.Messages
	}
	result.commit = sync.OnceFunc(func() {
		if restoration != nil && restoration.Publish != nil {
			restoration.Publish(*boundary.UUID)
		}
		if d.OnCompacted != nil {
			d.OnCompacted()
		}
	})
	if request != nil {
		request.OnCommitted = result.Commit
	}
	return result, nil
}

type preCompactOutcome struct {
	newInstructions []string
	displayMessages []string
}

func (d *Deps) preCompactResults(ctx context.Context, trigger, customInstructions string) preCompactOutcome {
	input := hooks.Input{
		HookEventName:      hooks.EventPreCompact,
		Trigger:            trigger,
		CustomInstructions: customInstructions,
	}
	results := d.Hooks.Execute(ctx, hooks.EventPreCompact, input, 0)
	outcome := preCompactOutcome{}
	for _, result := range results {
		command := result.Hook.Command
		label := "PreCompact [" + command + "]"
		trimmed := strings.TrimSpace(result.Output)
		if result.Outcome == hooks.OutcomeSuccess {
			if trimmed != "" {
				outcome.newInstructions = append(outcome.newInstructions, trimmed)
				outcome.displayMessages = append(outcome.displayMessages, label+" completed successfully: "+trimmed)
			} else {
				outcome.displayMessages = append(outcome.displayMessages, label+" completed successfully")
			}
		} else {
			if trimmed != "" {
				outcome.displayMessages = append(outcome.displayMessages, label+" failed: "+trimmed)
			} else {
				outcome.displayMessages = append(outcome.displayMessages, label+" failed")
			}
		}
	}
	return outcome
}

func (d *Deps) postCompactResults(ctx context.Context, trigger, summary string) []string {
	input := hooks.Input{
		HookEventName:  hooks.EventPostCompact,
		Trigger:        trigger,
		CompactSummary: summary,
	}
	results := d.Hooks.Execute(ctx, hooks.EventPostCompact, input, 0)
	var display []string
	for _, result := range results {
		label := "PostCompact [" + result.Hook.Command + "]"
		trimmed := strings.TrimSpace(result.Output)
		if result.Outcome == hooks.OutcomeSuccess {
			if trimmed != "" {
				display = append(display, label+" completed successfully: "+trimmed)
			} else {
				display = append(display, label+" completed successfully")
			}
		} else {
			if trimmed != "" {
				display = append(display, label+" failed: "+trimmed)
			} else {
				display = append(display, label+" failed")
			}
		}
	}
	return display
}

// callSummaryModel tries the parent's cache prefix first. A summary never runs
// tools: schemas remain solely to preserve the API cache key. The independent
// fallback strips media, disables thinking and uses the compact output cap.
func (d *Deps) callSummaryModel(ctx context.Context, messages []message.Message, summaryRequest *message.Message, model string, inherited *RequestContext) (string, error) {
	requestMessages := append(append([]message.Message{}, MessagesAfterCompactBoundary(messages)...), *summaryRequest)
	var fallbackTools []llm.ToolDef
	if inherited != nil && inherited.Build != nil {
		request, err := inherited.Build(requestMessages)
		if err != nil {
			return "", err
		}
		if request == nil {
			return "", errors.New("compaction request builder returned no request")
		}
		for _, tool := range request.Tools {
			if tool.Name == "Read" {
				fallbackTools = []llm.ToolDef{tool}
				break
			}
		}
		// Own the request value; do not change a parent's reusable template.
		shared := *request
		shared.QuerySource, shared.SkipCacheWrite, shared.FallbackModel = "compact", true, ""
		text, err := d.consumeSummary(ctx, &shared)
		var budget *llm.BudgetExceededError
		var resource *llm.ResponseLimitError
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &budget) || errors.As(err, &resource) {
			return "", err
		}
		if err == nil && strings.TrimSpace(text) != "" {
			return text, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return d.consumeSummary(ctx, &llm.Request{
		Model:           model,
		Messages:        stripImagesFromMessages(message.NormalizeMessagesForAPI(requestMessages, nil)),
		SystemPrompt:    []string{CompactSystemPrompt},
		Tools:           fallbackTools,
		Thinking:        llm.ThinkingConfig{Type: llm.ThinkingDisabled},
		MaxOutputTokens: compactMaxOutputTokens(model, d.Environment),
		QuerySource:     "compact",
	})
}

func (d *Deps) consumeSummary(ctx context.Context, request *llm.Request) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	events, errs := d.Client.CallStream(ctx, request)
	var text strings.Builder
	for events != nil {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case event, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			if event.Type == llm.EventRequestStart {
				// A retry replaces all blocks from the previous API attempt.
				text.Reset()
			}
			if event.Type == llm.EventAssistant && event.Assistant != nil {
				for _, block := range event.Assistant.Content {
					if block.Type == message.BlockText && block.Text != nil {
						if text.Len()+len(*block.Text) > llm.MaxAPIResponseBytes {
							return "", &llm.ResponseLimitError{Resource: "compaction summary bytes", Limit: llm.MaxAPIResponseBytes}
						}
						text.WriteString(*block.Text)
					}
				}
			}
		}
	}
	if errs != nil {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case err := <-errs:
			if err != nil {
				return "", err
			}
		}
	}
	return text.String(), ctx.Err()
}

func compactMaxOutputTokens(model string, envs ...*runtimeenv.Environment) int {
	cap := llm.CompactMaxOutputTokens
	if max := llm.MaxOutputTokensForModel(model, envs...); max < cap {
		return max
	}
	return cap
}

// stripImagesFromMessages replaces image/document blocks in user messages
// with text markers so the summarizing request carries no base64 media
// (stripImagesFromMessages). Assistant messages never hold media blocks.
func stripImagesFromMessages(messages []message.Message) []message.Message {
	out := make([]message.Message, len(messages))
	copy(out, messages)
	for i := range out {
		m := &out[i]
		if m.Type != message.TypeUser {
			continue
		}
		content, err := m.UserContent()
		if err != nil || content.Text != nil || len(content.Blocks) == 0 {
			continue
		}
		blocks, changed := stripMediaBlocks(content.Blocks)
		if !changed {
			continue
		}
		encoded, err := message.ContentValue{Blocks: blocks}.MarshalJSON()
		if err != nil {
			continue
		}
		var payload map[string]json.RawMessage
		if json.Unmarshal(m.Payload, &payload) != nil {
			continue
		}
		payload["content"] = encoded
		if rewritten, err := json.Marshal(payload); err == nil {
			m.Payload = rewritten
		}
	}
	return out
}

func mediaMarker(marker string) message.ContentBlock {
	return message.ContentBlock{Type: message.BlockText, Text: &marker}
}

func stripMediaBlocks(blocks []message.ContentBlock) ([]message.ContentBlock, bool) {
	changed := false
	out := make([]message.ContentBlock, len(blocks))
	for i, block := range blocks {
		switch block.Type {
		case message.BlockImage:
			out[i] = mediaMarker("[image]")
			changed = true
		case message.BlockDocument:
			out[i] = mediaMarker("[document]")
			changed = true
		case message.BlockToolResult:
			if block.Content == nil || block.Content.Text != nil {
				out[i] = block
				continue
			}
			nested, nestedChanged := stripMediaBlocks(block.Content.Blocks)
			if !nestedChanged {
				out[i] = block
				continue
			}
			replacement := block
			content := message.ContentValue{Blocks: nested}
			replacement.Content = &content
			out[i] = replacement
			changed = true
		default:
			out[i] = block
		}
	}
	return out, changed
}

var promptTooLongPattern = regexp.MustCompile(`(?i)prompt is too long|requested \d+ tokens|exceeds the maximum|context_length_exceeded`)

// isPromptTooLong recognizes prompt_too_long/413 API errors by text.
func isPromptTooLong(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	return promptTooLongPattern.MatchString(err.Error())
}

var tokenGapPattern = regexp.MustCompile(`(?i)prompt is too long[^0-9]*(\d+)\s*tokens?\s*>\s*(\d+)`)

// tokenGapFromError extracts how far the prompt exceeded the limit
// (getPromptTooLongTokenGap): actual minus limit, only when positive.
func tokenGapFromError(err error) (int, bool) {
	match := tokenGapPattern.FindStringSubmatch(err.Error())
	if match == nil {
		return 0, false
	}
	actual, actualErr := strconv.Atoi(match[1])
	limit, limitErr := strconv.Atoi(match[2])
	if actualErr != nil || limitErr != nil {
		return 0, false
	}
	gap := actual - limit
	if gap <= 0 {
		return 0, false
	}
	return gap, true
}

// GroupByAPIRound splits messages at assistant-id boundaries
// (groupMessagesByApiRound).
func GroupByAPIRound(messages []message.Message) [][]message.Message {
	var groups [][]message.Message
	var current []message.Message
	lastAssistantID := ""
	for i := range messages {
		m := &messages[i]
		if m.Type == message.TypeAssistant {
			id := ""
			if api, err := m.AssistantAPI(); err == nil && api != nil {
				id = api.ID
			}
			if id != lastAssistantID && len(current) > 0 {
				groups = append(groups, current)
				current = nil
			}
			lastAssistantID = id
		}
		current = append(current, *m)
	}
	if len(current) > 0 {
		groups = append(groups, current)
	}
	return groups
}

// TruncateHeadForPTLRetry drops the oldest API-round groups until the token
// gap is covered (20% fallback when unparseable); a synthetic user marker
// leads when the remainder starts with an assistant message
// (truncateHeadForPTLRetry).
func TruncateHeadForPTLRetry(messages []message.Message, cause error) []message.Message {
	input := messages
	if len(input) > 0 && input[0].Type == message.TypeUser && input[0].IsMeta != nil && *input[0].IsMeta {
		if content, err := input[0].UserContent(); err == nil && content.Text != nil && *content.Text == ptlRetryMarker {
			input = input[1:]
		}
	}

	groups := GroupByAPIRound(input)
	if len(groups) < 2 {
		return nil
	}

	dropCount := 0
	if gap, ok := tokenGapFromError(cause); ok {
		acc := 0
		for _, group := range groups {
			acc += EstimateMessages(group)
			dropCount++
			if acc >= gap {
				break
			}
		}
	} else {
		dropCount = len(groups) / 5
		if dropCount < 1 {
			dropCount = 1
		}
	}
	if dropCount > len(groups)-1 {
		dropCount = len(groups) - 1
	}
	if dropCount < 1 {
		return nil
	}

	var remaining []message.Message
	for _, group := range groups[dropCount:] {
		remaining = append(remaining, group...)
	}
	if len(remaining) > 0 && remaining[0].Type == message.TypeAssistant {
		marker, err := message.CreateUserMessage(ptlRetryMarker, &message.UserMessageOptions{IsMeta: true})
		if err != nil {
			return nil
		}
		return append([]message.Message{*marker}, remaining...)
	}
	return remaining
}

func joinNonEmpty(parts []string, sep string) string {
	var kept []string
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, sep)
}

// DisplayText renders the /compact command's visible output
// (buildDisplayText: the transcript-mode shortcut hint unless verbose, plus
// the hook display messages; the model-upgrade hint is not ported).
func DisplayText(result *Result, verbose bool) string {
	var parts []string
	if !verbose {
		parts = append(parts, "(ctrl+o to see full summary)")
	}
	if result != nil && result.UserDisplayMessage != "" {
		parts = append(parts, result.UserDisplayMessage)
	}
	return "Compacted " + strings.Join(parts, "\n")
}
