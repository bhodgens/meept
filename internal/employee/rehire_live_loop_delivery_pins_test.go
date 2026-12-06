package employee

// MED-ledger A-MED-3 pins (owner ruling 2026-12-06): a re-hire over a
// LIVE GoalLoop must deliver the NEW hire's constitution onto that loop —
// the same semantics the #227 amend path implements
// (deliverConstitutionToLiveLoop). The registration seam's refusal shape
// ("a loop already exists") keeps the live loop struct untouched (L5:
// never swap the struct under an in-flight round), which would otherwise
// strand the hire-time constitution on the store + cache only while the
// loop's Assess/Decide/Reflect keep enforcing the superseded
// pre-rehire constitution.
//
// Pins:
//   - TestRehireOverLiveLoopDeliversNewConstitution (a): re-hire over a
//     live loop → loop.Constitution() returns the NEW constitution.
//   - TestFreshHirePathUnchangedByLiveLoopDelivery (b): fresh hire (no
//     live loop) → normal registration, constitution installed at
//     construction (the deliver-over path must be inert).
//   - Retire-then-rehire keeps working exactly as today (fresh loop) —
//     pinned by TestRehiredEmployeeRunsRounds (retire_rehire_pins_test.go),
//     untouched by this fix because Retire deletes the loop.
//
// Red-proof (c): revert the delivery call in Hire (delete the
// deliverHireConstitutionToLiveLoop block after
// registerGoalLoopBestEffort) — pin (a) fails: the live loop still holds
// the OLD constitution (v1 charter) after the re-hire, while pin (b)
// keeps passing.

import (
	"context"
	"testing"

	"github.com/bhodgens/meept/internal/bot"
)

// rehireDeliverManager builds the shared-DB fixture manager and a
// daemon-seam registrar that mirrors the daemon's refusal shape: it
// registers a NEW loop only when none exists; a live loop makes it
// refuse (return nil error, register nothing) exactly like
// internal/daemon registerGoalLoopFor's RegisterGoalLoopIfAbsent loser.
func rehireDeliverManager(t *testing.T, empID string, loop **GoalLoop) *Manager {
	t.Helper()
	m, _ := newHirePersistenceManager(t)
	m.SetGoalLoopRegistrar(func(_ context.Context, employeeID string) error {
		if m.GetGoalLoop(employeeID) != nil {
			// REFUSED: a loop already exists (L5 posture — the live
			// loop struct must never be swapped). No error: not a
			// hire failure, matching the daemon seam.
			return nil
		}
		emp, err := m.GetEmployee(context.Background(), employeeID)
		if err != nil {
			return err
		}
		c := emp.Constitution
		fresh := NewGoalLoop(employeeID, &c, nil, nil)
		if !m.RegisterGoalLoopIfAbsent(employeeID, fresh) {
			return nil // lost a race: discard the fresh loop
		}
		*loop = fresh
		return nil
	})
	return m
}

// hireConstitution builds the hire request constitution with a marker
// charter so the pin can tell OLD (v1) from NEW (v2) on the loop.
func hireConstitution(charter string, version int) Constitution {
	c := validConstitution()
	c.AutonomyTier = Tier1Reactive
	c.AmendmentPolicy.FrozenFields = nil
	c.Charter = charter
	c.Version = version
	return c
}

// hireWithConstitution runs the full production Hire path with the given
// constitution.
func hireWithConstitution(t *testing.T, m *Manager, id string, c Constitution) {
	t.Helper()
	if _, err := m.Hire(context.Background(), HireRequest{
		ID:           id,
		Name:         id,
		Prompt:       "test prompt",
		Enabled:      true,
		Triggers:     []bot.BotTrigger{{Type: bot.TriggerTypeWebhook, Enabled: true}},
		Constitution: constitutionToMap(t, c),
	}); err != nil {
		t.Fatalf("Hire(%s): %v", id, err)
	}
}

