package task

import (
	"fmt"
	"time"
)

// taskAuditNote is an in-memory, not-yet-persisted transition audit note.
// Reopen stashes one on the Task so the task-level writer runs at persist
// time (Registry.Update), keeping the state mutation and its audit row in
// the same durable transaction of intent: an abandoned Reopen that is never
// persisted writes no audit row, and a persisted reopen always carries one.
//
// The task-level table has no dedicated task column — rows are keyed by
// step_id (task-level reopen rows key step_id to the TASK id; the FK on
// task_steps(id) is not enforced by the tasks-DB DSN, which never enables
// foreign_keys). See Discovered issues in the leaf report.
type taskAuditNote struct {
	From   TaskState
	To     TaskState
	Reason string
}

// Reopen flips a completed task back to executing (contract C4, mission-
// control foundation leaf 06). This is the ONLY legal out-edge from
// StateCompleted (the evaluator-reopen edge in taskTransitions); every other
// source state is rejected with ErrNotReopenable and the state is left
// untouched.
//
// The transition goes through SetStateChecked so the SINGLE enforcement
// source (taskTransitions) gates it, and it stashes an audit note carrying
// the reason. The task_state_transitions row is written when the task is
// persisted through Registry.Update (the audited write path); a Reopen whose
// result is never persisted intentionally leaves no audit trail because no
// state change reached the database.
func (t *Task) Reopen(reason string) error {
	if t.State != StateCompleted {
		return fmt.Errorf("%w: current state %s cannot reopen (only completed tasks reopen; reason: %s)",
			ErrNotReopenable, t.State, reason)
	}
	from := t.State
	if err := t.SetStateChecked(StateExecuting); err != nil {
		return err
	}
	t.pendingAudit = &taskAuditNote{From: from, To: StateExecuting, Reason: reason}
	return nil
}

// takePendingReopenAudit returns and clears the stashed audit note, if any.
func (t *Task) takePendingReopenAudit() *taskAuditNote {
	note := t.pendingAudit
	t.pendingAudit = nil
	return note
}

// RecordTaskTransition writes a TASK-LEVEL row into task_state_transitions.
// Step-level writers key step_id to the step; task-level reopen rows key
// step_id to the task id (the table has no separate task column and the
// tasks-DB connection does not enforce the task_steps FK). Failures are the
// caller's to log — mirroring the StepStore transition writers, which Warn
// and continue rather than failing the state write.
func (s *Store) RecordTaskTransition(taskID string, from, to TaskState, reason string) error {
	_, err := s.db.Exec(`
		INSERT INTO task_state_transitions (step_id, from_state, to_state, reason, agent_id, timestamp)
		VALUES (?, ?, ?, ?, ?, ?)`,
		taskID, string(from), string(to),
		nullableString(reason), nullableString(""),
		time.Now().UTC().Format(time.RFC3339),
	)
	if err != nil {
		return fmt.Errorf("failed to record task transition: %w", err)
	}
	return nil
}
