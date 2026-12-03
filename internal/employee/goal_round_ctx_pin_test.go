package employee

// Issue #191 A6-8 pins: the deferred goal round must carry the
// manager-owned PER-EMPLOYEE cancellation sources. The M17 fix replaced the
// raw context.Background() with mgr.ShutdownContext() (daemon shutdown
// reaches an abandoned round), but a per-employee cancel — retirement — had
// no path to the round the scheduler fires later. Manager.RoundContext is a
// child of ShutdownContext that the retire path cancels; scheduleDeferredTurn
// now builds its payload lookup AND its Trigger ctx from it.
//
// Shape choices pinned here (residuals documented in the code):
//   - RoundContext derives from ShutdownContext (shutdownCtxKey value rides).
//   - cancelRoundContext (the retire seam) cancels a captured ctx; a later
//     RoundContext for the same id (re-hire) lazily creates a fresh live one.
//   - Retire reaches the deferred round: a round scheduled before the
//     retire must NOT run after it; the control (no retire) must run
//     (non-vacuity).

import (
	"context"
	"log/slog"
	"testing"

	"github.com/bhodgens/meept/internal/llm"
)

// TestRoundContextDerivesFromShutdownContext pins the M17+A6-8 layering: the
// per-employee round ctx is a CHILD of ShutdownContext — the shutdownCtxKey
// value (bughunt M17 seam marker) must ride through WithCancel.
func TestRoundContextDerivesFromShutdownContext(t *testing.T) {
	mgr := NewManagerWithStores(nil, nil, nil, nil, nil, slog.New(slog.DiscardHandler))

	rc := mgr.RoundContext("emp_a68_layer")
	if rc.Value(shutdownCtxKey{}) == nil {
		t.Fatal("RoundContext is not derived from ShutdownContext (shutdownCtxKey value missing)")
	}
	// Stable per id: two calls hand back the same cancellation source.
	if rc2 := mgr.RoundContext("emp_a68_layer"); rc2 != rc {
		t.Fatal("RoundContext must return the same ctx for the same employee id")
	}
	// Distinct per id: one employee's cancel must not touch another's.
	if other := mgr.RoundContext("emp_other"); other == rc {
		t.Fatal("two employees must not share one round context")
	}
	// Empty id degrades to ShutdownContext itself (nil-safe seam).
	if mgr.RoundContext("") != mgr.ShutdownContext() {
		t.Fatal("RoundContext(\"\") must be ShutdownContext")
	}

	// Cancel propagates ONLY to the targeted employee.
	mgr.cancelRoundContext("emp_a68_layer")
	if rc.Err() == nil {
		t.Fatal("captured round ctx must be cancelled after cancelRoundContext")
	}
	if mgr.RoundContext("emp_other").Err() != nil {
		t.Fatal("canceling one employee must not cancel another's round ctx")
	}
	// Re-hire shape: the map entry was dropped, so a fresh RoundContext
	// creates a new LIVE child.
	if fresh := mgr.RoundContext("emp_a68_layer"); fresh == rc || fresh.Err() != nil {
		t.Fatal("post-cancel RoundContext must lazily create a fresh live ctx (re-hire shape)")
	}
}

// TestGoalRoundDriver_RetireCancelsDeferredRound pins the A6-8 residual:
// retire the employee after the deferred turn is scheduled — firing the
// scheduled job must run NO round (the payload's drivable-goal lookup
// observes the cancelled per-employee ctx), while the same flow WITHOUT the
// retire does run the round (control leg = non-vacuity).
func TestGoalRoundDriver_RetireCancelsDeferredRound(t *testing.T) {
	run := func(t *testing.T, retire bool) int32 {
		t.Helper()
		ctx := context.Background()
		const empID = "emp_a68_retire"
		mgr := newDriverAutoTestManager(t, empID)
		if _, err := mgr.CreateGoal(ctx, GoalSpec{
			EmployeeID: empID, Title: "a68", Mandate: "m", Source: "user", MaxRounds: 3,
		}); err != nil {
			t.Fatalf("create goal: %v", err)
		}

		// Swap in a candidate-returning reflector so a round that RUNS is
		// observable: tier-1 Assess = exactly one reflector Chat per round.
		stub := newStubReflector()
		stub.default_ = &llm.Response{Content: `{"candidates":[{"title":"t","description":"d","prompt":"p"}]}`}
		mgr.RegisterGoalLoop(empID, NewGoalLoop(empID, testTier1Constitution(), mgr.goalStore, nil).WithReflector(stub))

		harness := newGoalRoundDriverAutoTestHarness()
		d := NewGoalRoundDriver(mgr, slog.New(slog.DiscardHandler)).
			WithDeferredScheduler(harness)

		if outcome, err := d.OnRoundSettled(ctx, empID); err != nil || outcome != GoalRoundAdvanced {
			t.Fatalf("settle = %v, %v; want advanced", outcome, err)
		}
		if harness.count() != 1 {
			t.Fatalf("deferred turn must be scheduled (pending=%d)", harness.count())
		}

		if retire {
			// The real retire seam: markRetired + cancelRoundContext +
			// cascade (the goal rows go retired — but this pin's point is
			// the CANCELLATION SOURCE reaching the round, asserted with the
			// ctx itself below, not the store state).
			rc := mgr.RoundContext(empID)
			if err := mgr.Retire(ctx, empID); err != nil {
				t.Fatalf("retire: %v", err)
			}
			if rc.Err() == nil {
				t.Fatal("Retire must cancel the employee's round context (A6-8: the retire path never wired the cancel)")
			}
		}

		// Fire the deferred job (the scheduler tick). It runs SYNCHRONOUSLY
		// in the harness, so the reflector count immediately after the fire
		// is the round's execution verdict.
		harness.fireAll()
		return stub.CallCount()
	}

	if n := run(t, false); n == 0 {
		t.Fatal("control leg: the deferred round must actually run when nothing cancelled it (pin would be vacuous)")
	}
	if n := run(t, true); n != 0 {
		t.Fatalf("retired employee's deferred round ran %d reflector calls — the per-employee cancel did NOT reach the round (A6-8 regression)", n)
	}
}