// Pin (a): re-hire over a LIVE loop — no Retire in between — must leave
// the loop holding the NEW hire's constitution (version 2, new charter).
func TestRehireOverLiveLoopDeliversNewConstitution(t *testing.T) {
	t.Parallel()
	const empID = "emp-rehire-live-delivery"

	var registered *GoalLoop
	m := rehireDeliverManager(t, empID, &registered)
	ctx := context.Background()

	// First life: fresh hire, the registrar installs the loop at
	// construction with the hire-time (v1) constitution.
	hireWithConstitution(t, m, empID, hireConstitution("first-life charter", 1))
	if registered == nil {
		t.Fatal("precondition: fresh hire must register a loop via the seam")
	}
	if got := registered.Constitution(); got == nil || got.Version != 1 || got.Charter != "first-life charter" {
		t.Fatalf("precondition: loop after first hire = %+v, want v1 first-life charter", got)
	}
	liveLoop := registered // the LIVE loop struct (must never be swapped)

	// Second life over the LIVE loop: no Retire. The registrar refuses
	// (loop exists); Hire must deliver the new constitution onto it.
	// A no-retire re-hire first clears the live bot row the way a
	// corrected re-hire does after a rolled-back hire (retireEmployee's
	// hard sweep leaves the id free so CreateBot's UNIQUE id constraint
	// does not block it) — deliberately NOT via operator Retire, which
	// would also delete the live GoalLoop and turn this into the
	// retire-then-rehire shape. After the sweep the loop registry still
	// holds the LIVE loop — exactly the over-live-loop refusal shape.
	if err := m.botManager.DeleteBot(ctx, empID); err != nil {
		t.Fatalf("precondition: clear live bot rows for no-retire rehire: %v", err)
	}
	if m.GetGoalLoop(empID) == nil {
		t.Fatal("precondition: the sweep must NOT delete the live goal loop")
	}
	hireWithConstitution(t, m, empID, hireConstitution("second-life charter", 2))

	if m.GetGoalLoop(empID) != liveLoop {
		t.Fatal("the live loop struct was swapped by the re-hire (L5 violation: never stomp a live loop)")
	}
	got := liveLoop.Constitution()
	if got == nil {
		t.Fatal("live loop has nil constitution after re-hire over live loop")
	}
	if got.Version != 2 {
		t.Errorf("live loop constitution version after re-hire = %d, want 2 (the NEW hire's constitution)",
			got.Version)
	}
	if got.Charter != "second-life charter" {
		t.Errorf("live loop charter after re-hire = %q, want \"second-life charter\" (A-MED-3: hire-time constitution must reach the live loop)",
			got.Charter)
	}
}

// Pin (b): the fresh-hire path is unchanged — no live loop before the
// hire means normal registration, and the loop carries the hire-time
// constitution from construction (the deliver-over path must never
// fire: no double-delivery, no second SetConstitution call observed).
func TestFreshHirePathUnchangedByLiveLoopDelivery(t *testing.T) {
	t.Parallel()
	const empID = "emp-fresh-hire-no-delivery"

	var registered *GoalLoop
	m := rehireDeliverManager(t, empID, &registered)

	hireWithConstitution(t, m, empID, hireConstitution("fresh charter", 1))

	if registered == nil {
		t.Fatal("fresh hire must register a loop via the seam (path unchanged)")
	}
	if m.GetGoalLoop(empID) != registered {
		t.Fatal("fresh-hire registered loop must be the live loop (unchanged path)")
	}
	got := registered.Constitution()
	if got == nil || got.Version != 1 || got.Charter != "fresh charter" {
		t.Fatalf("fresh-hire loop constitution = %+v, want v1 \"fresh charter\" installed at construction", got)
	}
}

// Pin (b2): retire-then-rehire keeps today's shape — Retire deletes the
// loop, so the rehire registers a FRESH loop whose constitution is the
// new hire's, installed at construction (no live-loop delivery
// involved), and the loop registry holds exactly one loop after both.
func TestRetireThenRehireRegistersFreshLoop(t *testing.T) {
	t.Parallel()
	const empID = "emp-retire-rehire-fresh"

	var registered *GoalLoop
	m := rehireDeliverManager(t, empID, &registered)

	hireWithConstitution(t, m, empID, hireConstitution("first-life charter", 1))
	if registered == nil {
		t.Fatal("precondition: first hire must register a loop")
	}
	firstLoop := registered

	if err := m.Retire(context.Background(), empID); err != nil {
		t.Fatalf("Retire: %v", err)
	}
	if m.GetGoalLoop(empID) != nil {
		t.Fatal("precondition: Retire must delete the goal loop")
	}

	hireWithConstitution(t, m, empID, hireConstitution("second-life charter", 2))

	if registered == nil || registered == firstLoop {
		t.Fatal("retire-then-rehire must register a FRESH loop (unchanged behavior)")
	}
	if m.GetGoalLoop(empID) != registered {
		t.Fatal("the fresh loop must be the live loop after retire-then-rehire")
	}
	got := registered.Constitution()
	if got == nil || got.Version != 2 || got.Charter != "second-life charter" {
		t.Fatalf("fresh loop constitution after retire-then-rehire = %+v, want v2 \"second-life charter\" at construction", got)
	}
}
