package agent

// 04-cost-usage TEST-GATE T2 (master GC6; branch contract C-D1; plan leaf
// 00T-cost-usage-tests.md).
//
// Auxiliary callers (memory consolidation / distill / bridges, title gen,
// compression, vision) must attribute their LLM calls: when the caller's ctx
// carries an llm.CallScope, the resulting llm_calls row carries its session
// and agent ids (never empty).
//
// RED reason: llm.CallScope/WithCallScope do not exist and the client ignores
// ctx scope; auxiliary callers that forward ctx record unscoped rows.
// GREEN path: CallScope helpers exist; the bridge generator (a memory
// auxiliary caller that forwards ctx to llm.Chat) stamps scope into llm_calls.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/memory"
	appmetrics "github.com/bhodgens/meept/internal/metrics"
	"github.com/jmoiron/sqlx"
)

// sfCostAuxCallRow is the attribution projection of one llm_calls row.
type sfCostAuxCallRow struct {
	SessionID string `db:"session_id"`
	AgentID   string `db:"agent_id"`
}

// TestGateAuxScope_BridgeCallerAttributed drives the memory bridge generator
// (llm.Chatter + ctx) and asserts the recorded llm_calls row carries the
// CallScope session/agent ids from the originating ctx.
func TestGateAuxScope_BridgeCallerAttributed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"id": "chatcmpl-gate-aux", "object": "chat.completion", "model": "aux-model",
			"choices": []map[string]any{
				{
					"index":         0,
					"message":       map[string]any{"role": "assistant", "content": "[]"},
					"finish_reason": "stop",
				},
			},
			"usage": map[string]any{
				"prompt_tokens": 20, "completion_tokens": 4, "total_tokens": 24,
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(srv.Close)

	dbPath := filepath.Join(t.TempDir(), "metrics.db")
	store, err := appmetrics.NewStore(&appmetrics.StoreConfig{
		DatabasePath:  dbPath,
		FlushInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("metrics store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	db, err := sqlx.Connect("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sidecar: %v", err)
	}
	if _, err := db.Exec("PRAGMA busy_timeout=5000"); err != nil {
		t.Fatalf("sidecar busy_timeout: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	client := llm.NewClient(&llm.ModelConfig{
		BaseURL:    srv.URL,
		ModelID:    "aux-model",
		ProviderID: "prov-aux",
	})
	client.SetUsageStore(store)

	gen := memory.NewBridgeGenerator(client)
	ctx := llm.WithCallScope(context.Background(), llm.CallScope{
		SessionID: "session-aux-1",
		AgentID:   "memory-consolidator",
	})
	if _, err := gen.GenerateBridgeFacts(ctx, "Acme", []memory.Memory{
		{ID: "m1", Content: "Acme shipped the bridge feature"},
	}); err != nil {
		t.Fatalf("GenerateBridgeFacts: %v", err)
	}

	var rows []sfCostAuxCallRow
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rows = nil
		if err := db.Select(&rows, `SELECT session_id, agent_id FROM llm_calls`); err == nil && len(rows) == 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 llm_calls row from auxiliary bridge call, got %d", len(rows))
	}
	if rows[0].SessionID != "session-aux-1" {
		t.Errorf("auxiliary call session_id = %q, want session-aux-1 (ctx CallScope)", rows[0].SessionID)
	}
	if rows[0].AgentID != "memory-consolidator" {
		t.Errorf("auxiliary call agent_id = %q, want memory-consolidator (ctx CallScope)", rows[0].AgentID)
	}
}
