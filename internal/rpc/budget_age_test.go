package rpc

// budget_age_test.go — M4 pins: a budget ask's created_at/age_secs come
// from the TRIP EPISODE, not from the poll.
//
// THE RED PROOF: before this fix both budget sources stamped
// `CreatedAt: formatAttentionTime(time.Now().UTC()), AgeSecs: 0` on every
// poll, so polling twice produced two different created_at strings and an
// age of 0 both times. Both assertions below fail on that tree:
// "created_at changed between polls" and "age_secs did not grow".

import (
	"context"
	"database/sql"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/task"
)

// clockHandler builds an attention handler with a dial-able clock and one
// seeded goal-attributed task, so the budget source has something to place.
func clockHandler(t *testing.T, deps AttentionDeps) (*AttentionHandler, *time.Time) {
	t.Helper()
	tasks, err := task.NewStore(filepath.Join(t.TempDir(), "tasks.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("task store: %v", err)
	}
	t.Cleanup(func() { _ = tasks.Close() })
	const seeded = "2026-12-18T00:00:00Z"
	for _, id := range []string{"t-m4", "t-m4b"} {
		if _, err := tasks.DB().Exec(
			`INSERT INTO tasks (id, name, state, created_at, updated_at, goal_id) VALUES (?, 'seed', 'executing', ?, ?, 'g-m4')`,
			id, seeded, seeded,
		); err != nil {
			t.Fatalf("seed task %s: %v", id, err)
		}
	}
	deps.TasksDB = func() *sql.DB { return tasks.DB() }
	h := NewAttentionHandler(deps)
	clock := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	h.nowFn = func() time.Time { return clock }
	return h, &clock
}

// pollKinds runs attention.list and returns the items of the given kind.
func pollKinds(t *testing.T, h *AttentionHandler, kind string) []AttentionItem {
	t.Helper()
	res, err := h.handleAttentionList(context.Background(), []byte(`{}`))
	if err != nil {
		t.Fatalf("attention.list: %v", err)
	}
	items := res.(map[string]any)["items"].([]AttentionItem)
	out := []AttentionItem{}
	for _, it := range items {
		if it.Kind == kind {
			out = append(out, it)
		}
	}
	return out
}

// TestBudgetAttentionAge_StableAcrossPolls is the M4 pin: the same trip
// polled twice must carry the SAME created_at (byte-identical) and an
// age_secs that GREW by the elapsed clock, never reset to 0.
func TestBudgetAttentionAge_StableAcrossPolls(t *testing.T) {
	h, clock := clockHandler(t, AttentionDeps{
		TaskCosts: func(context.Context) (map[string]float64, float64) {
			return map[string]float64{"t-m4": 12.5}, 10.0
		},
	})

	first := pollKinds(t, h, AttentionKindBudget)
	if len(first) != 1 {
		t.Fatalf("first poll items = %d, want 1", len(first))
	}
	// The episode opens at the first observation: age 0, created_at = now.
	if first[0].AgeSecs != 0 {
		t.Errorf("first poll age_secs = %d, want 0 (crossing just observed)", first[0].AgeSecs)
	}
	if first[0].CreatedAt != "2026-12-30T12:00:00Z" {
		t.Errorf("first poll created_at = %q, want the first-observation stamp", first[0].CreatedAt)
	}

	// 90s later: same trip, older ask.
	*clock = clock.Add(90 * time.Second)
	second := pollKinds(t, h, AttentionKindBudget)
	if len(second) != 1 {
		t.Fatalf("second poll items = %d, want 1", len(second))
	}
	if second[0].CreatedAt != first[0].CreatedAt {
		t.Errorf("created_at changed between polls: %q -> %q (the age basis must be stable)",
			first[0].CreatedAt, second[0].CreatedAt)
	}
	if second[0].AgeSecs != 90 {
		t.Errorf("second poll age_secs = %d, want 90 (the ask must AGE, not reset)", second[0].AgeSecs)
	}

	// And it keeps aging: a third poll an hour in is 1h 1m 30s old.
	*clock = clock.Add(time.Hour)
	third := pollKinds(t, h, AttentionKindBudget)
	if len(third) != 1 {
		t.Fatalf("third poll items = %d, want 1", len(third))
	}
	if third[0].CreatedAt != first[0].CreatedAt {
		t.Errorf("created_at changed on the third poll: %q, want %q", third[0].CreatedAt, first[0].CreatedAt)
	}
	if want := int64(90 + 3600); third[0].AgeSecs != want {
		t.Errorf("third poll age_secs = %d, want %d", third[0].AgeSecs, want)
	}
}

// TestBudgetAttentionAge_ReArmsAfterClearing pins the episode boundary: when
// the task drops back under the cap the stamp closes, so a later re-crossing
// opens a NEW episode (fresh age) instead of resuming the old clock.
func TestBudgetAttentionAge_ReArmsAfterClearing(t *testing.T) {
	cost := 12.5
	h, clock := clockHandler(t, AttentionDeps{
		TaskCosts: func(context.Context) (map[string]float64, float64) {
			return map[string]float64{"t-m4": cost}, 10.0
		},
	})

	if got := pollKinds(t, h, AttentionKindBudget); len(got) != 1 {
		t.Fatalf("first poll items = %d, want 1", len(got))
	}
	*clock = clock.Add(5 * time.Minute)

	// Cap raised above the spend: the ask clears and the episode closes.
	cost = 5
	if got := pollKinds(t, h, AttentionKindBudget); len(got) != 0 {
		t.Fatalf("under-cap poll items = %d, want 0", len(got))
	}

	// Re-crossing later opens a new episode: age restarts from THIS poll.
	*clock = clock.Add(10 * time.Minute)
	cost = 11
	re := pollKinds(t, h, AttentionKindBudget)
	if len(re) != 1 {
		t.Fatalf("re-cross poll items = %d, want 1", len(re))
	}
	if re[0].AgeSecs != 0 {
		t.Errorf("re-cross age_secs = %d, want 0 (a new episode starts now)", re[0].AgeSecs)
	}
	if re[0].CreatedAt != "2026-12-30T12:15:00Z" {
		t.Errorf("re-cross created_at = %q, want the re-crossing stamp", re[0].CreatedAt)
	}
}

// TestBudgetCapAttentionAge_StableAcrossPolls is the same pin for the
// per-goal budget_cap kind (source 8), which shared the defect.
func TestBudgetCapAttentionAge_StableAcrossPolls(t *testing.T) {
	spend := 12.5
	h, clock := clockHandler(t, AttentionDeps{
		GoalBudgetCaps: func(context.Context) (map[string]float64, error) {
			return map[string]float64{"g-m4": 10}, nil
		},
		GoalSpend: func(context.Context) ([]GoalSpendEntry, error) {
			return []GoalSpendEntry{{GoalID: "g-m4", SpentUSD: spend}}, nil
		},
	})

	first := pollKinds(t, h, AttentionKindBudgetCap)
	if len(first) != 1 {
		t.Fatalf("first poll items = %d, want 1", len(first))
	}
	if first[0].AgeSecs != 0 {
		t.Errorf("first poll age_secs = %d, want 0", first[0].AgeSecs)
	}

	*clock = clock.Add(2 * time.Minute)
	second := pollKinds(t, h, AttentionKindBudgetCap)
	if len(second) != 1 {
		t.Fatalf("second poll items = %d, want 1", len(second))
	}
	if second[0].CreatedAt != first[0].CreatedAt {
		t.Errorf("created_at changed between polls: %q -> %q", first[0].CreatedAt, second[0].CreatedAt)
	}
	if second[0].AgeSecs != 120 {
		t.Errorf("second poll age_secs = %d, want 120", second[0].AgeSecs)
	}
}

// TestBudgetAttentionAge_PollIsOrderStable pins the companion rule: with the
// age basis fixed, two polls of the same snapshot must return the budget asks
// in the same order (the old body ranged over the cost map, so order was
// map-random and two equally-aged asks could swap places between polls).
func TestBudgetAttentionAge_PollIsOrderStable(t *testing.T) {
	costs := map[string]float64{"t-m4": 20, "t-m4b": 30}
	h, _ := clockHandler(t, AttentionDeps{
		TaskCosts: func(context.Context) (map[string]float64, float64) { return costs, 10.0 },
	})

	first := pollKinds(t, h, AttentionKindBudget)
	if len(first) != 2 {
		t.Fatalf("first poll items = %d, want 2", len(first))
	}
	if first[0].TaskID != "t-m4" || first[1].TaskID != "t-m4b" {
		t.Fatalf("first poll order = [%s %s], want [t-m4 t-m4b] (sorted by id)",
			first[0].TaskID, first[1].TaskID)
	}
	for i := 0; i < 5; i++ {
		again := pollKinds(t, h, AttentionKindBudget)
		if len(again) != 2 || again[0].TaskID != first[0].TaskID || again[1].TaskID != first[1].TaskID {
			t.Fatalf("poll %d order = %+v, want [t-m4 t-m4b] every time", i+2, again)
		}
	}
}
