// Package query implements the agent loop state machine of src/query.ts:
// stream a model response, execute its tool calls, and iterate until the
// model stops calling tools.
package query

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/Huiyicc/claudecode/sdk/compact"
	"github.com/Huiyicc/claudecode/sdk/hooks"
	"github.com/Huiyicc/claudecode/sdk/llm"
	"github.com/Huiyicc/claudecode/sdk/message"
	"github.com/Huiyicc/claudecode/sdk/permission"
	"github.com/Huiyicc/claudecode/sdk/runtimeenv"
	"github.com/Huiyicc/claudecode/sdk/sandbox"
	"github.com/Huiyicc/claudecode/sdk/tools"
)

// Terminal reasons (query/transitions.ts plus loop return sites).
const (
	ReasonCompleted         = "completed"
	ReasonBlockingLimit     = "blocking_limit"
	ReasonModelError        = "model_error"
	ReasonPromptTooLong     = "prompt_too_long"
	ReasonAbortedStreaming  = "aborted_streaming"
	ReasonAbortedTools      = "aborted_tools"
	ReasonHookStopped       = "hook_stopped"
	ReasonStopHookPrevented = "stop_hook_prevented"
	ReasonMaxTurns          = "max_turns"
	ReasonMaxModelRequests  = "max_model_requests"
	ReasonMaxBudget         = "max_budget_usd"
)

// PromptTooLongErrorMessage mirrors errors.ts.
const PromptTooLongErrorMessage = "Prompt is too long"

// maxOutputTokensRecoveryLimit caps resume-message retries after a
// max_tokens stop.
const maxOutputTokensRecoveryLimit = 3

// Output is one item yielded by the loop to its consumer.
type Output struct {
	RequestStart bool
	// Compacted carries a complete replacement. The consumer must durably save
	// the whole batch before accepting it or releasing the old model context.
	Compacted   bool
	Replacement []message.Message
	StreamEvent json.RawMessage
	Msg         *message.Message
}

// Terminal is the loop's final state.
type Terminal struct {
	Reason    string
	TurnCount int
	Err       error
}

// Deps are the injectable collaborators (query/deps.ts).
type Deps struct {
	// UUID generates identifiers; nil uses crypto random UUIDs.
	UUID func() string
	// Autocompact runs pre-flight compaction; nil disables it.
	Autocompact func(ctx context.Context, messages []message.Message, request *compact.RequestContext) ([]message.Message, bool)
	// StopHooks overrides the normal Stop/SubagentStop executor. The second result
	// carries blocking error messages to append. stopHookActive is true on
	// re-entry after a previous Stop-hook block.
	StopHooks func(ctx context.Context, messages []message.Message, assistant []message.Message, stopHookActive bool) (prevent bool, blocking []message.Message)
	// Hooks executes command and SDK hooks for tools and query completion.
	// A nil executor disables them.
	Hooks *hooks.Executor
}

// ModelCaller abstracts the LLM client so tests can script responses.
type ModelCaller interface {
	CallStream(ctx context.Context, req *llm.Request) (<-chan llm.Event, <-chan error)
}

// Params configures one query run.
type Params struct {
	Environment *runtimeenv.Environment
	// MaxToolConcurrency bounds admitted calls, including waiting goroutines.
	// Zero uses the session environment or the default of ten.
	MaxToolConcurrency int
	Client             ModelCaller
	Messages           []message.Message
	SystemPrompt       []string
	UserContext        map[string]string
	SystemContext      map[string]string
	CanUseTool         permission.CanUseToolFn
	ToolCtx            *tools.Context
	Model              string
	FallbackModel      string
	QuerySource        string
	MaxTurns           int
	// MaxModelRequests bounds calls to Client, including stop-hook re-entry,
	// output-token recovery and model fallback. Zero disables this limit.
	// Provider-internal HTTP retries remain the provider's responsibility.
	MaxModelRequests    int
	MaxOutputTokens     int
	SkipCacheWrite      bool
	EnablePromptCaching bool
	// ConfigureRequest resolves model-dependent settings, including fallbacks.
	ConfigureRequest func(*llm.Request) error
	// PrepareContext reloads invalidated session context before lazy discovery
	// and after a committed automatic compaction, before the next API request.
	PrepareContext func(context.Context) error
	Deps           Deps
}

type loopState struct {
	messages        []message.Message
	turnCount       int
	maxTokRecovery  int
	maxTokEscalated bool
	maxTokOverride  int
	transition      string
	stopHookBlocked bool
}

