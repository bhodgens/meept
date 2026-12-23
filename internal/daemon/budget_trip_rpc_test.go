package daemon

// budget_trip_rpc_test.go — issue #290 pins (daemon wiring half): the
// goalBudgetCapsReader / goalSpendReader seams read the real stores —
// the cap reader only sees goals with budget_cap_usd > 0, and the spend
// reader folds the goal's llm_calls rows (the same rows the C2 rollup
// sums) in ONE GROUP BY query.
//
// RED-proof: before #290 neither reader nor the GoalStore.DB accessor
// existed; this file fails to compile against the pre-change tree.

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/metrics"
)

func new290WiringStores(t *testing.T) (*employee.GoalStore, *metrics.Store) {
	t.Helper()
	goals, err := employee.NewGoalStore(filepath.Join(t.TempDir(), "goals.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("goal store: %v", err)
	}
	t.Cleanup(func() { _ = goals.Close() })
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := goals.DB().Exec(
		`INSERT INTO bot_definitions (id, data, created_at, updated_at) VALUES ('e-290d','{}',?,?)`, now, now,
	); err != nil {
		t.Fatalf("seed FK anchor: %v", err)
	}
	mstore, err := metrics.NewStore(&metrics.StoreConfig{
		DatabasePath:  filepath.Join(t.TempDir(), "metrics.db"),
		FlushInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("metrics store: %v", err)
	}
	t.Cleanup(func() { _ = mstore.Close() })
	return goals, mstore
}

func seed290Goal(t *testing.T, store *employee.GoalStore, id string, capUSD float64) {
	t.Helper()
	g := &employee.Goal{
		ID: id, EmployeeID: "e-290d", Title: "290 wiring", Mandate: "wiring pin",
		State: employee.GoalActive, Source: employee.SourceUser,
		Health: employee.GoalUnknown, CreatedAt: time.Now().UTC(),
		BudgetCapUSD: capUSD,
	}
	if err := store.Create(context.Background(), g); err != nil {
		t.Fatalf("create %s: %v", id, err)
	}
}

func seed290Call(t *testing.T, mstore *metrics.Store, goalID string, cost float64) {
	t.Helper()
	span := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := mstore.DB().Exec(
		`INSERT INTO llm_calls (provider, model_id, tokens_sent, tokens_received, error, span_id, cost_usd, task_id, goal_id, timestamp)
		 VALUES ('t290d', 'm-290d', 10, 5, 0, ?, ?, '', ?, ?)`,
		span, cost, goalID, time.Now().UTC().Format(time.RFC3339),
	); err != nil {
		t.Fatalf("seed llm_call: %v", err)
	}
}

// TestGoalBudgetCapsReader_OnlyCappedGoals pins the cap reader: goals
// with a set cap appear; cap-less and zero-cap goals do not.
func TestGoalBudgetCapsReader_OnlyCappedGoals(t *testing.T) {
	goals, _ := new290WiringStores(t)
	seed290Goal(t, goals, "g-w1", 15)
	seed290Goal(t, goals, "g-w2", 0)
	seed290Goal(t, goals, "g-w3", 7.25)

	reader := goalBudgetCapsReader(goals.DB())
	if reader == nil {
		t.Fatal("goalBudgetCapsReader(nil store) must be nil, got non-nil; (non-nil store) must be non-nil")
	}
	caps, err := reader(context.Background())
	if err != nil {
		t.Fatalf("caps read: %v", err)
	}
	if len(caps) != 2 {
		t.Fatalf("caps = %v, want 2 entries", caps)
	}
	if caps["g-w1"] != 15 || caps["g-w3"] != 7.25 {
		t.Errorf("caps values = %v, want g-w1:15 g-w3:7.25", caps)
	}
	if _, present := caps["g-w2"]; present {
		t.Errorf("zero-cap goal leaked into caps: %v", caps)
	}
}

// TestGoalBudgetCapsReader_NilStore pins the nil-safe degradation.
func TestGoalBudgetCapsReader_NilStore(t *testing.T) {
	if goalBudgetCapsReader(nil) != nil {
		t.Error("goalBudgetCapsReader(nil) != nil, want nil (kind absent)")
	}
	if goalSpendReader(nil) != nil {
		t.Error("goalSpendReader(nil) != nil, want nil (kind absent)")
	}
}

// TestGoalSpendReader_FoldsGoalCalls pins the spend reader: the goal's
// llm_calls rows fold to one spent total (the same rows the rollup's
// cost_usd sums), other goals' rows stay out, and the query is ONE
// GROUP BY (a single rows round-trip by construction).
func TestGoalSpendReader_FoldsGoalCalls(t *testing.T) {
	_, mstore := new290WiringStores(t)
	seed290Call(t, mstore, "g-w1", 4.0)
	seed290Call(t, mstore, "g-w1", 3.5)
	seed290Call(t, mstore, "g-other", 99.0)

	reader := goalSpendReader(mstore.DB())
	if reader == nil {
		t.Fatal("goalSpendReader(non-nil) = nil, want non-nil")
	}
	spend, err := reader(context.Background())
	if err != nil {
		t.Fatalf("spend read: %v", err)
	}
	byGoal := map[string]float64{}
	for _, e := range spend {
		byGoal[e.GoalID] = e.SpentUSD
	}
	if v := byGoal["g-w1"]; v < 7.49 || v > 7.51 {
		t.Errorf("g-w1 spend = %v, want ~7.50", v)
	}
	if v := byGoal["g-other"]; v < 98.99 || v > 99.01 {
		t.Errorf("g-other spend = %v, want ~99.00", v)
	}
	if len(spend) != 2 {
		t.Errorf("spend rows = %d (%v), want 2 (one per goal)", len(spend), spend)
	}
}
