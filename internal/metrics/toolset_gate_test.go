package metrics

// 03-reasoning-training TEST-GATE T3 (master GC5; branch contract C-C3;
// plan leaf 00T-reasoning-training-tests.md).
//
// C-C3: metrics.db gains
//   CREATE TABLE tool_schema_blobs (hash TEXT PRIMARY KEY, json BLOB NOT NULL,
//     tool_count INTEGER NOT NULL, created_at TEXT NOT NULL)
//   llm_calls: ADD COLUMN toolset_hash TEXT NOT NULL DEFAULT ''
//              ADD COLUMN tool_count INTEGER NOT NULL DEFAULT 0
// Canonical hash = sha256 hex of json.Marshal(tools) over the exact
// []llm.ToolDefinition slice passed to llm.WithTools (ordered slice, not
// re-sorted). Empty/nil tools => hash "" and count 0, no blob.
// Store read surface (leaf T1 names): UpsertToolSchemaBlob (INSERT OR
// IGNORE, idempotent) / GetToolSchemaBlob returning {hash, json,
// tool_count, created_at}. RPC metrics.toolset.get {hash} ->
// {hash, json, tool_count}; HTTP GET /api/v1/metrics/toolsets/{hash}.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func newGateToolsetStore(t *testing.T) *Store {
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

// gateToolDefinition mirrors llm.ToolDefinition's JSON shape (internal/metrics
// cannot import internal/llm: llm imports metrics). json.Marshal of the same
// values yields the exact bytes hashed by the production hash rule.
type gateToolDefinition struct {
	Type     string          `json:"type"`
	Function gateFunctionDef `json:"function"`
}

type gateFunctionDef struct {
	Name        string             `json:"name"`
	Description string             `json:"description"`
	Parameters  gateFunctionParams `json:"parameters"`
}

type gateFunctionParams struct {
	Type       string                       `json:"type"`
	Properties map[string]gateParameterProp `json:"properties"`
	Required   []string                     `json:"required,omitempty"`
}

type gateParameterProp struct {
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
}

func gateToolsetFixture() []gateToolDefinition {
	return []gateToolDefinition{
		{
			Type: "function",
			Function: gateFunctionDef{
				Name:        "shell",
				Description: "run a command",
				Parameters: gateFunctionParams{
					Type: "object",
					Properties: map[string]gateParameterProp{
						"command": {Type: "string", Description: "command line"},
					},
					Required: []string{"command"},
				},
			},
		},
		{
			Type: "function",
			Function: gateFunctionDef{
				Name:        "read_file",
				Description: "read a file",
				Parameters: gateFunctionParams{
					Type: "object",
					Properties: map[string]gateParameterProp{
						"path": {Type: "string", Description: "file path"},
					},
					Required: []string{"path"},
				},
			},
		},
	}
}

func gateToolsetHash(t *testing.T, tools []gateToolDefinition) (string, []byte) {
	t.Helper()
	raw, err := json.Marshal(tools)
	if err != nil {
		t.Fatalf("marshal tools: %v", err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), raw
}

type gateColumnInfo struct {
	notNull int
	dflt    string
	pk      int
}

func gateTableColumns(t *testing.T, store *Store, table string) map[string]gateColumnInfo {
	t.Helper()
	rows, err := store.DB().Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		t.Fatalf("PRAGMA table_info(%s): %v", table, err)
	}
	defer rows.Close()
	out := map[string]gateColumnInfo{}
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dflt *string
		if scanErr := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); scanErr != nil {
			t.Fatalf("scan table_info(%s): %v", table, scanErr)
		}
		info := gateColumnInfo{notNull: notNull, pk: pk}
		if dflt != nil {
			info.dflt = *dflt
		}
		out[name] = info
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("table_info(%s) rows: %v", table, err)
	}
	return out
}

// TestGateToolsetSchema pins the C-C3 schema: tool_schema_blobs table with
// hash PK + json/tool_count/created_at, and llm_calls additive
// toolset_hash/tool_count columns with the NOT NULL DEFAULT shapes.
func TestGateToolsetSchema(t *testing.T) {
	store := newGateToolsetStore(t)

	blobCols := gateTableColumns(t, store, "tool_schema_blobs")
	if len(blobCols) == 0 {
		t.Fatalf("RED: tool_schema_blobs table missing (C-C3)")
	}
	for _, name := range []string{"hash", "json", "tool_count", "created_at"} {
		if _, ok := blobCols[name]; !ok {
			t.Errorf("tool_schema_blobs missing column %q (have %v)", name, blobCols)
		}
	}
	if hashCol, ok := blobCols["hash"]; ok && hashCol.pk != 1 {
		t.Errorf("tool_schema_blobs.hash pk = %d, want 1 (TEXT PRIMARY KEY)", hashCol.pk)
	}

	callCols := gateTableColumns(t, store, "llm_calls")
	tsHash, ok := callCols["toolset_hash"]
	if !ok {
		t.Fatalf("RED: llm_calls missing column toolset_hash (C-C3)")
	}
	if tsHash.notNull != 1 {
		t.Errorf("llm_calls.toolset_hash NOT NULL = %d, want 1", tsHash.notNull)
	}
	if tsHash.dflt != "''" {
		t.Errorf("llm_calls.toolset_hash default = %q, want ''", tsHash.dflt)
	}
	tsCount, ok := callCols["tool_count"]
	if !ok {
		t.Fatalf("RED: llm_calls missing column tool_count (C-C3)")
	}
	if tsCount.notNull != 1 {
		t.Errorf("llm_calls.tool_count NOT NULL = %d, want 1", tsCount.notNull)
	}
	if tsCount.dflt != "0" {
		t.Errorf("llm_calls.tool_count default = %q, want 0", tsCount.dflt)
	}
}

