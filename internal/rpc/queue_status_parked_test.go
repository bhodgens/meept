package rpc

// 05-navigation TEST-GATE T6 (leaf 00T-gate.md, matrix F12c; leaf
// 03-restore-queue-visibility T2; audit B5).
//
// Pins queue_status parked/planning visibility: chat.queue_status must
// report the session's non-terminal TASK states (task_states
// []{task_id,state,name}), not just the running-loop queue depths.
// Today a parked/planning/awaiting_approval task with no active loop
// answers all zeros - the work is invisible (B5).
//
// RED today: handleStatus returns only steering_depth/followup_depth/
// is_active/generation; no task_states key exists. The lookup must be
// session-scoped (never cross-session) and work with NO active queue.

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/task"
)

// gateParkedStore opens a real task store in the test's temp dir and
// seeds one planning + one awaiting_approval task linked to sess-parked,
// plus one executing task linked to a DIFFERENT session (the
// cross-session leak probe).
func gateParkedStore(t *testing.T) *task.Store {
	t.Helper()
	store, err := task.NewStore(filepath.Join(t.TempDir(), "tasks.db"), nil)
	if err != nil {
		t.Fatalf("task store: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	now := time.Now().UTC()
	seed := []struct {
		id, name, session string
		state             task.TaskState
	}{
		{"task-plan-1", "quartz planning work", "sess-parked", task.StatePlanning},
		{"task-approval-1", "quartz approval wait", "sess-parked", task.StateAwaitingApproval},
		{"task-other-session", "foreign executing work", "sess-other", task.StateExecuting},
	}
	for _, s := range seed {
		tk := &task.Task{
			ID:        s.id,
			Name:      s.name,
			State:     s.state,
			CreatedAt: now,
			UpdatedAt: now,
		}
		if err := store.Create(tk); err != nil {
			t.Fatalf("create task %s: %v", s.id, err)
		}
		if err := store.LinkSession(s.id, s.session); err != nil {
			t.Fatalf("link task %s: %v", s.id, err)
		}
	}
	return store
}

// gateQueueStatus calls chat.queue_status through the registered handler
// (the same dispatch the TUI/GUI queue views use) and decodes the result.
func gateQueueStatus(t *testing.T, h *QueueHandler, convID string) queueStatusResult {
	t.Helper()
	params, err := json.Marshal(map[string]any{"conversation_id": convID})
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	result, err := h.handleStatus(context.Background(), params)
	if err != nil {
		t.Fatalf("handleStatus: %v", err)
	}
	resp, ok := result.(queueStatusResult)
	if !ok {
		t.Fatalf("handleStatus result is %T, want queueStatusResult", result)
	}
	return resp
}

// TestQueueStatusParked pins the parked/planning visibility contract:
// with NO active loop queue, queue_status still lists the session's
// non-terminal tasks with their states.
func TestQueueStatusParked(t *testing.T) {
	store := gateParkedStore(t)
	reg := agent.NewAgentRegistry(agent.RegistryConfig{TaskStore: store})
	t.Cleanup(func() { reg.Close() })
	h := NewQueueHandler(reg)

	resp := gateQueueStatus(t, h, "sess-parked")

	rows := resp.TaskStates
	if rows == nil {
		t.Fatalf("queue_status has no task_states - parked/planning work is invisible (B5; zeros-only payload): %+v", resp)
	}

	byID := map[string]queueTaskState{}
	for _, row := range rows {
		if row.TaskID == "" {
			t.Errorf("task_states row missing task_id: %+v", row)
			continue
		}
		if row.State == "" || row.Name == "" {
			t.Errorf("task_states row %s missing state/name (contract: {task_id,state,name}): %+v", row.TaskID, row)
		}
		byID[row.TaskID] = row
	}

	plan, ok := byID["task-plan-1"]
	if !ok {
		t.Errorf("planning task task-plan-1 not listed in task_states (parked/planning invisible; B5): %+v", rows)
	} else if plan.State != "planning" {
		t.Errorf("task-plan-1 state = %v, want planning", plan.State)
	}
	approval, ok := byID["task-approval-1"]
	if !ok {
		t.Errorf("awaiting_approval task task-approval-1 not listed in task_states: %+v", rows)
	} else if approval.State != "awaiting_approval" {
		t.Errorf("task-approval-1 state = %v, want awaiting_approval", approval.State)
	}

	// Session scoping: the other session's task must never leak.
	if _, leaked := byID["task-other-session"]; leaked {
		t.Errorf("task_states leaked a task from another session (must be session-scoped): %+v", rows)
	}
}

// TestQueueStatusParkedWithActiveQueue pins the combined arm: an active
// steering queue AND parked tasks both surface (depths keep working,
// task_states is additive - C3 resolution unchanged).
func TestQueueStatusParkedWithActiveQueue(t *testing.T) {
	store := gateParkedStore(t)
	reg := agent.NewAgentRegistry(agent.RegistryConfig{TaskStore: store})
	t.Cleanup(func() { reg.Close() })

	q := agent.NewMessageQueue(agent.WithQueueAgentID("gate"))
	reg.RegisterActiveQueue("sess-parked", q, nil)
	if err := q.Steer(context.Background(), "change approach", "gate"); err != nil {
		t.Fatalf("steer: %v", err)
	}

	h := NewQueueHandler(reg)
	resp := gateQueueStatus(t, h, "sess-parked")

	if resp.SteeringDepth != 1 {
		t.Errorf("steering_depth = %v, want 1 (existing depth contract must survive)", resp.SteeringDepth)
	}
	if resp.TaskStates == nil {
		t.Errorf("queue_status with an active queue still omits task_states (parked work invisible beside the loop; B5): %+v", resp)
	}
}
