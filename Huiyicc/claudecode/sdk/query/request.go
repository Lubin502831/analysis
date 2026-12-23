package query

import (
	"github.com/Huiyicc/claudecode/sdk/compact"
	"github.com/Huiyicc/claudecode/sdk/llm"
	"github.com/Huiyicc/claudecode/sdk/message"
	"github.com/Huiyicc/claudecode/sdk/permission"
)

func currentModel(params *Params) string {
	if params.ToolCtx != nil && params.ToolCtx.MainLoopModel != "" {
		return params.ToolCtx.MainLoopModel
	}
	return params.Model
}

// CompactionRequestContext reuses exactly the main request builder. Callers
// prepare session context first and consume this within the serial turn. The
// builder retains no transcript body; PTL retries supply their truncated chain.
func CompactionRequestContext(params *Params, model string, maxOutputTokens int) *compact.RequestContext {
	return &compact.RequestContext{Model: capabilityModel(params, model), Build: func(messages []message.Message) (*llm.Request, error) {
		return buildModelRequest(params, messages, model, maxOutputTokens)
	}}
}

func capabilityModel(params *Params, model string) string {
	if client, ok := params.Client.(interface{ ModelForCapabilities(string) string }); ok {
		return client.ModelForCapabilities(model)
	}
	return model
}

func buildModelRequest(params *Params, messages []message.Message, model string, maxOutputTokens int) (*llm.Request, error) {
	requestMessages := append([]message.Message(nil), messages...)
	if len(params.UserContext) > 0 {
		reminder, err := createUserContextMessage(params.UserContext)
		if err != nil {
			return nil, err
		}
		requestMessages = append([]message.Message{*reminder}, requestMessages...)
	}
	request := &llm.Request{
		Model:               model,
		Messages:            message.NormalizeMessagesForAPI(requestMessages, nil),
		SystemPrompt:        appendSystemContext(params.SystemPrompt, params.SystemContext),
		Tools:               toolDefs(params.ToolCtx),
		MaxOutputTokens:     maxOutputTokens,
		FallbackModel:       params.FallbackModel,
		EnablePromptCaching: params.EnablePromptCaching,
		SkipCacheWrite:      params.SkipCacheWrite,
		QuerySource:         params.QuerySource,
	}
	if params.ToolCtx != nil {
		if params.ToolCtx.Permissions != nil && params.ToolCtx.Permissions.CurrentMode() == permission.ModePlan {
			guidance := "Plan mode is active. Only read-only exploration is permitted until the user approves ExitPlanMode."
			if params.ToolCtx.Plan != nil && params.ToolCtx.AgentID == "" {
				guidance += " Write your implementation plan only to " + params.ToolCtx.Plan.Path() + "."
			}
			request.SystemPrompt = append(append([]string(nil), request.SystemPrompt...), guidance)
		}
		request.Thinking = llm.ThinkingConfig{Type: params.ToolCtx.Thinking, BudgetTokens: params.ToolCtx.ThinkingBudgetTokens}
	}
	if request.MaxOutputTokens == 0 {
		request.MaxOutputTokens = params.MaxOutputTokens
	}
	if params.ConfigureRequest != nil {
		if err := params.ConfigureRequest(request); err != nil {
			return nil, err
		}
	}
	return request, nil
}
