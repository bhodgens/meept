//go:build e2e

// Gate leaf 00T — telemetry contract tests (master Test Gate rows F1, F2;
// contract C1; owner branch 01-instrumentation).
//
// RED today: metrics.Store has NO SessionCacheStats/CacheStats/
// DetectCacheBreak — the undefined-symbol compile error IS the gate.
// GREEN when branch 01's leaves land (C1 verbatim shapes).
//
// F1 also rides the live daemon: a scripted cached_tokens usage envelope
// must land tokens_cached in the metrics.db llm_calls row (C1's known
// parse-gap inventory — client.go fills CachedTokens; CacheCreationTokens
// has zero OpenAI-compatible writers, which branch 01's T4 report closes).
package contextengineering

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
	"github.com/bhodgens/meept/internal/metrics"

	_ "modernc.org/sqlite" // pure-Go sqlite driver (module dep of the daemon)
)

// TestTelemetryTokensRecorded (F1): one tool turn whose FakeLLM usage
// carries cached_tokens + cache_creation_tokens lands the full token set
// on the llm_calls row (tokens_sent / tokens_received / tokens_cached /
// cache_creation_tokens / session_id). RED today: the daemon records
// CachedTokens but NEVER CacheCreationTokens on OpenAI-compatible paths
// (master C1 known gap) — the cache_creation_tokens column stays 0.
func TestTelemetryTokensRecorded(t *testing.T) {
	s := ceStack(t, nil)
	sessionID := s.CreateSession(t, "ce-f1", s.ProjectDir)

	// Scripted usage: prompt 1000 (of which 800 cached), completion 50,
	// cache creation 120. The SSE finish chunk carries usage (FakeLLM
	// writeSSE lane); the executor request streams.
	artifact := filepath.Join(s.ProjectDir, "ce-f1.txt")
	s.Fake.SetPostToolText("F1 turn complete.")
	s.Fake.EnqueueFileWrite("call-cef1", artifact, "f1")
	s.Fake.Script(
		harness.And(harness.IsExecutorRequest(), harness.LastUserMessageContains("ce-f1-probe")),
		harness.ScriptedResponse{
			Text: "done",
			Usage: map[string]int{
				"prompt_tokens":         1000,
				"completion_tokens":     50,
				"total_tokens":          1050,
				"cached_tokens":         800,
				"cache_creation_tokens": 120,
			},
		},
	)

	s.ChatTurn(t, sessionID, "ce-f1-probe: note the scripted usage row", 120*time.Second)

	// Poll the ledger: async write path (recordUsageStore goroutine).
	// Match by the scripted TOKEN SIGNATURE, not session id: the executor
	// step's llm_calls row carries the TASK session id (step-task-...), not
	// the chat session (orchestrator fix 2026-12-03; the ledger's
	// session attribution for dispatched tasks is the task session by
	// design - internal/llm/AGENTS.md ledger contract).
	var gotTokensCached, gotCacheCreation bool
	harness.WaitFor(t, 30*time.Second, "the scripted llm_calls row", func() bool {
		for _, r := range ceLLMCallsRows(t, filepath.Join(s.StateDir, "metrics.db"), 50) {
			if r.TokensSent == 1000 && r.TokensRecv == 50 {
				if r.TokensCached == 800 {
					gotTokensCached = true
				}
				if r.CacheCreationTokens == 120 {
					gotCacheCreation = true
				}
			}
		}
		return gotTokensCached && gotCacheCreation
	})
	if !gotTokensCached {
		t.Fatalf("F1 RED: no llm_calls row for session %s carries tokens_cached=800 with tokens_sent=1000/tokens_received=50 — C1 parse/record gap", sessionID)
	}
	if !gotCacheCreation {
		t.Fatalf("F1 RED: no llm_calls row carries cache_creation_tokens=120 — the OpenAI-compatible write site never fills CacheCreationTokens (master C1 KNOWN GAP; branch 01 T4 closes it)")
	}
}