// Run drives the agent loop, emitting outputs until completion. Emit
// returning false cancels the loop as a consumer abort.
func Run(ctx context.Context, params *Params, emit func(Output) bool) Terminal {
	if params.Environment == nil && params.ToolCtx != nil {
		params.Environment = params.ToolCtx.Environment
	}
	ctx = runtimeenv.WithContext(ctx, params.Environment)
	if params.ToolCtx != nil && params.ToolCtx.CWD != "" {
		ctx = runtimeenv.WithWorkingDirectory(ctx, params.ToolCtx.CWD)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if params.ToolCtx != nil {
		params.ToolCtx.RequestContext = ctx
		params.ToolCtx.MainLoopModel = params.Model
		if params.ToolCtx.AgentID == "" {
			params.ToolCtx.CheckpointTurn = ""
			for i := len(params.Messages) - 1; i >= 0; i-- {
				msg := params.Messages[i]
				if msg.Type == message.TypeUser && msg.UUID != nil {
					params.ToolCtx.CheckpointTurn = *msg.UUID
					break
				}
			}
		}
	}
	// Concurrent tools can emit hooks/progress while other tools finish.
	// Consumers own mutable transcript and UI state, so serialize delivery.
	consumer := emit
	var emitMu sync.Mutex
	consumerStopped := false
	emit = func(out Output) bool {
		emitMu.Lock()
		defer emitMu.Unlock()
		if consumerStopped {
			return false
		}
		if !consumer(out) {
			consumerStopped = true
			cancel()
			return false
		}
		return true
	}
	state := &loopState{messages: params.Messages, turnCount: 1}
	modelRequests := 0
	syncReadBoundary(params.ToolCtx, state.messages)
	if params.PrepareContext != nil {
		if err := params.PrepareContext(ctx); err != nil {
			return terminalFromError(ctx, emit, state, nil, err)
		}
	}
	if params.ToolCtx != nil && params.ToolCtx.Instructions != nil {
		params.ToolCtx.Instructions.Begin(messagesAfterCompactBoundary(state.messages))
		injected, err := loadInstructions(ctx, params, attachmentInstructionPaths(state.messages), emit)
		if err != nil {
			return Terminal{Reason: ReasonModelError, Err: err}
		}
		state.messages = concatMessages(state.messages, nil, injected)
	}

	for {
		select {
		case <-ctx.Done():
			return Terminal{Reason: ReasonAbortedStreaming, TurnCount: state.turnCount}
		default:
		}
		if err := checkBudget(params.Client); err != nil {
			return terminalFromError(ctx, emit, state, nil, err)
		}
		if owner := params.ToolCtx; owner != nil && owner.Catalog != nil {
			snapshot, err := owner.Catalog(ctx)
			if err != nil {
				return terminalFromError(ctx, emit, state, nil, err)
			}
			// Publish the initial state too: resumed history may describe a
			// server that was available in a previous process but is now down.
			changed := owner.CatalogVersion != snapshot.Version
			if changed && snapshot.Context != "" {
				msg, err := message.CreateUserMessage(snapshot.Context, &message.UserMessageOptions{IsMeta: true})
				if err != nil {
					return terminalFromError(ctx, emit, state, nil, err)
				}
				msg.SetAdditional("mcpCatalogVersion", snapshot.Version)
				if !emit(Output{Msg: msg}) {
					return Terminal{Reason: ReasonAbortedStreaming, TurnCount: state.turnCount}
				}
				state.messages = append(state.messages, *msg)
			}
			// The consumer must durably accept the change before it becomes the
			// request's active catalog. A failed save must remain retryable.
			owner.Tools, owner.CatalogVersion, owner.CatalogContext = snapshot.Tools, snapshot.Version, snapshot.Context
		}

		if !emit(Output{RequestStart: true}) {
			return Terminal{Reason: ReasonAbortedStreaming, TurnCount: state.turnCount}
		}

		messagesForQuery := messagesAfterCompactBoundary(state.messages)

		compacted := false
		if params.Deps.Autocompact != nil {
			compactRequest := CompactionRequestContext(params, currentModel(params), state.maxTokOverride)
			replaced, didCompact := params.Deps.Autocompact(ctx, messagesForQuery, compactRequest)
			if err := ctx.Err(); err != nil {
				return Terminal{Reason: ReasonAbortedStreaming, TurnCount: state.turnCount, Err: err}
			}
			if didCompact {
				if !emit(Output{Compacted: true, Replacement: replaced}) {
					return Terminal{Reason: ReasonAbortedStreaming, TurnCount: state.turnCount}
				}
				messagesForQuery = replaced
				state.messages = replaced
				syncReadBoundary(params.ToolCtx, replaced)
				if compactRequest.OnCommitted != nil {
					compactRequest.OnCommitted()
				}
				if params.PrepareContext != nil {
					if err := params.PrepareContext(ctx); err != nil {
						return terminalFromError(ctx, emit, state, nil, err)
					}
				}
				if params.ToolCtx != nil && params.ToolCtx.Instructions != nil {
					params.ToolCtx.Instructions.Begin(replaced)
					injected, err := loadInstructions(ctx, params, attachmentInstructionPaths(replaced), emit)
					if err != nil {
						return terminalFromError(ctx, emit, state, nil, err)
					}
					messagesForQuery = concatMessages(replaced, nil, injected)
					state.messages = messagesForQuery
				}
				compacted = true
			}
		}

		// Local prompt-too-long preempt (query.ts isAtBlockingLimit): fires on
		// every non-compaction turn, using the effective window.
		if err := checkBudget(params.Client); err != nil {
			return terminalFromError(ctx, emit, state, nil, err)
		}
		if !compacted && params.QuerySource != "compact" && params.QuerySource != "session_memory" {
			if tokenCountWithEstimation(messagesForQuery) >= compact.BlockingLimit(capabilityModel(params, currentModel(params)), runtimeenv.FromContext(ctx)) {
				errMsg, _ := message.CreateAssistantAPIErrorMessage(PromptTooLongErrorMessage)
				emitMessage(emit, errMsg)
				return Terminal{Reason: ReasonBlockingLimit, TurnCount: state.turnCount}
			}
		}

		var assistantMessages []*message.Message
		var toolUses []message.ContentBlock
		needsFollowUp := false
		modelForRequest := currentModel(params)

	fallbackLoop:
		for {
			if params.MaxModelRequests > 0 && modelRequests >= params.MaxModelRequests {
				return Terminal{Reason: ReasonMaxModelRequests, TurnCount: state.turnCount}
			}
			request, err := buildModelRequest(params, messagesForQuery, modelForRequest, state.maxTokOverride)
			if err != nil {
				return Terminal{Reason: ReasonModelError, TurnCount: state.turnCount, Err: err}
			}

			modelRequests++
			events, errs := params.Client.CallStream(ctx, request)

			for event := range events {
				switch event.Type {
				case llm.EventRequestStart:
					// A retry starts a new response. Tool calls are executed only
					// after the stream succeeds; discard the earlier attempt's
					// collected blocks so they cannot execute twice (TS inc-4258).
					for _, orphan := range assistantMessages {
						emitMessage(emit, tombstone(orphan))
					}
					assistantMessages, toolUses, needsFollowUp = nil, nil, false
					if !emit(Output{RequestStart: true}) {
						drainCanceledStream(events, errs)
						return Terminal{Reason: ReasonAbortedStreaming, TurnCount: state.turnCount}
					}
				case llm.EventStream:
					if !emit(Output{StreamEvent: event.Raw}) {
						drainCanceledStream(events, errs)
						return Terminal{Reason: ReasonAbortedStreaming, TurnCount: state.turnCount}
					}
				case llm.EventAssistant:
					msg := assistantEnvelope(event.Assistant)
					assistantMessages = append(assistantMessages, msg)
					if !emitMessage(emit, msg) {
						drainCanceledStream(events, errs)
						return Terminal{Reason: ReasonAbortedStreaming, TurnCount: state.turnCount}
					}
					for _, block := range event.Assistant.Content {
						if block.Type == message.BlockToolUse {
							toolUses = append(toolUses, block)
							needsFollowUp = true
						}
					}
				case llm.EventRetryNotice:
					if event.Notice != nil {
						notice, _ := message.CreateSystemAPIErrorMessage(
							retryNoticeText(event.Notice), "error",
							int(event.Notice.DelayMS), event.Notice.Attempt, event.Notice.MaxRetries,
							event.Notice.Status, event.Notice.Message)
						emitMessage(emit, notice)
					}
				}
			}

			terminalErr := <-errs
			if terminalErr == nil {
				break fallbackLoop
			}
			var fallback *llm.FallbackTriggeredError
			if errors.As(terminalErr, &fallback) && params.FallbackModel != "" {
				modelForRequest = params.FallbackModel
				for _, orphan := range assistantMessages {
					emitMessage(emit, tombstone(orphan))
				}
				assistantMessages = nil
				toolUses = nil
				needsFollowUp = false
				warning, _ := message.CreateSystemMessage(
					"Switched to "+params.FallbackModel+" due to high demand for "+params.Model, "warning")
				emitMessage(emit, warning)
				continue fallbackLoop
			}
			return terminalFromError(ctx, emit, state, assistantMessages, terminalErr)
		}

		if isContextAborted(ctx) {
			yieldMissingToolResults(emit, assistantMessages, "Interrupted by user")
			if !isSubmitInterrupt(ctx) {
				interruption, _ := message.CreateUserInterruptionMessage(false)
				emitMessage(emit, interruption)
			}
			return Terminal{Reason: ReasonAbortedStreaming, TurnCount: state.turnCount}
		}

		if err := checkBudget(params.Client); err != nil {
			return terminalFromError(ctx, emit, state, assistantMessages, err)
		}
		if !needsFollowUp {
			last := lastAssistant(assistantMessages)
			if last != nil && isMaxOutputTokens(last) {
				// Escalation only pairs with the capped default (off by
				// default, mirroring the original's gate) and never when the
				// user pinned an explicit output cap.
				if llm.IsEnvTruthy(runtimeenv.FromContext(ctx).Get("CLAUDE_CODE_ENABLE_TOKENS_CAP")) &&
					runtimeenv.FromContext(ctx).Get("CLAUDE_CODE_MAX_OUTPUT_TOKENS") == "" &&
					!state.maxTokEscalated && state.maxTokOverride == 0 {
					state.maxTokEscalated = true
					state.maxTokOverride = llm.EscalatedMaxTokens
					state.messages = messagesForQuery
					state.transition = "max_output_tokens_escalate"
					continue
				}
				if state.maxTokRecovery < maxOutputTokensRecoveryLimit {
					state.maxTokRecovery++
					state.maxTokOverride = 0
					resume, _ := message.CreateUserMessage(
						"Output token limit hit. Resume directly — no apology, no recap of what you were doing. "+
							"Pick up mid-thought if that is where the cut happened. Break remaining work into smaller pieces.",
						&message.UserMessageOptions{IsMeta: true})
					state.messages = concatMessages(messagesForQuery, assistantMessages, []*message.Message{resume})
					state.transition = "max_output_tokens_recovery"
					continue
				}
			}

			var prevent, blocked bool
			var stopMessages []message.Message
			if params.Deps.StopHooks != nil {
				prevent, stopMessages = params.Deps.StopHooks(ctx, messagesForQuery, envelopes(assistantMessages), state.stopHookBlocked)
				blocked = len(stopMessages) > 0
			} else {
				prevent, blocked, stopMessages = stopHookMessages(ctx, params.Deps.Hooks, envelopes(assistantMessages), state.stopHookBlocked)
			}
			if err := ctx.Err(); err != nil {
				return Terminal{Reason: ReasonAbortedStreaming, TurnCount: state.turnCount, Err: err}
			}
			for i := range stopMessages {
				if !emitMessage(emit, &stopMessages[i]) {
					return Terminal{Reason: ReasonAbortedStreaming, TurnCount: state.turnCount, Err: errors.New("Stop hook output could not be recorded")}
				}
			}
			if prevent {
				return Terminal{Reason: ReasonStopHookPrevented, TurnCount: state.turnCount}
			}
			if blocked {
				state.stopHookBlocked = true
				state.messages = concatMessages(messagesForQuery, assistantMessages, slicePointers(stopMessages))
				state.transition = "stop_hook_blocking"
				continue
			}
			state.stopHookBlocked = false

			return Terminal{Reason: ReasonCompleted, TurnCount: state.turnCount}
		}

		if params.ToolCtx == nil {
			return Terminal{Reason: ReasonModelError, TurnCount: state.turnCount,
				Err: errors.New("tool use requested but no tool context configured")}
		}

		var toolResults []*message.Message
		var readPaths []string
		for _, update := range runTools(ctx, params, toolUses, assistantMessages, emit) {
			if update.err != nil {
				return Terminal{Reason: ReasonModelError, TurnCount: state.turnCount, Err: update.err}
			}
			if update.msg != nil {
				toolResults = append(toolResults, update.msg)
			}
			toolResults = append(toolResults, update.extra...)
			readPaths = append(readPaths, update.readPaths...)
		}
		injected, err := loadInstructions(ctx, params, readPaths, emit)
		if err != nil {
			return Terminal{Reason: ReasonModelError, TurnCount: state.turnCount, Err: err}
		}
		toolResults = append(toolResults, injected...)
		if err := checkBudget(params.Client); err != nil {
			return terminalFromError(ctx, emit, state, nil, err)
		}
		if isContextAborted(ctx) {
			if !isSubmitInterrupt(ctx) {
				interruption, _ := message.CreateUserInterruptionMessage(true)
				emitMessage(emit, interruption)
			}
			if params.MaxTurns > 0 && state.turnCount+1 > params.MaxTurns {
				emitMessage(emit, maxTurnsAttachment(params.MaxTurns, state.turnCount+1))
			}
			return Terminal{Reason: ReasonAbortedTools, TurnCount: state.turnCount}
		}

		nextTurn := state.turnCount + 1
		if params.MaxTurns > 0 && nextTurn > params.MaxTurns {
			emitMessage(emit, maxTurnsAttachment(params.MaxTurns, nextTurn))
			return Terminal{Reason: ReasonMaxTurns, TurnCount: nextTurn}
		}

		state.messages = concatMessages(messagesForQuery, assistantMessages, toolResults)
		state.turnCount = nextTurn
		state.maxTokRecovery = 0
		state.maxTokEscalated = false
		state.maxTokOverride = 0
		state.transition = "next_turn"
	}
}

func terminalFromError(ctx context.Context, emit func(Output) bool, state *loopState, assistantMessages []*message.Message, err error) Terminal {
	if isContextAborted(ctx) {
		yieldMissingToolResults(emit, assistantMessages, "Interrupted by user")
		interruption, _ := message.CreateUserInterruptionMessage(false)
		emitMessage(emit, interruption)
		return Terminal{Reason: ReasonAbortedStreaming, TurnCount: state.turnCount}
	}
	var budget *llm.BudgetExceededError
	if errors.As(err, &budget) {
		yieldMissingToolResults(emit, assistantMessages, err.Error())
		notice, _ := message.CreateSystemMessage(err.Error(), "warning")
		emitMessage(emit, notice)
		return Terminal{Reason: ReasonMaxBudget, TurnCount: state.turnCount, Err: err}
	}
	if isPromptTooLongError(err) {
		errMsg, _ := message.CreateAssistantAPIErrorMessage(PromptTooLongErrorMessage)
		emitMessage(emit, errMsg)
		return Terminal{Reason: ReasonPromptTooLong, TurnCount: state.turnCount}
	}
	yieldMissingToolResults(emit, assistantMessages, err.Error())
	errMsg, _ := message.CreateAssistantAPIErrorMessage(err.Error())
	emitMessage(emit, errMsg)
	return Terminal{Reason: ReasonModelError, TurnCount: state.turnCount, Err: err}
}

func checkBudget(client ModelCaller) error {
	if checker, ok := client.(interface{ CheckBudget() error }); ok {
		return checker.CheckBudget()
	}
	return nil
}

// Wait for the canceled request to settle its usage before producing the
// terminal SDK result. CallStream implementations must honor cancellation.
func drainCanceledStream(events <-chan llm.Event, errs <-chan error) {
	for range events {
	}
	<-errs
}

func isPromptTooLongError(err error) bool {
	if err == nil {
		return false
	}
	var cannot *llm.CannotRetryError
	msg := err.Error()
	if errors.As(err, &cannot) && cannot.Err != nil {
		msg = cannot.Err.Error()
	}
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "prompt is too long") ||
		strings.Contains(lower, "input length and") ||
		strings.Contains(lower, "request too large")
}

