package metrics

import (
	"testing"
	"time"
)

// forceLLMCallInsertFailure closes the store's underlying DB handle so the
// next INSERT fails ("sql: database is closed") without corrupting the
// store for other tests: each pin builds its own store via newTestStore.
func forceLLMCallInsertFailure(t *testing.T, s *Store) {
	t.Helper()
	if err := s.db.Close(); err != nil {
		t.Fatalf("close db to force insert failure: %v", err)
	}
}

// TestRecordLLMCall_InsertFailureCounter (issue #226 pin c): a swallowed
// RecordLLMCall insert failure must increment the expvar counter — the
// failure never reaches the caller (best-effort by contract), so the
// counter is the only observability for the dropped row. The Error log
// stays; this pin covers the counting half.
func TestRecordLLMCall_InsertFailureCounter(t *testing.T) {
	s := newTestStore(t)

	before := llmCallInsertFailures.Value()

	forceLLMCallInsertFailure(t, s)
	// Swallowed: RecordLLMCall does not return the error; the counter is
	// the observable effect.
	s.RecordLLMCall(LLMCallRecord{
		Timestamp: time.Now(), Provider: "prov-x", ModelID: "m1",
		AgentID: "coder", TokensSent: 10, TokensRecv: 1, LatencyMs: 5,
	})

	after := llmCallInsertFailures.Value()
	if after != before+1 {
		t.Fatalf("llmCallInsertFailures = %d, want %d (before %d + 1)", after, before+1, before)
	}

	// A second swallowed failure on the same dead store increments again.
	s.RecordLLMCall(LLMCallRecord{Timestamp: time.Now(), Provider: "prov-x", ModelID: "m1"})
	if got := llmCallInsertFailures.Value(); got != before+2 {
		t.Fatalf("second failure: llmCallInsertFailures = %d, want %d", got, before+2)
	}
}

// TestRecordLLMCall_SuccessDoesNotBumpFailureCounter: the counter counts
// FAILURES only — healthy inserts must leave it untouched.
func TestRecordLLMCall_SuccessDoesNotBumpFailureCounter(t *testing.T) {
	s := newTestStore(t)

	before := llmCallInsertFailures.Value()
	s.RecordLLMCall(LLMCallRecord{
		Timestamp: time.Now(), Provider: "prov-ok", ModelID: "m1",
		AgentID: "coder", TokensSent: 10, TokensRecv: 1, LatencyMs: 5,
	})
	if got := llmCallInsertFailures.Value(); got != before {
		t.Fatalf("healthy insert bumped failure counter: %d -> %d", before, got)
	}
}