// TestSessionCacheStats (F2a): C1 SessionCacheStats returns the C1 CacheStats
// shape (CachedTokens/UncachedTokens floored at 0/OutputTokens/Calls/
// HitRatio guarded on denom 0) and (zero-value, ok=false) on an unknown
// session. Compile-RED: the method does not exist.
func TestSessionCacheStats(t *testing.T) {
	store, err := metrics.NewStore(&metrics.StoreConfig{
		DatabasePath:  filepath.Join(t.TempDir(), "metrics.db"),
		BatchSize:     1,
		FlushInterval: time.Hour, // gate-rig fix (orchestrator): disable bg flush; RecordLLMCall flushes at BatchSize=1
	})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	store.RecordLLMCall(metrics.LLMCallRecord{
		Timestamp:    time.Now(),
		SessionID:    "sess-ce-f2",
		TokensSent:   1000,
		TokensRecv:   50,
		TokensCached: 800,
	})
	store.RecordLLMCall(metrics.LLMCallRecord{
		Timestamp:    time.Now(),
		SessionID:    "sess-ce-f2",
		TokensSent:   2000,
		TokensRecv:   60,
		TokensCached: 400,
	})

	stats, ok := store.SessionCacheStats("sess-ce-f2")
	if !ok {
		t.Fatal("F2 RED: SessionCacheStats reported ok=false for a session with recorded rows (method undefined pre-branch-01 — the compile error is the gate)")
	}
	if stats.CachedTokens != 1200 {
		t.Fatalf("F2: CachedTokens = %d, want 1200 (SUM(tokens_cached))", stats.CachedTokens)
	}
	// UncachedTokens = SUM(tokens_sent) - SUM(tokens_cached), floored at 0.
	if stats.UncachedTokens != 1800 {
		t.Fatalf("F2: UncachedTokens = %d, want 1800", stats.UncachedTokens)
	}
	if stats.OutputTokens != 110 {
		t.Fatalf("F2: OutputTokens = %d, want 110 (SUM(tokens_received))", stats.OutputTokens)
	}
	if stats.Calls != 2 {
		t.Fatalf("F2: Calls = %d, want 2", stats.Calls)
	}
	if want := 1200.0 / 3000.0; stats.HitRatio < want-1e-9 || stats.HitRatio > want+1e-9 {
		t.Fatalf("F2: HitRatio = %f, want %f (CachedTokens/(CachedTokens+UncachedTokens))", stats.HitRatio, want)
	}

	// No rows -> zero-value, ok=false.
	if zero, ok := store.SessionCacheStats("sess-ce-absent"); ok || zero.CachedTokens != 0 || zero.Calls != 0 {
		t.Fatalf("F2: unknown session = (%+v, %v), want (zero-value CacheStats, false)", zero, ok)
	}
}

// TestDetectCacheBreak (F2b): C1 DetectCacheBreak — true iff the session's
// latest call cached fewer than HALF the previous call's prompt tokens;
// fewer than two rows -> (false, nil). Compile-RED: method undefined.
func TestDetectCacheBreak(t *testing.T) {
	store, err := metrics.NewStore(&metrics.StoreConfig{
		DatabasePath:  filepath.Join(t.TempDir(), "metrics.db"),
		BatchSize:     1,
		FlushInterval: time.Hour, // gate-rig fix (orchestrator): disable bg flush; RecordLLMCall flushes at BatchSize=1
	})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	// Single row: not enough evidence.
	store.RecordLLMCall(metrics.LLMCallRecord{
		Timestamp: time.Now(), SessionID: "sess-ce-break-1",
		TokensSent: 1000, TokensCached: 10,
	})
	if broke, err := store.DetectCacheBreak("sess-ce-break-1"); err != nil || broke {
		t.Fatalf("F2: single-row DetectCacheBreak = (%v, %v), want (false, nil)", broke, err)
	}

	// Healthy: latest cached >= half the previous prompt.
	store.RecordLLMCall(metrics.LLMCallRecord{
		Timestamp: time.Now(), SessionID: "sess-ce-break-1",
		TokensSent: 2000, TokensCached: 1900,
	})
	if broke, err := store.DetectCacheBreak("sess-ce-break-1"); err != nil || broke {
		t.Fatalf("F2: healthy pair = (%v, %v), want (false, nil) — 1900 >= 2000/2", broke, err)
	}

	// Break: latest cached (100) < half the previous prompt (500).
	store.RecordLLMCall(metrics.LLMCallRecord{
		Timestamp: time.Now(), SessionID: "sess-ce-break-1",
		TokensSent: 4000, TokensCached: 100,
	})
	broke, err := store.DetectCacheBreak("sess-ce-break-1")
	if err != nil {
		t.Fatalf("F2: DetectCacheBreak error: %v", err)
	}
	if !broke {
		t.Fatal("F2 RED: DetectCacheBreak = false on a known-bad pattern (100 < 500) — C1 break detector undefined; the compile error on the method is the documented gate")
	}
}

// ceLLMCallsRow is one llm_calls row normalized for the token asserts.
type ceLLMCallsRow struct {
	ID                  int64
	SessionID           string
	TokensSent          int64
	TokensRecv          int64
	TokensCached        int64
	CacheCreationTokens int64
}

// ceLLMCallsRows reads llm_calls newest-first (metrics.db read-only;
// tasksdb.go read pattern).
func ceLLMCallsRows(t *testing.T, dbPath string, limit int) []ceLLMCallsRow {
	t.Helper()
	db := ceOpenReadOnlyDB(t, dbPath)
	rows, err := db.Query(`SELECT id, COALESCE(session_id,''), COALESCE(tokens_sent,0),
		COALESCE(tokens_received,0), COALESCE(tokens_cached,0), COALESCE(cache_creation_tokens,0)
		FROM llm_calls ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		t.Fatalf("query llm_calls: %v", err)
	}
	defer rows.Close()
	var out []ceLLMCallsRow
	for rows.Next() {
		var r ceLLMCallsRow
		if err := rows.Scan(&r.ID, &r.SessionID, &r.TokensSent, &r.TokensRecv, &r.TokensCached, &r.CacheCreationTokens); err != nil {
			t.Fatalf("scan llm_calls: %v", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate llm_calls: %v", err)
	}
	return out
}
