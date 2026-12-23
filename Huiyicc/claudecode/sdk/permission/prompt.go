package permission

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// PromptAnswer is collected without changing policy or canceling the parent
// turn. Only the selected answer may be committed.
type PromptAnswer struct {
	Decision  Decision
	Updates   []Update
	Interrupt bool
	Warning   string
	Source    string
}

type PromptCallbacks struct {
	ApplyUpdates func(context.Context, []Update) error
	Interrupt    func()
	Fail         func(error)
	Warn         func(string)
}

type PromptCollector func(context.Context) PromptAnswer

// RacePromptAnswers starts both producers without waiting for either. A hook
// with no decision leaves the prompt pending. Producers must honor cancellation;
// the loser is canceled and joined before the caller can commit or run a tool.
func RacePromptAnswers(ctx context.Context, prompt, hook PromptCollector) PromptAnswer {
	if ctx.Err() != nil {
		return interruptedAnswer()
	}
	raceCtx, cancel := context.WithCancel(ctx)
	var joined sync.WaitGroup
	defer func() { cancel(); joined.Wait() }()
	results := make(chan PromptAnswer, 2)
	pending := 0
	for _, collect := range []PromptCollector{prompt, hook} {
		if collect == nil {
			continue
		}
		pending++
		joined.Add(1)
		go func() {
			defer joined.Done()
			results <- collect(raceCtx)
		}()
	}
	for pending > 0 {
		select {
		case answer := <-results:
			pending--
			if ctx.Err() != nil {
				return interruptedAnswer()
			}
			if answer.Decision.Behavior == BehaviorAllow || answer.Decision.Behavior == BehaviorDeny {
				return answer
			}
		case <-ctx.Done():
			return interruptedAnswer()
		}
	}
	return PromptAnswer{}
}

func interruptedAnswer() PromptAnswer {
	return PromptAnswer{Decision: Deny("Tool permission request interrupted")}
}

// CommitPromptAnswer applies only the chosen answer, under the original turn
// context. Cancellation of a competing producer cannot cancel this commit.
func CommitPromptAnswer(ctx context.Context, answer PromptAnswer, callbacks PromptCallbacks) Decision {
	if ctx.Err() != nil {
		return interruptedAnswer().Decision
	}
	if answer.Warning != "" && callbacks.Warn != nil {
		callbacks.Warn(answer.Warning)
	}
	switch answer.Decision.Behavior {
	case BehaviorAllow:
		if len(answer.Updates) > 0 {
			var err error
			if callbacks.ApplyUpdates == nil {
				err = fmt.Errorf("permission updates are unavailable in this session")
			} else {
				err = callbacks.ApplyUpdates(ctx, answer.Updates)
			}
			if err != nil {
				if ctx.Err() != nil && errors.Is(err, ctx.Err()) && !errors.Is(err, ErrUpdateRollback) {
					return interruptedAnswer().Decision
				}
				source := answer.Source
				if source == "" {
					source = "Interactive"
				}
				err = fmt.Errorf("%s permission update failed: %w", source, err)
				if callbacks.Fail != nil {
					callbacks.Fail(err)
				}
				return Deny(err.Error())
			}
		}
	case BehaviorDeny:
		if answer.Interrupt && callbacks.Interrupt != nil {
			callbacks.Interrupt()
		}
	}
	if ctx.Err() != nil && answer.Decision.Behavior == BehaviorAllow {
		return interruptedAnswer().Decision
	}
	return answer.Decision
}