// yieldMissingToolResults emits synthetic error results for tool_use blocks
// that will never receive real ones.
func yieldMissingToolResults(emit func(Output) bool, assistantMessages []*message.Message, text string) {
	for _, assistant := range assistantMessages {
		api, err := assistant.AssistantAPI()
		if err != nil || api == nil {
			continue
		}
		var blocks []message.ContentBlock
		for _, block := range api.Content {
			if block.Type != message.BlockToolUse {
				continue
			}
			blocks = append(blocks, message.ToolResultBlock(deref(block.ID), text, true))
		}
		if len(blocks) == 0 {
			continue
		}
		result, err := message.CreateUserMessage(blocks, &message.UserMessageOptions{
			ToolUseResult:           text,
			SourceToolAssistantUUID: deref(assistant.UUID),
		})
		if err == nil {
			emitMessage(emit, result)
		}
	}
}

func runTools(ctx context.Context, params *Params, toolUses []message.ContentBlock, assistantMessages []*message.Message, emit func(Output) bool) []toolUpdate {
	updates := make([]toolUpdate, 0)
	for _, batch := range partitionToolCalls(toolUses, params.ToolCtx.Tools) {
		if batch.concurrent {
			results := make([]toolUpdate, len(batch.blocks))
			limit := params.MaxToolConcurrency
			if limit <= 0 {
				limit = maxToolUseConcurrency(runtimeenv.FromContext(ctx))
			}
			wg := concurrentGroup(ctx, min(limit, len(batch.blocks)))
			for i, block := range batch.blocks {
				block := block
				i := i
				if !wg.Go(func() {
					results[i] = executeToolUse(ctx, params, block, assistantMessages, emit)
				}) {
					// Keep a result for every tool_use even when admission was cancelled.
					results[i] = executeToolUse(ctx, params, block, assistantMessages, emit)
				}
			}
			_ = wg.Wait()
			updates = append(updates, results...)
			continue
		}
		for _, block := range batch.blocks {
			updates = append(updates, executeToolUse(ctx, params, block, assistantMessages, emit))
		}
	}
	return updates
}

