package task

// Issue #492: structured task/step token_usage JSON persistence pins.
//
// ApplyStepTokenUsage persists the full TokenUsage breakdown (input,
// output, cached, reasoning, cost) as token_usage_json on the step and
// accumulates every numeric field into the parent task's token_usage_json
// in the same transaction, beside the existing integer-usage totals.
// Idempotent retries (same or different payload) leave both the integer
// totals and the JSON unchanged.

import (
	"database/sql"
	"encoding/json"
	"math"
	"path/filepath"
	"testing"
)

func sfUsageJSONStores(t *testing.T) (*Store, *StepStore) {
	t.Helper()
	store, err := NewStore(filepath.Join(t.TempDir(), "tasks.db"), nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	return store, store.StepStore()
}

func sfParseStepUsageJSON(t *testing.T, raw string) TokenUsage {
	t.Helper()
	u, err := ParseTokenUsageJSON(raw)
	if err != nil {
		t.Fatalf("ParseTokenUsageJSON(%q): %v", raw, err)
	}
	return u
}

func pfUsageAlmostEqual(a, b TokenUsage) bool {
	return a.InputTokens == b.InputTokens &&
		a.OutputTokens == b.OutputTokens &&
		a.CachedTokens == b.CachedTokens &&
		a.ReasoningTokens == b.ReasoningTokens &&
		math.Abs(a.CostUSD-b.CostUSD) < 1e-9
}

func TestApplyStepTokenUsage_PersistsStepJSON(t *testing.T) {
	store, stepStore := sfUsageJSONStores(t)

	task := NewTask("usage json roundtrip", "t492")
	task.State = StateExecuting
	if err := store.Create(task); err != nil {
		t.Fatalf("create task: %v", err)
	}
	step := NewTaskStep(task.ID, "step with usage", 1)
	step.State = StepCompleted
	if err := stepStore.Create(step); err != nil {
		t.Fatalf("create step: %v", err)
	}

	want := TokenUsage{
		InputTokens:     1200,
		OutputTokens:    300,
		CachedTokens:    40,
		ReasoningTokens: 25,
		CostUSD:         0.0123,
	}
	if err := store.ApplyStepTokenUsage(step.ID, want); err != nil {
		t.Fatalf("ApplyStepTokenUsage: %v", err)
	}

	gotStep, err := stepStore.GetByID(step.ID)
	if err != nil {
		t.Fatalf("get step: %v", err)
	}
	if gotStep.TokenUsage != 1500 {
		t.Errorf("step token_usage = %d, want 1500", gotStep.TokenUsage)
	}
	if gotStep.TokenUsageJSON == "" {
		t.Fatal("step token_usage_json is empty after apply")
	}
	gotStepUsage := sfParseStepUsageJSON(t, gotStep.TokenUsageJSON)
	if !pfUsageAlmostEqual(gotStepUsage, want) {
		t.Errorf("step token_usage_json = %+v, want %+v", gotStepUsage, want)
	}

	// Raw JSON carries the exact five contract keys.
	var keys map[string]any
	if err := json.Unmarshal([]byte(gotStep.TokenUsageJSON), &keys); err != nil {
		t.Fatalf("unmarshal step token_usage_json: %v", err)
	}
	for _, k := range []string{"input_tokens", "output_tokens", "cached_tokens", "reasoning_tokens", "cost_usd"} {
		if _, ok := keys[k]; !ok {
			t.Errorf("step token_usage_json missing key %q (got %v)", k, keys)
		}
	}

	gotTask, err := store.GetByID(task.ID)
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if gotTask.TokenUsageJSON == "" {
		t.Fatal("task token_usage_json is empty after apply")
	}
	gotTaskUsage := sfParseStepUsageJSON(t, gotTask.TokenUsageJSON)
	if !pfUsageAlmostEqual(gotTaskUsage, want) {
		t.Errorf("task token_usage_json = %+v, want %+v", gotTaskUsage, want)
	}
}

func TestApplyStepTokenUsage_MultiStepTaskSumsBreakdown(t *testing.T) {
	store, stepStore := sfUsageJSONStores(t)

	task := NewTask("usage json multi-step sum", "t492")
	task.State = StateExecuting
	if err := store.Create(task); err != nil {
		t.Fatalf("create task: %v", err)
	}

	usages := []TokenUsage{
		{InputTokens: 100, OutputTokens: 20, CachedTokens: 10, ReasoningTokens: 5, CostUSD: 0.001},
		{InputTokens: 250, OutputTokens: 60, CachedTokens: 30, ReasoningTokens: 15, CostUSD: 0.004},
	}
	for i, u := range usages {
		step := NewTaskStep(task.ID, "step", i)
		step.State = StepCompleted
		if err := stepStore.Create(step); err != nil {
			t.Fatalf("create step %d: %v", i, err)
		}
		if err := store.ApplyStepTokenUsage(step.ID, u); err != nil {
			t.Fatalf("apply step %d: %v", i, err)
		}
	}

	gotTask, err := store.GetByID(task.ID)
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if gotTask.TokenUsage != 430 {
		t.Errorf("task token_usage = %d, want 430 (350+80)", gotTask.TokenUsage)
	}
	want := TokenUsage{
		InputTokens:     350,
		OutputTokens:    80,
		CachedTokens:    40,
		ReasoningTokens: 20,
		CostUSD:         0.005,
	}
	got := sfParseStepUsageJSON(t, gotTask.TokenUsageJSON)
	if !pfUsageAlmostEqual(got, want) {
		t.Errorf("task token_usage_json = %+v, want %+v", got, want)
	}
}

func TestApplyStepTokenUsage_RetryDifferentPayloadIsNoOp(t *testing.T) {
	store, stepStore := sfUsageJSONStores(t)

	task := NewTask("usage json retry idempotency", "t492")
	task.State = StateExecuting
	if err := store.Create(task); err != nil {
		t.Fatalf("create task: %v", err)
	}
	step := NewTaskStep(task.ID, "step", 0)
	step.State = StepCompleted
	if err := stepStore.Create(step); err != nil {
		t.Fatalf("create step: %v", err)
	}

	first := TokenUsage{InputTokens: 1200, OutputTokens: 300, CachedTokens: 40, ReasoningTokens: 25, CostUSD: 0.0123}
	if err := store.ApplyStepTokenUsage(step.ID, first); err != nil {
		t.Fatalf("ApplyStepTokenUsage first: %v", err)
	}
	beforeStep, err := stepStore.GetByID(step.ID)
	if err != nil {
		t.Fatalf("get step: %v", err)
	}
	beforeTask, err := store.GetByID(task.ID)
	if err != nil {
		t.Fatalf("get task: %v", err)
	}

	// Retry with a DIFFERENT payload: must not add to integer totals or JSON.
	second := TokenUsage{InputTokens: 9999, OutputTokens: 1111, CachedTokens: 222, ReasoningTokens: 333, CostUSD: 9.5}
	if err := store.ApplyStepTokenUsage(step.ID, second); err != nil {
		t.Fatalf("ApplyStepTokenUsage retry: %v", err)
	}
	afterStep, err := stepStore.GetByID(step.ID)
	if err != nil {
		t.Fatalf("get step after retry: %v", err)
	}
	afterTask, err := store.GetByID(task.ID)
	if err != nil {
		t.Fatalf("get task after retry: %v", err)
	}

	if afterStep.TokenUsage != beforeStep.TokenUsage {
		t.Errorf("step token_usage changed on retry: %d -> %d", beforeStep.TokenUsage, afterStep.TokenUsage)
	}
	if afterStep.TokenUsageJSON != beforeStep.TokenUsageJSON {
		t.Errorf("step token_usage_json changed on retry:\n before=%s\n after =%s", beforeStep.TokenUsageJSON, afterStep.TokenUsageJSON)
	}
	if afterTask.TokenUsage != beforeTask.TokenUsage {
		t.Errorf("task token_usage changed on retry: %d -> %d", beforeTask.TokenUsage, afterTask.TokenUsage)
	}
	if afterTask.TokenUsageJSON != beforeTask.TokenUsageJSON {
		t.Errorf("task token_usage_json changed on retry:\n before=%s\n after =%s", beforeTask.TokenUsageJSON, afterTask.TokenUsageJSON)
	}
}

func TestParseTokenUsageJSON(t *testing.T) {
	zero, err := ParseTokenUsageJSON("")
	if err != nil {
		t.Fatalf("ParseTokenUsageJSON(empty): %v", err)
	}
	if zero != (TokenUsage{}) {
		t.Errorf("ParseTokenUsageJSON(empty) = %+v, want zero", zero)
	}
	if _, err := ParseTokenUsageJSON("{not json"); err == nil {
		t.Error("ParseTokenUsageJSON(malformed) = nil error, want error")
	}
}

func TestMigration38_39AddTokenUsageJSONColumns(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tasks.db")

	store, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("seed store: %v", err)
	}
	task := NewTask("legacy usage", "pre-492")
	task.State = StateExecuting
	if err := store.Create(task); err != nil {
		t.Fatalf("create legacy task: %v", err)
	}
	step := NewTaskStep(task.ID, "legacy step", 0)
	if err := store.StepStore().Create(step); err != nil {
		t.Fatalf("create legacy step: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close seed store: %v", err)
	}

	// Carve the pre-#492 shape: drop both columns, freeze user_version at 37.
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	for _, stmt := range []string{
		`ALTER TABLE tasks DROP COLUMN token_usage_json`,
		`ALTER TABLE task_steps DROP COLUMN token_usage_json`,
		`PRAGMA user_version = 37`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("carve legacy shape (%s): %v", stmt, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close raw db: %v", err)
	}

	reopened, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("re-open store on pre-492 database: %v", err)
	}
	defer func() {
		if cerr := reopened.Close(); cerr != nil {
			t.Errorf("close reopened store: %v", cerr)
		}
	}()

	rd, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw reader: %v", err)
	}
	defer func() {
		if cerr := rd.Close(); cerr != nil {
			t.Errorf("close raw reader: %v", cerr)
		}
	}()
	for _, tbl := range []string{"tasks", "task_steps"} {
		var n int
		if err := rd.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = 'token_usage_json'`, tbl).Scan(&n); err != nil {
			t.Fatalf("pragma check %s: %v", tbl, err)
		}
		if n != 1 {
			t.Errorf("migration did not add %s.token_usage_json", tbl)
		}
	}
	var version int
	if err := rd.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatalf("read user_version: %v", err)
	}
	if version < 39 {
		t.Errorf("user_version = %d, want >= 39 after re-open", version)
	}

	gotTask, err := reopened.GetByID(task.ID)
	if err != nil {
		t.Fatalf("GetByID legacy task: %v", err)
	}
	if gotTask.TokenUsageJSON != "" {
		t.Errorf("legacy task token_usage_json = %q, want empty default", gotTask.TokenUsageJSON)
	}
	gotStep, err := reopened.StepStore().GetByID(step.ID)
	if err != nil {
		t.Fatalf("GetByID legacy step: %v", err)
	}
	if gotStep.TokenUsageJSON != "" {
		t.Errorf("legacy step token_usage_json = %q, want empty default", gotStep.TokenUsageJSON)
	}
}

// TestApplyStepTokenUsageDelta_AccruesRetriedAttempt pins B-03 at the store
// layer: the idempotent ApplyStepTokenUsage intentionally no-ops a repeat, so
// a RETRIED attempt records its spend through ApplyStepTokenUsageDelta, which
// adds to the step and task in one transaction and returns the merged step
// totals.
func TestApplyStepTokenUsageDelta_AccruesRetriedAttempt(t *testing.T) {
	store, stepStore := sfUsageJSONStores(t)

	tk := NewTask("usage delta accrual", "b03")
	tk.State = StateExecuting
	if err := store.Create(tk); err != nil {
		t.Fatalf("create task: %v", err)
	}
	step := NewTaskStep(tk.ID, "step", 0)
	step.State = StepCompleted
	if err := stepStore.Create(step); err != nil {
		t.Fatalf("create step: %v", err)
	}

	first := TokenUsage{InputTokens: 1000, OutputTokens: 200, CachedTokens: 10, CostUSD: 0.01}
	if err := store.ApplyStepTokenUsage(step.ID, first); err != nil {
		t.Fatalf("ApplyStepTokenUsage attempt 1: %v", err)
	}
	// A repeat of the same completion must stay a no-op (idempotent).
	if err := store.ApplyStepTokenUsage(step.ID, first); err != nil {
		t.Fatalf("ApplyStepTokenUsage repeat: %v", err)
	}

	delta := TokenUsage{InputTokens: 700, OutputTokens: 50, CachedTokens: 5, CostUSD: 0.02}
	newTotal, newJSON, err := store.ApplyStepTokenUsageDelta(step.ID, delta)
	if err != nil {
		t.Fatalf("ApplyStepTokenUsageDelta: %v", err)
	}
	if newTotal != 1950 {
		t.Fatalf("returned step total = %d, want 1950 (1200 + 750)", newTotal)
	}
	if got := sfParseStepUsageJSON(t, newJSON); !pfUsageAlmostEqual(got, first.add(delta)) {
		t.Fatalf("returned step JSON = %+v, want %+v", got, first.add(delta))
	}

	gotStep, err := stepStore.GetByID(step.ID)
	if err != nil {
		t.Fatalf("get step: %v", err)
	}
	gotTask, err := store.GetByID(tk.ID)
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if gotStep.TokenUsage != 1950 || gotTask.TokenUsage != 1950 {
		t.Errorf("integer token_usage step=%d task=%d, want 1950/1950", gotStep.TokenUsage, gotTask.TokenUsage)
	}
	if got := sfParseStepUsageJSON(t, gotStep.TokenUsageJSON); !pfUsageAlmostEqual(got, first.add(delta)) {
		t.Errorf("step JSON = %+v, want %+v", got, first.add(delta))
	}
	if got := sfParseStepUsageJSON(t, gotTask.TokenUsageJSON); !pfUsageAlmostEqual(got, first.add(delta)) {
		t.Errorf("task JSON = %+v, want %+v", got, first.add(delta))
	}
}
