//go:build e2e && mission_wiring_pending

package mission_wiring

// C5/leaf-10 gate: RecordError production write (T3, TestRecordError_Wired).
//
// Pinned C5 semantics: "llm retry/failover paths call Store.RecordError
// (exists, internal/metrics/store.go:1141, today test-only callers); one
// call per classified transient failure that triggers a retry (NOT per
// request; not on success)".
//
// Seam + why: white-box through the EXPORTED llm client surface — a real
// llm.Client pointed at a scripted httptest server (429, 429, then 200),
// with a temp-dir metrics.Store injected via the existing
// WithMetricsStore option (the same injection daemon wiring uses; leaf 10's
// "store handle exists" anchor). Fast failure-policy config keeps the
// retry sleeps sub-millisecond. Then: query the store's error_records
// table directly. No daemon boot, no unit-tier file in internal/.
//
// Today RED: internal/llm writes llm_calls/metrics_live rows on errors
// (client.go Record paths) but has ZERO callers of Store.RecordError, so
// the table stays empty -> "C5 RED (leaf 10)" assertion.
//
// Success leg double-pin: the scripted sequence ends in a 2xx success, so
// rows must equal the number of RETRIED failures (2), not every request
// including the winner — "not on success" is part of C5. A leaf that
// writes per-request rows (3) overshoots the pinned bound.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

func TestRecordError_Wired(t *testing.T) {
	store, dbPath := newMetricsStore(t)

	var hits int32
	// Scripted sequence: throttle, throttle, success. The last step repeats.
	seq := []struct {
		status int
		body   string
	}{
		{status: http.StatusTooManyRequests, body: `{"error":{"message":"gate slow down"}}`},
		{status: http.StatusTooManyRequests, body: `{"error":{"message":"gate slow down"}}`},
		{status: http.StatusOK, body: gateOKChatBody(t)},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(atomic.AddInt32(&hits, 1)) - 1
		if i >= len(seq) {
			i = len(seq) - 1
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(seq[i].status)
		_, _ = w.Write([]byte(seq[i].body))
	}))
	defer srv.Close()

	c := llm.NewClient(&llm.ModelConfig{
		ProviderID: "openai",
		ModelID:    "gate-err-record",
		BaseURL:    srv.URL,
		APIKey:     "gate-test-key",
		MaxTokens:  16,
	}, llm.WithLogger(quietLogger()))
	// The APP-level metrics store (internal/metrics — metrics.db, the one
	// with error_records + Store.RecordError) rides SetUsageStore, the same
	// seam daemon wiring uses (client.go:529); recordUsageStore proves the
	// handle exists at the retry sites leaf 10 edits.
	c.SetUsageStore(store)
	// Sub-ms throttle sleeps so the retry loop is instant (same config the
	// internal/llm failure-policy tests use).
	c.SetFailurePolicyConfig(&llm.FailurePolicyConfig{
		Horizon:      time.Hour,
		BaseThrottle: time.Millisecond,
		PollFloor:    2 * time.Millisecond,
		ShortRetries: 3,
	})

	resp, err := c.Chat(context.Background(), []llm.ChatMessage{{Role: llm.RoleUser, Content: "hi"}})
	if err != nil || resp == nil {
		t.Fatalf("gate precondition: scripted 429,429,200 Chat should succeed, got err=%v resp=%+v", err, resp)
	}
	if got := atomic.LoadInt32(&hits); got != 3 {
		t.Fatalf("gate precondition: server hits = %d, want 3 (2 retries + success)", got)
	}

	// RecordError writes are direct INSERTs (not batched); a short grace
	// window covers any future async-write wiring without slowing the RED.
	var rows int
	deadline := time.Now().Add(2 * time.Second)
	db := openMetricsDB(t, dbPath)
	for {
		if qErr := db.QueryRow(`SELECT COUNT(*) FROM error_records`).Scan(&rows); qErr != nil {
			t.Fatalf("query error_records: %v", qErr)
		}
		if rows > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if rows == 0 {
		t.Errorf("C5 RED (leaf 10): error_records empty after a retried 429x2-then-success " +
			"turn — Store.RecordError has zero production callers; the llm retry/failover " +
			"classification path never writes the table")
		return
	}
	// One row per retried transient failure, not per request: 2 retries,
	// terminal success excluded (C5: "NOT per request; not on success").
	if rows > 2 {
		t.Errorf("C5 wiring overshoot: %d error_records rows for 2 retried failures — "+
			"success/per-request writes are excluded by C5", rows)
	}

	// Row content pin: the taxonomy the table was built for.
	var provider, modelID, errorType, outcome string
	var retryAttempts int
	scanErr := db.QueryRow(
		`SELECT provider, model_id, error_type, retry_attempts, final_outcome
		 FROM error_records ORDER BY id DESC LIMIT 1`,
	).Scan(&provider, &modelID, &errorType, &retryAttempts, &outcome)
	if scanErr != nil {
		t.Fatalf("scan latest error_records row: %v", scanErr)
	}
	if provider == "" {
		t.Errorf("error_records.provider empty — C5 requires the classified retry to populate the record it declares")
	}
	if modelID == "" {
		t.Errorf("error_records.model_id empty, want the retried model id")
	}
}

// gateOKChatBody builds a minimal OpenAI-shaped chat completion (mirrors
// internal/llm test helper okChatBody; that package's test file is not
// importable from e2e).
func gateOKChatBody(t *testing.T) string {
	t.Helper()
	resp := llm.ChatResponse{
		ID:    "chatcmpl-gate-1",
		Model: "gate-err-record",
		Choices: []llm.Choice{{
			Index: 0,
			Message: llm.ResponseMessage{
				Role:    "assistant",
				Content: json.RawMessage(`"ok"`),
			},
			FinishReason: "stop",
		}},
	}
	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal scripted success body: %v", err)
	}
	return string(b)
}
