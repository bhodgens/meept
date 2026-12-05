package agent

// Issue #172 pin (b): terminal-relay idempotency per turn id.
//
// The task-end relay (publishTaskTerminalRelay) must publish EXACTLY ONE
// turn.terminal per turn id. A duplicate task.completed delivery or a
// completed/failed race on the same task must not send a second terminal
// to a client that already got its answer. Contrast invariant: the
// handler's own async-ack parked terminal never claims the id — the relay
// is the real result and must still flow (suppressing it would reintroduce
// the #172 hang).

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/pkg/models"
)

// relayCompletedTask pushes a task.completed event through the handler's
// subscribed funnel (same wiring as the #172 outcome pin).
func relayCompletedTask(t *testing.T, h *ChatHandler, taskID, result string) {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{
		"task_id":         taskID,
		"name":            "approved quick plan",
		"completed_jobs":  1,
		"total_jobs":      1,
		"linked_sessions": []string{},
		"result":          result,
		"status":          "completed",
	})
	h.handleTaskCompleted(&models.BusMessage{
		ID:        "tc-" + taskID + "-" + result,
		Type:      models.MessageTypeEvent,
		Source:    "test",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	})
}

// TestIssue172_DuplicateTaskCompletedPublishesOneTerminal pins idempotency
// per turn id: the same task completing twice relays ONE terminal.
//
// RED-PROOF: disabling the claimTurnTerminalRelay guard in
// publishTaskTerminalRelay lets the second delivery through, and the
// second-event assertion fails ("unexpected second turn.terminal").
func TestIssue172_DuplicateTaskCompletedPublishesOneTerminal(t *testing.T) {
	reg, err := task.NewRegistry(filepath.Join(t.TempDir(), "tasks.db"), bus.New(nil, slogDiscardLogger()), slogDiscardLogger())
	if err != nil {
		t.Fatalf("task registry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	h := newTestChatHandlerWithBus(t)
	h.SetTurnRegistry(NewTurnRegistry())
	h.SetTaskStore(reg.Store())

	const originalTurnID = "turn-parked-172-dup"
	const resumedTaskID = "task-resumed-172-dup"
	h.turnRegistry.Register(originalTurnID, "conv-172-dup")
	h.completeTurn(originalTurnID)

	tk := task.NewTask("approved quick plan", "do the planned work")
	tk.ID = resumedTaskID
	tk.TurnID = originalTurnID
	if err := reg.Store().Create(tk); err != nil {
		t.Fatalf("create resumed task: %v", err)
	}

	sub := h.bus.Subscribe("test-172-dup", "turn.terminal")
	defer h.bus.Unsubscribe(sub)

	relayCompletedTask(t, h, resumedTaskID, "the planned work is done")
	ev := waitTurnTerminal(t, sub)
	if ev.TurnID != originalTurnID {
		t.Errorf("turn.terminal turn_id = %q, want %q", ev.TurnID, originalTurnID)
	}
	if ev.Status != "completed" {
		t.Errorf("status = %q, want completed", ev.Status)
	}

	// The duplicate delivery (re-published task.completed) must be
	// suppressed: exactly one terminal per turn id.
	relayCompletedTask(t, h, resumedTaskID, "the planned work is done")
	assertNoSecondTurnTerminal(t, sub)
}

// TestIssue172_CompletedFailedRacePublishesOneTerminal pins the race shape:
// a task.failed arriving after the task's completed relay fires must not
// send a second terminal under the same turn id.
func TestIssue172_CompletedFailedRacePublishesOneTerminal(t *testing.T) {
	reg, err := task.NewRegistry(filepath.Join(t.TempDir(), "tasks.db"), bus.New(nil, slogDiscardLogger()), slogDiscardLogger())
	if err != nil {
		t.Fatalf("task registry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	h := newTestChatHandlerWithBus(t)
	h.SetTurnRegistry(NewTurnRegistry())
	h.SetTaskStore(reg.Store())

	const originalTurnID = "turn-parked-172-race"
	const resumedTaskID = "task-resumed-172-race"
	h.turnRegistry.Register(originalTurnID, "conv-172-race")
	h.completeTurn(originalTurnID)

	tk := task.NewTask("approved quick plan", "do the planned work")
	tk.ID = resumedTaskID
	tk.TurnID = originalTurnID
	if err := reg.Store().Create(tk); err != nil {
		t.Fatalf("create resumed task: %v", err)
	}

	sub := h.bus.Subscribe("test-172-race", "turn.terminal")
	defer h.bus.Unsubscribe(sub)

	relayCompletedTask(t, h, resumedTaskID, "the planned work is done")
	ev := waitTurnTerminal(t, sub)
	if ev.Status != "completed" {
		t.Errorf("status = %q, want completed", ev.Status)
	}

	// The late failed event on the SAME task must not double-terminal.
	payload, _ := json.Marshal(map[string]any{
		"task_id":         resumedTaskID,
		"name":            "approved quick plan",
		"error":           "late failure after completion",
		"linked_sessions": []string{},
	})
	h.handleTaskFailed(&models.BusMessage{
		ID:        "tf-172-race",
		Type:      models.MessageTypeEvent,
		Source:    "test",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	})
	assertNoSecondTurnTerminal(t, sub)
}

// TestIssue172_AckedParkedTerminalDoesNotBlockRelay pins the contrast
// invariant that keeps the fix honest: the handler's own async-ack parked
// terminal does NOT claim the turn id — the later task-end relay (the real
// result) must still flow to the awaiting client. Suppressing the relay
// here would reintroduce the exact #172 hang.
func TestIssue172_AckedParkedTerminalDoesNotBlockRelay(t *testing.T) {
	reg, err := task.NewRegistry(filepath.Join(t.TempDir(), "tasks.db"), bus.New(nil, slogDiscardLogger()), slogDiscardLogger())
	if err != nil {
		t.Fatalf("task registry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	h := newTestChatHandlerWithBus(t)
	h.SetTurnRegistry(NewTurnRegistry())
	h.SetTaskStore(reg.Store())

	const originalTurnID = "turn-parked-172-ack"
	const resumedTaskID = "task-resumed-172-ack"

	// Subscribe BEFORE the ack so the parked terminal is observable.
	sub := h.bus.Subscribe("test-172-ack", "turn.terminal")
	defer h.bus.Unsubscribe(sub)

	// The ack's own funnel terminal (status=parked, handler_case
	// async_dispatch) published at the bottom of handleRequest — replay
	// its exact effect on the claim map's world: the ack NEVER calls
	// claimTurnTerminalRelay, so the claim must still be free.
	h.turnRegistry.Register(originalTurnID, "conv-172-ack")
	h.completeTurn(originalTurnID)
	h.publishTurnTerminal(TurnTerminalEvent{
		ConversationID: "conv-172-ack",
		TurnID:         originalTurnID,
		HandlerCase:    "async_dispatch",
		Status:         "parked",
	})

	tk := task.NewTask("approved quick plan", "do the planned work")
	tk.ID = resumedTaskID
	tk.TurnID = originalTurnID
	if err := reg.Store().Create(tk); err != nil {
		t.Fatalf("create resumed task: %v", err)
	}

	// First terminal on the sub is the parked ack.
	ack := waitTurnTerminal(t, sub)
	if ack.Status != "parked" || ack.HandlerCase != "async_dispatch" {
		t.Fatalf("ack terminal = %q/%q, want parked/async_dispatch", ack.HandlerCase, ack.Status)
	}

	// The relay (the real result) must STILL publish under the same id.
	relayCompletedTask(t, h, resumedTaskID, "the planned work is done")
	ev := waitTurnTerminal(t, sub)
	if ev.TurnID != originalTurnID {
		t.Errorf("relay turn_id = %q, want the ORIGINAL parked turn id %q (suppressing the relay reintroduces the #172 hang)", ev.TurnID, originalTurnID)
	}
	if ev.Status != "completed" {
		t.Errorf("relay status = %q, want completed (the task outcome)", ev.Status)
	}
}

// TestIssue172_DifferentTurnsStillRelayIndependently guards the idempotency
// granularity: the claim is per TURN id, not global — a second parked turn
// whose own task completes must still get its terminal.
func TestIssue172_DifferentTurnsStillRelayIndependently(t *testing.T) {
	reg, err := task.NewRegistry(filepath.Join(t.TempDir(), "tasks.db"), bus.New(nil, slogDiscardLogger()), slogDiscardLogger())
	if err != nil {
		t.Fatalf("task registry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	h := newTestChatHandlerWithBus(t)
	h.SetTurnRegistry(NewTurnRegistry())
	h.SetTaskStore(reg.Store())

	const turnA = "turn-parked-172-a"
	const turnB = "turn-parked-172-b"
	const taskA = "task-resumed-172-a"
	const taskB = "task-resumed-172-b"
	for _, p := range [][2]string{{turnA, taskA}, {turnB, taskB}} {
		h.turnRegistry.Register(p[0], "conv-"+p[0])
		h.completeTurn(p[0])
		tk := task.NewTask("approved quick plan", "do the planned work")
		tk.ID = p[1]
		tk.TurnID = p[0]
		if err := reg.Store().Create(tk); err != nil {
			t.Fatalf("create resumed task: %v", err)
		}
	}

	sub := h.bus.Subscribe("test-172-multi", "turn.terminal")
	defer h.bus.Unsubscribe(sub)

	relayCompletedTask(t, h, taskA, "work a done")
	if ev := waitTurnTerminal(t, sub); ev.TurnID != turnA {
		t.Errorf("first relay turn_id = %q, want %q", ev.TurnID, turnA)
	}
	relayCompletedTask(t, h, taskB, "work b done")
	if ev := waitTurnTerminal(t, sub); ev.TurnID != turnB {
		t.Errorf("second relay turn_id = %q, want %q (per-turn-id granularity: distinct turns relay independently)", ev.TurnID, turnB)
	}
}
