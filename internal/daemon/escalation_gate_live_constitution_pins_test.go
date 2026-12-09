package daemon

// Bughunt 2026-12-08 M8 pins: the tier-3 escalation gate must evaluate the
// LIVE constitution on every decision — the same pointer GoalLoop.
// SetConstitution replaces on amend / rehire-over-live-loop — not the
// hire-time snapshot its closure captured at construction.
//
// Before the fix, escalationGateForTier's closure ignored the constitution
// argument decideTier3 passes (goal_loop.go reads l.constitution under the
// loop mutex) and always evaluated the construction-time copy. A rehire
// over a LIVE tier-3 loop delivered the new charter to Assess/Decide/
// Reflect (SetConstitution) but the gate kept enforcing the OLD charter:
// a split-brain charter.
//
// Pins (all outcome-level through the real decideTier3 → gate path):
//   - TestEscalationGateUsesLiveConstitutionAfterRehire (a): rehire with a
//     CHANGED constitution → the next escalation decision enforces the NEW
//     charter (candidate that escalated before now executes).
//   - TestEscalationGateUnchangedConstitutionRehireIdentical (d): rehire
//     with an UNCHANGED constitution is behavior-identical (still escalates).
//   - TestEscalationGateRetireRehireComposes (c): retire→rehire (fresh gate
//     from the new constitution) and rehire→retire (gate dropped with the
//     loop; late calls stay consistent) leave the gate consistent.
//
// Pin (b) tier-1 unchanged: covered by TestEscalationGateForTier_WiredOnly
// ForTier3 (tier-1/2 produce NO gate) and the decideTier1/2 paths never
// consult the gate; the full employee suite stays green unchanged.
//
// RED-PROOF: revert escalationGateForTier's closure to the captured-
// constitution shape (`constitution := c`; ignore the live argument) —
// pin (a) FAILS (the post-rehire round still escalates under the old
// charter); pins (c)/(d) and the whole suite stay green. Restore, green.

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/llm"
)

// escStubReflector is a minimal employee.Reflector stub popping queued
// responses (assess candidates JSON first, reflect health JSON after an
// executed round).
type escStubReflector struct {
	mu        sync.Mutex
	responses []*llm.Response
}

func (s *escStubReflector) queue(content string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.responses = append(s.responses, &llm.Response{Content: content})
}

func (s *escStubReflector) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.responses = nil
}

func (s *escStubReflector) Chat(_ context.Context, _ []llm.ChatMessage, _ ...llm.ChatOption) (*llm.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.responses) == 0 {
		return &llm.Response{Content: `{"candidates":[]}`}, nil
	}
	resp := s.responses[0]
	s.responses = s.responses[1:]
	return resp, nil
}

// escStubExecutor counts tier-3 immediate executions.
type escStubExecutor struct{ calls atomic.Int32 }

func (e *escStubExecutor) ExecuteBot(context.Context, string, string) (string, int, error) {
	e.calls.Add(1)
	return "done", 10, nil
}

// escStubPlanner counts escalated pending-plan creations.
type escStubPlanner struct{ calls atomic.Int32 }

func (p *escStubPlanner) CreatePlan(_ context.Context, _, _, _, _ string) (employee.PlanRef, error) {
	p.calls.Add(1)
	return employee.PlanRef{ID: "esc-plan-fixture"}, nil
}

// escTier3Constitution builds a valid tier-3 constitution whose escalation
// behavior is driven by triggers: `trigger` adds a shell_execute tool
// trigger (the candidate below always matches it); empty = full autonomy.
func escTier3Constitution(trigger bool) *employee.Constitution {
	c := &employee.Constitution{
		Purpose:      "keep CI green",
		Role:         "CI Reliability Engineer",
		Charter:      "investigate failures, open issues",
		AutonomyTier: employee.Tier3Autonomous,
		EscalatesTo:  []string{"user"},
		Constraints: employee.ConstitutionalConstraints{
			RiskCeiling: employee.RiskCeilingMedium,
		},
		Version: 1,
	}
	if trigger {
		c.Constraints.EscalationTriggers = []employee.EscalationTrigger{
			{On: employee.EscalateOnTool, Match: "shell_execute", Reason: "shell needs signoff"},
		}
	}
	return c
}

// escMatchingCandidate always matches the shell_execute tool trigger.
var escMatchingCandidate = `{"candidates":[{"title":"shell op","description":"d","prompt":"run shell_execute to fix CI"}]}`

// escLiveLoop builds a tier-3 loop wired exactly like the daemon hire seam
// (goal_loop_hire.go): gate from escalationGateForTier, real stub executor
// chain, no goal store (decideTier3's cap checks see no active goal).
func escLiveLoop(t *testing.T, id string, c *employee.Constitution) (*employee.GoalLoop, *escStubReflector, *escStubExecutor, *escStubPlanner) {
	t.Helper()
	gate := escalationGateForTier(c, id, slog.New(slog.DiscardHandler))
	if gate == nil {
		t.Fatal("tier-3 constitution must produce a gate")
	}
	reflector := &escStubReflector{}
	executor := &escStubExecutor{}
	planner := &escStubPlanner{}
	loop := employee.NewGoalLoop(id, c, nil, slog.New(slog.DiscardHandler)).
		WithEscalationGate(gate).
		WithReflector(reflector).
		WithExecutor(executor).
		WithPlanner(planner)
	return loop, reflector, executor, planner
}

