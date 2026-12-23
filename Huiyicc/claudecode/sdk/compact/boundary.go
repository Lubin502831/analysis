package compact

import (
	"time"

	"github.com/Huiyicc/claudecode/sdk/message"
)

// CreateCompactBoundaryMessage builds the compact boundary marker
// (createCompactBoundaryMessage). compactMetadata rides as additional
// members so the transcript carries trigger/preTokens.
func CreateCompactBoundaryMessage(trigger string, preTokens int, lastPreCompactMessageUUID string) (*message.Message, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	id := newUUID()
	subtype := "compact_boundary"
	level := "info"
	isMeta := false
	text := "Conversation compacted"
	boundary := &message.Message{
		Type:      message.TypeSystem,
		UUID:      &id,
		Timestamp: &now,
		Subtype:   &subtype,
		Level:     &level,
		Content:   &text,
		IsMeta:    &isMeta,
	}
	boundary.SetAdditional("compactMetadata", map[string]any{
		"trigger":   trigger,
		"preTokens": preTokens,
	})
	if lastPreCompactMessageUUID != "" {
		boundary.SetAdditional("logicalParentUuid", lastPreCompactMessageUUID)
	}
	return boundary, nil
}

// IsCompactBoundary reports whether a message is the boundary marker
// (isCompactBoundaryMessage).
func IsCompactBoundary(m *message.Message) bool {
	return message.CompactBoundary(m)
}

// MessagesAfterCompactBoundary slices from the last boundary onward
// (getMessagesAfterCompactBoundary); the boundary itself is kept.
func MessagesAfterCompactBoundary(messages []message.Message) []message.Message {
	active, err := message.ActiveConversation(messages)
	if err != nil {
		// Startup validates persisted segments. If a caller supplies invalid
		// in-memory metadata, retain its context instead of silently losing it.
		return messages
	}
	return active
}

// RetainActiveConversation detaches the active context from the backing array
// that held pre-compaction payloads. Slicing alone keeps that history alive.
// Call only after the replacement has been persisted; the journal keeps history.
func RetainActiveConversation(messages []message.Message) []message.Message {
	active := MessagesAfterCompactBoundary(messages)
	if len(active) == len(messages) {
		return active
	}
	return append([]message.Message(nil), active...)
}
