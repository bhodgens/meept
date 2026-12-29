package session

// Branch 07 test gate (00T-lifecycle-tests.md): compaction outcome telemetry
// contract C-G4 / master GC9.
//
// RED intent: CompactionContent.Attempt, FallbackUsed, TokensBefore,
// TokensAfter, SummaryModel and Failures are planned fields that do not exist
// yet (compile RED). Assertions encode C-G4 once they land:
//   CompactionContent JSON adds attempt int, fallback_used bool,
//   tokens_before int, tokens_after int, summary_model string, failures []string
//   (existing summary, compressed_ids preserved). Legacy JSON without the new
//   fields still decodes (zero values). GetCompactionEntries returns entries
//   whose content carries the telemetry.

import (
	"encoding/json"
	"testing"
	"time"
)

func sfLifeCompactionContent(t *testing.T, raw string) CompactionContent {
	t.Helper()
	var cc CompactionContent
	if err := json.Unmarshal([]byte(raw), &cc); err != nil {
		t.Fatalf("unmarshal compaction content %q: %v", raw, err)
	}
	return cc
}

func sfLifeStringsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestGateCompactionTelemetryPersisted pins the CompactionContent telemetry
// fields, their exact JSON keys, and persistence/read through
// GetCompactionEntries.
func TestGateCompactionTelemetryPersisted(t *testing.T) {
	content := CompactionContent{
		Summary:       "rolled up the middle",
		CompressedIDs: []int64{1, 2},
		Attempt:       2,
		FallbackUsed:  true,
		TokensBefore:  4200,
		TokensAfter:   900,
		SummaryModel:  "local-summarizer",
		Failures:      []string{"primary timeout", "secondary 503"},
	}
	raw, err := json.Marshal(content)
	if err != nil {
		t.Fatalf("marshal CompactionContent: %v", err)
	}

	// Exact JSON keys from C-G4.
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal compaction JSON: %v", err)
	}
	for _, key := range []string{
		"summary", "compressed_ids", "attempt", "fallback_used",
		"tokens_before", "tokens_after", "summary_model", "failures",
	} {
		if _, ok := doc[key]; !ok {
			t.Errorf("compaction JSON missing key %q; json=%s", key, raw)
		}
	}
	if got, ok := doc["attempt"].(float64); !ok || int(got) != 2 {
		t.Errorf("json attempt = %v, want 2", doc["attempt"])
	}
	if got, ok := doc["fallback_used"].(bool); !ok || !got {
		t.Errorf("json fallback_used = %v, want true", doc["fallback_used"])
	}
	if got, ok := doc["tokens_before"].(float64); !ok || int(got) != 4200 {
		t.Errorf("json tokens_before = %v, want 4200", doc["tokens_before"])
	}
	if got, ok := doc["tokens_after"].(float64); !ok || int(got) != 900 {
		t.Errorf("json tokens_after = %v, want 900", doc["tokens_after"])
	}
	if got, ok := doc["summary_model"].(string); !ok || got != "local-summarizer" {
		t.Errorf("json summary_model = %v, want local-summarizer", doc["summary_model"])
	}

	// Struct round-trip.
	var back CompactionContent
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal back into CompactionContent: %v", err)
	}
	if back.Summary != content.Summary {
		t.Errorf("Summary = %q, want %q", back.Summary, content.Summary)
	}
	if len(back.CompressedIDs) != 2 || back.CompressedIDs[0] != 1 || back.CompressedIDs[1] != 2 {
		t.Errorf("CompressedIDs = %v, want [1 2]", back.CompressedIDs)
	}
	if back.Attempt != 2 {
		t.Errorf("Attempt = %d, want 2", back.Attempt)
	}
	if !back.FallbackUsed {
		t.Errorf("FallbackUsed = false, want true")
	}
	if back.TokensBefore != 4200 {
		t.Errorf("TokensBefore = %d, want 4200", back.TokensBefore)
	}
	if back.TokensAfter != 900 {
		t.Errorf("TokensAfter = %d, want 900", back.TokensAfter)
	}
	if back.SummaryModel != "local-summarizer" {
		t.Errorf("SummaryModel = %q, want local-summarizer", back.SummaryModel)
	}
	if !sfLifeStringsEqual(back.Failures, []string{"primary timeout", "secondary 503"}) {
		t.Errorf("Failures = %v, want [primary timeout secondary 503]", back.Failures)
	}

	// Persist a compaction entry row carrying the telemetry JSON and read it
	// back through GetCompactionEntries (content JSON preserved verbatim).
	store := sfLifeNewStore(t)
	defer store.Close()
	sess := sfLifeCreateSession(t, store, "compaction-telemetry")
	if _, err := store.DB().Exec(`
		INSERT INTO session_messages (session_id, role, content, reasoning, timestamp, parent_id, entry_type, branch_id, model, agent_id, name, tool_call_id, metadata)
		VALUES (?, 'system', ?, '', ?, NULL, 'compaction', 'main', '', '', '', '', NULL)`,
		sess.ID, string(raw), messageTimestamp(time.Now())); err != nil {
		t.Fatalf("insert compaction row: %v", err)
	}

	entries, err := store.GetCompactionEntries(sess.ID)
	if err != nil {
		t.Fatalf("GetCompactionEntries: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("GetCompactionEntries len = %d, want 1", len(entries))
	}
	if len(entries[0].CompressedIDs) != 2 || entries[0].CompressedIDs[0] != 1 || entries[0].CompressedIDs[1] != 2 {
		t.Errorf("entry.CompressedIDs = %v, want [1 2]", entries[0].CompressedIDs)
	}
	persisted := sfLifeCompactionContent(t, entries[0].Content)
	if persisted.Summary != content.Summary {
		t.Errorf("persisted Summary = %q, want %q", persisted.Summary, content.Summary)
	}
	if persisted.Attempt != 2 || !persisted.FallbackUsed || persisted.TokensBefore != 4200 ||
		persisted.TokensAfter != 900 || persisted.SummaryModel != "local-summarizer" {
		t.Errorf("persisted telemetry = %+v, want attempt=2 fallback=true before=4200 after=900 model=local-summarizer", persisted)
	}
	if !sfLifeStringsEqual(persisted.Failures, content.Failures) {
		t.Errorf("persisted Failures = %v, want %v", persisted.Failures, content.Failures)
	}
}