// TestGateToolsetHashRule pins the canonical hash + blob upsert/get: hash =
// sha256 hex over json.Marshal of the exact tools slice (deterministic,
// order-sensitive), upsert is idempotent (INSERT OR IGNORE, first write
// wins), and Get returns json + count.
func TestGateToolsetHashRule(t *testing.T) {
	store := newGateToolsetStore(t)

	tools := gateToolsetFixture()
	hash, raw := gateToolsetHash(t, tools)

	// Deterministic: identical tool set marshals to the same hash bytes.
	againHash, _ := gateToolsetHash(t, gateToolsetFixture())
	if againHash != hash {
		t.Fatalf("toolset hash not deterministic: %s vs %s", hash, againHash)
	}
	if len(hash) != 64 {
		t.Fatalf("toolset hash length = %d, want 64 (sha256 hex)", len(hash))
	}

	if err := store.UpsertToolSchemaBlob(hash, raw, len(tools)); err != nil {
		t.Fatalf("UpsertToolSchemaBlob: %v", err)
	}
	// Idempotent re-upsert with a different count: INSERT OR IGNORE keeps
	// the first row (no duplicate, count unchanged).
	if err := store.UpsertToolSchemaBlob(hash, raw, 999); err != nil {
		t.Fatalf("second UpsertToolSchemaBlob: %v", err)
	}
	var n int
	if err := store.DB().QueryRow("SELECT COUNT(*) FROM tool_schema_blobs WHERE hash = ?", hash).Scan(&n); err != nil {
		t.Fatalf("count blobs: %v", err)
	}
	if n != 1 {
		t.Errorf("tool_schema_blobs rows for hash = %d, want 1 (idempotent upsert)", n)
	}

	blob, err := store.GetToolSchemaBlob(hash)
	if err != nil {
		t.Fatalf("GetToolSchemaBlob: %v", err)
	}
	if blob == nil {
		t.Fatalf("RED: GetToolSchemaBlob(%s) returned nil after upsert", hash)
	}
	if blob.Hash != hash {
		t.Errorf("blob.Hash = %q, want %q", blob.Hash, hash)
	}
	if !bytes.Equal([]byte(blob.JSON), raw) {
		t.Errorf("blob.JSON = %s, want %s", blob.JSON, raw)
	}
	if blob.ToolCount != len(tools) {
		t.Errorf("blob.ToolCount = %d, want %d (first upsert wins)", blob.ToolCount, len(tools))
	}
	if blob.CreatedAt == "" {
		t.Errorf("blob.CreatedAt empty; created_at TEXT NOT NULL must be stamped")
	}

	// Order sensitivity: the hash is over the slice AS SENT (no re-sort).
	reordered := []gateToolDefinition{tools[1], tools[0]}
	reorderedHash, reorderedRaw := gateToolsetHash(t, reordered)
	if reorderedHash == hash {
		t.Errorf("reordered tool slice produced the same hash %s; hash must be over the slice as sent", hash)
	}
	if err := store.UpsertToolSchemaBlob(reorderedHash, reorderedRaw, len(reordered)); err != nil {
		t.Fatalf("UpsertToolSchemaBlob reordered: %v", err)
	}

	// Unknown hash: no blob, no error (read API maps it to 404).
	missing, err := store.GetToolSchemaBlob("ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff")
	if err != nil {
		t.Errorf("GetToolSchemaBlob(unknown) error = %v, want nil", err)
	}
	if missing != nil {
		t.Errorf("GetToolSchemaBlob(unknown) = %+v, want nil", missing)
	}
}

