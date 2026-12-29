package session

import (
	"encoding/json"
	"log/slog"
	"path/filepath"
	"testing"
)

func TestCompactionTelemetryInsertContentSQLiteRoundTrip(t *testing.T) {
	store, err := NewSQLiteStore(filepath.Join(t.TempDir(), "sessions.db"), slog.Default())
	if err != nil {
		t.Fatalf("NewSQLiteStore: %v", err)
	}
	defer store.Close()
	sess, err := store.Create("compaction-telemetry")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	want := CompactionContent{
		Summary:       "rolled up",
		CompressedIDs: []int64{1, 2},
		Attempt:       2,
		FallbackUsed:  true,
		TokensBefore:  4200,
		TokensAfter:   900,
		SummaryModel:  "local-summarizer",
		Failures:      []string{"primary timeout", "secondary 503"},
	}
	if _, err := store.InsertCompactionContent(sess.ID, 0, want); err != nil {
		t.Fatalf("InsertCompactionContent: %v", err)
	}
	entries, err := store.GetCompactionEntries(sess.ID)
	if err != nil {
		t.Fatalf("GetCompactionEntries: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("len(entries) = %d, want 1", len(entries))
	}
	var got CompactionContent
	if err := json.Unmarshal([]byte(entries[0].Content), &got); err != nil {
		t.Fatalf("unmarshal content: %v", err)
	}
	if got.Attempt != want.Attempt || got.FallbackUsed != want.FallbackUsed ||
		got.TokensBefore != want.TokensBefore || got.TokensAfter != want.TokensAfter ||
		got.SummaryModel != want.SummaryModel || len(got.Failures) != 2 {
		t.Fatalf("telemetry round-trip = %+v, want %+v", got, want)
	}

	// Negative counters are clamped to zero (never negative).
	if _, err := store.InsertCompactionContent(sess.ID, 0, CompactionContent{
		Summary:      "clamped",
		TokensBefore: -10,
		TokensAfter:  -1,
		Attempt:      -3,
	}); err != nil {
		t.Fatalf("InsertCompactionContent(clamped): %v", err)
	}
	entries, err = store.GetCompactionEntries(sess.ID)
	if err != nil {
		t.Fatalf("GetCompactionEntries: %v", err)
	}
	var clamped CompactionContent
	if err := json.Unmarshal([]byte(entries[len(entries)-1].Content), &clamped); err != nil {
		t.Fatalf("unmarshal clamped: %v", err)
	}
	if clamped.Attempt != 0 || clamped.TokensBefore != 0 || clamped.TokensAfter != 0 {
		t.Errorf("clamped telemetry = %+v, want zero counters", clamped)
	}
}

func TestCompactionTelemetryInsertContentMemoryRoundTrip(t *testing.T) {
	store := NewMemoryStore(nil)
	sess, err := store.Create("compaction-telemetry-memory")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := store.InsertCompactionContent(sess.ID, 0, CompactionContent{
		Summary:      "mem summary",
		Attempt:      1,
		TokensBefore: 100,
		TokensAfter:  40,
		SummaryModel: "mem-model",
	}); err != nil {
		t.Fatalf("InsertCompactionContent: %v", err)
	}
	entries, err := store.GetCompactionEntries(sess.ID)
	if err != nil {
		t.Fatalf("GetCompactionEntries: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("len(entries) = %d, want 1", len(entries))
	}
	var got CompactionContent
	if err := json.Unmarshal([]byte(entries[0].Content), &got); err != nil {
		t.Fatalf("unmarshal content: %v", err)
	}
	if got.Summary != "mem summary" || got.Attempt != 1 || got.TokensBefore != 100 ||
		got.TokensAfter != 40 || got.SummaryModel != "mem-model" {
		t.Errorf("memory telemetry round-trip = %+v", got)
	}
}