// TestGateCompactionTelemetryLegacyJSON pins backward compatibility: legacy
// compaction JSON without telemetry decodes with zero values, and the
// existing InsertCompaction writer still preserves summary/compressed_ids.
func TestGateCompactionTelemetryLegacyJSON(t *testing.T) {
	legacy := sfLifeCompactionContent(t, `{"summary":"old summary","compressed_ids":[3,4]}`)
	if legacy.Summary != "old summary" {
		t.Errorf("legacy Summary = %q, want old summary", legacy.Summary)
	}
	if len(legacy.CompressedIDs) != 2 || legacy.CompressedIDs[0] != 3 || legacy.CompressedIDs[1] != 4 {
		t.Errorf("legacy CompressedIDs = %v, want [3 4]", legacy.CompressedIDs)
	}
	if legacy.Attempt != 0 || legacy.FallbackUsed || legacy.TokensBefore != 0 ||
		legacy.TokensAfter != 0 || legacy.SummaryModel != "" || len(legacy.Failures) != 0 {
		t.Errorf("legacy telemetry decode = %+v, want zero values", legacy)
	}

	store := sfLifeNewStore(t)
	defer store.Close()
	sess := sfLifeCreateSession(t, store, "compaction-legacy-writer")

	if _, err := store.InsertCompaction(sess.ID, 0, "generated summary", []int64{5, 6}); err != nil {
		t.Fatalf("InsertCompaction: %v", err)
	}
	entries, err := store.GetCompactionEntries(sess.ID)
	if err != nil {
		t.Fatalf("GetCompactionEntries: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("GetCompactionEntries len = %d, want 1", len(entries))
	}
	cc := sfLifeCompactionContent(t, entries[0].Content)
	if cc.Summary != "generated summary" {
		t.Errorf("InsertCompaction Summary = %q, want generated summary", cc.Summary)
	}
	if len(cc.CompressedIDs) != 2 || cc.CompressedIDs[0] != 5 || cc.CompressedIDs[1] != 6 {
		t.Errorf("InsertCompaction CompressedIDs = %v, want [5 6]", cc.CompressedIDs)
	}
}
