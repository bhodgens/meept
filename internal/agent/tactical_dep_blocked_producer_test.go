package agent

// Issue #272 (HI-4 follow-up) pins: the dependency-cascade StateBlocked
// producer. When a blocker task terminalizes FAILED, its still-PENDING
// dependent tasks (Task.InheritedFrom == blocker id) must park at
// StateBlocked through the LEGAL pending -> blocked edge with blocked_by
// metadata; dependents already past pending (executing here) are untouched;
// the task.ev.update notification carries the state change so the kanban
// EventKindTask blocked classification picks it up.

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/task"
)

func TestBlockPendingDependents_PendingDependentGoesBlocked(t *testing.T) {
	ts, msgBus, cleanup := newTacticalTestSetup(t)
	defer cleanup()

	blockedSub := msgBus.Subscribe("test-dep-blocked", task.TopicTaskUpdate.Name)
	defer msgBus.Unsubscribe(blockedSub)

	blocker := newTestTask("task-272-blocker", "blocker that fails")
	if err := ts.taskStore.Create(blocker); err != nil {
		t.Fatalf("create blocker: %v", err)
	}

	dep := task.NewTask("task-272-dep", "pending dependent of the blocker")
	dep.WithInheritedFrom(blocker.ID) // the task→task dependency edge
	if err := ts.taskStore.Create(dep); err != nil {
		t.Fatalf("create dependent: %v", err)
	}

	ts.blockPendingDependents(blocker.ID, "blocker task failed (test)")

	got, err := ts.taskStore.GetByID(dep.ID)
	if err != nil || got == nil {
		t.Fatalf("get dependent: %v (nil: %v)", err, got == nil)
	}
	if got.State != task.StateBlocked {
		t.Errorf("dependent state = %q, want %q (pending -> blocked is a legal HI-4 edge)",
			got.State, task.StateBlocked)
	}
	if len(got.Metadata) == 0 {
		t.Fatal("dependent metadata empty, want blocked_by stamped")
	}
	var meta map[string]any
	if err := json.Unmarshal(got.Metadata, &meta); err != nil {
		t.Fatalf("unmarshal metadata: %v (%s)", err, string(got.Metadata))
	}
	if v, _ := meta["blocked_by"].(string); v != blocker.ID {
		t.Errorf("metadata blocked_by = %q, want %q", v, blocker.ID)
	}
	if v, _ := meta["blocked_reason"].(string); v == "" {
		t.Error("metadata blocked_reason empty, want the human-readable cause")
	}

	// The task.ev.update notification must carry the state change (the
	// wire path the kanban EventKindTask classifier and other state-driven
	// consumers read).
	select {
	case m, ok := <-blockedSub.Channel:
		if !ok {
			t.Fatal("task.ev.update subscriber closed")
		}
		var ev task.TaskUpdateEvent
		if err := json.Unmarshal(m.Payload, &ev); err != nil {
			t.Fatalf("decode TaskUpdateEvent: %v (%s)", err, string(m.Payload))
		}
		if ev.TaskID != dep.ID || ev.State != string(task.StateBlocked) {
			t.Errorf("task.ev.update = {%s, %s}, want {%s, blocked}", ev.TaskID, ev.State, dep.ID)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("no task.ev.update notification for the blocked dependent")
	}
}

func TestBlockPendingDependents_ExecutingDependentUntouched(t *testing.T) {
	ts, _, cleanup := newTacticalTestSetup(t)
	defer cleanup()

	blocker := newTestTask("task-272-blocker-exec", "blocker that fails")
	if err := ts.taskStore.Create(blocker); err != nil {
		t.Fatalf("create blocker: %v", err)
	}

	running := task.NewTask("task-272-exec-dep", "dependent already executing")
	running.WithInheritedFrom(blocker.ID)
	running.SetState(task.StateExecuting)
	if err := ts.taskStore.Create(running); err != nil {
		t.Fatalf("create executing dependent: %v", err)
	}

	ts.blockPendingDependents(blocker.ID, "blocker task failed (test)")

	got, err := ts.taskStore.GetByID(running.ID)
	if err != nil || got == nil {
		t.Fatalf("get executing dependent: %v (nil: %v)", err, got == nil)
	}
	if got.State != task.StateExecuting {
		t.Errorf("executing dependent state = %q, want untouched %q", got.State, task.StateExecuting)
	}
}

func TestBlockPendingDependents_UnrelatedTaskUntouched(t *testing.T) {
	ts, _, cleanup := newTacticalTestSetup(t)
	defer cleanup()

	blocker := newTestTask("task-272-blocker-unrel", "blocker that fails")
	if err := ts.taskStore.Create(blocker); err != nil {
		t.Fatalf("create blocker: %v", err)
	}

	// A pending task with NO dependency edge on the blocker.
	unrelated := task.NewTask("task-272-unrel", "pending task, unrelated")
	if err := ts.taskStore.Create(unrelated); err != nil {
		t.Fatalf("create unrelated task: %v", err)
	}

	ts.blockPendingDependents(blocker.ID, "blocker task failed (test)")

	got, err := ts.taskStore.GetByID(unrelated.ID)
	if err != nil || got == nil {
		t.Fatalf("get unrelated task: %v (nil: %v)", err, got == nil)
	}
	if got.State != task.StatePending {
		t.Errorf("unrelated task state = %q, want untouched pending", got.State)
	}
}
