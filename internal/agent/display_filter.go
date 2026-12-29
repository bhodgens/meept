package agent

import "github.com/bhodgens/meept/internal/session"

// entryTypeToolIteration is the session_messages.entry_type value for an
// intermediate assistant tool-call iteration row (session-fidelity C-C2).
// Each such row carries its own content/reasoning/timestamp and its own
// session_tool_calls rows (dense seq per row); the turn's final reply is an
// ordinary entry_type "message" assistant row.
const entryTypeToolIteration = "tool_iteration"

// FilterChatDisplayMessages returns the rows a chat bubble surface renders:
// only role user/assistant entries with entry_type "message". Intermediate
// tool_iteration rows (and system/anchor/compaction/other entry types) are
// hidden from chat bubbles while trace/tasks/exports read the full row set
// from the store. The input slice is never mutated.
func FilterChatDisplayMessages(msgs []session.Message) []session.Message {
	out := make([]session.Message, 0, len(msgs))
	for _, m := range msgs {
		entryType := m.EntryType
		if entryType == "" {
			entryType = "message"
		}
		if entryType != "message" {
			continue
		}
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		out = append(out, m)
	}
	return out
}
