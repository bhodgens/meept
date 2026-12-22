package llm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

// Issue #254 pins (mission-control-foundation leaf 02 parity): the
// Anthropic and Codex recordUsageStore twins must carry CostUSD / TaskID /
// GoalID the same way Client.recordUsageStore does. Pre-fix, llm_calls rows
// for Anthropic/Codex-served calls had cost_usd=0 / task_id='' / goal_id='',
// so CostRollup / CostByGoal / CostByTask undercounted every call those
// clients served.

// anthropicGoalCostBody is a minimal Anthropic messages response with
// per-million-priced usage (100 in / 50 out).
const anthropicGoalCostBody = `{"id":"m_goalcost","type":"message","role":"assistant","model":"claude-test","stop_reason":"end_turn","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":100,"output_tokens":50}}`

// anthropicCostWant computes the CostUSD the Chat path must stamp from the
// pinned price fields (same arithmetic as anthropic.go's success sites).
func anthropicCostWant(inCost, outCost float64) float64 {
	return float64(100)*inCost/1_000_000 + float64(50)*outCost/1_000_000
}

// TestAnthropicClient_UsageStoreCarriesCostTaskGoal drives the REAL
// recordUsageStore path (Chat -> async record -> metrics.db) and verifies
// the llm_calls row carries non-zero cost_usd, the WithTaskScope task id,
// and the goal id resolved through the SetGoalResolver seam.
func TestAnthropicClient_UsageStoreCarriesCostTaskGoal(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(anthropicGoalCostBody))
	}))
	defer server.Close()

	store, dbPath := newUsageTestStoreAtPath(t, filepath.Join(t.TempDir(), "metrics.db"))
	db := openLLMCallsSidecar(t, dbPath)
	cfg := &ModelConfig{
		ProviderID:           "anthropic",
		ModelID:              "claude-test",
		BaseURL:              server.URL,
		APIKey:               "test-key",
		MaxTokens:            128,
		CostPerMillionInput:  3.0,
		CostPerMillionOutput: 15.0,
	}
	c := NewAnthropicClient(cfg)
	c.SetUsageStore(store)
	resolved := make(chan string, 1)
	c.SetGoalResolver(func(taskID string) string {
		resolved <- taskID
		return "goal-42"
	})

	_, err := c.Chat(context.Background(),
		[]ChatMessage{{Role: RoleUser, Content: "hello"}},
		WithTaskScope("task-254", "sess-goalcost"))
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}

	var rows []struct {
		CostUSD float64 `db:"cost_usd"`
		TaskID  string  `db:"task_id"`
		GoalID  string  `db:"goal_id"`
	}
	pollUntil(t, func() bool {
		return db.Select(&rows, `SELECT cost_usd, task_id, goal_id FROM llm_calls`) == nil &&
			len(rows) == 1
	})
	if len(rows) != 1 {
		t.Fatalf("expected 1 llm_calls row, got %d", len(rows))
	}
	want := anthropicCostWant(3.0, 15.0)
	if rows[0].CostUSD <= 0 {
		t.Errorf("CostUSD = %v, want non-zero (priced from the effective config)", rows[0].CostUSD)
	}
	if diff := rows[0].CostUSD - want; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("CostUSD = %v, want %v (100 in @3.0 + 50 out @15.0 per million)", rows[0].CostUSD, want)
	}
	if rows[0].TaskID != "task-254" {
		t.Errorf("TaskID = %q, want task-254 (WithTaskScope verbatim)", rows[0].TaskID)
	}
	if rows[0].GoalID != "goal-42" {
		t.Errorf("GoalID = %q, want goal-42 (resolved via SetGoalResolver)", rows[0].GoalID)
	}
	select {
	case got := <-resolved:
		if got != "task-254" {
			t.Errorf("resolver received taskID %q, want task-254", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("goal resolver never called")
	}
}

// TestAnthropicClient_UsageStoreNoResolverGoalEmpty pins the nil-resolver
// posture: without SetGoalResolver the goal_id column stays "" (byte-
// identical to the pre-leaf posture) while cost/task attribution still land.
func TestAnthropicClient_UsageStoreNoResolverGoalEmpty(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(anthropicGoalCostBody))
	}))
	defer server.Close()

	store, dbPath := newUsageTestStoreAtPath(t, filepath.Join(t.TempDir(), "metrics.db"))
	db := openLLMCallsSidecar(t, dbPath)
	cfg := &ModelConfig{
		ProviderID: "anthropic",
		ModelID:    "claude-test",
		BaseURL:    server.URL,
		APIKey:     "test-key",
		MaxTokens:  128,
	}
	c := NewAnthropicClient(cfg)
	c.SetUsageStore(store)

	_, err := c.Chat(context.Background(),
		[]ChatMessage{{Role: RoleUser, Content: "hello"}},
		WithTaskScope("task-255", "sess-goalcost-none"))
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}

	var rows []struct {
		CostUSD float64 `db:"cost_usd"`
		TaskID  string  `db:"task_id"`
		GoalID  string  `db:"goal_id"`
	}
	pollUntil(t, func() bool {
		return db.Select(&rows, `SELECT cost_usd, task_id, goal_id FROM llm_calls`) == nil &&
			len(rows) == 1
	})
	if len(rows) != 1 {
		t.Fatalf("expected 1 llm_calls row, got %d", len(rows))
	}
	if rows[0].GoalID != "" {
		t.Errorf("GoalID = %q, want \"\" with no resolver attached", rows[0].GoalID)
	}
	if rows[0].TaskID != "task-255" {
		t.Errorf("TaskID = %q, want task-255", rows[0].TaskID)
	}
}

