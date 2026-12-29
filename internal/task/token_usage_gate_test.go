package task

// 04-cost-usage TEST-GATE T3 (master GC6; branch contract C-D2; plan leaf
// 00T-cost-usage-tests.md, leaf 02).
//
// C-D2: the step-job completion envelope carries
//
//	token_usage: {input_tokens,output_tokens,cached_tokens,reasoning_tokens int64, cost_usd float64}
//
// On step completion the usage is added to task_steps.token_usage AND
// tasks.token_usage via the existing AddTokenUsage semantics, in one
// transaction, exactly once: re-completing the same step is a no-op
// (idempotent by step completion state / already-recorded step usage).
//
// Pinned task-package API (gate binding rule — whatever the gate references is
// the contract):
//
//	type TokenUsage struct { InputTokens, OutputTokens, CachedTokens, ReasoningTokens int64; CostUSD float64 }
//	func (s *Store) ApplyStepTokenUsage(stepID string, usage TokenUsage) error
//
// RED reason: task.TokenUsage and (*Store).ApplyStepTokenUsage do not exist.
// GREEN path: type decodes the contract JSON; the helper updates step + task
// in one tx guarded against double-add.

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

// sfCostTaskStores builds a task store + its shared-db step store.
func sfCostTaskStores(t *testing.T) (*Store, *StepStore) {
	t.Helper()
	store, err := NewStore(filepath.Join(t.TempDir(), "tasks.db"), nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, store.StepStore()
}

// TestGateTokenUsage_EnvelopeShape: the contract type decodes the step-job
// envelope token_usage JSON object with the exact five keys.
func TestGateTokenUsage_EnvelopeShape(t *testing.T) {
	raw := []byte(`{"token_usage":{"input_tokens":1200,"output_tokens":300,"cached_tokens":40,"reasoning_tokens":25,"cost_usd":0.0123}}`)
	var env struct {
		TokenUsage TokenUsage `json:"token_usage"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal envelope token_usage: %v", err)
	}
	got := env.TokenUsage
	if got.InputTokens != 1200 || got.OutputTokens != 300 ||
		got.CachedTokens != 40 || got.ReasoningTokens != 25 || got.CostUSD != 0.0123 {
		t.Errorf("decoded TokenUsage = %+v, want input=1200 output=300 cached=40 reasoning=25 cost=0.0123", got)
	}

	// Wire keys must round-trip exactly (contract JSON names).
	out, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal TokenUsage: %v", err)
	}
	var keys map[string]any
	if err := json.Unmarshal(out, &keys); err != nil {
		t.Fatalf("unmarshal marshaled keys: %v", err)
	}
	for _, k := range []string{"input_tokens", "output_tokens", "cached_tokens", "reasoning_tokens", "cost_usd"} {
		if _, ok := keys[k]; !ok {
			t.Errorf("TokenUsage JSON missing key %q (got %v)", k, keys)
		}
	}
}

// TestGateTokenUsage_ApplyOnce: applying a completed step's envelope usage
// updates step + task once; a repeated apply (retry) does not double-add.
// cached/reasoning are 0 so the stored integer total is unambiguous
// (input + output = 1500).
func TestGateTokenUsage_ApplyOnce(t *testing.T) {
	store, stepStore := sfCostTaskStores(t)

	task := NewTask("token usage task", "gate fixture")
	task.State = StateExecuting
	if err := store.Create(task); err != nil {
		t.Fatalf("create task: %v", err)
	}
	step := NewTaskStep(task.ID, "complete with usage", 1)
	step.State = StepCompleted
	if err := stepStore.Create(step); err != nil {
		t.Fatalf("create step: %v", err)
	}

	usage := TokenUsage{InputTokens: 1200, OutputTokens: 300, CostUSD: 0.0123}
	if err := store.ApplyStepTokenUsage(step.ID, usage); err != nil {
		t.Fatalf("ApplyStepTokenUsage: %v", err)
	}

	gotStep, err := stepStore.GetByID(step.ID)
	if err != nil {
		t.Fatalf("get step: %v", err)
	}
	gotTask, err := store.GetByID(task.ID)
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if gotStep.TokenUsage != 1500 {
		t.Errorf("step token_usage = %d, want 1500 (input+output once)", gotStep.TokenUsage)
	}
	if gotTask.TokenUsage != 1500 {
		t.Errorf("task token_usage = %d, want 1500 (input+output once)", gotTask.TokenUsage)
	}

	// Retry / duplicate completion: same step, same envelope => no double-add.
	if err := store.ApplyStepTokenUsage(step.ID, usage); err != nil {
		t.Fatalf("ApplyStepTokenUsage (retry): %v", err)
	}
	gotStep2, err := stepStore.GetByID(step.ID)
	if err != nil {
		t.Fatalf("get step after retry: %v", err)
	}
	gotTask2, err := store.GetByID(task.ID)
	if err != nil {
		t.Fatalf("get task after retry: %v", err)
	}
	if gotStep2.TokenUsage != 1500 {
		t.Errorf("step token_usage after retry = %d, want 1500 (idempotent)", gotStep2.TokenUsage)
	}
	if gotTask2.TokenUsage != 1500 {
		t.Errorf("task token_usage after retry = %d, want 1500 (idempotent)", gotTask2.TokenUsage)
	}
}
