package agent

// Issue #293(b) (owner ruling, HI-1 strict completion in review-disabled
// deployments): a task parked at awaiting_approval is waiting on a HUMAN.
// The Ralph loop must stand DOWN for it — no evidence re-evaluation, no
// replan, no "could not verify the work after N attempts" failure pushed to
// chat — while every non-parked task keeps the existing evidence/replan
// logic byte-identically.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/bhodgens/meept/internal/task"
)

// parkedRalphFixture seeds one awaiting_approval task in the loop's store
// and returns the loop plus its bus.
func parkedRalphFixture(t *testing.T) (*RalphLoop, string, func(topic string) int) {
	t.Helper()
	rl, messageBus := newCapTestRalphLoop(t)

	parked := task.NewTask("parked strict-completion task", "awaiting the operator's approval")
	parked.SetState(task.StateAwaitingApproval)
	if err := rl.taskStore.Create(parked); err != nil {
		t.Fatalf("create parked task: %v", err)
	}

	replanSub := messageBus.Subscribe("parked-replan", "orchestrator.replan")
	failSub := messageBus.Subscribe("parked-failed", "task.failed")
	pending := func(topic string) int {
		switch topic {
		case "orchestrator.replan":
			return len(replanSub.Channel)
		case "task.failed":
			return len(failSub.Channel)
		}
		return -1
	}
	return rl, parked.ID, pending
}

// TestRalphLoop_ParkedTaskStandsDown drives CheckCompletion +
// TriggerReplan for more cycles than the replan cap allows. A parked task
// must never report needsReplan, never publish orchestrator.replan, never
// publish task.failed, and must never be terminalized — the park owns the
// outcome.
func TestRalphLoop_ParkedTaskStandsDown(t *testing.T) {
	rl, taskID, pending := parkedRalphFixture(t)
	ctx := context.Background()

	// Evidence that matches NONE of the task's key terms: the exact shape
	// that made the loop read "Evidence insufficient" and fail the task.
	result, err := json.Marshal(map[string]any{
		"success":  true,
		"result":   "done",
		"evidence": []string{"unrelated evidence that matches none of the key terms"},
	})
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}

	for i := 0; i < rl.config.MaxIterations+1; i++ {
		isComplete, evidence, needsReplan := rl.CheckCompletion(ctx, taskID, result)
		if isComplete {
			t.Fatalf("cycle %d: CheckCompletion reported complete for an awaiting_approval task — a park is not a completion", i+1)
		}
		if needsReplan {
			t.Fatalf("cycle %d: CheckCompletion asked for a replan of an awaiting_approval task — the strict park must stand the loop down (issue #293(b))", i+1)
		}
		if len(evidence) != 0 {
			t.Fatalf("cycle %d: CheckCompletion returned evidence for a parked task (len=%d); no evidence evaluation should run", i+1, len(evidence))
		}
		if err := rl.TriggerReplan(ctx, taskID, evidence); err != nil {
			t.Fatalf("cycle %d: TriggerReplan: %v", i+1, err)
		}
	}

	if got := pending("orchestrator.replan"); got != 0 {
		t.Fatalf("orchestrator.replan published %d times for a parked task, want 0", got)
	}
	if got := pending("task.failed"); got != 0 {
		t.Fatalf("task.failed published %d times for a parked task, want 0 (the turn must not surface as 'could not verify the work after N attempts')", got)
	}
	if iterations := rl.GetIterationCount(taskID); iterations != 0 {
		t.Fatalf("iteration counter = %d for a parked task, want 0 — a stand-down must not consume the replan budget", iterations)
	}

	got, err := rl.taskStore.GetByID(taskID)
	if err != nil || got == nil {
		t.Fatalf("reload parked task: %v", err)
	}
	if got.State != task.StateAwaitingApproval {
		t.Fatalf("state = %s, want awaiting_approval — the park must survive every Ralph cycle", got.State)
	}
}

// TestRalphLoop_NonParkedTaskStillReplans is the allow side: an executing
// task with insufficient evidence keeps the pre-#293(b) behavior, so the
// stand-down is scoped to the park and nothing else.
func TestRalphLoop_NonParkedTaskStillReplans(t *testing.T) {
	rl, messageBus := newCapTestRalphLoop(t)
	ctx := context.Background()

	executing := task.NewTask("executing task", "pins the non-parked replan path")
	executing.SetState(task.StateExecuting)
	if err := rl.taskStore.Create(executing); err != nil {
		t.Fatalf("create executing task: %v", err)
	}
	replanSub := messageBus.Subscribe("executing-replan", "orchestrator.replan")

	result, err := json.Marshal(map[string]any{
		"success":  true,
		"result":   "done",
		"evidence": []string{"unrelated evidence that matches none of the key terms"},
	})
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}

	isComplete, evidence, needsReplan := rl.CheckCompletion(ctx, executing.ID, result)
	if isComplete || !needsReplan {
		t.Fatalf("CheckCompletion (executing) = (isComplete=%v, needsReplan=%v), want (false, true) — the stand-down must not leak beyond parked tasks", isComplete, needsReplan)
	}
	if err := rl.TriggerReplan(ctx, executing.ID, evidence); err != nil {
		t.Fatalf("TriggerReplan: %v", err)
	}
	if got := len(replanSub.Channel); got != 1 {
		t.Fatalf("orchestrator.replan published %d times for an executing task, want 1", got)
	}
}
