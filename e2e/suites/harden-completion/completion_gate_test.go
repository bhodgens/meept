//go:build e2e

// G-INT gate suite (plans/20261218-review-hardening, HI-1 strict completion
// semantics; matrix rows F1). In-process against the real internal/task
// Store/Registry and internal/agent TacticalScheduler — the mission-reopen
// T-G3 precedent for module-internal gate assertions (Dispatch Addendum A1
// point 3). No daemon needed: every HI-1 decision is a library-level gate.
//
// Consumed contract symbols (frozen names; undefined today -> the file is
// compile-RED until impl leaves 01/02 ship them):
//
//	config.Config.Agent.CompletionStrict            (agent.completion_strict, default true)
//	task.StepNeedsInfo                               (HI-1 D2 step terminal state)
//	task.TaskStep.Unreviewed                         (HI-1 D1 persisted stamp)
//	(*task.Task).AllStepsHaveTerminalEvidence()      (HI-1 D3 helper, leaf 02 exposes)
//
// strict=false regression pins (rollback flag, Open Question 2) live in the
// same table: today's behavior must stay byte-identical under false.
package harden_completion

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/task"
)

// gateDevNull discards scheduler/store log output during gate runs.
type gateDevNull struct{}

func (gateDevNull) Write(p []byte) (int, error) { return len(p), nil }

var _ io.Writer = gateDevNull{}

func gateLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(gateDevNull{}, nil))
}

// ---------------------------------------------------------------------------
// Symbol pins (compile-RED until HI-1 ships)
// ---------------------------------------------------------------------------

// TestStrictCompletion_ContractSymbols pins the frozen HI-1 surface: the
// config flag with its owner-ruled default (Open Question 2: TRUE), and the
// D3 helper on Task. RED: unknown field CompletionStrict / method not on
// *task.Task (compile), not an assertion.
func TestStrictCompletion_ContractSymbols(t *testing.T) {
	// HI-1 flag identity + default: agent.completion_strict defaults true.
	def := config.DefaultConfig()
	if !def.Agent.CompletionStrict {
		t.Fatalf("config default: agent.completion_strict = false, want true (owner ruling 2026-12-18, master.md Open Question 2)")
	}
	cfg := config.DefaultConfig()
	cfg.Agent.CompletionStrict = false // rollback flag must be settable

	// HI-1 D3 helper (name frozen by leaf 02's Exposes section).
	var _ interface {
		AllStepsHaveTerminalEvidence() bool
	} = (*task.Task)(nil)
}

// TestStrictCompletion_NeedsInfo pins HI-1 D2: the needs_info verdict lands
// the step in the terminal StepNeedsInfo state (NOT silent completion) and
// the task moves to StateAwaitingApproval via a legal edge.
// RED: undefined: task.StepNeedsInfo (compile).
func TestStrictCompletion_NeedsInfo(t *testing.T) {
	// The step state must join the terminal set — D2: "step -> terminal
	// StepNeedsInfo state".
	if !task.StepNeedsInfo.IsTerminal() {
		t.Fatalf("HI-1 D2: StepNeedsInfo.IsTerminal() = false; needs_info steps are terminal states (step lifecycle enum, internal/task/step.go), no silent completion path may keep them open")
	}
	if task.StepNeedsInfo.String() != "needs_info" {
		t.Fatalf("HI-1 D2: StepNeedsInfo wire string = %q, want \"needs_info\" (enum-string passthrough contract, master.md C3 graph note)", task.StepNeedsInfo.String())
	}
	// The task edge D2 needs: executing -> awaiting_approval must be legal
	// in the SINGLE enforcement source (taskTransitions), otherwise the
	// needs_info terminalizer cannot move the task to approval without a
	// raw SetState bypass.
	tk := task.NewTask("hi1-d2-edge", "needs_info awaiting_approval edge")
	tk.SetState(task.StateExecuting)
	if err := tk.SetStateChecked(task.StateAwaitingApproval); err != nil {
		t.Fatalf("HI-1 D2: executing -> awaiting_approval rejected (%v); the needs_info force-complete must route through a legal edge instead of completing silently", err)
	}
}

// ---------------------------------------------------------------------------
// D1: review-disabled terminalize path (internal/agent/tactical.go:2290-2296
// anchor) — an unreviewed, evidence-less step must block StateCompleted
// under completion_strict.
// ---------------------------------------------------------------------------