type toolUpdate struct {
	msg       *message.Message
	err       error
	readPaths []string
	// extra messages follow the tool_result (ToolResult.newMessages).
	extra []*message.Message
}

func partitionToolCalls(blocks []message.ContentBlock, pool []tools.Tool) []toolBatch {
	registry := tools.NewRegistry(pool)
	var batches []toolBatch
	for _, block := range blocks {
		tool := registry.Find(deref(block.Name))
		concurrentSafe := false
		if tool != nil {
			if input, err := tools.ParseInput(block.Input); err == nil {
				func() {
					defer func() { recover() }()
					concurrentSafe = tool.IsConcurrencySafe(input)
				}()
			}
		}
		if concurrentSafe && len(batches) > 0 && batches[len(batches)-1].concurrent {
			batches[len(batches)-1].blocks = append(batches[len(batches)-1].blocks, block)
			continue
		}
		batches = append(batches, toolBatch{concurrent: concurrentSafe, blocks: []message.ContentBlock{block}})
	}
	return batches
}

type toolBatch struct {
	concurrent bool
	blocks     []message.ContentBlock
}

// executeToolUse runs one call through validation, permissions, and
// execution, emitting the tool_result message.
func executeToolUse(ctx context.Context, params *Params, block message.ContentBlock, assistantMessages []*message.Message, emit func(Output) bool) (update toolUpdate) {
	if params.ToolCtx != nil {
		ctx = sandbox.WithExecutor(ctx, params.ToolCtx.Sandbox)
	}
	var hookMessages []*message.Message
	defer func() { update.extra = append(hookMessages, update.extra...) }()
	toolName := deref(block.Name)
	toolUseID := deref(block.ID)
	if err := ctx.Err(); err != nil {
		return toolResult(emit, toolUseID, toolName, err.Error(), true)
	}
	if err := checkBudget(params.Client); err != nil {
		return toolResult(emit, toolUseID, toolName, err.Error(), true)
	}
	registry := tools.NewRegistry(params.ToolCtx.Tools)
	tool := registry.Find(toolName)

	input, err := tools.ParseInput(block.Input)
	if tool == nil {
		return toolResult(emit, toolUseID, toolName,
			fmt.Sprintf("Tool not found: %s", toolName), true)
	}
	if err != nil {
		return toolResult(emit, toolUseID, toolName,
			fmt.Sprintf("Input validation failed: %v", err), true)
	}
	if err := tools.ValidateInput(tool, input); err != nil {
		return toolResult(emit, toolUseID, toolName, err.Error(), true)
	}
	if err := tools.CheckExecutionPolicy(tool, input, params.ToolCtx); err != nil {
		return toolResult(emit, toolUseID, toolName, err.Error(), true)
	}

	// Apply hook input rewrites before permission checks and validate them
	// again. Interaction tools always go through their host/UI callback.
	var hookDecision permission.Decision
	hookDecided := false
	if params.Deps.Hooks != nil {
		results := params.Deps.Hooks.PreToolUseResults(ctx, toolName, input, toolUseID)
		for _, result := range results {
			for _, attachment := range hooks.AttachmentsFor(result, hooks.EventPreToolUse, toolName) {
				if !emitMessage(emit, attachment) {
					return toolUpdate{err: errors.New("PreToolUse hook output could not be recorded")}
				}
				hookMessages = append(hookMessages, attachment)
			}
		}
		agg := hooks.Aggregate(results)
		if agg.UpdatedInput != nil {
			input = agg.UpdatedInput
		}
		if agg.PreventContinuation {
			emitMessage(emit, hooks.StoppedContinuation(hooks.EventPreToolUse, "", agg.StopReason))
			return toolResult(emit, toolUseID, toolName,
				"Tool use was stopped by PreToolUse hook", true)
		}
		switch {
		case agg.Blocked:
			hookDecision = permission.Deny(fmt.Sprintf(
				"PreToolUse:%s hook error: %s", toolName, agg.BlockingError))
			hookDecided = true
		case agg.PermissionBehavior == hooks.BehaviorAllow:
			hookDecision = permission.AllowWithInput(agg.UpdatedInput)
			hookDecided = true
		case agg.PermissionBehavior == hooks.BehaviorAsk:
			message := agg.PermissionDecisionReason
			if message == "" {
				message = fmt.Sprintf("Hook PreToolUse:%s asked for confirmation for this tool", toolName)
			}
			hookDecision = permission.Ask(message)
			hookDecision.Reason = permission.ReasonHook
			hookDecision.UpdatedInput = agg.UpdatedInput
			hookDecided = true
		case agg.PermissionBehavior == hooks.BehaviorDeny:
			message := agg.PermissionDecisionReason
			if message == "" {
				message = fmt.Sprintf("Hook PreToolUse:%s denied this tool", toolName)
			}
			hookDecision = permission.Deny(message)
			hookDecided = true
		}
	}
	if err := tools.ValidateInput(tool, input); err != nil {
		return toolResult(emit, toolUseID, toolName, err.Error(), true)
	}
	interaction, needsInteraction := tool.(tools.UserInteractionTool)
	if err := tools.CheckExecutionPolicy(tool, input, params.ToolCtx); err != nil {
		return toolResult(emit, toolUseID, toolName, err.Error(), true)
	}
	needsInteraction = needsInteraction && interaction.RequiresUserInteraction()
	if needsInteraction && hookDecided && hookDecision.Behavior == permission.BehaviorAllow {
		hookDecided = false
	}

	// The engine checks rules, modes and the tool's own permissions. Every ask,
	// including a forced hook decision, then uses this query owner's channel.
	decision := permission.Allow()
	switch {
	case hookDecided:
		decision = hookDecision
		if decision.Behavior != permission.BehaviorDeny && params.ToolCtx.Permissions != nil {
			policy := params.ToolCtx.Permissions.Snapshot()
			policy.ShouldAvoidPermissionPrompts = false
			if policy.CurrentMode() == permission.ModeDontAsk {
				policy.SetMode(permission.ModeDefault)
			}
			checkCtx := *params.ToolCtx
			checkCtx.Permissions = policy
			ruleDecision := permission.HasPermissionsToUseTool(policy, toolName, input, func(in map[string]any) permission.Decision { return tool.CheckPermissions(in, &checkCtx) })
			if ruleDecision.Behavior == permission.BehaviorDeny || ruleDecision.IsAskFromAskRule() || ruleDecision.IsSafetyCheck() {
				decision = ruleDecision
			}
		}
	case params.CanUseTool != nil:
		raw, _ := json.Marshal(input)
		decision = params.CanUseTool(toolName, raw, toolUseID)
	case needsInteraction:
		decision = permission.Deny("This tool requires a user interaction channel.")
	}
	if decision.Behavior == permission.BehaviorAsk {
		promptsAllowed := ctx.Err() == nil
		if params.ToolCtx.Permissions != nil {
			policy := params.ToolCtx.Permissions.Snapshot()
			promptsAllowed = promptsAllowed && policy.CurrentMode() != permission.ModeDontAsk && !policy.ShouldAvoidPermissionPrompts
		}
		if promptsAllowed && params.ToolCtx.AskPermission != nil {
			promptInput := input
			if decision.UpdatedInput != nil {
				promptInput = decision.UpdatedInput
			}
			raw, _ := json.Marshal(promptInput)
			agentType := ""
			if params.Deps.Hooks != nil {
				agentType = params.Deps.Hooks.AgentType
			}
			decision = params.ToolCtx.AskPermission(ctx, permission.PromptRequest{
				ToolName: toolName, Input: raw, ToolUseID: toolUseID,
				AgentID: params.ToolCtx.AgentID, AgentType: agentType, Decision: decision, Policy: params.ToolCtx.Permissions,
			})
			if decision.Behavior == permission.BehaviorAllow && decision.UpdatedInput == nil {
				decision.UpdatedInput = promptInput
			}
		}
	}
	switch decision.Behavior {
	case permission.BehaviorAllow:
		if decision.UpdatedInput != nil {
			input = decision.UpdatedInput
		}
	default:
		denial := decision.Message
		if denial == "" {
			denial = message.AutoRejectMessage(toolName)
		}
		if params.Deps.Hooks != nil {
			params.Deps.Hooks.PermissionDeniedFire(ctx, toolName, input, toolUseID,
				denial)
		}
		return toolResult(emit, toolUseID, toolName, denial, true)
	}
	if err := tools.ValidateExecutionInput(tool, input); err != nil {
		return toolResult(emit, toolUseID, toolName, err.Error(), true)
	}
	if err := ctx.Err(); err != nil {
		return toolResult(emit, toolUseID, toolName, err.Error(), true)
	}
	if err := tools.CheckExecutionPolicy(tool, input, params.ToolCtx); err != nil {
		return toolResult(emit, toolUseID, toolName, err.Error(), true)
	}

	if err := checkBudget(params.Client); err != nil {
		return toolResult(emit, toolUseID, toolName, err.Error(), true)
	}
	result, err := tool.Call(ctx, input, &tools.CallContext{
		Query:     params.ToolCtx,
		ToolUseID: toolUseID,
		OnProgress: func(text string) {
			progress := &message.Message{Type: message.TypeProgress}
			progress.SetAdditional("toolUseID", toolUseID)
			progress.SetAdditional("text", text)
			emitMessage(emit, progress)
		},
	})
	if err != nil {
		if params.Deps.Hooks != nil {
			results := params.Deps.Hooks.PostToolUseFailureResults(ctx, toolName, input, toolUseID, err.Error(), ctx.Err() != nil)
			for _, result := range results {
				for _, attachment := range hooks.AttachmentsFor(result, hooks.EventPostToolUseFail, toolName) {
					if !emitMessage(emit, attachment) {
						return toolUpdate{err: errors.New("PostToolUseFailure hook output could not be recorded")}
					}
					hookMessages = append(hookMessages, attachment)
				}
			}
		}
		return toolResult(emit, toolUseID, toolName, err.Error(), true)
	}
	if result == nil {
		result = &tools.Result{}
	}

	text := formatToolResult(result.Data, params.ToolCtx.MainLoopModel)
	for _, mod := range result.ContextMods {
		if mod != nil {
			mod(params.ToolCtx)
		}
	}
	resultEmit := emit
	if result.RetrievedTaskID != "" {
		resultEmit = func(out Output) bool {
			if out.Msg != nil {
				out.Msg.SetAdditional("retrievedTask", result.RetrievedTaskID)
			}
			return emit(out)
		}
	}
	if isMCPTool(tool) {
		update = params.mcpToolResult(resultEmit, ctx, tool, input, toolUseID, text, result.ContentBlocks)
	} else {
		update = toolResult(resultEmit, toolUseID, toolName, text, false, result.ContentBlocks)
	}
	if update.err != nil {
		return update
	}
	if update.msg != nil && result.RetrievedTaskID != "" {
		if params.ToolCtx.Background == nil {
			update.err = errors.New("background task receipt has no owning manager")
		} else {
			update.err = params.ToolCtx.Background.MarkRetrieved(result.RetrievedTaskID)
		}
		if update.err != nil {
			return update
		}
	}
	if !isMCPTool(tool) {
		update = params.postToolUse(emit, ctx, toolName, input, toolUseID, update)
	}
	if update.err != nil {
		return update
	}
	update.readPaths = result.ReadPaths
	for _, extra := range result.NewMessages {
		if extra != nil && emitMessage(emit, extra) {
			update.extra = append(update.extra, extra)
		}
	}
	return update
}

