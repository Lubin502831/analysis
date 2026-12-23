package compact

import (
	"context"
	"fmt"
	"strings"

	"github.com/Huiyicc/claudecode/sdk/message"
)

type Direction string

const (
	From Direction = "from"
	UpTo Direction = "up_to"
)

type partialPlan struct {
	direction                          Direction
	pivot, summarized, recentUserTurns int
	kept                               []message.Message
}

// SelectableUser excludes tool results, summaries and generated context. A cut
// always starts at a real user turn, never in the middle of tool execution.
func SelectableUser(msg *message.Message) bool {
	if msg == nil || msg.UUID == nil || msg.Type != message.TypeUser || msg.IsMeta != nil && *msg.IsMeta || msg.IsCompactSummary != nil && *msg.IsCompactSummary {
		return false
	}
	content, err := msg.UserContent()
	if err != nil {
		return false
	}
	for _, block := range content.Blocks {
		if block.Type == message.BlockToolResult {
			return false
		}
	}
	return content.Text != nil && strings.TrimSpace(*content.Text) != "" || len(content.Blocks) > 0
}

func UserText(msg *message.Message) string {
	content, err := msg.UserContent()
	if err != nil {
		return ""
	}
	if content.Text != nil {
		return *content.Text
	}
	var texts []string
	for _, block := range content.Blocks {
		if block.Type == message.BlockText && block.Text != nil {
			texts = append(texts, *block.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func (d *Deps) PartialCompactConversation(ctx context.Context, messages []message.Message, pivotUUID string, direction Direction, model, instructions string, request *RequestContext) (*Result, error) {
	active, err := message.ActiveConversation(messages)
	if err != nil {
		return nil, err
	}
	if direction != From && direction != UpTo {
		return nil, fmt.Errorf("invalid summary direction")
	}
	pivot := -1
	for i := range active {
		if active[i].UUID != nil && *active[i].UUID == pivotUUID && SelectableUser(&active[i]) {
			pivot = i
			break
		}
	}
	if pivot < 0 {
		return nil, fmt.Errorf("selected user message is no longer in the active context")
	}
	if err := validatePartialCut(active, pivot); err != nil {
		return nil, err
	}
	plan := &partialPlan{direction: direction, pivot: pivot}
	toSummarize, toKeep := active[pivot:], active[:pivot]
	if direction == UpTo {
		toSummarize, toKeep = active[:pivot], active[pivot:]
	}
	for _, msg := range toSummarize {
		if !IsCompactBoundary(&msg) && msg.Type != message.TypeProgress {
			plan.summarized++
		}
		if SelectableUser(&msg) {
			plan.recentUserTurns++
		}
	}
	if plan.summarized == 0 {
		return nil, fmt.Errorf("no messages before the selected message to summarize")
	}
	for _, msg := range toKeep {
		if IsCompactBoundary(&msg) || msg.Type == message.TypeProgress || direction == UpTo && msg.IsCompactSummary != nil && *msg.IsCompactSummary {
			continue
		}
		if msg.UUID == nil || *msg.UUID == "" {
			return nil, fmt.Errorf("preserved message has no UUID")
		}
		plan.kept = append(plan.kept, message.WithoutContextUsage(msg))
	}
	if len(plan.kept) > 4092 {
		return nil, fmt.Errorf("too many preserved messages; select a smaller segment")
	}
	return d.compactConversation(ctx, active, model, instructions, false, request, plan)
}

func validatePartialCut(messages []message.Message, pivot int) error {
	calls, results := map[string]bool{}, map[string]bool{}
	for i, msg := range messages {
		if msg.Type == message.TypeAssistant {
			api, err := msg.AssistantAPI()
			if err != nil || api == nil {
				continue
			}
			for _, block := range api.Content {
				if block.Type == message.BlockToolUse && block.ID != nil {
					calls[*block.ID] = i < pivot
				}
			}
		} else if msg.Type == message.TypeUser {
			content, err := msg.UserContent()
			if err != nil {
				continue
			}
			for _, block := range content.Blocks {
				if block.Type == message.BlockToolResult && block.ToolUseID != nil {
					results[*block.ToolUseID] = i < pivot
				}
			}
		}
	}
	for id, before := range calls {
		if resultBefore, ok := results[id]; ok && resultBefore != before {
			return fmt.Errorf("selected message splits a tool call from its result; select another user turn")
		}
	}
	return nil
}

func (p *partialPlan) prompt(instructions string) string {
	intro := fmt.Sprintf("Summarize only the RECENT portion of the conversation, beginning with the last %d user turns (excluding tool results and generated context). Earlier messages will remain verbatim and must not be summarized.\n\n", p.recentUserTurns)
	if p.direction == UpTo {
		intro = "Summarize this earlier portion of the conversation. Newer messages that you cannot see here will follow your summary verbatim. Include work completed and the context needed to continue it.\n\n"
	}
	return noToolsPreamble + intro + detailedAnalysisInstruction + `

Include these sections in your summary, limited to the portion being summarized:
1. Primary Request and Intent
2. Key Technical Concepts
3. Files and Code Sections (include relevant code, decisions and changes)
4. Errors and fixes (including user feedback)
5. Problem Solving
6. All user messages in this portion, excluding tool results
7. Pending Tasks
8. Work Completed and Current Work
9. Context for Continuing Work and the next requested step
` + partialInstructions(instructions) + noToolsTrailer
}

func partialInstructions(instructions string) string {
	if strings.TrimSpace(instructions) == "" {
		return ""
	}
	return "\n\nAdditional Instructions:\n" + instructions
}

func (p *partialPlan) summaryText(summary, path string) string {
	text := "The following summary covers the recent conversation after the earlier messages retained above."
	if p.direction == UpTo {
		text = "The following summary covers the earlier conversation. Recent messages are preserved verbatim below."
	}
	text += "\n\n" + FormatCompactSummary(summary)
	if path != "" {
		text += "\n\nRead the full transcript for details from before compaction: " + path
	}
	return text
}

func (p *partialPlan) annotate(boundary, summary *message.Message, instructions string) {
	summary.SetAdditional("summarizeMetadata", map[string]any{"messagesSummarized": p.summarized, "userContext": instructions, "direction": p.direction})
	if len(p.kept) == 0 {
		return
	}
	ids := make([]string, 0, len(p.kept))
	for _, msg := range p.kept {
		if msg.UUID != nil {
			ids = append(ids, *msg.UUID)
		}
	}
	anchor := *boundary.UUID
	if p.direction == UpTo {
		anchor = *summary.UUID
	}
	metadata, _ := boundary.AdditionalField("compactMetadata")
	metadata.(map[string]any)["preservedSegment"] = message.PreservedSegment{HeadUUID: ids[0], TailUUID: ids[len(ids)-1], AnchorUUID: anchor, GoUUIDs: ids}
}
