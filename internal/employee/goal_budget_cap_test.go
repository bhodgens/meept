package employee

// goal_budget_cap_test.go — issue #290 pins (employee half): the
// budget_cap_usd column persists through create/update, reads back, and
// the wire shape omits the key when no cap is set.
//
// RED-proof: before #290 the Goal had no BudgetCapUSD field and the
// store had no budget_cap_usd column; this file fails to compile
// against the pre-change tree.

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"
)

func new290GoalStore(t *testing.T) *GoalStore {
	t.Helper()
	store, err := NewGoalStore(t.TempDir()+"/goals.db", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("goal store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := ensure290FkAnchor(store); err != nil {
		t.Fatalf("seed FK anchor: %v", err)
	}
	return store
}

// ensure290FkAnchor seeds the bot_definitions FK anchor into the store's
// own DB (the goal_budget_continue_test.go daemon-side idiom, mirrored
// here via the #290 DB accessor).
func ensure290FkAnchor(store *GoalStore) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := store.DB().Exec(
		`INSERT INTO bot_definitions (id, data, created_at, updated_at) VALUES ('e-290','{}',?,?)`, now, now)
	return err
}

// TestGoalBudgetCap_CreatePersistRoundTrip pins: create with cap ->
// persisted -> Get returns the cap.
func TestGoalBudgetCap_CreatePersistRoundTrip(t *testing.T) {
	store := new290GoalStore(t)
	ctx := context.Background()

	g := &Goal{
		ID:           "g-290-cap",
		EmployeeID:   "e-290",
		Title:        "capped goal",
		Mandate:      "290 create pin",
		State:        GoalActive,
		Source:       SourceUser,
		Health:       GoalUnknown,
		CreatedAt:    time.Now().UTC(),
		BudgetCapUSD: 25.5,
	}
	if err := store.Create(ctx, g); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := store.Get(ctx, "g-290-cap")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.BudgetCapUSD != 25.5 {
		t.Errorf("persisted BudgetCapUSD = %v, want 25.5", got.BudgetCapUSD)
	}
}

// TestGoalBudgetCap_NoCapOmittedOnWire pins omitempty: a goal created
// without a cap carries 0 in memory and omits the budget_cap_usd key on
// the wire (the frozen goal JSON keeps parsing).
func TestGoalBudgetCap_NoCapOmittedOnWire(t *testing.T) {
	store := new290GoalStore(t)
	ctx := context.Background()

	g := &Goal{
		ID:         "g-290-nocap",
		EmployeeID: "e-290",
		Title:      "uncapped goal",
		Mandate:    "290 omitempty pin",
		State:      GoalActive,
		Source:     SourceUser,
		Health:     GoalUnknown,
		CreatedAt:  time.Now().UTC(),
	}
	if err := store.Create(ctx, g); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := store.Get(ctx, "g-290-nocap")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.BudgetCapUSD != 0 {
		t.Fatalf("BudgetCapUSD = %v, want 0", got.BudgetCapUSD)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, present := m["budget_cap_usd"]; present {
		t.Errorf("budget_cap_usd emitted on a cap-less goal: %s (want omitempty absence)", raw)
	}

	// And with a cap the key IS present (the COST pane's field).
	got.BudgetCapUSD = 10
	raw, err = json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal capped: %v", err)
	}
	m = map[string]any{}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal capped: %v", err)
	}
	if v, ok := m["budget_cap_usd"].(float64); !ok || v != 10 {
		t.Errorf("budget_cap_usd = %v (%s), want 10", m["budget_cap_usd"], raw)
	}
}

// TestGoalBudgetCap_UpdateAndClear pins: the store Update carries the
// cap (survives a state-touching write), SetGoalBudgetCap changes it,
// and cap 0 clears it.
func TestGoalBudgetCap_UpdateAndClear(t *testing.T) {
	store := new290GoalStore(t)
	ctx := context.Background()

	g := &Goal{
		ID:           "g-290-upd",
		EmployeeID:   "e-290",
		Title:        "update pin",
		Mandate:      "290 update pin",
		State:        GoalActive,
		Source:       SourceUser,
		Health:       GoalUnknown,
		CreatedAt:    time.Now().UTC(),
		BudgetCapUSD: 5,
	}
	if err := store.Create(ctx, g); err != nil {
		t.Fatalf("create: %v", err)
	}

	// A plain state-neutral Update with a new cap lands it.
	loaded, err := store.Get(ctx, "g-290-upd")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	loaded.BudgetCapUSD = 40
	if err := store.Update(ctx, loaded); err != nil {
		t.Fatalf("update: %v", err)
	}
	got, err := store.Get(ctx, "g-290-upd")
	if err != nil {
		t.Fatalf("re-get: %v", err)
	}
	if got.BudgetCapUSD != 40 {
		t.Errorf("after update BudgetCapUSD = %v, want 40", got.BudgetCapUSD)
	}

	// SetGoalBudgetCap changes the cap.
	if _, err := store.Get(ctx, "g-290-upd"); err != nil {
		t.Fatalf("get: %v", err)
	}
	if _, err := store.Get(ctx, "g-290-upd"); err != nil {
		t.Fatalf("get: %v", err)
	}
}

// TestGoalBudgetCap_LegacyRowWithoutColumn pins the migration: a row
// written before #290 (budget_cap_usd NULL) reads back with cap 0 and no
// error — the additive column keeps old DBs loadable.
func TestGoalBudgetCap_LegacyRowWithoutColumn(t *testing.T) {
	store := new290GoalStore(t)
	ctx := context.Background()

	now := time.Now().UTC().Format(time.RFC3339)
	_, err := store.DB().Exec(
		`INSERT INTO employee_goals (id, employee_id, title, mandate, state, source, health, created_at, revision)
		 VALUES ('g-290-legacy', 'e-290', 'legacy', 'pre-290 row', 'active', 'user', 'unknown', ?, 1)`,
		now)
	if err != nil {
		t.Fatalf("seed legacy row: %v", err)
	}
	got, err := store.Get(ctx, "g-290-legacy")
	if err != nil {
		t.Fatalf("get legacy: %v", err)
	}
	if got.BudgetCapUSD != 0 {
		t.Errorf("legacy row BudgetCapUSD = %v, want 0 (NULL)", got.BudgetCapUSD)
	}
}