// postToolUse fires feedback hooks after an ordinary tool's committed result.
// MCP tools instead stage their result until output rewrites are consumed.
func (p *Params) postToolUse(emit func(Output) bool, ctx context.Context, toolName string, input map[string]any, toolUseID string, update toolUpdate) toolUpdate {
	if p.Deps.Hooks == nil || update.msg == nil {
		return update
	}
	results := p.Deps.Hooks.PostToolUseResults(ctx, toolName, input, update.msg.ToolUseResult, toolUseID)
	for _, result := range results {
		for _, attachment := range postToolAttachments(result, toolName) {
			if !emitMessage(emit, attachment) {
				update.err = errors.New("PostToolUse hook output could not be recorded")
				return update
			}
			update.extra = append(update.extra, attachment)
		}
	}
	return update
}

// formatToolResult serializes a tool result for the model. Results may
// implement ToolResultText(model string) string for custom serialization.
func formatToolResult(data any, model string) string {
	if data == nil {
		return ""
	}
	if tx, ok := data.(interface{ ToolResultText(string) string }); ok {
		return tx.ToolResultText(model)
	}
	if s, ok := data.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", data)
}

func toolResult(emit func(Output) bool, toolUseID string, toolName string, text string, isError bool, content ...[]message.ContentBlock) toolUpdate {
	block := message.ToolResultBlock(toolUseID, text, isError)
	if len(content) > 0 && len(content[0]) > 0 && !isError {
		block.Content = &message.ContentValue{Blocks: content[0]}
	}
	var toolUseResult any = text
	result, err := message.CreateUserMessage([]message.ContentBlock{block}, &message.UserMessageOptions{
		ToolUseResult: toolUseResult,
	})
	if err != nil {
		return toolUpdate{}
	}
	if !emitMessage(emit, result) {
		return toolUpdate{}
	}
	return toolUpdate{msg: result}
}

