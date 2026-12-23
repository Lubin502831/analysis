package compact

import (
	"encoding/json"

	"github.com/Huiyicc/claudecode/sdk/message"
)

// imageMaxTokens estimates one image/document block
// (roughTokenCountEstimationForBlock's vision constant).
const imageMaxTokens = 2000

// RoughTokens estimates len(content)/bytesPerToken
// (roughTokenCountEstimation).
func RoughTokens(content string, bytesPerToken int) int {
	if bytesPerToken <= 0 {
		bytesPerToken = 4
	}
	return (len(content) + bytesPerToken/2) / bytesPerToken
}

// EstimateMessages sums block-level estimates across user/assistant
// messages (roughTokenCountEstimationForMessages).
func EstimateMessages(messages []message.Message) int {
	total := 0
	for i := range messages {
		total += estimateMessage(&messages[i])
	}
	return total
}

func estimateMessage(m *message.Message) int {
	switch m.Type {
	case message.TypeUser:
		if value, err := m.UserContent(); err == nil {
			return estimateContentValue(&value)
		}
	case message.TypeAssistant:
		if api, err := m.AssistantAPI(); err == nil && api != nil {
			return estimateBlocks(api.Content)
		}
	}
	return 0
}

func estimateContentValue(value *message.ContentValue) int {
	if value == nil {
		return 0
	}
	if value.Text != nil {
		return RoughTokens(*value.Text, 4)
	}
	return estimateBlocks(value.Blocks)
}

func estimateBlocks(blocks []message.ContentBlock) int {
	total := 0
	for i := range blocks {
		total += estimateBlock(&blocks[i])
	}
	return total
}

func estimateBlock(block *message.ContentBlock) int {
	switch block.Type {
	case message.BlockText:
		if block.Text != nil {
			return RoughTokens(*block.Text, 4)
		}
		return 0
	case message.BlockImage, message.BlockDocument:
		return imageMaxTokens
	case message.BlockToolResult:
		if block.Content != nil {
			return estimateContentValue(block.Content)
		}
		return 0
	case message.BlockToolUse:
		name := ""
		if block.Name != nil {
			name = *block.Name
		}
		input := "{}"
		if len(block.Input) > 0 {
			input = string(block.Input)
		}
		return RoughTokens(name+input, 4)
	case message.BlockThinking:
		if block.Thinking != nil {
			return RoughTokens(*block.Thinking, 4)
		}
		return 0
	case message.BlockRedactedThinking:
		for _, value := range block.Additional() {
			if data, ok := value.(string); ok {
				return RoughTokens(data, 4)
			}
		}
		return 0
	}
	// Server tool blocks and future types: estimate by serialized length.
	if raw, err := json.Marshal(block); err == nil {
		return RoughTokens(string(raw), 4)
	}
	return 0
}
