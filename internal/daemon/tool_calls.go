package daemon

import (
	"strings"
	"time"
)

// IC1 per-step tool-call ledger bounds: the collector list is capped per
// conversation, the tracked-conversation map is capped (DM-3), and the args
// summary + error text are bounded (SEC-4) so a runaway tool loop can never
// grow the step-job result envelope or the daemon-lifetime collector map
// without limit.
const (
	maxToolCallsPerConversation = 100
	maxToolCallArgsRunes        = 200
	maxToolCallErrorRunes       = 500
	// maxToolCallConversations caps the number of conversations whose ledger
	// is retained. On overflow a NEW conversation is dropped (documented
	// choice: no per-entry timestamps are tracked, and step conversations
	// drain at job completion so steady state stays far below this bound);
	// an existing conversation's entries are never evicted mid-job.
	maxToolCallConversations = 64
	// stepConversationPrefix identifies step-job conversations (Process
	// builds them as "step-<taskID>-<stepID>"). DM-3/SEC-3: only these are
	// retained in the ledger — chat/voice/employee turns reuse the daemon
	// bus and would otherwise accumulate records forever (never drained).
	stepConversationPrefix = "step-"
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
// ledger. Malformed records (missing conversation or tool) and NON-step
// conversations (chat/voice/employee turns — DM-3/SEC-3, never drained) are
// dropped; args_summary and error are bounded (rune-safe); the list is
// capped per conversation and the number of tracked conversations is capped
// (new conversations are dropped on overflow).
func (c *toolEvidenceCollector) recordToolCall(conversationID string, rec stepToolCallRecord) {
	if conversationID == "" || rec.Tool == "" {
		return
	}
	if !strings.HasPrefix(conversationID, stepConversationPrefix) {
		return
	}
	rec.ArgsSummary = boundToolCallArgs(rec.ArgsSummary)
	rec.Error = boundToolCallError(rec.Error)
	if rec.Timestamp == "" {
		rec.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.toolCalls == nil {
		c.toolCalls = make(map[string][]stepToolCallRecord)
	}
	if _, tracked := c.toolCalls[conversationID]; !tracked && len(c.toolCalls) >= maxToolCallConversations {
		return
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

// discardToolCalls clears the ordered ledger for one conversation without
// returning it (DM-4: the step conversation id is deterministic and reused
// across retries/requeues, so Process discards leftovers at attempt start
// and on early failure returns instead of leaking them into the next attempt).
func (c *toolEvidenceCollector) discardToolCalls(conversationID string) {
	c.mu.Lock()
	delete(c.toolCalls, conversationID)
	c.mu.Unlock()
}

// boundToolCallArgs truncates an args summary to maxToolCallArgsRunes runes
// (rune-safe; never splits a multi-byte character).
func boundToolCallArgs(s string) string {
	return boundToolCallString(s, maxToolCallArgsRunes)
}

// boundToolCallError truncates a tool error to maxToolCallErrorRunes runes
// (rune-safe; SEC-4: tool errors can embed command/git output).
func boundToolCallError(s string) string {
	return boundToolCallString(s, maxToolCallErrorRunes)
}

// boundToolCallString truncates s to maxRunes runes (rune-safe) with the
// shared ellipsis suffix.
func boundToolCallString(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes-1]) + "…"
}
