// Pins for issue #237: a genuinely non-array ambient-classifier response is
// an expected degraded shape, not a system fault.
//
//   - pin (a): the no-array shape is classifiable via
//     errors.Is(err, ErrNoAmbientArray) and both distill L1 paths log it at
//     DEBUG ONLY — no WARN/ERROR line ever reaches a capturing sink.
//   - pin (b): the no-array path enqueues NO retry — the job returns a
//     success result (zero claims) instead of an error (a returned error is
//     what arms the queue retry that fired "step not found"), and the L1
//     window marker still advances so the same window is never re-run.
package memory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/queue"
)

// captureSink is a mutex-guarded slog handler capturing every record's level
// and message (issue #237 pin (a)). The package's existing test helpers use
// slog.DiscardHandler; there is no shared capture logger, so this pins its
// own.
type captureSink struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *captureSink) Enabled(_ context.Context, _ slog.Level) bool { return true }

func (s *captureSink) Handle(_ context.Context, r slog.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buf.WriteString(r.Level.String() + " " + r.Message + "\n")
	return nil
}

func (s *captureSink) WithAttrs([]slog.Attr) slog.Handler { return s }

func (s *captureSink) WithGroup(string) slog.Handler { return s }

func (s *captureSink) lines() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := strings.Split(strings.TrimRight(s.buf.String(), "\n"), "\n")
	if len(out) == 1 && out[0] == "" {
		return nil
	}
	return out
}

// capturedLevel finds the level of the first captured line whose message
// contains needle; ok=false when no line matched.
func (s *captureSink) capturedLevel(needle string) (string, bool) {
	for _, ln := range s.lines() {
		if strings.Contains(ln, needle) {
			level, _, _ := strings.Cut(ln, " ")
			return level, true
		}
	}
	return "", false
}

// noWarnNoError fails the test if any captured line is WARN or ERROR level.
func noWarnNoError(t *testing.T, sink *captureSink) {
	t.Helper()
	for _, ln := range sink.lines() {
		if strings.HasPrefix(ln, "WARN") || strings.HasPrefix(ln, "ERROR") {
			t.Fatalf("no-array path must not log at WARN/ERROR, got line: %s", ln)
		}
	}
}

// TestParseAmbientCandidates_NoArrayIsSentinel pins the errors.Is contract
// the DEBUG-only skip paths dispatch on: a prose response with no JSON array
// must be classifiable as ErrNoAmbientArray, and every tolerated array shape
// must parse WITHOUT carrying the sentinel.
func TestParseAmbientCandidates_NoArrayIsSentinel(t *testing.T) {
	_, err := ParseAmbientCandidates([]byte("I could not find any assertions in this conversation."))
	if err == nil {
		t.Fatal("expected error for prose-only response")
	}
	if !errors.Is(err, ErrNoAmbientArray) {
		t.Fatalf("no-array error must satisfy errors.Is(ErrNoAmbientArray), got: %v", err)
	}
	for _, shape := range []string{
		`[]`,
		`[{"type":"claim","text":"x","source":"conversation","confidence":0.9,"premises":[],"category":"technical"}]`,
		`{"candidates":[]}`,
		"```json\n[]\n```",
	} {
		if _, err := ParseAmbientCandidates([]byte(shape)); err != nil {
			if errors.Is(err, ErrNoAmbientArray) {
				t.Fatalf("shape %q must not be the no-array sentinel: %v", shape, err)
			}
			t.Fatalf("shape %q must parse: %v", shape, err)
		}
	}
}