// --- helpers ---

func emitMessage(emit func(Output) bool, msg *message.Message) bool {
	return emit(Output{Msg: msg})
}

func assistantEnvelope(api *message.APIMessage) *message.Message {
	id := newUUID()
	now := nowISO()
	encoded, _ := api.MarshalJSON()
	return &message.Message{
		Type:      message.TypeAssistant,
		UUID:      &id,
		Timestamp: &now,
		Payload:   encoded,
	}
}

func tombstone(msg *message.Message) *message.Message {
	id := newUUID()
	now := nowISO()
	payload, _ := json.Marshal(msg)
	return &message.Message{
		Type:      message.TypeTombstone,
		UUID:      &id,
		Timestamp: &now,
		Payload:   payload,
	}
}

func createUserContextMessage(userContext map[string]string) (*message.Message, error) {
	var b strings.Builder
	b.WriteString("<system-reminder>\nAs you answer the user's questions, you can use the following context:\n")
	keys := sortedKeys(userContext)
	for i, key := range keys {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString("# " + key + "\n" + userContext[key])
	}
	b.WriteString("\n\n      IMPORTANT: this context may or may not be relevant to your tasks. You should not respond to this context unless it is highly relevant to your task.\n</system-reminder>\n")
	return message.CreateUserMessage(b.String(), &message.UserMessageOptions{IsMeta: true})
}