// TestGateToolsetLLMCallColumns pins the llm_calls write path: RecordLLMCall
// stores ToolsetHash/ToolCount on the row; a no-tool call stores ”/0.
func TestGateToolsetLLMCallColumns(t *testing.T) {
	store := newGateToolsetStore(t)
	tools := gateToolsetFixture()
	hash, raw := gateToolsetHash(t, tools)
	if err := store.UpsertToolSchemaBlob(hash, raw, len(tools)); err != nil {
		t.Fatalf("UpsertToolSchemaBlob: %v", err)
	}

	store.RecordLLMCall(LLMCallRecord{
		Timestamp:   time.Now().UTC(),
		Provider:    "gate-provider",
		ModelID:     "gate-model",
		AgentID:     "gate-agent",
		SessionID:   "session-gate-toolset",
		TokensSent:  10,
		TokensRecv:  5,
		ToolsetHash: hash,
		ToolCount:   len(tools),
	})

	var gotHash string
	var gotCount int
	if err := store.DB().QueryRow(
		`SELECT toolset_hash, tool_count FROM llm_calls WHERE session_id = ? ORDER BY id DESC LIMIT 1`,
		"session-gate-toolset",
	).Scan(&gotHash, &gotCount); err != nil {
		t.Fatalf("SELECT llm_calls toolset columns: %v", err)
	}
	if gotHash != hash {
		t.Errorf("llm_calls.toolset_hash = %q, want %q", gotHash, hash)
	}
	if gotCount != len(tools) {
		t.Errorf("llm_calls.tool_count = %d, want %d", gotCount, len(tools))
	}

	// Warning-zone / no-tool call: empty hash, zero count.
	store.RecordLLMCall(LLMCallRecord{
		Timestamp: time.Now().UTC(),
		Provider:  "gate-provider",
		ModelID:   "gate-model",
		SessionID: "session-gate-notools",
	})
	if err := store.DB().QueryRow(
		`SELECT toolset_hash, tool_count FROM llm_calls WHERE session_id = ? ORDER BY id DESC LIMIT 1`,
		"session-gate-notools",
	).Scan(&gotHash, &gotCount); err != nil {
		t.Fatalf("SELECT no-tool llm_calls row: %v", err)
	}
	if gotHash != "" || gotCount != 0 {
		t.Errorf("no-tool llm_calls toolset = (%q, %d), want (\"\", 0)", gotHash, gotCount)
	}
}

// TestGateToolsetRPCShape pins the read API wire shape: the blob returned
// by GetToolSchemaBlob marshals with exactly the RPC keys {hash, json,
// tool_count} (plus optional created_at) and carries the stored schema JSON
// ver-batim.
func TestGateToolsetRPCShape(t *testing.T) {
	store := newGateToolsetStore(t)
	tools := gateToolsetFixture()
	hash, raw := gateToolsetHash(t, tools)
	if err := store.UpsertToolSchemaBlob(hash, raw, len(tools)); err != nil {
		t.Fatalf("UpsertToolSchemaBlob: %v", err)
	}
	blob, err := store.GetToolSchemaBlob(hash)
	if err != nil || blob == nil {
		t.Fatalf("GetToolSchemaBlob: %v (blob=%v)", err, blob)
	}
	encoded, err := json.Marshal(blob)
	if err != nil {
		t.Fatalf("marshal blob wire shape: %v", err)
	}
	var wire map[string]any
	if err := json.Unmarshal(encoded, &wire); err != nil {
		t.Fatalf("decode blob wire shape: %v", err)
	}
	for _, key := range []string{"hash", "json", "tool_count"} {
		if _, ok := wire[key]; !ok {
			t.Errorf("metrics.toolset.get wire shape missing key %q: %s", key, encoded)
		}
	}
	if wire["hash"] != hash {
		t.Errorf("wire hash = %v, want %q", wire["hash"], hash)
	}
	if tc, _ := wire["tool_count"].(float64); int(tc) != len(tools) {
		t.Errorf("wire tool_count = %v, want %d", wire["tool_count"], len(tools))
	}
	// The json field must carry the stored schema JSON verbatim (either as
	// an embedded JSON value or as the JSON text string).
	rawWire, err := json.Marshal(wire["json"])
	if err != nil {
		t.Fatalf("marshal wire json field: %v", err)
	}
	var wireVal any
	if err := json.Unmarshal(rawWire, &wireVal); err != nil {
		t.Fatalf("decode wire json field: %v", err)
	}
	var wantVal any
	if err := json.Unmarshal(raw, &wantVal); err != nil {
		t.Fatalf("decode stored schema JSON: %v", err)
	}
	// Embedded JSON value (json.RawMessage) OR text string carrying the raw JSON.
	if s, isString := wireVal.(string); isString {
		var inner any
		if err := json.Unmarshal([]byte(s), &inner); err != nil {
			t.Fatalf("wire json string is not valid JSON: %v (%q)", err, s)
		}
		wireVal = inner
	}
	wantJSON, _ := json.Marshal(wantVal)
	gotJSON, _ := json.Marshal(wireVal)
	if !bytes.Equal(wantJSON, gotJSON) {
		t.Errorf("wire json = %s, want %s", gotJSON, wantJSON)
	}
}