func newGateScheduler(t *testing.T) (*agent.TacticalScheduler, *task.Store, *bus.MessageBus, func()) {
	t.Helper()
	store, err := task.NewStore(t.TempDir()+"/tasks.db", gateLogger())
	if err != nil {
		t.Fatalf("harden-completion: new task store: %v", err)
	}
	msgBus := bus.New(nil, gateLogger())
	ts := agent.NewTacticalScheduler(agent.TacticalSchedulerConfig{
		StepStore: store.StepStore(),
		TaskStore: store,
		Bus:       msgBus,
		Logger:    gateLogger(),
		// No ReviewManager: OnJobCompleted takes the review-disabled branch
		// (the D1 anchor path) byte-identically to production.
	})
	return ts, store, msgBus, func() { store.Close() }
}

func gateJobResult(t *testing.T, resultText string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"success": true, "result": resultText})
	if err != nil {
		t.Fatalf("harden-completion: marshal job result: %v", err)
	}
	return raw
}

// TestStrictCompletion_Unreviewed drives the real OnJobCompleted flow: a
// single step completes with no review flow (review disabled) and no tool
// evidence rows. HI-1 D1 pins: the step is stamped Unreviewed=true, and
// under the strict default the task CANNOT reach StateCompleted.
// RED: task.TaskStep.Unreviewed undefined (compile); once it compiles, the
// behavior assertion fails today because no completion check exists.
func TestStrictCompletion_Unreviewed(t *testing.T) {
	ts, store, _, cleanup := newGateScheduler(t)
	defer cleanup()
	ctx := context.Background()

	parent := task.NewTask("hi1-d1-unreviewed", "review-disabled, evidence-less step")
	parent.TotalJobs = 1
	parent.SetState(task.StateExecuting)
	if err := store.Create(parent); err != nil {
		t.Fatalf("harden-completion: create task: %v", err)
	}

	step := task.NewTaskStep(parent.ID, "do the thing", 0)
	step.State = task.StepScheduled
	if err := store.StepStore().Create(step); err != nil {
		t.Fatalf("harden-completion: create step: %v", err)
	}
	if err := store.StepStore().SetJobID(step.ID, "job-hi1-d1"); err != nil {
		t.Fatalf("harden-completion: set job id: %v", err)
	}

	if err := ts.OnJobCompleted(ctx, "job-hi1-d1", gateJobResult(t, "done, trust me")); err != nil {
		t.Fatalf("harden-completion: OnJobCompleted: %v", err)
	}

	gotStep, err := store.StepStore().GetByID(step.ID)
	if err != nil || gotStep == nil {
		t.Fatalf("harden-completion: reload step: %v", err)
	}
	// D1 stamp: the review-disabled terminalize path must record that no
	// review/validation flow ran.
	if !gotStep.Unreviewed {
		t.Fatalf("HI-1 D1: step terminalized via the review-disabled path carries Unreviewed=false; the terminalizeStepCompleted seam must stamp the flag so the completion gate can see the gap")
	}
	if len(gotStep.Evidence) != 0 {
		t.Fatalf("harden-completion fixture drift: seeded step unexpectedly carries %d evidence rows", len(gotStep.Evidence))
	}

	gotTask, err := store.GetByID(parent.ID)
	if err != nil || gotTask == nil {
		t.Fatalf("harden-completion: reload task: %v", err)
	}
	// D1 gate: unreviewed + zero evidence => no silent completion under
	// the strict default.
	if gotTask.State == task.StateCompleted {
		t.Fatalf("HI-1 D1: task completed with an Unreviewed, evidence-less step — completion_strict=true must block StateCompleted via the completion check (tactical.go completion gate) until leaf 01 ships it")
	}
}

// ---------------------------------------------------------------------------
// D3: Registry.CompleteJob count-only auto-complete
// (internal/task/registry.go:672+ anchor).
// ---------------------------------------------------------------------------

