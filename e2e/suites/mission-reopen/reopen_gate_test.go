//go:build e2e

// Leaf 06 half of the T-G3 gate suite (mission-control-foundation C4): the
// completed -> executing reopen edge and Task.Reopen(reason) against the
// real internal/task Store/Registry. Split mechanically from
// mission_reopen_test.go (f6b49338f) with zero assertion changes; the leaf
// 07 pins (EffectiveModel tier + goal.reopen) remain gated under
// mission_reopen_pending in verifier_gate_test.go. Do not weaken.
package mission_reopen

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/task"
)

// devNull discards the registry's log output during in-process gate tests.
type devNull struct{}

func (devNull) Write(p []byte) (int, error) { return len(p), nil }

var _ io.Writer = devNull{}

// ---------------------------------------------------------------------------
// TestTaskReopen_CompletedToExecutingAllowed (gate T1)
//
// Given: a completed task on a scratch task-registry DB (real Store/Registry,
//
//	same migration path the daemon uses).
//
// When:  Task.Reopen("evidence missing") is called and the task is persisted.
// Then:  the in-memory state is executing, the reloaded row is executing,
//
//	and a task_state_transitions audit row carrying the reason exists.
//
//	The same edge must be drivable through the checked Registry.UpdateState
//	path (the C4 edge is in the SINGLE enforcement source, taskTransitions).
//
// RED: undefined: task.Reopen (compile).
// ---------------------------------------------------------------------------

func TestTaskReopen_CompletedToExecutingAllowed(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tasks.db")
	reg, err := task.NewRegistry(dbPath, nil, slog.New(slog.NewTextHandler(devNull{}, nil)))
	if err != nil {
		t.Fatalf("mission-reopen: new registry: %v", err)
	}
	defer reg.Close()
	ctx := context.Background()

	// Seed a completed task through the real store: pending -> executing ->
	// completed (both legal edges today).
	created, err := reg.Create(ctx, "reopen-allowed", "gate T1 fixture")
	if err != nil {
		t.Fatalf("mission-reopen: create task: %v", err)
	}
	created.SetState(task.StateExecuting)
	if err := created.SetStateChecked(task.StateCompleted); err != nil {
		t.Fatalf("mission-reopen: seed completed: %v", err)
	}
	if err := reg.Update(ctx, created); err != nil {
		t.Fatalf("mission-reopen: persist seeded task: %v", err)
	}

	// --- Reopen helper (leaf 06 C4): completed -> executing, reason carried.
	tk, err := reg.Get(ctx, created.ID)
	if err != nil || tk == nil {
		t.Fatalf("mission-reopen: get task: %v", err)
	}
	if err := tk.Reopen("evidence missing"); err != nil {
		t.Fatalf("Reopen on a completed task must succeed once C4 lands, got: %v", err)
	}
	if tk.State != task.StateExecuting {
		t.Fatalf("after Reopen: state = %s, want executing", tk.State)
	}
	if err := reg.Update(ctx, tk); err != nil {
		t.Fatalf("mission-reopen: persist reopened task: %v", err)
	}
	// The persisted row must read back executing (audited write path, not
	// just an in-memory flip).
	reloaded, err := reg.Get(ctx, created.ID)
	if err != nil || reloaded == nil {
		t.Fatalf("mission-reopen: reload task: %v", err)
	}
	if reloaded.State != task.StateExecuting {
		t.Fatalf("reloaded state = %s, want executing", reloaded.State)
	}

	// Audit row: the leaf pins "task_state_transitions has a row" carrying the
	// reason. The transition-audited write path is the registry pattern at
	// internal/task/registry.go (SetStateChecked + reason row); leaf 06 must
	// route Reopen through an audited write so the row exists.
	assertTaskTransitionRow(t, dbPath, created.ID, "completed", "executing", "evidence missing")

	// --- The C4 edge must be legal via the checked registry path too (the
	// transition map is the SINGLE enforcement source; RPC/HTTP write surfaces
	// drive state through UpdateState).
	second, err := reg.Create(ctx, "reopen-via-registry", "gate T1 registry-path fixture")
	if err != nil {
		t.Fatalf("mission-reopen: create second task: %v", err)
	}
	second.SetState(task.StateExecuting)
	if err := second.SetStateChecked(task.StateCompleted); err != nil {
		t.Fatalf("mission-reopen: seed second completed: %v", err)
	}
	if err := reg.Update(ctx, second); err != nil {
		t.Fatalf("mission-reopen: persist second task: %v", err)
	}
	if err := reg.UpdateState(ctx, second.ID, task.StateExecuting); err != nil {
		t.Fatalf("Registry.UpdateState(completed -> executing) must be allowed once C4 lands, got: %v", err)
	}
	got, err := reg.Get(ctx, second.ID)
	if err != nil || got == nil {
		t.Fatalf("mission-reopen: get second task: %v", err)
	}
	if got.State != task.StateExecuting {
		t.Fatalf("second task state = %s, want executing", got.State)
	}
}

