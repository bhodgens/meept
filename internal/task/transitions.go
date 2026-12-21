package task

import (
	"errors"
	"fmt"
	"slices"
)

// ErrInvalidTransition is returned when a task transition is not allowed.
var ErrInvalidTransition = errors.New("invalid task state transition")

// ErrInvalidTaskState is returned when a state STRING is not a member of the
// TaskState enum at all (a typo like "done"), as opposed to a legal enum value
// reached by an illegal edge. Both surfaces that accept untrusted state strings
// (the agent task-update tool, the RPC/HTTP/bus write paths) must validate the
// enum BEFORE consulting taskTransitions.
var ErrInvalidTaskState = errors.New("invalid task state")

// ErrNotReopenable is returned by Task.Reopen when the task is not in
// StateCompleted: reopen is a completed-only edge (C4, mission-control
// foundation leaf 06), and every other source state must fail with this
// typed error without mutating the task.
var ErrNotReopenable = errors.New("task not reopenable")

// knownTaskStates is the human-readable enum listing used in error text, in
// declaration order.
const knownTaskStates = "pending, planning, awaiting_approval, executing, testing, blocked, completed, failed, rejected, cancelled"

// AllowedTransitionsText renders the legal edge set for an error message. The
// agent task-update tool has shipped this exact shape since bughunt M-1; every
// transport (RPC, HTTP, bus) reuses it so all surfaces report identical text.
// Exported so callers outside internal/task (e.g. internal/services) do not
// keep a second copy of the legal-edge list that can silently drift.
func AllowedTransitionsText() string {
	return "allowed transitions: pending -> planning/awaiting_approval/executing/blocked/cancelled; " +
		"planning -> awaiting_approval/executing/testing/blocked/cancelled/failed; " +
		"awaiting_approval -> executing/testing/cancelled/failed/rejected; " +
		"executing -> testing/completed/failed/rejected/cancelled/awaiting_approval; " +
		"testing -> completed/failed/rejected/cancelled/executing/awaiting_approval; " +
		"blocked -> executing/cancelled/failed; " +
		"completed -> executing (evaluator reopen only)"
}

// validateTaskStateString is the single state-string gate for every write
// surface that takes a string: it rejects unknown enum values with an error
// carrying ErrInvalidTaskState and naming the known set.
func validateTaskStateString(s string) error {
	if !ValidTaskState(TaskState(s)) {
		return fmt.Errorf("%w %q: must be one of %s", ErrInvalidTaskState, s, knownTaskStates)
	}
	return nil
}

// taskTransitions is the SINGLE source of legal task state transitions.
var taskTransitions = map[TaskState][]TaskState{
	// pending -> planning, awaiting_approval, executing, blocked, cancelled
	StatePending: {StatePlanning, StateAwaitingApproval, StateExecuting, StateBlocked, StateCancelled},
	// planning -> awaiting_approval, executing, testing, blocked, cancelled, failed
	StatePlanning: {StateAwaitingApproval, StateExecuting, StateTesting, StateBlocked, StateCancelled, StateFailed},
	// awaiting_approval -> executing, testing, cancelled, failed, rejected
	StateAwaitingApproval: {StateExecuting, StateTesting, StateCancelled, StateFailed, StateRejected},
	// executing -> testing, completed, failed, rejected, cancelled;
	// awaiting_approval (HI-1, plan 20261218-review-hardening): the strict
	// completion gate parks a task at the approval gate when a terminalized
	// step was never reviewed and carries no evidence (D1) or a review
	// returned needs_info (D2), instead of completing it silently.
	StateExecuting: {StateTesting, StateCompleted, StateFailed, StateRejected, StateCancelled, StateAwaitingApproval},
	// testing -> completed, failed, rejected, cancelled, executing;
	// awaiting_approval (issue #293(b)): the strict-completion park must be
	// reachable from EVERY flow state a task can be in when its last step
	// terminalizes — a park refused by an illegal edge left the task
	// non-terminal in state testing, which the Ralph loop then read as
	// "evidence insufficient" until it failed the turn after three
	// attempts. Executing->awaiting_approval (HI-1) is the primary edge;
	// this is its missing sibling.
	StateTesting: {StateCompleted, StateFailed, StateRejected, StateCancelled, StateExecuting, StateAwaitingApproval},
	// blocked -> executing, cancelled, failed (HI-4, leaf 12). The out-edge
	// set is frozen by the G-RTS F10 gate: unblock goes straight to
	// executing (the scheduler promote path), plus the two terminal exits.
	// blocked -> pending is NOT legal — no silent re-queue.
	StateBlocked: {StateExecuting, StateCancelled, StateFailed},
	// completed -> executing (evaluator reopen only, C4 mission-control
	// foundation leaf 06); every other out-edge from completed stays illegal.
	StateCompleted: {StateExecuting},
}

// taskAllows reports whether from -> to is a member of the taskTransitions map.
func taskAllows(from, to TaskState) bool {
	return slices.Contains(taskTransitions[from], to)
}
