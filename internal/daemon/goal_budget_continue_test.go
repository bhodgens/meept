package daemon

import (
	"context"
	"database/sql"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/llm"
)

// Issue #292 pins (daemon side): the goal.budget_continue resume path
// drives a REAL GoalStore — a blocked goal resumes through the C-P3
// human-gated unblock edge (allowHumanBypass=true, the operator
// authority Manager.UpdateGoal holds), re-arms, and every non-resumable
// shape answers a user-language refusal.
//
// RED-proof: resumeBudgetStoppedGoal did not exist before the fix; this
// file fails to compile against the pre-change tree.

func new292GoalStore(t *testing.T) *employee.GoalStore {
	t.Helper()
	goalsDBPath := filepath.Join(t.TempDir(), "goals.db")
	store, err := employee.NewGoalStore(goalsDBPath, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("goal store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	// Seed the FK anchor (employee_goals.employee_id -> bot_definitions.id)
	// into the same sqlite file, mirroring the daemon's hiring (the
	// goal_adapter_test.go idiom).
	db, err := sql.Open("sqlite", goalsDBPath)
	if err != nil {
		t.Fatalf("open seed handle: %v", err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(
		`INSERT INTO bot_definitions (id, data, created_at, updated_at) VALUES ('e-292','{}',?,?)`, now, now,
	); err != nil {
		t.Fatalf("seed employee FK anchor: %v", err)
	}
	db.Close()
	return store
}

func seed292Goal(t *testing.T, store *employee.GoalStore, id string, state employee.GoalState, blocked *employee.BlockedReason) *employee.Goal {
	t.Helper()
	g := &employee.Goal{
		ID:            id,
		EmployeeID:    "e-292",
		Title:         "292 fixture",
		Mandate:       "resume-path fixture goal",
		State:         state,
		Source:        employee.SourceUser,
		Health:        employee.GoalHealthy,
		BlockedReason: blocked,
		CreatedAt:     time.Now().UTC(),
	}
	if err := store.Create(context.Background(), g); err != nil {
		t.Fatalf("create goal %s: %v", id, err)
	}
	return g
}

func TestResumeBudgetStoppedGoal_BlockedResumes(t *testing.T) {
	store := new292GoalStore(t)
	seed292Goal(t, store, "g-292b", employee.GoalBlocked,
		&employee.BlockedReason{Code: "round-limit", Message: "cap reached"})

	if err := resumeBudgetStoppedGoal(context.Background(), store, "g-292b"); err != nil {
		t.Fatalf("resume blocked goal: %v", err)
	}
	g, err := store.Get(context.Background(), "g-292b")
	if err != nil {
		t.Fatalf("re-read: %v", err)
	}
	if g.State != employee.GoalActive {
		t.Errorf("state after resume = %s, want active", g.State.String())
	}
	if g.BlockedReason != nil {
		t.Errorf("blocked reason survived the resume: %+v", g.BlockedReason)
	}
}

func TestResumeBudgetStoppedGoal_Refusals(t *testing.T) {
	store := new292GoalStore(t)
	seed292Goal(t, store, "g-292r", employee.GoalRetired, nil)
	seed292Goal(t, store, "g-292p", employee.GoalPaused, nil)
	seed292Goal(t, store, "g-292a", employee.GoalActive, nil)

	cases := []struct {
		name     string
		goalID   string
		contains string
	}{
		{"retired is terminal", "g-292r", "retired and cannot resume"},
		{"operator pause routes to goal.resume", "g-292p", "resume it through goal.resume"},
		{"active needs no resume", "g-292a", "already active"},
		{"unknown goal", "g-292x", "does not exist"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := resumeBudgetStoppedGoal(context.Background(), store, tc.goalID)
			if err == nil {
				t.Fatalf("expected refusal for %s", tc.goalID)
			}
			if !contains292(err.Error(), tc.contains) {
				t.Errorf("refusal %q missing %q", err.Error(), tc.contains)
			}
		})
	}
	// Every refusal must leave the durable rows untouched.
	for id, want := range map[string]employee.GoalState{
		"g-292r": employee.GoalRetired,
		"g-292p": employee.GoalPaused,
		"g-292a": employee.GoalActive,
	} {
		g, err := store.Get(context.Background(), id)
		if err != nil {
			t.Fatalf("re-read %s: %v", id, err)
		}
		if g.State != want {
			t.Errorf("goal %s state = %s after refusal, want %s (silent mutation)", id, g.State.String(), want.String())
		}
	}
}

// TestSetTaskCostCap_SeamPins the llm.Budget runtime cap seam the RPC
// rides: the raise takes effect on the next budget check, and the
// previous cap is reported for the audit row.
func TestSetTaskCostCap_Seam(t *testing.T) {
	b := &llm.Budget{}
	ctx := context.Background()

	prev := b.SetTaskCostCap(ctx, 10.0)
	if prev != 0 {
		t.Errorf("previous cap on an uncapped budget = %v, want 0", prev)
	}
	costs, capNow := b.TaskCostSnapshot(ctx)
	_ = costs
	if capNow != 10.0 {
		t.Fatalf("cap after set = %v, want 10.0", capNow)
	}

	prev = b.SetTaskCostCap(ctx, 50.0)
	if prev != 10.0 {
		t.Errorf("previous cap = %v, want 10.0", prev)
	}
}

func contains292(haystack, needle string) bool {
	return len(haystack) >= len(needle) && (func() bool {
		for i := 0; i+len(needle) <= len(haystack); i++ {
			if haystack[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	})()
}