// ---------------------------------------------------------------------------
// TestTaskReopen_NonCompletedRejected (gate T2)
//
// Two halves:
//
//	a) Task.Reopen must ERROR on every non-completed state (executing,
//	   failed, cancelled, pending, planning, awaiting_approval, testing,
//	   rejected) and must not mutate the state.
//	b) The completed out-edge set is EXACTLY {executing} — asserted through
//	   exported behavior (SetStateChecked / Registry.UpdateState), which
//	   reads the unexported taskTransitions map: completed must reject
//	   transitions to every other state, and AllowedTransitionsText must
//	   advertise the reopen edge so error text across surfaces stays honest.
//
// RED: undefined: task.Reopen (compile).
// ---------------------------------------------------------------------------

func TestTaskReopen_NonCompletedRejected(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tasks.db")
	reg, err := task.NewRegistry(dbPath, nil, slog.New(slog.NewTextHandler(devNull{}, nil)))
	if err != nil {
		t.Fatalf("mission-reopen: new registry: %v", err)
	}
	defer reg.Close()
	ctx := context.Background()

	// (a) Reopen is accepted ONLY from completed.
	nonCompleted := []task.TaskState{
		task.StatePending,
		task.StatePlanning,
		task.StateAwaitingApproval,
		task.StateExecuting,
		task.StateTesting,
		task.StateFailed,
		task.StateRejected,
		task.StateCancelled,
	}
	for i, st := range nonCompleted {
		tk, err := reg.Create(ctx, "reopen-reject", "gate T2 fixture")
		if err != nil {
			t.Fatalf("mission-reopen: create fixture %d: %v", i, err)
		}
		// Direct seed via SetState — bypasses the edge table on purpose;
		// the fixture state itself is not under test.
		tk.SetState(st)
		if err := reg.Update(ctx, tk); err != nil {
			t.Fatalf("mission-reopen: persist fixture %d: %v", i, err)
		}
		fresh, err := reg.Get(ctx, tk.ID)
		if err != nil || fresh == nil {
			t.Fatalf("mission-reopen: get fixture %d: %v", i, err)
		}
		if err := fresh.Reopen("must be rejected from " + st.String()); err == nil {
			t.Fatalf("Reopen from %s must be rejected (C4: completed is the only legal source state)", st)
		}
		if fresh.State != st {
			t.Fatalf("rejected Reopen must not mutate state: %s -> %s", st, fresh.State)
		}
	}

	// (b) completed's ONLY out-edge is executing. SetStateChecked enforces
	// taskTransitions, so rejecting every other target (plus the C4 edge
	// being accepted — asserted in the allowed test) pins the exact shape.
	tk, err := reg.Create(ctx, "reopen-edge-shape", "gate T2 edge-shape fixture")
	if err != nil {
		t.Fatalf("mission-reopen: create edge-shape fixture: %v", err)
	}
	tk.SetState(task.StateExecuting)
	if err := tk.SetStateChecked(task.StateCompleted); err != nil {
		t.Fatalf("mission-reopen: seed edge-shape completed: %v", err)
	}
	for _, to := range []task.TaskState{
		task.StatePending,
		task.StatePlanning,
		task.StateAwaitingApproval,
		task.StateTesting,
		task.StateFailed,
		task.StateRejected,
		task.StateCancelled,
	} {
		// Fresh copy each probe so a hypothetical accepted edge can't leak.
		probe := *tk
		if err := probe.SetStateChecked(to); err == nil {
			t.Fatalf("completed -> %s must remain illegal (C4 adds EXACTLY the executing out-edge, no widening)", to)
		}
		if probe.State != task.StateCompleted {
			t.Fatalf("rejected SetStateChecked(completed -> %s) mutated state to %s", to, probe.State)
		}
	}
	// The positive edge on the same copy (guards against a test that only
	// ever saw rejections pass vacuously).
	if err := tk.SetStateChecked(task.StateExecuting); err != nil {
		t.Fatalf("completed -> executing must be legal once C4 lands: %v", err)
	}

	// The human-readable edge list (shipped verbatim on every transport's
	// error text) must name the reopen edge — the leaf 06 brief requires the
	// prose list to be updated with the map.
	if txt := task.AllowedTransitionsText(); !reopenEdgeAdvertised(txt) {
		t.Fatalf("AllowedTransitionsText must advertise the completed -> executing reopen edge once C4 lands; got: %q", txt)
	}
}