// TestStrictCompletion_CountOnly seeds an executing task whose only step is
// successfully-terminal with ZERO evidence rows, fills the job counters,
// and calls CompleteJob. HI-1 D3: under the strict default, auto-complete
// additionally requires AllStepsHaveTerminalEvidence, so the task must not
// reach StateCompleted. (Legacy jobs-only tasks with NO step rows keep
// today's count rule + Info marker — leaf 02's documented fallback; the
// existing registry_completejob pins stay green, so this gate deliberately
// seeds a step row.)
// RED: *task.Task has no AllStepsHaveTerminalEvidence method (compile);
// once shipped, the assertion fails today because CompleteJob ignores
// evidence.
func TestStrictCompletion_CountOnly(t *testing.T) {
	dbPath := t.TempDir() + "/tasks.db"
	reg, err := task.NewRegistry(dbPath, nil, gateLogger())
	if err != nil {
		t.Fatalf("harden-completion: new task registry: %v", err)
	}
	defer reg.Close()
	ctx := context.Background()

	created, err := reg.Create(ctx, "hi1-d3-countonly", "count-only auto-complete fixture")
	if err != nil {
		t.Fatalf("harden-completion: create: %v", err)
	}
	if err := reg.UpdateState(ctx, created.ID, task.StateExecuting); err != nil {
		t.Fatalf("harden-completion: to executing: %v", err)
	}

	// One successfully-terminal step, no Evidence rows.
	step := task.NewTaskStep(created.ID, "self-reported complete", 0)
	step.State = task.StepCompleted
	if err := reg.StepStore().Create(step); err != nil {
		t.Fatalf("harden-completion: seed step: %v", err)
	}

	// A bare Task loaded from the store must grade the D3 predicate:
	// terminal step without evidence => helper reports not-eligible.
	tk, err := reg.Get(ctx, created.ID)
	if err != nil || tk == nil {
		t.Fatalf("harden-completion: get task: %v", err)
	}
	if tk.AllStepsHaveTerminalEvidence() {
		t.Fatalf("HI-1 D3: AllStepsHaveTerminalEvidence() = true for a terminal step with zero Evidence rows — the helper predicate is wrong (or fixture drift)")
	}

	if err := reg.IncrementJobCount(ctx, created.ID); err != nil {
		t.Fatalf("harden-completion: increment: %v", err)
	}
	if err := reg.CompleteJob(ctx, created.ID); err != nil {
		t.Fatalf("harden-completion: CompleteJob: %v", err)
	}

	got, err := reg.Get(ctx, created.ID)
	if err != nil || got == nil {
		t.Fatalf("harden-completion: reload: %v", err)
	}
	if got.CompletedJobs != got.TotalJobs || got.TotalJobs != 1 {
		t.Fatalf("bookkeeping drift: counters %d/%d, want 1/1 (D3 blocks the TRANSITION, not the counters — M-3 precedent)", got.CompletedJobs, got.TotalJobs)
	}
	if got.State == task.StateCompleted {
		t.Fatalf("HI-1 D3: count-only CompleteJob auto-completed a task whose terminal steps lack evidence — under completion_strict=true the registry must gate the auto-complete on AllStepsHaveTerminalEvidence() until leaf 02 ships it")
	}
}

// TestStrictCompletion_CountOnly_StrictFalse is the D3 rollback mirror
// (leaf 02 T2): with SetCompletionStrict(false) the SAME fixture — legal
// executing state, terminal evidence-less step, counter parity — must
// auto-complete exactly as pre-HI-1. Strict=false restores today's behavior
// byte-identically (master.md HI-1 ruling), so the gate must not consult
// evidence at all on that path.
func TestStrictCompletion_CountOnly_StrictFalse(t *testing.T) {
	reg, err := task.NewRegistry(t.TempDir()+"/tasks.db", nil, gateLogger())
	if err != nil {
		t.Fatalf("harden-completion: new task registry: %v", err)
	}
	defer reg.Close()
	reg.SetCompletionStrict(false)
	ctx := context.Background()

	created, err := reg.Create(ctx, "hi1-d3-strict-false", "rollback pin: count-only restored")
	if err != nil {
		t.Fatalf("harden-completion: create: %v", err)
	}
	if err := reg.UpdateState(ctx, created.ID, task.StateExecuting); err != nil {
		t.Fatalf("harden-completion: to executing: %v", err)
	}
	step := task.NewTaskStep(created.ID, "self-reported complete", 0)
	step.State = task.StepCompleted
	if err := reg.StepStore().Create(step); err != nil {
		t.Fatalf("harden-completion: seed step: %v", err)
	}
	if err := reg.IncrementJobCount(ctx, created.ID); err != nil {
		t.Fatalf("harden-completion: increment: %v", err)
	}
	if err := reg.CompleteJob(ctx, created.ID); err != nil {
		t.Fatalf("harden-completion: CompleteJob: %v", err)
	}

	got, err := reg.Get(ctx, created.ID)
	if err != nil || got == nil {
		t.Fatalf("harden-completion: reload: %v", err)
	}
	if got.State != task.StateCompleted {
		t.Fatalf("HI-1 D3 rollback: strict=false state = %s, want completed — SetCompletionStrict(false) must restore the legacy count-only auto-complete byte-identically (same fixture the strict pin blocks)", got.State)
	}
}
