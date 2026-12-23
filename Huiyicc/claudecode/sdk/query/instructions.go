package query

import (
	"context"
	"fmt"

	"github.com/Huiyicc/claudecode/sdk/instructions"
	"github.com/Huiyicc/claudecode/sdk/message"
	"github.com/Huiyicc/claudecode/sdk/tools"
)

// Instruction discovery follows successful reads after the concurrent tool
// batch joins. Ordering and dedup remain deterministic in both transcript/API.
func loadInstructions(ctx context.Context, params *Params, paths []string, emit func(Output) bool) ([]*message.Message, error) {
	if len(paths) == 0 || params.ToolCtx == nil || params.ToolCtx.Instructions == nil {
		return nil, nil
	}
	if err := checkBudget(params.Client); err != nil {
		return nil, err
	}
	files, err := params.ToolCtx.Instructions.Load(ctx, paths, params.ToolCtx.Permissions)
	if err != nil {
		return nil, fmt.Errorf("loading file instructions: %w", err)
	}
	var messages []*message.Message
	for _, file := range files {
		msg, err := instructions.Message(file)
		if err != nil {
			return nil, err
		}
		if !emitMessage(emit, msg) {
			return nil, fmt.Errorf("saving file instructions was interrupted")
		}
		params.ToolCtx.Instructions.Commit(file)
		if params.ToolCtx.ReadFileState != nil {
			content := file.Content
			if file.ContentDiffersFromDisk {
				content = file.RawContent
			}
			previous, ok := params.ToolCtx.ReadFileState.Get(file.Path)
			if !ok || previous.IsPartialView || previous.Timestamp != file.Timestamp {
				params.ToolCtx.ReadFileState.Set(file.Path, tools.ReadFileEntry{Content: content, Timestamp: file.Timestamp, IsPartialView: file.ContentDiffersFromDisk})
			}
		}
		instructions.NotifyLoaded(ctx, params.Deps.Hooks, file, "nested_traversal")
		messages = append(messages, msg)
	}
	return messages, nil
}

func attachmentInstructionPaths(messages []message.Message) []string {
	var result []string
	for i := len(messages) - 1; i >= 0; i-- {
		msg := messages[i]
		if msg.Type == message.TypeAssistant {
			break
		}
		value := msg.Additional()["instructionTargets"]
		switch paths := value.(type) {
		case []string:
			result = append(result, paths...)
		case []any:
			for _, value := range paths {
				if path, ok := value.(string); ok {
					result = append(result, path)
				}
			}
		}
	}
	return result
}

func syncReadBoundary(toolCtx *tools.Context, messages []message.Message) {
	if toolCtx == nil || toolCtx.ReadFileState == nil {
		return
	}
	boundary := ""
	for i := len(messages) - 1; i >= 0; i-- {
		msg := messages[i]
		if msg.Type == message.TypeSystem && msg.Subtype != nil && *msg.Subtype == "compact_boundary" {
			if msg.UUID != nil {
				boundary = *msg.UUID
			}
			break
		}
	}
	toolCtx.ReadFileState.SyncCompactBoundary(boundary)
}