// TestDistillL1_NoArrayLogsDebugOnlyNoRetry pins (a)+(b) for the day-file
// window shape: DEBUG-only logging, a success result (the queue never arms a
// retry on a nil error), zero claims, and an advanced l0_progress marker so
// a re-run of the same window is suppressed.
func TestDistillL1_NoArrayLogsDebugOnlyNoRetry(t *testing.T) {
	sink := &captureSink{}
	mgr := newDistillTestManager(t)
	dataDir, l0Path, recs := writeL0Fixture(t, dataDirForFixture(t), "sess-noarray", 2)
	w := NewDistillWorker(DistillWorkerConfig{
		Manager:  mgr,
		LLM:      scriptedNoArrayDistillLLM(),
		DataDir:  dataDir,
		Enqueuer: &capturedNoRetryEnqueuer{},
		Logger:   slog.New(sink),
	})
	ctx := context.Background()
	l1Payload, err := json.Marshal(L1ExtractPayload{
		SessionID: "sess-noarray",
		L0Path:    l0Path,
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	res, err := w.handleL1Extract(ctx, l1Payload)
	if err != nil {
		t.Fatalf("no-array L1 distill must NOT fail the job (an error arms the queue retry): %v", err)
	}
	resMap, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("result type %T, want map[string]any", res)
	}
	if resMap["status"] != "ok" {
		t.Fatalf("status = %v, want ok", resMap["status"])
	}
	if claims := resMap["claims_stored"]; claims != 0 {
		t.Fatalf("claims_stored = %v, want 0", claims)
	}
	if marker := readMarker(t, w, "sess-noarray"); marker != recs[len(recs)-1].ID {
		t.Fatalf("marker = %q, want last window record %q (marker must advance on the no-array path)", marker, recs[len(recs)-1].ID)
	}
	if lvl, ok := sink.capturedLevel("no JSON array in ambient response"); !ok {
		t.Fatalf("expected a DEBUG skip line, captured: %v", sink.lines())
	} else if lvl != "DEBUG" {
		t.Fatalf("no-array log level = %s, want DEBUG (pin a)", lvl)
	}
	noWarnNoError(t, sink)
}

// TestDistillL1RowCompress_NoArrayLogsDebugOnlyNoRetry pins (a)+(b) for the
// row-compress shape: DEBUG-only logging, success result, and rows still
// flagged so no re-run of the same prompt can ever be armed.
func TestDistillL1RowCompress_NoArrayLogsDebugOnlyNoRetry(t *testing.T) {
	sink := &captureSink{}
	mgr := newDistillTestManager(t)
	ctx := context.Background()
	idA := storeCompressRow(t, mgr, "alpha row content about project alpha")
	idB := storeCompressRow(t, mgr, "beta row content about project beta")
	dataDir := dataDirForFixture(t)
	w := NewDistillWorker(DistillWorkerConfig{
		Manager: mgr,
		LLM:     scriptedNoArrayDistillLLM(),
		DataDir: dataDir,
		Logger:  slog.New(sink),
	})
	res, err := w.handleL1RowCompress(ctx, L1ExtractPayload{
		SessionID: "sess-noarray-row",
		MemoryIDs: []string{idA, idB},
	})
	if err != nil {
		t.Fatalf("no-array row compress must NOT fail the job: %v", err)
	}
	if resMap, ok := res.(map[string]any); !ok || resMap["status"] != "ok" {
		t.Fatalf("result = (%T) %v, want map with status ok", res, res)
	}
	// Rows are flagged even on the no-array path: a second identical payload
	// is the "suppressed" duplicate shape, proving no retry lane re-runs it.
	res2, err := w.handleL1RowCompress(ctx, L1ExtractPayload{
		SessionID: "sess-noarray-row",
		MemoryIDs: []string{idA, idB},
	})
	if err != nil {
		t.Fatalf("second pass failed: %v", err)
	}
	if res2Map, ok := res2.(map[string]any); !ok || res2Map["status"] != "suppressed" {
		t.Fatalf("second pass result = (%T) %v, want map with status suppressed (rows must be flagged so no retry re-runs the prompt)", res2, res2)
	}
	if lvl, ok := sink.capturedLevel("no JSON array in ambient response"); !ok {
		t.Fatalf("expected a DEBUG skip line, captured: %v", sink.lines())
	} else if lvl != "DEBUG" {
		t.Fatalf("no-array log level = %s, want DEBUG (pin a)", lvl)
	}
	noWarnNoError(t, sink)
}

// scriptedNoArrayDistillLLM answers every distill prompt with prose that
// contains no JSON array (the degraded shape under pin).
func scriptedNoArrayDistillLLM() *fakeDistillLLM {
	return &fakeDistillLLM{script: []fakeDistillEntry{{
		response: "I read the conversation but found no assertions worth extracting.",
	}}}
}

// dataDirForFixture is the worker data dir backing the L0/L2 layout.
func dataDirForFixture(t *testing.T) string {
	t.Helper()
	return t.TempDir()
}

// capturedNoRetryEnqueuer is a plain JobEnqueuer that counts chained jobs.
// The #237 pin only needs the job itself to succeed (nil error = no retry
// armed), but the chain stays observable.
type capturedNoRetryEnqueuer struct {
	mu   sync.Mutex
	jobs int
}

func (e *capturedNoRetryEnqueuer) Enqueue(_ context.Context, _ *queue.Job) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.jobs++
	return nil
}
