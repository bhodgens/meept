package shadow

// 03-reasoning-training TEST-GATE T4 (master GC5/C-C4; branch contract C-C4;
// plan leaf 00T-reasoning-training-tests.md).
//
// C-C4: shadow schema_version = 2. Message record:
//   {role, content, reasoning?, tool_calls?: [{tool_call_id, name,
//    arguments, result, seq}], toolset_hash?}
// shadow_records.messages_json carries the new shape; export formats
// (jsonl/dpo/openai/alpaca) include reasoning when present; export metadata
// includes toolset_hash; exporter accepts store rows at v1 AND v2 (v1 rows
// export cleanly with empty new fields). Additions are additive: a legacy
// v1 message JSON must still round-trip and export.

import (
	"bufio"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const gateShadowToolsetHash = "2f0c9c1e7a4b6d8e0f1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f7"

func gateShadowV2MessagesJSON() string {
	return `[` +
		`{"role":"user","content":"clean the tmp dir"},` +
		`{"role":"assistant","content":"done, cleaned /tmp/x",` +
		`"reasoning":"think step: list then remove",` +
		`"tool_calls":[{"tool_call_id":"call-1","name":"shell","arguments":"{\"command\":\"ls /tmp\"}","result":"x","seq":0},` +
		`{"tool_call_id":"call-2","name":"shell","arguments":"{\"command\":\"rm -rf /tmp/x\"}","result":"x","seq":1}],` +
		`"toolset_hash":"` + gateShadowToolsetHash + `"}` +
		`]`
}

func gateShadowDecodeMessages(t *testing.T, raw string) []Message {
	t.Helper()
	var msgs []Message
	if err := json.Unmarshal([]byte(raw), &msgs); err != nil {
		t.Fatalf("unmarshal messages JSON: %v", err)
	}
	return msgs
}

// TestGateShadowV2MessageShape pins the v2 Message record shape: reasoning,
// structured tool_calls (tool_call_id/name/arguments/result/seq, seq
// preserved), and toolset_hash survive a Message JSON round-trip; absent
// fields stay omitted (additive/omitempty).
func TestGateShadowV2MessageShape(t *testing.T) {
	msgs := gateShadowDecodeMessages(t, gateShadowV2MessagesJSON())
	if len(msgs) != 2 {
		t.Fatalf("decoded messages = %d, want 2", len(msgs))
	}

	encoded, err := json.Marshal(msgs[1])
	if err != nil {
		t.Fatalf("marshal assistant message: %v", err)
	}
	var row map[string]any
	if err := json.Unmarshal(encoded, &row); err != nil {
		t.Fatalf("decode assistant message: %v", err)
	}
	if row["role"] != "assistant" || row["content"] != "done, cleaned /tmp/x" {
		t.Errorf("base fields changed: %s", encoded)
	}
	if got, _ := row["reasoning"].(string); got != "think step: list then remove" {
		t.Errorf("RED: reasoning = %v, want %q (C-C4 message shape); row: %s", row["reasoning"], "think step: list then remove", encoded)
	}
	if got, _ := row["toolset_hash"].(string); got != gateShadowToolsetHash {
		t.Errorf("RED: toolset_hash = %v, want %q; row: %s", row["toolset_hash"], gateShadowToolsetHash, encoded)
	}
	calls, ok := row["tool_calls"].([]any)
	if !ok || len(calls) != 2 {
		t.Fatalf("RED: structured tool_calls = %v, want array of 2; row: %s", row["tool_calls"], encoded)
	}
	wantCalls := []struct {
		id, name, args, result string
		seq                    int
	}{
		{"call-1", "shell", `{"command":"ls /tmp"}`, "x", 0},
		{"call-2", "shell", `{"command":"rm -rf /tmp/x"}`, "x", 1},
	}
	for i, w := range wantCalls {
		c, ok := calls[i].(map[string]any)
		if !ok {
			t.Fatalf("tool_calls[%d] is %T, want object", i, calls[i])
		}
		for _, key := range []string{"tool_call_id", "name", "arguments", "result", "seq"} {
			if _, present := c[key]; !present {
				t.Errorf("tool_calls[%d] missing key %q: %v (C-C4 structured shape)", i, key, c)
			}
		}
		if c["tool_call_id"] != w.id || c["name"] != w.name || c["arguments"] != w.args || c["result"] != w.result {
			t.Errorf("tool_calls[%d] = %v, want %+v", i, c, w)
		}
		if seq, _ := c["seq"].(float64); int(seq) != w.seq {
			t.Errorf("tool_calls[%d].seq = %v, want %d", i, c["seq"], w.seq)
		}
	}

	// Minimal message: optional v2 fields stay omitted when empty.
	var minimal Message
	if err := json.Unmarshal([]byte(`{"role":"user","content":"hi"}`), &minimal); err != nil {
		t.Fatalf("unmarshal minimal message: %v", err)
	}
	minJSON, err := json.Marshal(minimal)
	if err != nil {
		t.Fatalf("marshal minimal message: %v", err)
	}
	var minRow map[string]any
	if err := json.Unmarshal(minJSON, &minRow); err != nil {
		t.Fatalf("decode minimal message: %v", err)
	}
	for _, key := range []string{"reasoning", "tool_calls", "toolset_hash"} {
		if v, present := minRow[key]; present && v != nil {
			t.Errorf("minimal message emitted non-empty %q = %v; additions must be omitempty", key, v)
		}
	}
}

// newGateShadowStore opens a real SQLite training store in a temp dir.
func newGateShadowStore(t *testing.T) *SQLiteTrainingStore {
	t.Helper()
	store, err := NewSQLiteTrainingStore(filepath.Join(t.TempDir(), "shadow.db"))
	if err != nil {
		t.Fatalf("NewSQLiteTrainingStore: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Errorf("close shadow store: %v", closeErr)
		}
	})
	return store
}