func escDecide(t *testing.T, loop *employee.GoalLoop, reflector *escStubReflector, willExecute bool) {
	t.Helper()
	reflector.reset()
	reflector.queue(escMatchingCandidate) // assess
	if willExecute {
		reflector.queue(`{"health":"healthy"}`) // reflect (executed round)
	}
	if err := loop.Decide(context.Background(), employee.TriggerEvent{
		Source:  "cron",
		Topic:   "*/15 * * * *",
		FiredAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("Decide: %v", err)
	}
}

// Pin (a): rehire over a LIVE tier-3 loop with a CHANGED constitution —
// the next escalation decision must enforce the NEW charter: the candidate
// that escalated under the old charter now executes autonomously.
func TestEscalationGateUsesLiveConstitutionAfterRehire(t *testing.T) {
	old := escTier3Constitution(true) // escalates shell_execute
	loop, reflector, executor, planner := escLiveLoop(t, "emp-m8-a", old)

	escDecide(t, loop, reflector, false)
	if got := planner.calls.Load(); got != 1 {
		t.Fatalf("round 1 (old charter): planner calls = %d, want 1 (escalated to signoff)", got)
	}
	if got := executor.calls.Load(); got != 0 {
		t.Fatalf("round 1 (old charter): executor calls = %d, want 0", got)
	}

	// Rehire over the live loop: Manager.deliverHireConstitutionToLiveLoop
	// → loop.SetConstitution(new). The NEW charter drops the trigger.
	rehired := escTier3Constitution(false)
	loop.SetConstitution(rehired)

	escDecide(t, loop, reflector, true)
	if got := executor.calls.Load(); got != 1 {
		t.Fatalf("round 2 (new charter): executor calls = %d, want 1 (new charter enforces full autonomy)", got)
	}
	if got := planner.calls.Load(); got != 1 {
		t.Fatalf("round 2 (new charter): planner calls = %d, want 1 (no NEW escalation under the new charter)", got)
	}
}

// Pin (d): rehire with an UNCHANGED constitution is behavior-identical —
// the gate keeps escalating the same candidate after the swap.
func TestEscalationGateUnchangedConstitutionRehireIdentical(t *testing.T) {
	old := escTier3Constitution(true)
	loop, reflector, executor, planner := escLiveLoop(t, "emp-m8-d", old)

	escDecide(t, loop, reflector, false)
	if got := planner.calls.Load(); got != 1 || executor.calls.Load() != 0 {
		t.Fatalf("round 1: plan=%d exec=%d, want plan=1 exec=0", planner.calls.Load(), executor.calls.Load())
	}

	// Rehire delivering an identical charter (fresh decode, same content).
	loop.SetConstitution(escTier3Constitution(true))

	escDecide(t, loop, reflector, false)
	if got := planner.calls.Load(); got != 2 {
		t.Fatalf("round 2 (unchanged charter): planner calls = %d, want 2 (still escalates)", got)
	}
	if got := executor.calls.Load(); got != 0 {
		t.Fatalf("round 2 (unchanged charter): executor calls = %d, want 0", got)
	}
}

// Pin (c): retire→rehire and rehire→retire compose. Retire deletes the
// loop (manager.go goalLoops delete), so the rehire builds a FRESH gate
// from the new constitution; the retired gate object is dropped with the
// loop — but a late call on the dropped closure (in-flight round racing
// the delete) must still evaluate consistently, never wedge.
func TestEscalationGateRetireRehireComposes(t *testing.T) {
	old := escTier3Constitution(true)
	retiredGate := escalationGateForTier(old, "emp-m8-c", slog.New(slog.DiscardHandler))
	if retiredGate == nil {
		t.Fatal("tier-3 constitution must produce a gate")
	}
	cand := employee.CandidatePlan{Title: "shell op", Prompt: "run shell_execute to fix CI"}

	// Pre-retire: old gate enforces the old charter.
	if esc, _ := retiredGate(old, cand); !esc {
		t.Fatal("pre-retire: old gate must escalate under old charter")
	}

	// RETIRE→REHIRE: fresh gate from the NEW charter (construction-time
	// binding, exactly what registerGoalLoopFor builds for the rehire).
	rehired := escTier3Constitution(false)
	rehired.Version = 2
	freshGate := escalationGateForTier(rehired, "emp-m8-c", slog.New(slog.DiscardHandler))
	if freshGate == nil {
		t.Fatal("rehired tier-3 constitution must produce a fresh gate")
	}
	if esc, _ := freshGate(rehired, cand); esc {
		t.Fatal("retire→rehire: fresh gate must NOT escalate under the new charter")
	}

	// REHIRE→RETIRE: the loop (and its gate) is deleted; a late call on
	// the dropped closure — the in-flight-race shape — stays consistent
	// with the charter it was built from and never panics.
	if esc, reason := retiredGate(old, cand); !esc || !strings.Contains(reason, "shell needs signoff") {
		t.Fatalf("rehire→retire: dropped gate late call = (%v, %q), want consistent escalate + old reason", esc, reason)
	}
}
