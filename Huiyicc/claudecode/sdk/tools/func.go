package tools

import (
	"context"
	"encoding/json"
	"fmt"
)

// Func adapts a Go function to a tool. Schema is validated by the query loop
// before Invoke. Parallel must only be set when the implementation and all
// state it touches support concurrent calls. Registered tools are capabilities
// selected by the host; use query.Params.CanUseTool for per-call authorization.
type Func struct {
	Base
	ToolName string
	Summary  string
	Schema   json.RawMessage
	Parallel bool
	ReadOnly bool
	Invoke   func(context.Context, map[string]any, *CallContext) (*Result, error)
}

func (f *Func) Name() string                          { return f.ToolName }
func (f *Func) Description(*Context) string           { return f.Summary }
func (f *Func) InputSchema() json.RawMessage          { return f.Schema }
func (f *Func) IsConcurrencySafe(map[string]any) bool { return f.Parallel }
func (f *Func) IsReadOnly(map[string]any) bool        { return f.ReadOnly }
func (f *Func) Call(ctx context.Context, input map[string]any, call *CallContext) (*Result, error) {
	if f.Invoke == nil {
		return nil, fmt.Errorf("tool %q has no implementation", f.ToolName)
	}
	return f.Invoke(ctx, input, call)
}
