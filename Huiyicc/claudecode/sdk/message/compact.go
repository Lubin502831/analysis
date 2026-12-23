package message

import (
	"encoding/json"
	"fmt"
)

// PreservedSegment references immutable journal records. GoUUIDs stores the
// exact order, including parallel tool results and segments from earlier
// compactions whose original parent links no longer describe the active view.
type PreservedSegment struct {
	HeadUUID   string   `json:"headUuid"`
	TailUUID   string   `json:"tailUuid"`
	AnchorUUID string   `json:"anchorUuid"`
	GoUUIDs    []string `json:"goUuids,omitempty"`
}

func CompactBoundary(m *Message) bool {
	return m != nil && m.Type == TypeSystem && m.Subtype != nil && *m.Subtype == "compact_boundary"
}

func LastCompactBoundary(messages []Message) int {
	for i := len(messages) - 1; i >= 0; i-- {
		if CompactBoundary(&messages[i]) {
			return i
		}
	}
	return -1
}

func CompactPreservedSegment(m *Message) (*PreservedSegment, error) {
	if !CompactBoundary(m) {
		return nil, nil
	}
	value, ok := m.AdditionalField("compactMetadata")
	if !ok {
		return nil, nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var metadata struct {
		Segment *PreservedSegment `json:"preservedSegment"`
	}
	if err := json.Unmarshal(raw, &metadata); err != nil {
		return nil, err
	}
	seg := metadata.Segment
	if seg == nil {
		return nil, nil
	}
	if seg.HeadUUID == "" || seg.TailUUID == "" || seg.AnchorUUID == "" || len(seg.GoUUIDs) > 4096 {
		return nil, fmt.Errorf("invalid preserved compact segment")
	}
	seen := map[string]bool{}
	for _, id := range seg.GoUUIDs {
		if id == "" || len(id) > 256 || seen[id] || id == seg.AnchorUUID {
			return nil, fmt.Errorf("invalid preserved compact message UUID")
		}
		seen[id] = true
	}
	if len(seg.GoUUIDs) > 0 && (seg.GoUUIDs[0] != seg.HeadUUID || seg.GoUUIDs[len(seg.GoUUIDs)-1] != seg.TailUUID) {
		return nil, fmt.Errorf("preserved compact segment endpoints do not match")
	}
	return seg, nil
}

// ActiveConversation projects the last boundary and its preserved records.
// It accepts either the full physical history or an already projected view.
// The source slice and its payloads are never changed.
func ActiveConversation(messages []Message) ([]Message, error) {
	boundary := LastCompactBoundary(messages)
	if boundary < 0 {
		return messages, nil
	}
	active := messages[boundary:]
	seg, err := CompactPreservedSegment(&active[0])
	if err != nil || seg == nil {
		return active, err
	}
	byID := make(map[string]Message, len(messages))
	for _, msg := range messages {
		if msg.UUID != nil {
			byID[*msg.UUID] = msg
		}
	}
	ids := seg.GoUUIDs
	if len(ids) == 0 {
		// Reference transcripts only record endpoints. Walk the original
		// parent links; malformed/cyclic chains must never lose context.
		seen := map[string]bool{}
		id := seg.TailUUID
		for {
			msg, ok := byID[id]
			if !ok || seen[id] || len(ids) >= 4096 {
				return nil, fmt.Errorf("preserved compact segment is incomplete")
			}
			seen[id], ids = true, append(ids, id)
			if id == seg.HeadUUID {
				break
			}
			if msg.ParentUUID == nil {
				return nil, fmt.Errorf("preserved compact parent is missing")
			}
			id = *msg.ParentUUID
		}
		for i, j := 0, len(ids)-1; i < j; i, j = i+1, j-1 {
			ids[i], ids[j] = ids[j], ids[i]
		}
	}
	kept := make([]Message, 0, len(ids))
	preserved := make(map[string]bool, len(ids))
	for _, id := range ids {
		msg, ok := byID[id]
		if !ok || CompactBoundary(&msg) || msg.Type == TypeProgress || id == seg.AnchorUUID {
			return nil, fmt.Errorf("preserved compact message %q is unavailable", id)
		}
		preserved[id] = true
		kept = append(kept, WithoutContextUsage(msg))
	}
	out := make([]Message, 0, len(active)+len(kept))
	anchored := false
	for _, msg := range active {
		if msg.UUID != nil && preserved[*msg.UUID] {
			continue
		}
		if msg.UUID != nil && active[0].UUID != nil && *msg.UUID == *active[0].UUID && len(seg.GoUUIDs) == 0 {
			// Normalize endpoint-only reference metadata in the active copy so
			// subsequent writes can select the physical journal parent too.
			raw, _ := json.Marshal(msg)
			var normalized Message
			if err := json.Unmarshal(raw, &normalized); err != nil {
				return nil, err
			}
			value, _ := normalized.AdditionalField("compactMetadata")
			meta, ok := value.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("invalid preserved compact metadata")
			}
			copy := *seg
			copy.GoUUIDs = ids
			meta["preservedSegment"] = copy
			msg = normalized
		}
		out = append(out, msg)
		if msg.UUID != nil && *msg.UUID == seg.AnchorUUID {
			if anchored {
				return nil, fmt.Errorf("duplicate preserved compact anchor")
			}
			out, anchored = append(out, kept...), true
		}
	}
	if !anchored {
		return nil, fmt.Errorf("preserved compact anchor is unavailable")
	}
	return out, nil
}

// WithoutContextUsage keeps content and identity but removes stale context
// counts so resuming a preserved assistant does not immediately recompact.
func WithoutContextUsage(msg Message) Message {
	if msg.Type != TypeAssistant || len(msg.Payload) == 0 {
		return msg
	}
	var payload map[string]json.RawMessage
	if json.Unmarshal(msg.Payload, &payload) != nil {
		return msg
	}
	if _, ok := payload["usage"]; !ok {
		return msg
	}
	var usage map[string]json.RawMessage
	if json.Unmarshal(payload["usage"], &usage) != nil || usage == nil {
		return msg
	}
	for _, key := range []string{"input_tokens", "output_tokens", "cache_creation_input_tokens", "cache_read_input_tokens"} {
		usage[key] = json.RawMessage("0")
	}
	payload["usage"], _ = json.Marshal(usage)
	msg.Payload, _ = json.Marshal(payload)
	return msg
}

// PhysicalConversation omits projected copies after the active boundary.
// The originals before that boundary remain available for history/imports.
func PhysicalConversation(messages []Message) ([]Message, error) {
	i := LastCompactBoundary(messages)
	if i < 0 {
		return messages, nil
	}
	seg, err := CompactPreservedSegment(&messages[i])
	if err != nil || seg == nil || len(seg.GoUUIDs) == 0 {
		return messages, err
	}
	ids := make(map[string]bool, len(seg.GoUUIDs))
	for _, id := range seg.GoUUIDs {
		ids[id] = true
	}
	out := append([]Message(nil), messages[:i]...)
	for _, msg := range messages[i:] {
		if msg.UUID == nil || !ids[*msg.UUID] {
			out = append(out, msg)
		}
	}
	return out, nil
}