func appendSystemContext(systemPrompt []string, systemContext map[string]string) []string {
	var lines []string
	for _, key := range sortedKeys(systemContext) {
		lines = append(lines, key+": "+systemContext[key])
	}
	out := append([]string{}, systemPrompt...)
	out = append(out, strings.Join(lines, "\n"))
	nonEmpty := out[:0]
	for _, s := range out {
		if s != "" {
			nonEmpty = append(nonEmpty, s)
		}
	}
	return nonEmpty
}

// sortedKeys keeps context sections in a stable order for prompt-cache
// stability.
func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func toolDefs(ctx *tools.Context) []llm.ToolDef {
	if ctx == nil {
		return nil
	}
	defs := make([]llm.ToolDef, 0, len(ctx.Tools))
	for _, tool := range ctx.Tools {
		defs = append(defs, llm.ToolDef{
			Name:        tool.Name(),
			Description: tool.Description(ctx),
			InputSchema: tool.InputSchema(),
		})
	}
	return defs
}

func messagesAfterCompactBoundary(messages []message.Message) []message.Message {
	for i := len(messages) - 1; i >= 0; i-- {
		m := &messages[i]
		if m.Type == message.TypeSystem && m.Subtype != nil && *m.Subtype == "compact_boundary" {
			return messages[i:]
		}
	}
	return messages
}