// TestCodexClient_UsageStoreCarriesCostTaskGoal drives the Codex twin
// through the REAL recordUsageStore path (Responses JSON, non-streaming
// Chat) and verifies cost_usd / task_id / goal_id land in the llm_calls row.
func TestCodexClient_UsageStoreCarriesCostTaskGoal(t *testing.T) {
	body := `{"output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":100,"output_tokens":50}}`
	srv, _ := newCodexTestServer(t, codexResponder{status: 200, body: body})

	store, dbPath := newUsageTestStoreAtPath(t, filepath.Join(t.TempDir(), "metrics.db"))
	db := openLLMCallsSidecar(t, dbPath)
	cfg := &ModelConfig{
		BaseURL:              srv.URL,
		ModelID:              "gpt-5.1-codex",
		ProviderID:           "openai-codex",
		CostPerMillionInput:  2.0,
		CostPerMillionOutput: 10.0,
	}
	c := NewCodexClient(cfg)
	c.SetUsageStore(store)
	resolved := make(chan string, 1)
	c.SetGoalResolver(func(taskID string) string {
		resolved <- taskID
		return "goal-cx-7"
	})

	_, err := c.Chat(context.Background(),
		[]ChatMessage{{Role: RoleUser, Content: "x"}},
		WithTaskScope("task-256", "sess-codex-goalcost"))
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}

	var rows []struct {
		CostUSD float64 `db:"cost_usd"`
		TaskID  string  `db:"task_id"`
		GoalID  string  `db:"goal_id"`
	}
	pollUntil(t, func() bool {
		return db.Select(&rows, `SELECT cost_usd, task_id, goal_id FROM llm_calls`) == nil &&
			len(rows) == 1
	})
	if len(rows) != 1 {
		t.Fatalf("expected 1 llm_calls row, got %d", len(rows))
	}
	want := float64(100)*2.0/1_000_000 + float64(50)*10.0/1_000_000
	if rows[0].CostUSD <= 0 {
		t.Errorf("CostUSD = %v, want non-zero (priced from the effective config)", rows[0].CostUSD)
	}
	if diff := rows[0].CostUSD - want; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("CostUSD = %v, want %v (100 in @2.0 + 50 out @10.0 per million)", rows[0].CostUSD, want)
	}
	if rows[0].TaskID != "task-256" {
		t.Errorf("TaskID = %q, want task-256 (WithTaskScope verbatim)", rows[0].TaskID)
	}
	if rows[0].GoalID != "goal-cx-7" {
		t.Errorf("GoalID = %q, want goal-cx-7 (resolved via SetGoalResolver)", rows[0].GoalID)
	}
	select {
	case got := <-resolved:
		if got != "task-256" {
			t.Errorf("resolver received taskID %q, want task-256", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("goal resolver never called")
	}
}

// TestClientSetGoalResolver_NilGuards pins the seam's attach-only nil
// contract on the embedded seam shared by all three client classes: nil
// receiver-safe setter, nil fn ignored, resolve with empty taskID is "".
func TestClientSetGoalResolver_NilGuards(t *testing.T) {
	var seam *goalResolverSeam
	// nil receiver must not panic.
	seam.setGoalResolver(func(string) string { return "g" })
	if seam.resolveGoalID("t") != "" {
		t.Fatal("nil seam resolveGoalID must return \"\"")
	}

	var live goalResolverSeam
	live.setGoalResolver(nil) // nil fn ignored
	if live.resolveGoalID("t") != "" {
		t.Fatal("nil fn must leave the resolver unset")
	}
	live.setGoalResolver(func(taskID string) string {
		if taskID == "" {
			t.Fatal("resolver must not be called with an empty taskID")
		}
		return "g-1"
	})
	if got := live.resolveGoalID(""); got != "" {
		t.Fatalf("resolveGoalID(\"\") = %q, want \"\"", got)
	}
	if got := live.resolveGoalID("t1"); got != "g-1" {
		t.Fatalf("resolveGoalID(t1) = %q, want g-1", got)
	}
	// Cached positive: second hit served from the cache (resolver swapped
	// underneath must not change the answer).
	live.setGoalResolver(func(string) string { return "g-2" })
	if got := live.resolveGoalID("t1"); got != "g-1" {
		t.Fatalf("cached positive changed after re-set: %q, want g-1", got)
	}
}
