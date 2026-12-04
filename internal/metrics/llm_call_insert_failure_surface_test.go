package metrics

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestLiveMetricsSnapshot_ExposesInsertFailureCounter (bughunt B-08
// pin): the "metrics.llm_call_insert_failures" expvar is registered but
// NO expvar HTTP handler is mounted anywhere in the daemon, so the only
// served surface is LiveMetricsSnapshot (GetLiveMetrics /
// SubscribeMetrics). After a forced swallowed insert, the counter value
// must be reachable through the snapshot struct, and the JSON wire name
// is the operator contract.
func TestLiveMetricsSnapshot_ExposesInsertFailureCounter(t *testing.T) {
	s := newTestStore(t)

	before := llmCallInsertFailures.Value()

	forceLLMCallInsertFailure(t, s)
	s.RecordLLMCall(LLMCallRecord{
		Timestamp: time.Now(), Provider: "prov-b08", ModelID: "m1",
		AgentID: "coder", TokensSent: 10, TokensRecv: 1, LatencyMs: 5,
	})

	after := llmCallInsertFailures.Value()
	if after != before+1 {
		t.Fatalf("llmCallInsertFailures = %d, want %d (before %d + 1)", after, before+1, before)
	}

	// The expvar value must ride the snapshot the live surface serves:
	// a fresh OPEN store reports the process-global counter verbatim
	// (cumulative since process start), so its value is >= after.
	openStore := newTestStore(t)
	snap, err := openStore.GetLiveMetrics()
	if err != nil {
		t.Fatalf("GetLiveMetrics: %v", err)
	}
	if snap.LLMCallInsertFailures < int(after) {
		t.Fatalf("LiveMetricsSnapshot.LLMCallInsertFailures = %d, want >= %d (expvar value)", snap.LLMCallInsertFailures, after)
	}

	// Fresh snapshot default.
	fresh := &LiveMetricsSnapshot{}
	if fresh.LLMCallInsertFailures != 0 {
		t.Fatalf("fresh snapshot default = %d, want 0", fresh.LLMCallInsertFailures)
	}

	// Wire contract: the JSON key is stable for operators/GUI.
	b, err := json.Marshal(&LiveMetricsSnapshot{LLMCallInsertFailures: 7})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(b), `"llm_call_insert_failures":7`) {
		t.Fatalf("snapshot JSON %s missing llm_call_insert_failures key", b)
	}
}
