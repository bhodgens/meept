package employee

// Issue #227 part 1 pins: AmendConstitution must deliver the amended
// constitution to the employee's LIVE GoalLoop, not just the persisted
// store and the manager cache. Before the fix, GoalLoop.SetConstitution
// had zero production callers — a live loop kept its hire-time
// constitution until daemon restart.

import (
	"context"
	"testing"

	"github.com/bhodgens/meept/internal/bot"
)

// amendDeliverManager hires a tier-1 employee with the shared-store
// fixture and returns the manager plus a registered live loop.
func amendDeliverManager(t *testing.T, empID string) (*Manager, *GoalLoop) {
	t.Helper()
	m, _ := newHirePersistenceManager(t)
	ctx := context.Background()
	c := validConstitution()
	c.AutonomyTier = Tier1Reactive // tier 1: no plan-approval hang-ups
	c.AmendmentPolicy.FrozenFields = nil
	if _, err := m.Hire(ctx, HireRequest{
		ID:           empID,
		Name:         empID,
		Prompt:       "test prompt",
		Enabled:      true,
		Triggers:     []bot.BotTrigger{{Type: bot.TriggerTypeWebhook, Enabled: true}},
		Constitution: constitutionToMap(t, c),
	}); err != nil {
		t.Fatalf("hire: %v", err)
	}
	loop := NewGoalLoop(empID, &c, nil, nil)
	m.RegisterGoalLoop(empID, loop)
	return m, loop
}

// Pin 1: a direct amend on an employee with a live GoalLoop installs the
// amended (bumped-version) constitution on that loop. Disabling the
// deliverConstitutionToLiveLoop call in AmendConstitution makes this fail
// (loop stays at the hire-time version).
func TestAmendDeliversConstitutionToLiveLoop(t *testing.T) {
	t.Parallel()
	const empID = "emp-amend-live"
	m, loop := amendDeliverManager(t, empID)

	if got := loop.Constitution().Version; got != 1 {
		t.Fatalf("pre-amend loop version = %d, want 1 (hire-time)", got)
	}

	if _, err := m.AmendConstitution(context.Background(), AmendRequest{
		EmployeeID: empID,
		By:         "user",
		Reason:     "pin: live-loop delivery",
		Fields:     map[string]any{"charter": "amended charter text"},
	}); err != nil {
		t.Fatalf("AmendConstitution: %v", err)
	}

	got := loop.Constitution()
	if got == nil {
		t.Fatal("live loop has nil constitution after amend")
	}
	if got.Version != 2 {
		t.Errorf("live loop constitution version = %d, want 2 (amended)", got.Version)
	}
	if got.Charter != "amended charter text" {
		t.Errorf("live loop charter = %q, want amended charter text", got.Charter)
	}
}

// Pin 1b: the same delivery guarantee through the plan-signoff route —
// after the plan carrying the pending amendment is approved, the live
// loop sees the new version.
func TestApprovePlanDeliversConstitutionToLiveLoop(t *testing.T) {
	t.Parallel()
	const empID = "emp-amend-signoff"
	m, loop := amendDeliverManager(t, empID)

	// Route amendments through a stub plan creator that just records the
	// plan ID; the manager stores the patch as pending under that ID.
	created := ""
	m.SetPlanCreator(func(_ context.Context, _ string, _, _ Constitution, _ string) (string, error) {
		created = "plan-amend-signoff-1"
		return created, nil
	})
	m.SetPlanDisposer(&auditRecordingDisposer{})

	planID, err := m.AmendConstitution(context.Background(), AmendRequest{
		EmployeeID: empID,
		By:         "user",
		Reason:     "pin: signoff delivery",
		Fields:     map[string]any{"charter": "signoff charter"},
	})
	if err != nil {
		t.Fatalf("AmendConstitution (signoff route): %v", err)
	}
	if planID == "" || planID != created {
		t.Fatalf("planID = %q, want %q", planID, created)
	}
	// Pending, not yet applied: the loop must still hold v1.
	if got := loop.Constitution().Version; got != 1 {
		t.Fatalf("loop version changed before approval = %d, want 1", got)
	}

	if err := m.ApprovePlan(context.Background(), "", planID, "user", "approve the amendment"); err != nil {
		t.Fatalf("ApprovePlan: %v", err)
	}

	got := loop.Constitution()
	if got == nil {
		t.Fatal("live loop has nil constitution after approval")
	}
	if got.Version != 2 {
		t.Errorf("live loop constitution version = %d, want 2 (approved amendment)", got.Version)
	}
	if got.Charter != "signoff charter" {
		t.Errorf("live loop charter = %q, want signoff charter", got.Charter)
	}
}

// Pin 2: amending an employee with NO registered loop is a no-op — no
// panic, no error (hire-time registration covers the gap).
func TestAmendWithNoLiveLoopIsNoop(t *testing.T) {
	t.Parallel()
	const empID = "emp-amend-noloop"
	m, _ := amendDeliverManager(t, empID)
	// Retire unregisters the loop (issue #227 part 2 seam); the employee
	// definition stays hireable, but amend must not touch a missing loop.
	m.goalLoopsMu.Lock()
	delete(m.goalLoops, empID)
	m.goalLoopsMu.Unlock()

	planID, err := m.AmendConstitution(context.Background(), AmendRequest{
		EmployeeID: empID,
		By:         "user",
		Reason:     "pin: no live loop",
		Fields:     map[string]any{"charter": "no loop charter"},
	})
	if err != nil {
		t.Fatalf("AmendConstitution with no live loop: %v", err)
	}
	_ = planID // direct route returns ""
	// Cache still updated even with no loop to notify.
	if c, ok := m.cachedConstitution(empID); !ok || c.Version != 2 {
		t.Errorf("cached constitution after amend = (v%d, %v), want (v2, true)", c.Version, ok)
	}
}

// Pin 2b: the delivery helper itself is nil-safe (typed-nil guard per
// CLAUDE.md) and tolerant of an unregistered employee.
func TestDeliverConstitutionToLiveLoopNilSafety(t *testing.T) {
	t.Parallel()
	m := NewManager(nil)
	m.deliverConstitutionToLiveLoop("", nil)            // both nil: no-op
	m.deliverConstitutionToLiveLoop("emp-unknown", nil) // nil constitution: no-op
	c := validConstitution()
	m.deliverConstitutionToLiveLoop("", &c)                // empty id: no-op
	m.deliverConstitutionToLiveLoop("emp-never-hired", &c) // no loop: no-op
	var nilLoop *GoalLoop
	nilLoop.SetConstitution(&c) // typed-nil loop receiver: no-op
	if nilLoop.Constitution() != nil {
		t.Error("nil loop Constitution() should return nil")
	}
}
