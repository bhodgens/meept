package llm

// 04-cost-usage TEST-GATE T1 (master GC6; branch contract C-D1; plan leaf
// 00T-cost-usage-tests.md).
//
// C-D1: internal/llm/scope.go provides
//
//	type CallScope struct { SessionID, TaskID, GoalID, AgentID string }
//	func WithCallScope(ctx context.Context, s CallScope) context.Context
//	func CallScopeFromContext(ctx context.Context) CallScope
//
// Precedence (leaf 01 contract): explicit call-option scope > ctx scope >
// empty. WithTaskScope/WithAgentScope populate the same scope fields. Every
// recorded llm_calls row carries the resolved attribution; session_id is the
// CANONICAL session id (session-*) and NEVER a conversation id (conv-*):
// unresolvable conv-* ids are left empty.
//
// RED reason: CallScope / WithCallScope / CallScopeFromContext do not exist,
// and Client.Chat ignores a ctx CallScope (chatOptions only reads options).
// GREEN path: helpers exist; buildChatRequest/recordUsageStore resolve option
// fields over ctx CallScope fields; conv-* session ids are dropped.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmoiron/sqlx"
)

// sfCostCallRow is the attribution projection of one llm_calls row.
type sfCostCallRow struct {
	SessionID string `db:"session_id"`
	TaskID    string `db:"task_id"`
	GoalID    string `db:"goal_id"`
	AgentID   string `db:"agent_id"`
}

// sfCostScopedClient wires a real llm.Client to a local mock provider and a
// temp metrics store, returning a sqlx sidecar for raw llm_calls reads.
func sfCostScopedClient(t *testing.T) (*Client, *sqlx.DB) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"id": "chatcmpl-gate-scope", "object": "chat.completion", "model": "test-model",
			"choices": []map[string]any{
				{
					"index":         0,
					"message":       map[string]any{"role": "assistant", "content": "hi"},
					"finish_reason": "stop",
				},
			},
			"usage": map[string]any{
				"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15,
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(srv.Close)

	store, dbPath := newUsageTestStoreAtPath(t, filepath.Join(t.TempDir(), "metrics.db"))
	db := openLLMCallsSidecar(t, dbPath)
	client := NewClient(&ModelConfig{BaseURL: srv.URL, ModelID: "test-model", ProviderID: "prov-x"})
	client.SetUsageStore(store)
	return client, db
}

// sfCostWaitRows polls the sidecar until n llm_calls rows landed.
func sfCostWaitRows(t *testing.T, db *sqlx.DB, n int) []sfCostCallRow {
	t.Helper()
	var rows []sfCostCallRow
	pollUntil(t, func() bool {
		rows = nil
		return db.Select(&rows, `SELECT session_id, task_id, goal_id, agent_id FROM llm_calls`) == nil &&
			len(rows) >= n
	})
	if len(rows) != n {
		t.Fatalf("expected %d llm_calls rows, got %d", n, len(rows))
	}
	return rows
}

// TestGateScope_ContextRoundTrip: WithCallScope stores all four fields and
// CallScopeFromContext returns them; a bare ctx yields the zero CallScope.
func TestGateScope_ContextRoundTrip(t *testing.T) {
	want := CallScope{
		SessionID: "session-abc",
		TaskID:    "task-123",
		GoalID:    "goal-9",
		AgentID:   "coder",
	}
	ctx := WithCallScope(context.Background(), want)
	if got := CallScopeFromContext(ctx); got != want {
		t.Errorf("CallScopeFromContext = %+v, want %+v", got, want)
	}
	if got := CallScopeFromContext(context.Background()); got != (CallScope{}) {
		t.Errorf("CallScopeFromContext(background) = %+v, want zero CallScope", got)
	}
}

// TestGateScope_ClientChatUsesContextScope: a Chat call whose ctx carries a
// CallScope records all four ids in llm_calls.
func TestGateScope_ClientChatUsesContextScope(t *testing.T) {
	client, db := sfCostScopedClient(t)
	ctx := WithCallScope(context.Background(), CallScope{
		SessionID: "session-ctx-1",
		TaskID:    "task-ctx-1",
		GoalID:    "goal-ctx-1",
		AgentID:   "agent-ctx-1",
	})
	if _, err := client.Chat(ctx, []ChatMessage{{Role: RoleUser, Content: "hello"}}); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	rows := sfCostWaitRows(t, db, 1)
	r := rows[0]
	if r.SessionID != "session-ctx-1" || r.TaskID != "task-ctx-1" ||
		r.GoalID != "goal-ctx-1" || r.AgentID != "agent-ctx-1" {
		t.Errorf("llm_calls attribution = %+v, want all four ids from ctx CallScope", r)
	}
}

// TestGateScope_ExplicitOptionPrecedence: explicit WithTaskScope /
// WithAgentScope options win for the fields they set; the ctx CallScope still
// fills the fields the options leave unset (GoalID).
func TestGateScope_ExplicitOptionPrecedence(t *testing.T) {
	client, db := sfCostScopedClient(t)
	ctx := WithCallScope(context.Background(), CallScope{
		SessionID: "session-ctx-2",
		TaskID:    "task-ctx-2",
		GoalID:    "goal-ctx-2",
		AgentID:   "agent-ctx-2",
	})
	_, err := client.Chat(ctx, []ChatMessage{{Role: RoleUser, Content: "hello"}},
		WithTaskScope("task-opt-2", "session-opt-2"),
		WithAgentScope("agent-opt-2"),
	)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	rows := sfCostWaitRows(t, db, 1)
	r := rows[0]
	if r.TaskID != "task-opt-2" {
		t.Errorf("task_id = %q, want explicit option task-opt-2", r.TaskID)
	}
	if r.SessionID != "session-opt-2" {
		t.Errorf("session_id = %q, want explicit option session-opt-2", r.SessionID)
	}
	if r.AgentID != "agent-opt-2" {
		t.Errorf("agent_id = %q, want explicit option agent-opt-2", r.AgentID)
	}
	if r.GoalID != "goal-ctx-2" {
		t.Errorf("goal_id = %q, want ctx-scope fallback goal-ctx-2", r.GoalID)
	}
}

// TestGateScope_CanonicalSessionID: llm_calls.session_id is never a
// conversation id — a conv-* value from ctx scope or from an explicit option
// is resolved to a session-* id or dropped to "".
func TestGateScope_CanonicalSessionID(t *testing.T) {
	client, db := sfCostScopedClient(t)

	// Case 1: ctx scope carries a conv-* id.
	ctx1 := WithCallScope(context.Background(), CallScope{
		SessionID: "conv-abc-123",
		AgentID:   "agent-x",
	})
	if _, err := client.Chat(ctx1, []ChatMessage{{Role: RoleUser, Content: "hello"}}); err != nil {
		t.Fatalf("Chat (ctx conv id): %v", err)
	}

	// Case 2: explicit option carries a conv-* id.
	ctx2 := WithCallScope(context.Background(), CallScope{SessionID: "session-ok-1"})
	if _, err := client.Chat(ctx2, []ChatMessage{{Role: RoleUser, Content: "hello"}},
		WithTaskScope("task-x", "conv-def-456")); err != nil {
		t.Fatalf("Chat (option conv id): %v", err)
	}

	rows := sfCostWaitRows(t, db, 2)
	for i, r := range rows {
		if strings.HasPrefix(r.SessionID, "conv-") {
			t.Errorf("row %d recorded conversation id %q as llm_calls.session_id; contract requires canonical session-* or empty",
				i, r.SessionID)
		}
	}
}
