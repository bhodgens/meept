package daemon

import "time"

// IC1 per-step tool-call ledger bounds: the collector list is capped per
// conversation and the args summary is bounded so a runaway tool loop can
// never grow the step-job result envelope without limit.
const (
	maxToolCallsPerConversation = 100
	maxToolCallArgsRunes        = 200
)

// stepToolCallRecord is one ordered tool-call entry for the IC1 per-step
// ledger. JSON keys are the frozen IC1 wire shape (same as
// task.StepToolCall); the daemon package mirrors it so the collector result
// envelope decodes straight into task.StepToolCall in OnJobCompleted.
type stepToolCallRecord struct {
	Tool        string `json:"tool"`
	ArgsSummary string `json:"args_summary"`
	ResultSize  int    `json:"result_size"`
	DurationMS  int64  `json:"duration_ms"`
	Error       string `json:"error,omitempty"`
	Timestamp   string `json:"timestamp"`
}

// recordToolCall appends one call record to the conversation's ordered
// ledger. Malformed records (missing conversation or tool) are dropped;
// the per-conversation list is capped at maxToolCallsPerConversation.
func (c *toolEvidenceCollector) recordToolCall(conversationID string, rec stepToolCallRecord) {
	if conversationID == "" || rec.Tool == "" {
		return
	}
	rec.ArgsSummary = boundToolCallArgs(rec.ArgsSummary)
	if rec.Timestamp == "" {
		rec.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.toolCalls == nil {
		c.toolCalls = make(map[string][]stepToolCallRecord)
	}
	if len(c.toolCalls[conversationID]) >= maxToolCallsPerConversation {
		return
	}
	c.toolCalls[conversationID] = append(c.toolCalls[conversationID], rec)
}

// drainToolCalls takes (and clears) the ordered tool-call ledger for one
// conversation. Always returns a non-nil slice so the envelope serializes
// as [] rather than null.
func (c *toolEvidenceCollector) drainToolCalls(conversationID string) []stepToolCallRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	got := c.toolCalls[conversationID]
	delete(c.toolCalls, conversationID)
	result := make([]stepToolCallRecord, len(got))
	copy(result, got)
	return result
}

// boundToolCallArgs truncates an args summary to maxToolCallArgsRunes runes
// (rune-safe; never splits a multi-byte character).
func boundToolCallArgs(s string) string {
	r := []rune(s)
	if len(r) <= maxToolCallArgsRunes {
		return s
	}
	return string(r[:maxToolCallArgsRunes-1]) + "…"
}