func tokenCountWithEstimation(messages []message.Message) int {
	// Last real usage anchors the count; new messages estimate at 4
	// bytes/token.
	for i := len(messages) - 1; i >= 0; i-- {
		api, err := messages[i].AssistantAPI()
		if err != nil || api == nil || api.Usage == nil || api.Model == message.SyntheticModel {
			continue
		}
		usage := api.Usage
		used := int(usage.InputTokens + usage.CacheCreationInputTokens + usage.CacheReadInputTokens + usage.OutputTokens)
		return used + estimateMessages(messages[i+1:])
	}
	return estimateMessages(messages)
}

func estimateMessages(messages []message.Message) int {
	total := 0
	for i := range messages {
		encoded, err := messages[i].Payload.MarshalJSON()
		if err != nil {
			continue
		}
		total += len(encoded) / 4
	}
	return total
}

func lastAssistant(messages []*message.Message) *message.Message {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i] != nil && messages[i].Type == message.TypeAssistant {
			return messages[i]
		}
	}
	return nil
}

func isMaxOutputTokens(msg *message.Message) bool {
	api, err := msg.AssistantAPI()
	if err != nil || api == nil {
		return false
	}
	return api.StopReason != nil && *api.StopReason == "max_tokens"
}

func maxTurnsAttachment(maxTurns int, turnCount int) *message.Message {
	attachment := map[string]any{"type": "max_turns_reached", "maxTurns": maxTurns, "turnCount": turnCount}
	encoded, _ := json.Marshal(attachment)
	msg := &message.Message{Type: message.TypeAttachment}
	msg.SetAdditional("attachment", json.RawMessage(encoded))
	return msg
}

func concatMessages(base []message.Message, assistant []*message.Message, results []*message.Message) []message.Message {
	out := make([]message.Message, 0, len(base)+len(assistant)+len(results))
	out = append(out, base...)
	for _, msg := range assistant {
		out = append(out, *msg)
	}
	for _, msg := range results {
		if msg != nil {
			out = append(out, *msg)
		}
	}
	return out
}

func slicePointers(messages []message.Message) []*message.Message {
	out := make([]*message.Message, len(messages))
	for i := range messages {
		out[i] = &messages[i]
	}
	return out
}

func envelopes(messages []*message.Message) []message.Message {
	out := make([]message.Message, len(messages))
	for i, msg := range messages {
		out[i] = *msg
	}
	return out
}

func retryNoticeText(notice *llm.RetryNotice) string {
	return fmt.Sprintf("API Error (attempt %d/%d): %s — retrying in %dms", notice.Attempt, notice.MaxRetries+1, notice.Message, notice.DelayMS)
}

func isContextAborted(ctx context.Context) bool {
	return ctx.Err() != nil
}

func isSubmitInterrupt(ctx context.Context) bool {
	return false
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
