//go:build e2e && harden_routing_pending

// TestBlockedState_* are the G-RTS F10 pins for HI-4 (leaf 12): 'blocked'
// becomes a first-class, NON-terminal TaskState. Edge set is frozen by the
// master contract: pending->blocked and planning->blocked legal;
// blocked->executing / blocked->cancelled / blocked->failed legal;
// completed->blocked illegal. validateTaskStateString (via
// Registry.UpdateState) must accept "blocked", and IsTerminal must stay
// false for it. Compile-RED today: task.StateBlocked does not exist.
package harden_routing

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/task"
)

func TestBlockedState_Legal(t *testing.T) {
	cases := []struct {
		from, to task.TaskState
	}{
		{task.StatePending, task.StateBlocked},
		{task.StatePlanning, task.StateBlocked},
		{task.StateBlocked, task.StateExecuting},
		{task.StateBlocked, task.StateCancelled},
		{task.StateBlocked, task.StateFailed},
	}
	for _, tc := range cases {
		tsk := task.NewTask("gate-blocked", "HI-4 pin")
		tsk.State = tc.from
		if err := tsk.SetStateChecked(tc.to); err != nil {
			t.Errorf("legal edge %s -> %s rejected: %v", tc.from, tc.to, err)
		}
	}

	// blocked is non-terminal (HI-4: "terminal? NO").
	b := task.NewTask("gate-nonterminal", "HI-4 pin")
	b.State = task.StateBlocked
	if b.State.IsTerminal() {
		t.Errorf("StateBlocked.IsTerminal() = true, want false (blocked is non-terminal)")
	}
	if !task.ValidTaskState(task.StateBlocked) {
		t.Errorf("ValidTaskState(StateBlocked) = false, want true")
	}
	if task.StateBlocked.String() != "blocked" {
		t.Errorf("StateBlocked.String() = %q, want %q", task.StateBlocked.String(), "blocked")
	}

	// The write-path state-string gate must accept "blocked": an Update
	// with the new enum must not fail with ErrInvalidTaskState.
	reg, err := task.NewRegistry(filepath.Join(t.TempDir(), "tasks.db"), nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("task.NewRegistry: %v", err)
	}
	tsk, err := reg.Create(context.Background(), "gate-store", "HI-4 store pin")
	if err != nil {
		t.Fatalf("registry create: %v", err)
	}
	if err := reg.UpdateState(context.Background(), tsk.ID, task.StateBlocked); err != nil {
		t.Errorf("UpdateState(pending -> blocked): %v, want accepted (pending->blocked is a legal HI-4 edge)", err)
	}
	got, err := reg.Get(context.Background(), tsk.ID)
	if err != nil {
		t.Fatalf("registry get: %v", err)
	}
	if got.State != task.StateBlocked {
		t.Errorf("persisted state = %q, want %q", got.State, task.StateBlocked)
	}
}

func TestBlockedState_Illegal(t *testing.T) {
	// completed -> blocked is illegal (the only completed out-edge stays
	// the C4 evaluator-reopen to executing).
	tsk := task.NewTask("gate-illegal", "HI-4 pin")
	tsk.State = task.StateCompleted
	err := tsk.SetStateChecked(task.StateBlocked)
	if err == nil {
		t.Fatalf("completed -> blocked accepted, want ErrInvalidTransition (HI-4 edge set is exact)")
	}
	if !errors.Is(err, task.ErrInvalidTransition) {
		t.Errorf("completed -> blocked error = %v, want wraps ErrInvalidTransition", err)
	}
	if tsk.State != task.StateCompleted {
		t.Errorf("illegal edge mutated state to %q, want unchanged completed", tsk.State)
	}
}