// newGateExporter builds an exporter that exports every record (no dedup,
// low quality included) into a deterministic OutputDir.
func newGateExporter(store TrainingStore, outDir string) *Exporter {
	return NewExporter(store, &ExportConfig{
		OutputDir:                outDir,
		IncludeLowQuality:        true,
		Deduplicate:              false,
		DedupSimilarityThreshold: 0,
	}, WithExporterLogger(slog.New(slog.DiscardHandler)))
}

func readExportLines(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open export %s: %v", path, err)
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line != "" {
			lines = append(lines, line)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan export %s: %v", path, err)
	}
	return lines
}

// TestGateShadowV2Export pins C-C4 store round-trip + export: a v2 record
// saved to the SQLite shadow store round-trips the new message fields, and
// jsonl + dpo exports carry reasoning, structured tool_calls and
// metadata.toolset_hash.
func TestGateShadowV2Export(t *testing.T) {
	store := newGateShadowStore(t)
	ctx := context.Background()

	msgs := gateShadowDecodeMessages(t, gateShadowV2MessagesJSON())
	rec := &ShadowRecord{
		ID:             "rec-v2-gate",
		CreatedAt:      time.Now().UTC(),
		ConversationID: "conv-v2-gate",
		Messages:       msgs,
		StudentModel:   "student-model",
		StudentContent: "done, cleaned /tmp/x",
		TeacherModel:   "teacher-model",
		TeacherContent: "teacher preferred answer",
		QualityScore:   0.9,
		Preference:     PreferenceTeacher,
		Domain:         DomainGeneral,
		TaskType:       TaskTypeToolUse,
		IsHighQuality:  true,
	}
	if err := store.SaveRecord(ctx, rec); err != nil {
		t.Fatalf("SaveRecord v2: %v", err)
	}

	stored, err := store.GetRecord(ctx, rec.ID)
	if err != nil {
		t.Fatalf("GetRecord v2: %v", err)
	}
	if len(stored.Messages) != 2 {
		t.Fatalf("stored messages = %d, want 2", len(stored.Messages))
	}
	storedJSON, err := json.Marshal(stored.Messages)
	if err != nil {
		t.Fatalf("marshal stored messages: %v", err)
	}
	for _, want := range []string{"think step: list then remove", gateShadowToolsetHash, `"tool_call_id"`, `"seq"`} {
		if !strings.Contains(string(storedJSON), want) {
			t.Errorf("store round-trip lost %q from messages_json: %s", want, storedJSON)
		}
	}

	// Preference pair for the DPO export (prompt carries the v2 messages).
	pair := NewPreferencePair(rec, 0.4, 0.9)
	if err := store.SavePreferencePair(ctx, pair); err != nil {
		t.Fatalf("SavePreferencePair: %v", err)
	}

	outDir := t.TempDir()
	exp := newGateExporter(store, outDir)

	// --- jsonl ---
	jsonlPath := filepath.Join(outDir, "gate-export.jsonl")
	res, err := exp.Export(ctx, ExportOptions{Format: FormatJSONL, OutputPath: jsonlPath})
	if err != nil {
		t.Fatalf("Export jsonl: %v", err)
	}
	if res.RecordsExported != 1 {
		t.Fatalf("jsonl records exported = %d, want 1", res.RecordsExported)
	}
	lines := readExportLines(t, jsonlPath)
	if len(lines) != 1 {
		t.Fatalf("jsonl lines = %d, want 1", len(lines))
	}
	var entry map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &entry); err != nil {
		t.Fatalf("decode jsonl row: %v", err)
	}
	msgsField, ok := entry["messages"].([]any)
	if !ok || len(msgsField) != 2 {
		t.Fatalf("jsonl messages = %v, want 2 entries", entry["messages"])
	}
	assistantRow, ok := msgsField[1].(map[string]any)
	if !ok {
		t.Fatalf("jsonl messages[1] is %T, want object", msgsField[1])
	}
	if got, _ := assistantRow["reasoning"].(string); got != "think step: list then remove" {
		t.Errorf("RED: jsonl assistant reasoning = %v, want %q", assistantRow["reasoning"], "think step: list then remove")
	}
	if got, _ := assistantRow["toolset_hash"].(string); got != gateShadowToolsetHash {
		t.Errorf("RED: jsonl assistant toolset_hash = %v, want %q", assistantRow["toolset_hash"], gateShadowToolsetHash)
	}
	tcField, ok := assistantRow["tool_calls"].([]any)
	if !ok || len(tcField) != 2 {
		t.Fatalf("RED: jsonl assistant tool_calls = %v, want structured array of 2", assistantRow["tool_calls"])
	}
	tc0, ok := tcField[0].(map[string]any)
	if !ok {
		t.Fatalf("jsonl tool_calls[0] is %T, want object", tcField[0])
	}
	for _, key := range []string{"tool_call_id", "name", "arguments", "result", "seq"} {
		if _, present := tc0[key]; !present {
			t.Errorf("jsonl tool_calls[0] missing structured key %q: %v", key, tc0)
		}
	}
	if tc0["tool_call_id"] != "call-1" || tc0["name"] != "shell" {
		t.Errorf("jsonl tool_calls[0] = %v, want call-1/shell", tc0)
	}
	meta, ok := entry["metadata"].(map[string]any)
	if !ok {
		t.Fatalf("jsonl metadata missing/not an object: %v", entry["metadata"])
	}
	if got, _ := meta["toolset_hash"].(string); got != gateShadowToolsetHash {
		t.Errorf("RED: jsonl metadata.toolset_hash = %v, want %q (C-C4)", meta["toolset_hash"], gateShadowToolsetHash)
	}
	// Existing metadata keys remain (additive only).
	for _, key := range []string{"domain", "task_type", "quality_score", "model"} {
		if _, present := meta[key]; !present {
			t.Errorf("jsonl metadata lost legacy key %q: %v", key, meta)
		}
	}

	// --- dpo ---
	dpoPath := filepath.Join(outDir, "gate-export-dpo.jsonl")
	res, err = exp.Export(ctx, ExportOptions{Format: FormatDPO, OutputPath: dpoPath})
	if err != nil {
		t.Fatalf("Export dpo: %v", err)
	}
	if res.RecordsExported != 1 {
		t.Fatalf("dpo records exported = %d, want 1", res.RecordsExported)
	}
	dpoLines := readExportLines(t, dpoPath)
	if len(dpoLines) != 1 {
		t.Fatalf("dpo lines = %d, want 1", len(dpoLines))
	}
	if !strings.Contains(dpoLines[0], "think step: list then remove") {
		t.Errorf("RED: dpo row dropped reasoning text: %s", dpoLines[0])
	}
	var dpoEntry map[string]any
	if err := json.Unmarshal([]byte(dpoLines[0]), &dpoEntry); err != nil {
		t.Fatalf("decode dpo row: %v", err)
	}
	dpoMeta, ok := dpoEntry["metadata"].(map[string]any)
	if !ok {
		t.Fatalf("RED: dpo row missing metadata object (needs toolset_hash): %s", dpoLines[0])
	}
	if got, _ := dpoMeta["toolset_hash"].(string); got != gateShadowToolsetHash {
		t.Errorf("RED: dpo metadata.toolset_hash = %v, want %q (C-C4)", dpoMeta["toolset_hash"], gateShadowToolsetHash)
	}
	// Existing dpo keys remain (no field removals).
	for _, key := range []string{"prompt", "chosen", "rejected", "domain", "task_type", "margin"} {
		if _, present := dpoEntry[key]; !present {
			t.Errorf("dpo row lost legacy key %q: %s", key, dpoLines[0])
		}
	}
}

