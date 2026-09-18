package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/memory"
)

// fakeExtractor records calls and returns canned candidates.
type fakeExtractorRej struct {
	cands []memory.AmbientCandidate
	wrote []memory.AmbientCandidate
}

func (f *fakeExtractorRej) Extract(ctx context.Context, messages []string) ([]memory.AmbientCandidate, error) {
	return f.cands, nil
}
func (f *fakeExtractorRej) WriteCandidates(ctx context.Context, candidates []memory.AmbientCandidate) ([]string, error) {
	f.wrote = candidates
	ids := make([]string, len(candidates))
	for i := range candidates {
		ids[i] = "claim-x"
	}
	return ids, nil
}

func TestSplitFiltered_ReasonsAndOrder(t *testing.T) {
	in := []memory.AmbientCandidate{
		{Text: "passes 1", Confidence: 0.8},
		{Text: "passes 2", Confidence: 0.85},
		{Text: "low conf decoy", Confidence: 0.2},
		{Text: "excluded cat", Confidence: 0.8, Category: "opinion"},
		{Text: "over max", Confidence: 0.95},
	}
	excluded := map[string]struct{}{"opinion": {}}
	// Post-calibration: threshold no longer drops (mid band is stored for
	// review); only category excludes and max_per_turn gate here. With max=2,
	// "low conf decoy" (3rd eligible in input order) is rejected as max_per_turn.
	passed, rejected := splitFiltered(in, 0.7, 0.0, excluded, 2)
	if len(passed) != 2 || passed[0].Text != "passes 1" || passed[1].Text != "passes 2" {
		t.Fatalf("passed = %v", passed)
	}
	wantReasons := map[string]string{
		"low conf decoy": "max_per_turn",
		"excluded cat":   "category",
		"over max":       "max_per_turn",
	}
	if len(rejected) != len(wantReasons) {
		t.Fatalf("rejected = %d, want %d", len(rejected), len(wantReasons))
	}
	for _, r := range rejected {
		want, ok := wantReasons[r.Text]
		if !ok {
			t.Errorf("unexpected rejected candidate %q", r.Text)
			continue
		}
		if r.Reason != want {
			t.Errorf("%s: reason = %q, want %q", r.Text, r.Reason, want)
		}
	}
}

// TestSplitFiltered_ThreeBand pins the corrected calibration wiring: below
// reject_below is hard-dropped (reject_band), the middle band is stored for
// librarian review, and default reject_below=0 keeps legacy behavior.
func TestSplitFiltered_ThreeBand(t *testing.T) {
	in := []memory.AmbientCandidate{
		{Text: "decoy activation", Confidence: 0.1},
		{Text: "mid band correct", Confidence: 0.5},
		{Text: "top band", Confidence: 1.0},
	}
	excluded := map[string]struct{}{}

	// With rejectBelow=0.3: 0.1 is hard-dropped; 0.5 (middle band) and 1.0
	// are stored for librarian review.
	passed, rejected := splitFiltered(in, 0.7, 0.3, excluded, 5)
	if len(passed) != 2 || passed[0].Text != "mid band correct" || passed[1].Text != "top band" {
		t.Fatalf("passed = %v", passed)
	}
	if len(rejected) != 1 || rejected[0].Reason != "reject_band" || rejected[0].Text != "decoy activation" {
		t.Fatalf("rejected = %+v", rejected)
	}

	// Default rejectBelow=0: byte-identical to legacy (nothing hard-dropped).
	passed, rejected = splitFiltered(in, 0.7, 0.0, excluded, 5)
	if len(passed) != 3 {
		t.Fatalf("default passed = %v", passed)
	}
	for _, r := range rejected {
		if r.Reason == "reject_band" {
			t.Errorf("reject_band fired with rejectBelow=0: %+v", r)
		}
	}
}

// TestRejectedCandidateLogger_Append pins the JSONL calibration-log contract:
// every gated-out candidate lands as one JSON line with its reason.
func TestRejectedCandidateLogger_Append(t *testing.T) {
	dir := t.TempDir()
	l := NewRejectedCandidateLogger(dir, nil)
	if l == nil {
		t.Fatal("logger must not be nil for a non-empty dir")
	}
	recs := []rejectedCandidateRecord{
		{Text: "joke extracted as claim", Type: "claim", Confidence: 0.1, Reason: "confidence"},
		{Text: "quoted opinion", Type: "claim", Confidence: 0.5, Reason: "category"},
	}
	l.LogRejected("chat", 0.7, recs)
	// second batch appends (not truncates)
	l.LogRejected("chat", 0.7, []rejectedCandidateRecord{
		{Text: "over max", Type: "claim", Confidence: 0.95, Reason: "max_per_turn"},
	})

	data, err := os.ReadFile(filepath.Join(dir, "rejected_candidates.jsonl"))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d lines, want 3:\n%s", len(lines), data)
	}
	var rec rejectedCandidateRecord
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if rec.Reason != "confidence" || rec.Confidence != 0.1 || rec.TS == "" {
		t.Errorf("line0 = %+v", rec)
	}
}

// TestEpistemicHook_RejectedLogged: the hook logs gate rejections while still
// writing the passing candidates.
func TestEpistemicHook_RejectedLogged(t *testing.T) {
	dir := t.TempDir()
	fake := &fakeExtractorRej{cands: []memory.AmbientCandidate{
		{Text: "real claim", Confidence: 0.9, Type: "claim"},
		{Text: "junk", Confidence: 0.1, Type: "claim"},
	}}
	cfg := config.EpistemicConfig{
		AmbientExtraction: config.AmbientExtractionConfig{
			Enabled:             true,
			ConfidenceThreshold: 0.7,
			MaxPerTurn:          3,
		},
	}
	hook := NewEpistemicHook(EpistemicHookConfig{
		Cfg:            cfg,
		Extractor:      fake,
		RejectedLogger: NewRejectedCandidateLogger(dir, nil),
	})
	ids, err := hook.AfterTurn(context.Background(), "chat", []string{"user: hello"})
	if err != nil {
		t.Fatalf("AfterTurn: %v", err)
	}
	if len(ids) != 2 {
		t.Fatalf("ids = %v, want 2 written claims (rejectBelow=0 stores junk band)", ids)
	}
	if _, err := os.Stat(filepath.Join(dir, "rejected_candidates.jsonl")); !os.IsNotExist(err) {
		data, _ := os.ReadFile(filepath.Join(dir, "rejected_candidates.jsonl"))
		t.Errorf("rejected log should not exist with rejectBelow=0, got:\n%s", data)
	}
}
