package metrics

// Pins for the issue #193 measurement step: the per-section prompt
// composition read surface. The WRITE path lives in internal/agent
// (AgentLoop.recordPromptSections via Store.Record); these pins prove the
// store-side aggregate over the real flush pipeline.

import (
	"path/filepath"
	"testing"
	"time"
)

// newPinStore builds a real store on a temp metrics.db with BatchSize=1 so
// every Record flushes synchronously (hermetic: no flush-loop timing).
func newPinStore(t *testing.T) *Store {
	t.Helper()
	store, err := NewStore(&StoreConfig{
		DatabasePath:  filepath.Join(t.TempDir(), "metrics.db"),
		BatchSize:     1,
		FlushInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("metrics store: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Errorf("close metrics store: %v", closeErr)
		}
	})
	return store
}

// promptSectionBytesMetric mirrors the metric name constant in
// internal/agent (PromptSectionBytesMetric) — internal/metrics cannot
// import internal/agent. A compile-time-independent mirror, not a drift
// risk: the agent-side pin asserts the emitted name and this pin asserts
// the query, and any rename breaks one of the two loudly.
const promptSectionBytesMetric = "agent.prompt_section.bytes"

// TestPromptSectionCompositionAggregate pins the read surface: records
// pushed through the real Record->flush path aggregate per section with
// count/avg/max bytes and the chars/4 token estimate.
func TestPromptSectionCompositionAggregate(t *testing.T) {
	store := newPinStore(t)

	// Two assemblies: "skills" at 400 and 600 bytes (avg 500, max 600),
	// "agents-context" once at 8000 bytes.
	store.Record(promptSectionBytesMetric, 400, map[string]string{"section": "skills"})
	store.Record(promptSectionBytesMetric, 600, map[string]string{"section": "skills"})
	store.Record(promptSectionBytesMetric, 8000, map[string]string{"section": "agents-context"})
	// A different metric with the same tag must NOT aggregate in.
	store.Record("some.other.metric", 999999, map[string]string{"section": "skills"})

	rows, err := store.QueryPromptSectionComposition(
		time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("QueryPromptSectionComposition: %v", err)
	}

	bySection := map[string]PromptSectionCompositionRow{}
	for _, r := range rows {
		bySection[r.Section] = r
	}

	skills, ok := bySection["skills"]
	if !ok {
		t.Fatalf("no skills row in aggregate: %+v", rows)
	}
	if skills.Count != 2 {
		t.Errorf("skills count = %d, want 2 (foreign metric must not aggregate in)", skills.Count)
	}
	if skills.AvgBytes != 500 {
		t.Errorf("skills avg_bytes = %v, want 500", skills.AvgBytes)
	}
	if skills.MaxBytes != 600 {
		t.Errorf("skills max_bytes = %v, want 600", skills.MaxBytes)
	}
	if skills.EstTokens != 125 { // 500/4 — the chars/4 margin
		t.Errorf("skills est_tokens = %v, want 125 (chars/4)", skills.EstTokens)
	}

	agents, ok := bySection["agents-context"]
	if !ok {
		t.Fatalf("no agents-context row in aggregate: %+v", rows)
	}
	if agents.Count != 1 || agents.MaxBytes != 8000 {
		t.Errorf("agents-context row = %+v, want count=1 max=8000", agents)
	}
}

// TestPromptSectionCompositionWindow pins the window predicate: rows
// outside [from, to] are excluded.
func TestPromptSectionCompositionWindow(t *testing.T) {
	store := newPinStore(t)
	store.Record(promptSectionBytesMetric, 1234, map[string]string{"section": "agents-context"})

	// Window that ends before now: the just-written row must be excluded.
	rows, err := store.QueryPromptSectionComposition(
		time.Now().Add(-2*time.Hour), time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("QueryPromptSectionComposition: %v", err)
	}
	if len(rows) != 0 {
		t.Errorf("past window returned %d rows, want 0", len(rows))
	}

	// Window covering the write: the row must be included.
	rows, err = store.QueryPromptSectionComposition(
		time.Now().Add(-time.Minute), time.Now().Add(time.Minute))
	if err != nil {
		t.Fatalf("QueryPromptSectionComposition: %v", err)
	}
	if len(rows) != 1 || rows[0].Section != "agents-context" {
		t.Errorf("covering window returned %+v, want one agents-context row", rows)
	}
}

// TestPromptSectionCompositionEmpty pins the empty-window shape: no rows
// in range returns a nil slice and no error.
func TestPromptSectionCompositionEmpty(t *testing.T) {
	store := newPinStore(t)
	rows, err := store.QueryPromptSectionComposition(
		time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("QueryPromptSectionComposition: %v", err)
	}
	if len(rows) != 0 {
		t.Errorf("empty store returned %d rows, want 0", len(rows))
	}
}