// TestGateShadowV2V1Compat pins the v1 row compatibility rule: a legacy
// shadow_records row (baseline columns only, v1 role/content messages_json)
// still loads and exports cleanly with empty new fields.
func TestGateShadowV2V1Compat(t *testing.T) {
	store := newGateShadowStore(t)
	ctx := context.Background()

	legacyMessages := `[{"role":"user","content":"legacy question"},{"role":"assistant","content":"legacy answer"}]`
	createdAt := time.Now().UTC().Format(time.RFC3339)
	if _, err := store.db.ExecContext(ctx, `
		INSERT INTO shadow_records (
			id, created_at, conversation_id, messages_json,
			student_model, student_content, student_tokens_in, student_tokens_out,
			teacher_model, teacher_content, quality_score, preference,
			domain, task_type, is_high_quality
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"rec-v1-legacy", createdAt, "conv-v1-legacy", legacyMessages,
		"old-model", "legacy answer", 0, 0,
		nil, nil, 0.9, string(PreferenceTie),
		string(DomainGeneral), string(TaskTypeChat), 1,
	); err != nil {
		t.Fatalf("insert v1 baseline row: %v", err)
	}

	rec, err := store.GetRecord(ctx, "rec-v1-legacy")
	if err != nil {
		t.Fatalf("GetRecord v1: %v", err)
	}
	if len(rec.Messages) != 2 || rec.Messages[0].Content != "legacy question" || rec.Messages[1].Content != "legacy answer" {
		t.Fatalf("v1 messages did not decode: %+v", rec.Messages)
	}

	outDir := t.TempDir()
	jsonlPath := filepath.Join(outDir, "gate-v1.jsonl")
	exp := newGateExporter(store, outDir)
	res, err := exp.Export(ctx, ExportOptions{Format: FormatJSONL, OutputPath: jsonlPath})
	if err != nil {
		t.Fatalf("Export v1 jsonl: %v", err)
	}
	if res.RecordsExported != 1 {
		t.Fatalf("v1 records exported = %d, want 1", res.RecordsExported)
	}
	lines := readExportLines(t, jsonlPath)
	if len(lines) != 1 {
		t.Fatalf("v1 jsonl lines = %d, want 1", len(lines))
	}
	var entry map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &entry); err != nil {
		t.Fatalf("decode v1 jsonl row: %v", err)
	}
	msgs, ok := entry["messages"].([]any)
	if !ok || len(msgs) != 2 {
		t.Fatalf("v1 jsonl messages = %v, want 2", entry["messages"])
	}
	first, _ := msgs[0].(map[string]any)
	if first["role"] != "user" || first["content"] != "legacy question" {
		t.Errorf("v1 jsonl message[0] = %v", first)
	}
	if entry["response"] != "legacy answer" {
		t.Errorf("v1 jsonl response = %v, want legacy answer", entry["response"])
	}
	// A v1 row carries no toolset hash; metadata may omit it or emit "".
	if meta, ok := entry["metadata"].(map[string]any); ok {
		if v, present := meta["toolset_hash"]; present && v != "" {
			t.Errorf("v1 metadata.toolset_hash = %v, want absent or empty", v)
		}
	}
	// v1 rows must also survive the DPO path without error (no pairs → 0).
	dpoPath := filepath.Join(outDir, "gate-v1-dpo.jsonl")
	if _, err := exp.Export(ctx, ExportOptions{Format: FormatDPO, OutputPath: dpoPath}); err != nil {
		t.Fatalf("Export v1 dpo: %v", err)
	}
}

// TestGateShadowOpenAIExportPreservesLastAssistantFidelity pins the openai
// exporter's last-assistant replacement path: when getBestResponse differs
// from the final assistant message's content, the rewritten message keeps the
// v2 fidelity fields (reasoning / tool_calls / toolset_hash).
func TestGateShadowOpenAIExportPreservesLastAssistantFidelity(t *testing.T) {
	store := newGateShadowStore(t)
	ctx := context.Background()
	rec := &ShadowRecord{
		ID:             "rec-v2-openai",
		CreatedAt:      time.Now().UTC(),
		ConversationID: "conv-v2-openai",
		Messages:       gateShadowDecodeMessages(t, gateShadowV2MessagesJSON()),
		StudentModel:   "student-model",
		StudentContent: "done, cleaned /tmp/x",
		TeacherModel:   "teacher-model",
		TeacherContent: "teacher preferred answer",
		QualityScore:   0.9,
		Preference:     PreferenceTeacher,
		Domain:         DomainGeneral,
		TaskType:       TaskTypeToolUse,
		IsHighQuality:  true,
	}
	if err := store.SaveRecord(ctx, rec); err != nil {
		t.Fatalf("SaveRecord: %v", err)
	}
	outDir := t.TempDir()
	path := filepath.Join(outDir, "gate-openai.jsonl")
	exp := newGateExporter(store, outDir)
	res, err := exp.Export(ctx, ExportOptions{Format: FormatOpenAI, OutputPath: path})
	if err != nil {
		t.Fatalf("Export openai: %v", err)
	}
	if res.RecordsExported != 1 {
		t.Fatalf("openai records exported = %d, want 1", res.RecordsExported)
	}
	lines := readExportLines(t, path)
	if len(lines) != 1 {
		t.Fatalf("openai lines = %d, want 1", len(lines))
	}
	var entry map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &entry); err != nil {
		t.Fatalf("decode openai row: %v", err)
	}
	msgs, ok := entry["messages"].([]any)
	if !ok || len(msgs) != 2 {
		t.Fatalf("openai messages = %v, want 2 entries", entry["messages"])
	}
	last, ok := msgs[len(msgs)-1].(map[string]any)
	if !ok {
		t.Fatalf("openai last message is %T, want object", msgs[len(msgs)-1])
	}
	if last["role"] != RoleAssistant {
		t.Errorf("openai last role = %v, want assistant", last["role"])
	}
	if last["content"] != "teacher preferred answer" {
		t.Errorf("openai last content = %v, want teacher preferred answer", last["content"])
	}
	if got, _ := last["reasoning"].(string); got != "think step: list then remove" {
		t.Errorf("openai last reasoning = %v, want preserved fidelity reasoning", last["reasoning"])
	}
	if calls, ok := last["tool_calls"].([]any); !ok || len(calls) != 2 {
		t.Errorf("openai last tool_calls = %v, want preserved structured array of 2", last["tool_calls"])
	}
	if got, _ := last["toolset_hash"].(string); got != gateShadowToolsetHash {
		t.Errorf("openai last toolset_hash = %v, want %q", last["toolset_hash"], gateShadowToolsetHash)
	}
}