// reopenEdgeAdvertised reports whether the edge list names a completed ->
// executing edge in the shipped "<from> -> <targets>" prose shape, e.g.
// "completed -> executing".
func reopenEdgeAdvertised(text string) bool {
	for _, clause := range strings.Split(text, ";") {
		from, targets, ok := strings.Cut(strings.TrimSpace(clause), "->")
		if !ok {
			continue
		}
		if strings.TrimSpace(from) != "completed" {
			continue
		}
		for _, t := range strings.FieldsFunc(targets, func(r rune) bool { return r == '/' || r == ' ' }) {
			if t == "executing" {
				return true
			}
		}
	}
	return false
}

// assertTaskTransitionRow queries task_state_transitions for the reopen edge
// carrying the reason. Post-#252 the table has a task-keyed slot: TASK-level
// rows (reopen) carry task_id set and step_id NULL, so the scan reads
// step_id as a nullable string and matches on the task_id column. The gate
// pins the edge + reason, the contract C4 actually freezes.
func assertTaskTransitionRow(t *testing.T, dbPath, taskID, from, to, reason string) {
	t.Helper()
	db := openRW(t, dbPath)
	rows, err := db.Query(`SELECT COALESCE(step_id,''), COALESCE(task_id,''), COALESCE(reason,'') FROM task_state_transitions
		WHERE from_state = ? AND to_state = ?`, from, to)
	if err != nil {
		t.Fatalf("mission-reopen: query transitions: %v", err)
	}
	defer rows.Close()
	var seen []string
	for rows.Next() {
		var sid, tid, r string
		if err := rows.Scan(&sid, &tid, &r); err != nil {
			t.Fatalf("mission-reopen: scan transition: %v", err)
		}
		seen = append(seen, sid+"|"+tid+"|"+r)
		if tid == taskID && strings.Contains(r, reason) {
			return
		}
	}
	// Legacy shape tolerance: a STEP-level row carrying the reason (the
	// pre-#252 writer put the task id in the step_id slot).
	for _, rec := range seen {
		parts := strings.SplitN(rec, "|", 3)
		if len(parts) == 3 && parts[0] == taskID && strings.Contains(parts[2], reason) {
			return
		}
	}
	if len(seen) == 0 {
		t.Fatalf("reopen wrote no task_state_transitions audit row for %s (%s -> %s)", taskID, from, to)
	}
	t.Fatalf("audit rows %v none carry the reopen reason %q", seen, reason)
}
