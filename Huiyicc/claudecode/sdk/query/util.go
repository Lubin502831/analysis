package query

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/Huiyicc/claudecode/sdk/runtimeenv"
	"github.com/google/uuid"
)

func newUUID() string {
	return uuid.NewString()
}

func nowISO() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

// maxToolUseConcurrency caps parallel read-only tool batches
// (CLAUDE_CODE_MAX_TOOL_USE_CONCURRENCY, default 10).
func maxToolUseConcurrency(envs ...*runtimeenv.Environment) int {
	if v := runtimeenv.Optional(envs...).Get("CLAUDE_CODE_MAX_TOOL_USE_CONCURRENCY"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			return parsed
		}
	}
	return 10
}

// group acquires capacity before creating a worker. The caller owns the
// queue, so a large tool batch cannot create one waiting goroutine per item.
type group struct {
	wg  sync.WaitGroup
	sem chan struct{}
	ctx context.Context
}

func concurrentGroup(ctx context.Context, limit int) *group {
	if limit <= 0 {
		limit = 1
	}
	return &group{sem: make(chan struct{}, limit), ctx: ctx}
}

func (g *group) Go(fn func()) bool {
	if g.ctx.Err() != nil {
		return false
	}
	select {
	case <-g.ctx.Done():
		return false
	case g.sem <- struct{}{}:
	}
	if g.ctx.Err() != nil {
		<-g.sem
		return false
	}
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		defer func() { <-g.sem }()
		fn()
	}()
	return true
}

func (g *group) Wait() error {
	g.wg.Wait()
	return g.ctx.Err()
}
