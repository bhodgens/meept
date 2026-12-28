package daemon

import (
	"context"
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
	// toolCallSettleQuiet is the DM-12 settle-barrier quiet window: Process
	// waits until no new ledger record for the step conversation has been
	// absorbed for this long before draining, so a tool.execution.complete
	// published just before the turn ends (async subscriber goroutine +
	// buffered channel + non-blocking publish) still lands in the ledger
	// instead of being missed or misattributed to the next attempt.
	toolCallSettleQuiet = 25 * time.Millisecond
	// toolCallSettleMaxWait bounds that wait: a continuous trickle of late
	// events can delay the drain by at most this much. Both windows are
	// small because a step job whose conversation has NO absorbed records
	// skips the barrier entirely (one map lookup).
	toolCallSettleMaxWait = 250 * time.Millisecond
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
	if c.lastRecord == nil {
		c.lastRecord = make(map[string]time.Time)
	}
	c.lastRecord[conversationID] = time.Now()
}

// drainToolCalls takes (and clears) the ordered tool-call ledger for one
// conversation. Always returns a non-nil slice so the envelope serializes
// as [] rather than null.
func (c *toolEvidenceCollector) drainToolCalls(conversationID string) []stepToolCallRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	got := c.toolCalls[conversationID]
	delete(c.toolCalls, conversationID)
	delete(c.lastRecord, conversationID)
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
	delete(c.lastRecord, conversationID)
	c.mu.Unlock()
}

// settleToolCalls is the DM-12 bounded settle barrier for the ledger drain:
// it waits until no new record for conversationID has been absorbed for the
// quiet window (toolCallSettleQuiet, 25ms) or maxWait
// (toolCallSettleMaxWait, 250ms) elapses, whichever comes first, and returns
// immediately when the conversation has NO recorded entries (the common
// no-tool-calls job costs one map lookup). tool.execution.complete delivery
// is asynchronous (subscriber goroutine + buffered channel + non-blocking
// publish), so a completion emitted just before RunOnce returns can still be
// in flight when Process reaches its drain; this barrier lets it land.
// ctx cancellation ends the wait early -- the drain then proceeds with
// whatever was absorbed. Nil-safe.
func (c *toolEvidenceCollector) settleToolCalls(ctx context.Context, conversationID string, quiet, maxWait time.Duration) {
	if c == nil || conversationID == "" || quiet <= 0 || maxWait <= 0 {
		return
	}
	deadline := time.Now().Add(maxWait)
	for {
		c.mu.Lock()
		last, ok := c.lastRecord[conversationID]
		c.mu.Unlock()
		if !ok {
			// Nothing recorded for this conversation: settle is a no-op.
			return
		}
		elapsed := time.Since(last)
		if elapsed >= quiet {
			return
		}
		wait := quiet - elapsed
		// Poll inside the quiet window so a late record resets it; the poll
		// interval is quiet/5 (5ms) so the loop runs only a handful of
		// iterations even in the worst case.
		if poll := quiet / 5; poll > 0 && wait > poll {
			wait = poll
		}
		if untilDeadline := time.Until(deadline); untilDeadline < wait {
			wait = untilDeadline
		}
		if wait <= 0 {
			return
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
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
