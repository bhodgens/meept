package task

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/kanban"
	"github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/models"
)

// Map key constants for task operations.
const (
	KeyTaskID = "task_id"
	KeyStatus = "status"
)

// taskEventSource is the bus message Source on every task notification.
const taskEventSource = "task-registry"

// TaskUpdateEvent is the payload of the task.ev.update notification: a task
// row changed and this is its new state. Frozen wire shape (task_id, state) —
// five of the six task.update publish sites carried exactly this map before the
// typed migration.
//
// State is the TaskState string (TaskState.String()), never the enum's numeric
// value, matching what every pre-migration publisher sent.
type TaskUpdateEvent struct {
	TaskID string `json:"task_id"`
	State  string `json:"state"`
}

// TaskGoalLinkedEvent is the payload of the OTHER task.ev.update shape: a task
// was stamped with its owning goal. SetGoalID published {task_id, goal_id} —
// no state key — so it is a distinct type rather than a union struct with an
// omitempty field. A union would emit "state":"" on the goal path, which is a
// different wire shape from what shipped.
type TaskGoalLinkedEvent struct {
	TaskID string `json:"task_id"`
	GoalID string `json:"goal_id"`
}

// Typed topics for the task.ev.* notification namespace. Names are the wire
// contract (taskEventTopic), so a typed publisher and a raw subscriber on the
// same name interoperate — that is what keeps the TUI/plan/WS consumers
// working while the producer side becomes compiler-checked.
//
// Declared as package vars beside the payload structs, per the
// internal/kanban/events.go and internal/storage/events.go precedent.
var (
	// TopicTaskUpdate carries TaskUpdateEvent — state changes and row updates.
	TopicTaskUpdate = bus.NewTopic[TaskUpdateEvent](taskEventTopic("task.update"))
	// TopicTaskUpdateGoal carries TaskGoalLinkedEvent — SetGoalID's distinct
	// {task_id, goal_id} payload on the same wire topic.
	TopicTaskUpdateGoal = bus.NewTopic[TaskGoalLinkedEvent](taskEventTopic("task.update"))
)

// publishTaskUpdate emits a task.ev.update notification carrying the task's
// current state. It replaces the five hand-rolled map[string]any publishes
// that used to build {task_id, state} inline; the typed payload is what makes
// a key typo or a missing key a compile error instead of a silent consumer
// failure.
//
// Uses PublishExternalOnly (not PublishT) because bus.PublishT always publishes
// and would therefore lose the registry's two hard rules:
//
//   - a nil bus must be a no-op (a registry built without a bus publishes
//     nothing, and that path is exercised by tests and embedded callers);
//   - a notification must NEVER land on a command topic. The registry's own
//     request handler subscribes to "task.update", "task.create", etc., and
//     executes every message it receives — a notification there is what caused
//     the 2026-10-08 self-replication incident (513M task rows). publishEvent
//     is the choke point that enforces it and it is unchanged.
//
// Note: this path leaves BusMessage.ID empty, where models.NewBusMessage set a
// generated ID. No task.ev.* consumer reads ID (the WS relay copies it only for
// chat_message frames), and it matches every other typed publish in the repo.
func (r *Registry) publishTaskUpdate(taskID string, state TaskState) {
	r.publishEventTyped(TopicTaskUpdate.Name, TaskUpdateEvent{
		TaskID: taskID,
		State:  state.String(),
	})
}

// publishTaskGoalLinked emits the goal-linkage variant of task.ev.update.
// Same nil-bus and command-topic rules as publishTaskUpdate.
func (r *Registry) publishTaskGoalLinked(taskID, goalID string) {
	r.publishEventTyped(TopicTaskUpdateGoal.Name, TaskGoalLinkedEvent{
		TaskID: taskID,
		GoalID: goalID,
	})
}

// publishEventTyped is the typed sibling of publishEvent: it marshals payload
// and publishes it on topicName, keeping publishEvent's command-topic guard and
// nil-bus no-op. Payload types are checked at the call site by Topic[T], so a
// caller cannot pass a map with a misspelled key.
//
// The envelope mirrors what models.NewBusMessage produced (Type=event, Source,
// Timestamp) so the typed path is wire-identical to the map path it replaced.
// ID stays EMPTY, matching every other typed publish in the repo
// (bus.PublishT sets no ID) — no task.ev.* consumer reads it; the WS relay
// copies ID into the frame only for chat_message topics.
//
// json.Marshal failure is payload-dependent, not type-dependent: TaskUpdateEvent
// and TaskGoalLinkedEvent contain only strings, so it cannot fail for them; an
// error here is a programming error in a new payload type and is logged and
// dropped rather than panicking mid-state-change.
func (r *Registry) publishEventTyped(topicName string, payload any) {
	if r.bus == nil {
		return
	}
	if strings.HasPrefix(topicName, "task.") && !strings.HasPrefix(topicName, taskEventPrefix) {
		r.logger.Error("refusing to publish a task event on a command topic",
			"topic", topicName, "required_prefix", taskEventPrefix)
		return
	}

	data, err := json.Marshal(payload)
	if err != nil {
		r.logger.Error("Failed to marshal task event payload",
			"topic", topicName, "error", err)
		return
	}

	r.bus.PublishExternalOnly(topicName, &models.BusMessage{
		Type:      models.MessageTypeEvent,
		Source:    taskEventSource,
		Timestamp: time.Now().UTC(),
		Payload:   data,
	})
}

// Registry manages tasks and provides a unified API.
type Registry struct {
	store           *Store
	bus             *bus.MessageBus
	logger          *slog.Logger
	interruptMgr    *InterruptManager
	interruptMgrBus *bus.MessageBus
	amendmentMgr    *AmendmentManager
	amendmentMgrBus *bus.MessageBus

	// completionStrict gates the HI-1 D3 evidence condition on CompleteJob's
	// auto-complete (plan 20261218-review-hardening). Default TRUE (owner
	// ruling 2026-12-18): a constructed Registry blocks the count-only
	// auto-complete when step rows exist but lack terminal evidence, unless
	// SetCompletionStrict(false) restores the legacy rule (the
	// agent.completion_strict rollback flag, wired by the daemon).
	completionStrict bool

	// kanbanEvents is the opt-in gate (plan 02/03) for the typed
	// kanban.event.task.state StateEvent publishers on the state-change
	// paths. Default false = no publish at all = byte-identical behavior.
	// Set via SetKanbanEventPublishing (guarded by mu, like the queue's
	// SetTaskCancelledCallback pattern).
	kanbanEvents bool

	mu     sync.RWMutex
	closed bool
}

// NewRegistry creates a new task registry.
func NewRegistry(dbPath string, msgBus *bus.MessageBus, logger *slog.Logger) (*Registry, error) {
	if logger == nil {
		logger = slog.Default()
	}

	store, err := NewStore(dbPath, logger)
	if err != nil {
		return nil, fmt.Errorf("failed to create store: %w", err)
	}

	reg := &Registry{
		store:           store,
		bus:             msgBus,
		logger:          logger,
		interruptMgr:    NewInterruptManager(logger.With("component", "interrupt-mgr")),
		interruptMgrBus: msgBus,
		amendmentMgr:    NewAmendmentManager(msgBus, logger.With("component", "amendment-mgr")),
		amendmentMgrBus: msgBus,
		// HI-1 strict completion ships ON (owner ruling 2026-12-18).
		completionStrict: true,
	}

	// Wire up amendment handlers
	amendmentHandlers := NewAmendmentHandlers(reg, nil)
	amendmentHandlers.RegisterAll(reg.amendmentMgr)

	logger.Info("Task registry initialized", "path", dbPath)
	return reg, nil
}

// taskEventPrefix namespaces NOTIFICATIONS, kept strictly separate from the
// command topics the registry's request handler subscribes to. See
// publishEvent for why conflating the two self-replicates.
const taskEventPrefix = "task.ev."

// taskEventTopic maps a command topic to its notification topic. Publishing a
// notification on the command topic itself is what created the runaway loop.
func taskEventTopic(commandTopic string) string {
	return taskEventPrefix + strings.TrimPrefix(commandTopic, "task.")
}

// SetKanbanEventPublishing arms the opt-in gate (plan 02/03) for the typed
// kanban.event.task.state StateEvent publishers on the state-change paths.
// Default false: the registry behaves byte-identically to pre-kanban builds —
// no StateEvent is ever constructed or published. The daemon wiring (leaf
// 07/01) turns it on; unit and wire tests drive both sides through this
// setter (same mutex-guarded setter pattern as PersistentQueue's).
func (r *Registry) SetKanbanEventPublishing(enabled bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.kanbanEvents = enabled
}

// SetCompletionStrict sets the HI-1 D3 strict condition on CompleteJob
// (plan 20261218-review-hardening). NewRegistry ships strict=true (owner
// ruling 2026-12-18); the daemon mirrors agent.completion_strict through
// this setter so an operator's false restores the legacy count-only rule
// (rollback flag). Same mutex-guarded setter pattern as
// SetKanbanEventPublishing.
func (r *Registry) SetCompletionStrict(enabled bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.completionStrict = enabled
}

// publishTaskState emits a task-machine StateEvent on kanban.event.task.state
// when (and only when) the opt-in gate is armed. Callers pass the pre-state
// captured BEFORE task.SetState mutated the in-memory row, and only invoke it
// after the store UPDATE confirmed the write. Follows the existing
// publishEvent pattern: publishing under r.mu is what every legacy task
// notification already does, so no locking is restructured here.
func (r *Registry) publishTaskState(taskID string, from, to TaskState, reason string) {
	if !r.kanbanEvents || from == to {
		return
	}
	kanban.PublishTaskState(r.bus, kanban.StateEvent{
		Kind:   kanban.EventKindTask,
		ID:     taskID,
		From:   from.String(),
		To:     to.String(),
		Reason: reason,
	})
}

// publishTaskStateLocked is the variant for callers OUTSIDE the registry
// mutex (the bus handler paths, which reach the store through Get/Update and
// never hold r.mu themselves). It takes the read lock ONLY for the gate bit,
// then publishes without it — the event itself rides the bus's own locking,
// exactly like the legacy publishEvent calls on those paths.
func (r *Registry) publishTaskStateLocked(taskID string, from, to TaskState, reason string) {
	r.mu.RLock()
	enabled := r.kanbanEvents
	r.mu.RUnlock()
	if !enabled || from == to {
		return
	}
	kanban.PublishTaskState(r.bus, kanban.StateEvent{
		Kind:   kanban.EventKindTask,
		ID:     taskID,
		From:   from.String(),
		To:     to.String(),
		Reason: reason,
	})
}

// Create creates a new task.
func (r *Registry) Create(ctx context.Context, name, description string) (*Task, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return nil, fmt.Errorf("registry is closed")
	}

	task := NewTask(name, description)
	if err := r.store.Create(task); err != nil {
		return nil, err
	}

	r.publishEvent(taskEventTopic("task.create"), map[string]any{
		KeyTaskID: task.ID,
		"name":    task.Name,
	})

	return task, nil
}

// Get retrieves a task by ID.
func (r *Registry) Get(ctx context.Context, taskID string) (*Task, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.store.GetByID(taskID)
}

// Update updates a task.
func (r *Registry) Update(ctx context.Context, task *Task) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return fmt.Errorf("registry is closed")
	}

	if err := r.store.Update(task); err != nil {
		return err
	}

	// Audited reopen (C4, leaf 06): a Reopen stashed an audit note on the
	// task; the row only becomes durable history once the state change is
	// persisted, so the task_state_transitions write rides the same Update.
	// Transition-audit failures mirror the StepStore writers: Warn, never
	// fail the state write.
	if note := task.takePendingReopenAudit(); note != nil {
		if err := r.store.RecordTaskTransition(task.ID, note.From, note.To, note.Reason); err != nil {
			r.logger.Warn("failed to record task reopen transition",
				KeyTaskID, task.ID, "error", err)
		}
	}

	r.publishTaskUpdate(task.ID, task.State)

	return nil
}

// Delete removes a task.
func (r *Registry) Delete(ctx context.Context, taskID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return fmt.Errorf("registry is closed")
	}

	if err := r.store.Delete(taskID); err != nil {
		return err
	}

	r.publishEvent(taskEventTopic("task.delete"), map[string]any{
		KeyTaskID: taskID,
	})

	return nil
}

// List returns all tasks, optionally filtered by state.
func (r *Registry) List(ctx context.Context, state *TaskState, limit int) ([]*Task, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if limit <= 0 {
		limit = 100
	}
	return r.store.List(state, limit)
}

// ListActive returns all active tasks.
func (r *Registry) ListActive(ctx context.Context) ([]*Task, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.store.ListActive()
}

// ListSummaries returns lightweight summaries of all tasks.
func (r *Registry) ListSummaries(ctx context.Context, limit int) ([]TaskSummary, error) {
	tasks, err := r.List(ctx, nil, limit)
	if err != nil {
		return nil, err
	}

	summaries := make([]TaskSummary, len(tasks))
	for i, t := range tasks {
		summaries[i] = t.Summary()
	}
	return summaries, nil
}

// UpdateState changes a task's state through the transition guard (issue #135).
//
// Caller classification (grep `-rn 'UpdateState\|handleUpdate\|TaskService.*Update'
// --include=*.go`, 2026-11-15):
//
//	REGISTRY.UpdateState (this method) — every in-tree caller is an INTERNAL
//	component driving a task it owns through a legal edge, i.e. should-be-checked:
//	  - internal/task/registry_test.go:145,236 (tests: pending->executing)
//	  - internal/task/registry_completejob_pin_test.go:60 (test staging)
//	  - internal/task/kanban_events_test.go:126,160,228,231 (publisher tests, walk
//	    taskTransitions keys — every edge driven is legal by construction)
//	  - internal/services/task_service_cancel_pin_test.go:34-83 (test staging for
//	    the terminal-state pins; every chain is pending->...->terminal)
//	  - internal/agent/recall_answer_test.go:51,143 (test staging)
//	  - production callers: NONE. Grep across internal/, cmd/, pkg/ finds no
//	    non-test caller. Kept (rather than deleted) because it is the registry's
//	    generic state driver and the deadcode gate churns on removals.
//	REGISTRY.Update (raw row write, NOT this method) — bypasses the guard by
//	design and stays that way; it is a field-level row write used by
//	amendment_handlers.go:54 (ContextQuery only), taskCreatorAdapter.SetTaskJobCount
//	(internal/daemon/daemon.go:3450), handleCancel and the agent planners, which
//	mutate fields they read back from the store. None of the listed callers
//	set .State, so Update is not the STATE-TRANSITION enforcement path
//	(UpdateState owns that — the transition-table guard). It IS, however, a
//	persistence path that may carry audited reopen writes: Reopen stashes a
//	transition note (see takePendingReopenAudit, reopen.go) and the
//	task_state_transitions row rides this Update (#253). Wrapping Update in
//	the transition guard would break all the field-level callers above.
//	HANDLER.handleUpdate (task.update bus contract) — should-be-checked; the
//	RPC (internal/rpc/proxy.go:210) and HTTP (PUT /api/v1/tasks/{id}) surfaces
//	both proxy onto it.
//	TASKSERVICE.Update — should-be-checked; reached from
//	internal/comm/http/api_handlers.go:761.
//
// LEGITIMATE FREE-FORM NEED: admin recovery. An operator repairing a stuck or
// mis-seeded task must be able to force an edge the table forbids (e.g.
// completed -> pending to re-run it). That need is real but it must be
// EXPLICIT and AUDITED, so it lives in UpdateStateUnchecked — the default a
// new caller reaches for is the checked form.
//
// Read-modify-write is performed under a single write lock to prevent lost
// updates from concurrent callers (the previous Get+mutate+Update sequence
// released the read lock between the read and the write).
func (r *Registry) UpdateState(ctx context.Context, taskID string, state TaskState) error {
	return r.updateState(ctx, taskID, state, false, "")
}

// UpdateStateUnchecked is the explicit operator escape hatch around
// UpdateState's transition guard (issue #135): it forces `state` onto a task
// regardless of the current edge, and LOGS the override at Warn with the
// caller-supplied reason. Use it ONLY for admin recovery of a stuck or
// mis-seeded task; the reason must name why the guard was bypassed, because
// that log line is the audit record for the illegal edge.
//
// The state ENUM is still validated — this is a transition-table override, not
// a license to persist arbitrary strings.
func (r *Registry) UpdateStateUnchecked(ctx context.Context, taskID string, state TaskState, reason string) error {
	return r.updateState(ctx, taskID, state, true, reason)
}

// updateState is the shared body behind UpdateState (checked) and
// UpdateStateUnchecked (audited override).
func (r *Registry) updateState(ctx context.Context, taskID string, state TaskState, force bool, reason string) error {
	if err := validateTaskStateString(string(state)); err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return fmt.Errorf("registry is closed")
	}

	task, err := r.store.GetByID(taskID)
	if err != nil {
		return err
	}
	if task == nil {
		return fmt.Errorf("task not found: %s", taskID)
	}

	// Capture the pre-state BEFORE SetState mutates the in-memory row so the
	// kanban StateEvent carries the true From (and so a same-state write,
	// which publishes nothing, is visible as such).
	oldState := task.State

	switch {
	case task.State == state:
		// Not a transition at all: nothing to guard, nothing to publish.
	case force:
		if reason == "" {
			reason = "unspecified"
		}
		r.logger.Warn("task state transition override",
			KeyTaskID, taskID,
			"from", oldState.String(),
			"to", state.String(),
			"reason", reason,
		)
		task.SetState(state)
	default:
		if err := task.SetStateChecked(state); err != nil {
			return fmt.Errorf("%w (%s)", err, AllowedTransitionsText())
		}
	}

	if err := r.store.Update(task); err != nil {
		return err
	}

	r.publishTaskState(task.ID, oldState, task.State, kanban.EventReasonUpdateState)

	r.publishTaskUpdate(task.ID, task.State)
	return nil
}

// ValidTaskState reports whether s is a known task.TaskState enum value.
// Exported for callers that receive state strings from untrusted input
// (agent-executed tools) and must reject arbitrary strings before any
// state write. Pair it with Task.SetStateChecked, which enforces the
// taskTransitions legality of the edge itself.
func ValidTaskState(s TaskState) bool {
	switch s {
	case StatePending, StatePlanning, StateAwaitingApproval, StateExecuting,
		StateTesting, StateBlocked, StateCompleted, StateFailed, StateRejected, StateCancelled:
		return true
	}
	return false
}

// CancelTask cancels a task through the SAME machinery the "task.cancel" bus
// handler uses (leaf 06 T2, audit F8): trigger the interrupt token so
// in-flight work observes the cancellation, drive the task to its terminal
// cancelled state, and publish the task.ev.task.cancelled notification. It
// is the direct-call sibling of handleCancel — the plan package reaches it
// via the optional plan.TaskCanceller seam (daemon's taskCreatorAdapter).
// A task that is already terminal is a no-op success (parity with the
// handler's "noop" status): the caller's intent — not-live — holds.
func (r *Registry) CancelTask(ctx context.Context, taskID, reason string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return fmt.Errorf("registry is closed")
	}

	t, err := r.store.GetByID(taskID)
	if err != nil {
		return err
	}
	if t == nil {
		return fmt.Errorf("task not found: %s", taskID)
	}
	if t.State.IsTerminal() {
		return nil
	}

	ir := InterruptReason(reason)
	if ir == "" {
		ir = ReasonUserCancelled
	}
	if err := r.interruptMgr.Trigger(taskID, ir, "Cancelled by plan manager"); err != nil {
		r.logger.Warn("Failed to trigger interrupt", KeyTaskID, taskID, "error", err)
	}

	oldState := t.State
	t.SetState(StateCancelled)
	if err := r.store.Update(t); err != nil {
		return err
	}

	r.publishTaskState(taskID, oldState, StateCancelled, kanban.EventReasonCancel)

	// MUST go through taskEventTopic — same self-replication guard as the
	// handler's publish (see handleCancel).
	r.publishEvent(taskEventTopic("task.cancelled"), map[string]any{
		KeyTaskID: taskID,
		"reason":  ir,
	})
	return nil
}

// SetGoalID stamps the owning goal onto a task (goal-completion C3): the
// task's GoalID is persisted in the same UPDATE the registry already owns,
// so a plan-level goal survives synthesis (bughunt 2026-10-14: Plan rows
// carried goal_id but the tasks synthesized FROM them did not). A task
// that does not exist returns an error.
func (r *Registry) SetGoalID(ctx context.Context, taskID, goalID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return fmt.Errorf("registry is closed")
	}

	t, err := r.store.GetByID(taskID)
	if err != nil {
		return err
	}
	if t == nil {
		return fmt.Errorf("task not found: %s", taskID)
	}
	t.GoalID = goalID
	if err := r.store.Update(t); err != nil {
		return err
	}
	r.publishTaskGoalLinked(t.ID, goalID)
	return nil
}

// SetInheritedFrom stamps the task→task dependency edge (issue #272 producer
// wiring): childTaskID's InheritedFrom is persisted pointing at parentTaskID,
// so the dep-cascade blocked producer (agent blockPendingDependents) finds
// the child among the parent's still-pending dependents when the parent
// fails or is rejected. A task that does not exist returns an error.
func (r *Registry) SetInheritedFrom(ctx context.Context, childTaskID, parentTaskID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return fmt.Errorf("registry is closed")
	}

	t, err := r.store.GetByID(childTaskID)
	if err != nil {
		return err
	}
	if t == nil {
		return fmt.Errorf("task not found: %s", childTaskID)
	}
	t.InheritedFrom = parentTaskID
	if err := r.store.Update(t); err != nil {
		return err
	}
	return nil
}

// LinkSession links a session to a task.
func (r *Registry) LinkSession(ctx context.Context, taskID, sessionID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return fmt.Errorf("registry is closed")
	}

	// Verify task exists
	task, err := r.store.GetByID(taskID)
	if err != nil {
		return err
	}
	if task == nil {
		return fmt.Errorf("task not found: %s", taskID)
	}

	if err := r.store.LinkSession(taskID, sessionID); err != nil {
		return err
	}

	r.publishEvent(taskEventTopic("task.link"), map[string]any{
		KeyTaskID:    taskID,
		"session_id": sessionID,
	})

	return nil
}

// UnlinkSession removes a session-task link.
func (r *Registry) UnlinkSession(ctx context.Context, taskID, sessionID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return fmt.Errorf("registry is closed")
	}

	if err := r.store.UnlinkSession(taskID, sessionID); err != nil {
		return err
	}

	r.publishEvent(taskEventTopic("task.unlink"), map[string]any{
		KeyTaskID:    taskID,
		"session_id": sessionID,
	})

	return nil
}

// GetLinkedSessions returns sessions linked to a task.
func (r *Registry) GetLinkedSessions(ctx context.Context, taskID string) ([]string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.store.GetLinkedSessions(taskID)
}

// GetTasksForSession returns tasks linked to a session.
func (r *Registry) GetTasksForSession(ctx context.Context, sessionID string) ([]*Task, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.store.GetTasksForSession(sessionID)
}

// GetTasksForSessions returns the deduped union of tasks linked to any of
// sessionIDs (order: sessionIDs order, then each session's store order;
// first occurrence wins). Used by include_lineage task listings
// (session-fidelity C-E2).
func (r *Registry) GetTasksForSessions(ctx context.Context, sessionIDs []string) ([]*Task, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]*Task, 0)
	seen := make(map[string]bool)
	for _, sessionID := range sessionIDs {
		if sessionID == "" || seen["sid:"+sessionID] {
			continue
		}
		seen["sid:"+sessionID] = true
		tasks, err := r.store.GetTasksForSession(sessionID)
		if err != nil {
			return nil, err
		}
		for _, t := range tasks {
			if t == nil || seen["task:"+t.ID] {
				continue
			}
			seen["task:"+t.ID] = true
			out = append(out, t)
		}
	}
	return out, nil
}

// IncrementJobCount increments the total job count for a task.
//
// Read-modify-write under a single write lock to prevent lost updates from
// concurrent IncrementJobCount callers (e.g., two enqueued jobs could both
// read TotalJobs=N, both set TotalJobs=N+1, losing one increment).
func (r *Registry) IncrementJobCount(ctx context.Context, taskID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return fmt.Errorf("registry is closed")
	}

	task, err := r.store.GetByID(taskID)
	if err != nil {
		return err
	}
	if task == nil {
		return fmt.Errorf("task not found: %s", taskID)
	}

	task.IncrementJobs()
	if err := r.store.Update(task); err != nil {
		return err
	}

	r.publishTaskUpdate(task.ID, task.State)
	return nil
}

// CompleteJob marks a job as completed for a task.
//
// Read-modify-write under a single write lock so the auto-complete
// transition (CompletedJobs == TotalJobs) observes a consistent pair of
// counters.
//
// NOTE: this API currently has NO production callers (dead API, grep-verified
// 2026-11-14); it is kept because the deadcode gate churns on removals. The
// auto-complete transition is guarded by taskTransitions (M-3, bughunt
// 2026-11-14 round 2): previously it set StateCompleted from ANY state,
// including illegal edges from pending/planning/awaiting_approval — a
// pending task with all its jobs externally marked done was "completed"
// without ever executing. The auto-complete now only fires from a legal
// source state; an illegal edge leaves the state untouched (the job counter
// still increments — that is bookkeeping, not a state transition).
//
// HI-1 D3 (plan 20261218-review-hardening): under completionStrict (default
// true, owner ruling 2026-12-18), the legal auto-complete additionally
// requires task.AllStepsHaveTerminalEvidence() — count parity alone is a
// self-report, and a task whose terminal steps carry no evidence rows must
// not silently complete. Tasks with NO step rows at all (legacy jobs-only
// workloads) keep today's count rule, with an slog.Info marker as the audit
// trail, so non-step callers do not deadlock. Strict=false restores the
// pre-HI-1 behavior byte-identically (agent.completion_strict rollback).
//
// Issue #293(b): when the strict condition blocks the auto-complete the task
// is PARKED at StateAwaitingApproval (via a legal edge) instead of being left
// in its current state — the park is the honest terminal outcome the step
// contract promises, and the state the attention feed's task_approval source
// reads. A source state with no legal edge to awaiting_approval keeps the M-3
// precedent (bookkeeping lands, the transition is blocked, the Warn records
// why).
func (r *Registry) CompleteJob(ctx context.Context, taskID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return fmt.Errorf("registry is closed")
	}

	task, err := r.store.GetByID(taskID)
	if err != nil {
		return err
	}
	if task == nil {
		return fmt.Errorf("task not found: %s", taskID)
	}

	task.CompleteJob()

	// Auto-complete task if all jobs done — only via a LEGAL transition.
	if task.CompletedJobs == task.TotalJobs && task.TotalJobs > 0 {
		blockReason := ""
		if r.completionStrict && !task.AllStepsHaveTerminalEvidence() {
			// D3: distinguish the legacy jobs-only fallback from a real
			// step-row evidence gap. No step rows (or an unreadable step
			// store) -> today's count rule + Info marker; step rows that
			// are non-terminal or evidence-less -> block the transition.
			hasSteps, stepErr := task.hasStepRows()
			if stepErr != nil {
				r.logger.Warn("strict completion: step rows unreadable; legacy count rule applies",
					KeyTaskID, task.ID, "error", stepErr)
			} else if hasSteps {
				blockReason = "terminal steps lack evidence rows"
			} else {
				r.logger.Info("strict completion: legacy jobs-only task (no step rows) auto-completes on the count rule",
					KeyTaskID, task.ID,
					"completed_jobs", task.CompletedJobs,
					"total_jobs", task.TotalJobs,
				)
			}
		}
		if blockReason != "" {
			// Issue #293(b) (owner ruling, recommended default): a
			// strict-blocked completion is a PARK, not a stalled task.
			// Leaving the task in its CURRENT state made the Ralph loop
			// re-read "evidence insufficient" and fail the turn after
			// three attempts ("could not verify the work after 3
			// attempts"), so the park the strict gate promises never
			// became an operator-visible approval. The park target is
			// StateAwaitingApproval — the state the step contract already
			// names (internal/task/step.go: StepNeedsInfo "the parent task
			// parks at awaiting_approval"), the edge HI-1 added to
			// taskTransitions (executing->awaiting_approval), and the only
			// state the attention feed's task_approval source reads
			// (internal/rpc/attention.go). An ILLEGAL source edge keeps the
			// M-3 precedent — keep the bookkeeping, block the TRANSITION —
			// and stays visible in the Warn.
			fromState := task.State.String()
			if perr := task.SetStateChecked(StateAwaitingApproval); perr != nil {
				r.logger.Warn("skipping strict-blocked auto-complete",
					KeyTaskID, task.ID,
					"state", fromState,
					"reason", blockReason,
					"error", perr,
				)
			} else {
				r.logger.Warn("strict completion blocked auto-complete; task parked at awaiting_approval",
					KeyTaskID, task.ID,
					"from_state", fromState,
					"state", task.State.String(),
					"reason", blockReason,
				)
			}
		} else if err := task.SetStateChecked(StateCompleted); err != nil {
			r.logger.Warn("skipping illegal auto-complete transition",
				KeyTaskID, task.ID,
				"state", task.State.String(),
				"error", err,
			)
		}
	}

	if err := r.store.Update(task); err != nil {
		return err
	}

	r.publishTaskUpdate(task.ID, task.State)
	return nil
}

// FailJob marks a job as failed for a task.
//
// Read-modify-write under a single write lock to prevent lost updates from
// concurrent FailJob callers.
func (r *Registry) FailJob(ctx context.Context, taskID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return fmt.Errorf("registry is closed")
	}

	task, err := r.store.GetByID(taskID)
	if err != nil {
		return err
	}
	if task == nil {
		return fmt.Errorf("task not found: %s", taskID)
	}

	task.FailJob()
	if err := r.store.Update(task); err != nil {
		return err
	}

	r.publishTaskUpdate(task.ID, task.State)
	return nil
}

// Close closes the registry.
// StepStore returns the underlying step store.
func (r *Registry) StepStore() *StepStore {
	return r.store.StepStore()
}

// Store returns the underlying task store.
func (r *Registry) Store() *Store {
	return r.store
}

// Bus returns the registry's message bus — the same instance every task
// event publishes on. Components that were handed the registry (rather than
// the bus) by the daemon use this to dispatch on the bus the registry is
// already bound to, so the two can never diverge across bus instances
// (issue #177 ruling B: the plan-approve resumer publishes orchestrator.plan
// on the daemon's one real bus). Nil when the registry was built without a
// bus (nil-bus no-op rule); callers must nil-guard.
func (r *Registry) Bus() *bus.MessageBus {
	return r.bus
}

// InterruptManager returns the interrupt manager.
func (r *Registry) InterruptManager() *InterruptManager {
	return r.interruptMgr
}

// AmendmentManager returns the amendment manager.
func (r *Registry) AmendmentManager() *AmendmentManager {
	return r.amendmentMgr
}

func (r *Registry) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return nil
	}

	r.closed = true
	var lastErr error

	// Close the amendment manager first so its subscriber goroutine exits and
	// pending amendments are marked ignored. Without this the goroutine and
	// bus subscription leak on every daemon shutdown.
	if r.amendmentMgr != nil {
		if err := r.amendmentMgr.Close(); err != nil { //nolint:mutexio // one-time teardown guarded by closed flag
			r.logger.Error("Failed to close amendment manager", "error", err)
			lastErr = err
		}
	}
	// Trigger interrupt tokens so in-flight tasks awaiting an interrupt at
	// shutdown receive one rather than blocking until process exit.
	if r.interruptMgr != nil {
		if err := r.interruptMgr.Close(); err != nil { //nolint:mutexio // one-time teardown guarded by closed flag
			r.logger.Error("Failed to close interrupt manager", "error", err)
			lastErr = err
		}
	}

	if err := r.store.Close(); err != nil { //nolint:mutexio // one-time teardown guarded by closed flag
		r.logger.Error("Failed to close task store", "error", err)
		lastErr = err
	}
	return lastErr
}

// publishEvent publishes a state-change NOTIFICATION on the event namespace.
//
// WHY THE "task.ev." PREFIX IS LOAD-BEARING. Every event this registry emits
// used to be published on the SAME topic the registry's own request handler
// subscribes to. NewTaskRegistry subscribes "task.create", "task.update",
// "task.delete", "task.link" and "task.unlink" (registry.go:475-486) and routes
// every message on them through handleMessage, which for "task.create" calls
// handleCreate -> registry.Create. publishEvent emitted a MessageTypeEvent on
// "task.create", SubscriptionHandler.Start applies NO message-type filter
// (internal/bus/handler.go:43-56), so the handler received the registry's own
// notification, read its "name" field, and created a new task — which published
// another "task.create", forever.
//
// That self-replication is what produced the 2026-10-08 incident: 513,000,000
// task rows (150 GB tasks.db) and a 145 GB meept.log at ~10,000-14,000
// rows/second, filling a 927 GB disk to 95%. Every row was named after the
// evolver plan title carried in the notification payload, which is why the rows
// looked like plan work rather than a plumbing bug.
//
// The event namespace is now distinct from the command namespace, so a
// notification can never be mistaken for a command. Nothing subscribed to the
// old event topics as events (the only subscriber was this handler), so no
// consumer migration is required.
func (r *Registry) publishEvent(topic string, data map[string]any) {
	if r.bus == nil {
		return
	}

	// Guard the invariant in code, not just in convention: a notification must
	// never land on a command topic, because the registry subscribes to those
	// and will execute them.
	if strings.HasPrefix(topic, "task.") && !strings.HasPrefix(topic, taskEventPrefix) {
		r.logger.Error("refusing to publish a task event on a command topic",
			"topic", topic, "required_prefix", taskEventPrefix)
		return
	}

	msg, err := models.NewBusMessage(models.MessageTypeEvent, "task-registry", data)
	if err != nil {
		r.logger.Error("Failed to create bus message", "error", err)
		return
	}

	r.bus.Publish(topic, msg)
}

// PublishExternal publishes a pre-constructed BusMessage to a topic on the
// registry's message bus. This allows external callers (e.g., the plan
// TaskCreator adapter) to publish events through the registry's bus.
func (r *Registry) PublishExternal(topic string, msg *models.BusMessage) {
	if r.bus == nil || msg == nil {
		return
	}
	r.bus.Publish(topic, msg)
}

// Handler handles task-related requests on the message bus.
type Handler struct {
	handler  *bus.SubscriptionHandler
	registry *Registry
	bus      *bus.MessageBus
	logger   *slog.Logger
	// planLister is the optional IC2 goal_id -> plan join seam. The task
	// package stays free of an internal/plan import: the daemon wires a
	// callback over its plan store. Nil (tests / plan system disabled)
	// leaves plan_id/plan_name empty on every row.
	planLister PlanLister
	// lineageResolver expands a session id to itself + its ancestors for
	// task.list include_lineage (session-fidelity C-E2). The task package
	// stays free of an internal/session import: the daemon wires a callback
	// over its session store. Nil leaves include_lineage equivalent to false.
	lineageResolver SessionLineageResolver
}

// SessionLineageResolver returns sessionID plus its ancestor session ids
// (nearest parent first). Wired by the daemon over the session store.
type SessionLineageResolver func(ctx context.Context, sessionID string) ([]string, error)

// SetLineageResolver wires the session-lineage expansion seam for task.list
// include_lineage. Nil is ignored.
func (h *Handler) SetLineageResolver(resolver SessionLineageResolver) {
	if resolver != nil {
		h.lineageResolver = resolver
	}
}

// PlanSummary is the minimal plan projection the task.list_extended join
// needs (IC2): plan_id resolved via goal_id, with the denormalized title.
type PlanSummary struct {
	ID     string
	GoalID string
	Title  string
}

// PlanLister returns the plans eligible for the task.list_extended join. One
// call is made per response (batched), never per row.
type PlanLister func(ctx context.Context) ([]PlanSummary, error)

// SetPlanLister wires the plan lookup seam for task.list_extended (IC2).
// Nil is ignored (leaves the join disabled).
func (h *Handler) SetPlanLister(lister PlanLister) {
	if lister != nil {
		h.planLister = lister
	}
}

// NewHandler creates a new task handler.
func NewHandler(registry *Registry, msgBus *bus.MessageBus, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	h := &Handler{
		handler:  bus.NewSubscriptionHandler(msgBus, logger.With("component", "task-handler")),
		registry: registry,
		bus:      msgBus,
		logger:   logger,
	}

	// Subscribe to all task topics
	topics := map[string]bus.MessageCallback{
		"task.create":        h.handleTaskCreate,
		"task.get":           h.handleTaskGet,
		"task.update":        h.handleTaskUpdate,
		"task.cancel":        h.handleTaskCancel,
		"task.delete":        h.handleTaskDelete,
		"task.list":          h.handleTaskList,
		"task.list_extended": h.handleTaskListExtended,
		"task.link":          h.handleTaskLink,
		"task.unlink":        h.handleTaskUnlink,
		"task.steps":         h.handleTaskSteps,
	}

	for topic, callback := range topics {
		h.handler.Subscribe(topic, callback)
	}

	return h
}

// Start begins listening for task requests.
func (h *Handler) Start(ctx context.Context) error {
	h.handler.Start(ctx)
	h.logger.Info("Task handler started")
	return nil
}

// Stop stops the handler.
func (h *Handler) Stop(ctx context.Context) error {
	h.handler.Stop()
	return nil
}

func (h *Handler) handleTaskCreate(ctx context.Context, topic string, msg any) {
	h.handleMessage(ctx, topic, msg.(*models.BusMessage))
}

func (h *Handler) handleTaskGet(ctx context.Context, topic string, msg any) {
	h.handleMessage(ctx, topic, msg.(*models.BusMessage))
}

func (h *Handler) handleTaskUpdate(ctx context.Context, topic string, msg any) {
	h.handleMessage(ctx, topic, msg.(*models.BusMessage))
}

func (h *Handler) handleTaskDelete(ctx context.Context, topic string, msg any) {
	h.handleMessage(ctx, topic, msg.(*models.BusMessage))
}

func (h *Handler) handleTaskCancel(ctx context.Context, topic string, msg any) {
	h.handleMessage(ctx, topic, msg.(*models.BusMessage))
}

func (h *Handler) handleTaskList(ctx context.Context, topic string, msg any) {
	h.handleMessage(ctx, topic, msg.(*models.BusMessage))
}

func (h *Handler) handleTaskListExtended(ctx context.Context, topic string, msg any) {
	h.handleMessage(ctx, topic, msg.(*models.BusMessage))
}

func (h *Handler) handleTaskLink(ctx context.Context, topic string, msg any) {
	h.handleMessage(ctx, topic, msg.(*models.BusMessage))
}

func (h *Handler) handleTaskUnlink(ctx context.Context, topic string, msg any) {
	h.handleMessage(ctx, topic, msg.(*models.BusMessage))
}

func (h *Handler) handleTaskSteps(ctx context.Context, topic string, msg any) {
	h.handleMessage(ctx, topic, msg.(*models.BusMessage))
}

func (h *Handler) handleMessage(ctx context.Context, topic string, msg *models.BusMessage) {
	var response any
	var err error

	switch topic {
	case "task.create":
		response, err = h.handleCreate(ctx, msg)
	case "task.get":
		response, err = h.handleGet(ctx, msg)
	case "task.update":
		response, err = h.handleUpdate(ctx, msg)
	case "task.list":
		response, err = h.handleList(ctx, msg)
	case "task.list_extended":
		response, err = h.handleListExtended(ctx, msg)
	case "task.delete":
		response, err = h.handleDelete(ctx, msg)
	case "task.cancel":
		response, err = h.handleCancel(ctx, msg)
	case "task.link":
		response, err = h.handleLink(ctx, msg)
	case "task.unlink":
		response, err = h.handleUnlink(ctx, msg)
	case "task.steps":
		response, err = h.handleSteps(ctx, msg)
	default:
		err = fmt.Errorf("unknown topic: %s", topic)
	}

	// Gate C-5 (07-scaffolding-payload-strip): this response IS a client
	// display feed (task.get / task.list / task.list_extended /
	// task.steps all funnel through the single switch above), so every
	// returned step row is display-stripped HERE - descriptions lose the
	// planner's session-context block + "## Your Task" header and results
	// lose the claims/evidence or executor-report envelope - at ONE choke
	// point rather than per-render sites. The rows come fresh from the
	// store per call, so mutating them cannot reach the database: the
	// STORE keeps the raw text for the planner (display-only strip).
	stripTaskResponseSteps(response)

	// ReplyTo carries the proxy's request ID: makeProxy sets the request's
	// ReplyTo to the RESPONSE TOPIC and correlates responses via
	// resp.ReplyTo == req.ID, so echoing msg.ID here is the contract
	// (aa7ddc88 fixed the same helper for the instructions handler).
	h.sendResponse(msg.ID, "task.result", response, err)
}

func (h *Handler) handleCreate(ctx context.Context, msg *models.BusMessage) (any, error) {
	var params struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	return h.registry.Create(ctx, params.Name, params.Description)
}

func (h *Handler) handleUpdate(ctx context.Context, msg *models.BusMessage) (any, error) {
	var params struct {
		ID          string `json:"id"`
		Name        string `json:"name,omitempty"`
		Description string `json:"description,omitempty"`
		State       string `json:"state,omitempty"`
		ProjectDir  string `json:"project_dir,omitempty"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	task, err := h.registry.Get(ctx, params.ID)
	if err != nil {
		return nil, err
	}
	if task == nil {
		return nil, fmt.Errorf("task not found: %s", params.ID)
	}

	if params.Name != "" {
		task.Name = params.Name
	}
	if params.Description != "" {
		task.Description = params.Description
	}
	if params.State != "" {
		// Issue #135: this was a raw SetState(TaskState(params.State)) — an
		// unvalidated state string from the task.update bus contract (proxied
		// by RPC task.update and HTTP PUT /api/v1/tasks/{id}) reached the
		// store with no enum check and no transition check. Validate the enum,
		// then enforce the edge, before any field is persisted.
		if err := validateTaskStateString(params.State); err != nil {
			return nil, err
		}
		if err := task.SetStateChecked(TaskState(params.State)); err != nil {
			return nil, fmt.Errorf("%w (%s)", err, AllowedTransitionsText())
		}
	}
	if params.ProjectDir != "" {
		task.ProjectDir = params.ProjectDir
	}

	if err := h.registry.Update(ctx, task); err != nil {
		return nil, err
	}

	return task, nil
}

// TaskGetResponse is the task.get wire shape (contract C-F3, task evidence
// surface): the bare Task fields (embedded, so every existing JSON name stays
// at the top level — additive) plus the task's step rows, which carry
// evidence, claims, review_verdict/review_reason/review_at, validated/
// validation_error and the unreviewed/review_waived markers.
//
//nolint:revive // stutter with package name is intentional for API clarity
type TaskGetResponse struct {
	*Task
	Steps []*TaskStep `json:"steps,omitempty"`
	// StepsError reports that the step listing failed while the task row
	// itself loaded. Without it a degraded read is indistinguishable on the
	// wire from a task with zero steps (B-09: a client rendering an evidence
	// surface showed "no evidence" for a DB error). Empty on a clean read.
	StepsError string `json:"steps_error,omitempty"`
}

// setSteps folds the step listing into the response. A listing error rides
// the explicit steps_error field (never a silent empty list) so a client can
// tell "no steps" from "read failed"; a clean read populates Steps and
// leaves StepsError empty.
func (r *TaskGetResponse) setSteps(steps []*TaskStep, err error) {
	if err != nil {
		r.StepsError = err.Error()
		return
	}
	r.Steps = steps
}

func (h *Handler) handleGet(ctx context.Context, msg *models.BusMessage) (any, error) {
	var params struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	t, err := h.registry.Get(ctx, params.ID)
	if err != nil || t == nil {
		return t, err
	}

	resp := &TaskGetResponse{Task: t}
	if stepStore := h.registry.StepStore(); stepStore != nil {
		steps, serr := stepStore.ListByTaskID(t.ID)
		if serr != nil {
			h.logger.Warn("task.get: step listing failed; returning task without steps",
				KeyTaskID, t.ID, "error", serr)
		}
		// B-09: surface the failure as steps_error instead of a silent empty
		// list, so the client can distinguish "no steps" from "read failed".
		resp.setSteps(steps, serr)
	}
	return resp, nil
}

func (h *Handler) handleList(ctx context.Context, msg *models.BusMessage) (any, error) {
	var params struct {
		State          string `json:"state,omitempty"`
		Limit          int    `json:"limit,omitempty"`
		SessionID      string `json:"session_id,omitempty"`
		IncludeLineage bool   `json:"include_lineage,omitempty"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	if params.SessionID != "" {
		ids := []string{params.SessionID}
		if params.IncludeLineage && h.lineageResolver != nil {
			resolved, rerr := h.lineageResolver(ctx, params.SessionID)
			if rerr != nil {
				return nil, rerr
			}
			if len(resolved) > 0 {
				ids = resolved
			}
		}
		tasks, err := h.registry.GetTasksForSessions(ctx, ids)
		if err != nil {
			return nil, err
		}
		return map[string]any{"tasks": tasks}, nil
	}

	var state *TaskState
	if params.State != "" {
		s := TaskState(params.State)
		state = &s
	}

	limit := params.Limit
	if limit <= 0 {
		limit = 100
	}

	tasks, err := h.registry.List(ctx, state, limit)
	if err != nil {
		return nil, err
	}
	return map[string]any{"tasks": tasks}, nil
}

// TaskExtendedResponse represents a task with all extended fields for TUI display.
//
//nolint:revive // stutter with package name is intentional for API clarity
type TaskExtendedResponse struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Description     string   `json:"description,omitempty"`
	ProjectDir      string   `json:"project_dir,omitempty"`
	WorkspaceDir    string   `json:"workspace_dir,omitempty"`
	State           string   `json:"state"`
	GitRepo         string   `json:"git_repo,omitempty"`
	MemvidZone      string   `json:"memvid_zone,omitempty"`
	TotalJobs       int      `json:"total_jobs"`
	CompletedJobs   int      `json:"completed_jobs"`
	FailedJobs      int      `json:"failed_jobs"`
	LinkedSessions  []string `json:"linked_sessions,omitempty"`
	MemoryRefs      []string `json:"memory_refs,omitempty"`
	ContextQuery    string   `json:"context_query,omitempty"`
	InheritedFrom   string   `json:"inherited_from,omitempty"`
	CreatedMemories []string `json:"created_memories,omitempty"`
	AssignedAgent   string   `json:"assigned_agent,omitempty"`
	// GoalID is the task's owning goal (IC2 plan join key); additive, omitted
	// when empty.
	GoalID string `json:"goal_id,omitempty"`
	// PlanID / PlanName are the IC2 join fields resolved via goal_id in one
	// batched lookup per response (empty when no plan matches).
	PlanID    string      `json:"plan_id,omitempty"`
	PlanName  string      `json:"plan_name,omitempty"`
	CreatedAt string      `json:"created_at"`
	UpdatedAt string      `json:"updated_at"`
	Steps     []*TaskStep `json:"steps,omitempty"`
}

func (h *Handler) handleListExtended(ctx context.Context, _ *models.BusMessage) (any, error) {
	// Get all tasks (no filter, reasonable limit)
	tasks, err := h.registry.List(ctx, nil, 100)
	if err != nil {
		return nil, err
	}

	// Get step store for enriching with step data
	stepStore := h.registry.StepStore()

	// IC2 plan join: ONE batched plan lookup per response (never per row).
	// A lookup failure (or an unwired lister) leaves plan_id/plan_name
	// empty and never fails task.list_extended.
	plansByGoal := make(map[string]PlanSummary)
	if h.planLister != nil {
		plans, perr := h.planLister(ctx)
		if perr != nil {
			h.logger.Warn("task.list_extended plan lookup failed", "error", perr)
		} else {
			for _, p := range plans {
				if p.GoalID == "" {
					continue
				}
				// listers return newest-updated first; keep the first match
				// so the choice is deterministic.
				if _, exists := plansByGoal[p.GoalID]; !exists {
					plansByGoal[p.GoalID] = p
				}
			}
		}
	}

	// Build extended response
	extended := make([]TaskExtendedResponse, len(tasks))
	for i, t := range tasks {
		ext := TaskExtendedResponse{
			ID:              t.ID,
			Name:            t.Name,
			Description:     t.Description,
			ProjectDir:      t.ProjectDir,
			WorkspaceDir:    t.WorkspaceDir,
			State:           string(t.State),
			GitRepo:         t.GitRepo,
			MemvidZone:      t.MemvidZone,
			TotalJobs:       t.TotalJobs,
			CompletedJobs:   t.CompletedJobs,
			FailedJobs:      t.FailedJobs,
			LinkedSessions:  t.LinkedSessions,
			MemoryRefs:      t.MemoryRefs,
			ContextQuery:    t.ContextQuery,
			InheritedFrom:   t.InheritedFrom,
			CreatedMemories: t.CreatedMemories,
			AssignedAgent:   t.AssignedAgent,
			GoalID:          t.GoalID,
			CreatedAt:       t.CreatedAt.Format(time.RFC3339),
			UpdatedAt:       t.UpdatedAt.Format(time.RFC3339),
		}
		if t.GoalID != "" {
			if p, ok := plansByGoal[t.GoalID]; ok {
				ext.PlanID = p.ID
				ext.PlanName = p.Title
			}
		}

		// Fetch steps if step store is available
		if stepStore != nil {
			steps, err := stepStore.ListByTaskID(t.ID)
			if err == nil {
				// Gate T4b (04-clutter/01): this response IS a client
				// display feed, so each step description goes through
				// StripPromptScaffolding (planner session-context block +
				// "## Your Task" header are internal machinery). The
				// TaskStep rows are freshly scanned from SQLite per call
				// and the STORE keeps the raw description untouched --
				// the strip is display-only.
				for _, st := range steps {
					if st != nil {
						st.Description = StripPromptScaffolding(st.Description)
					}
				}
				ext.Steps = steps
			}
		}

		extended[i] = ext
	}

	return map[string]any{"tasks": extended}, nil
}

func (h *Handler) handleDelete(ctx context.Context, msg *models.BusMessage) (any, error) {
	var params struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	if err := h.registry.Delete(ctx, params.ID); err != nil {
		return nil, err
	}

	return map[string]string{KeyStatus: "deleted"}, nil
}

// handleCancel flips a task into StateCancelled and triggers the interrupt token.
func (h *Handler) handleCancel(ctx context.Context, msg *models.BusMessage) (any, error) {
	var params struct {
		ID      string `json:"id"`
		Reason  string `json:"reason,omitempty"`
		Message string `json:"message,omitempty"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}
	if params.ID == "" {
		return nil, fmt.Errorf("task id is required")
	}

	task, err := h.registry.Get(ctx, params.ID)
	if err != nil {
		return nil, err
	}
	if task == nil {
		return nil, fmt.Errorf("task not found: %s", params.ID)
	}

	if task.State.IsTerminal() {
		return map[string]any{
			KeyStatus: "noop",
			"state":   string(task.State),
			"message": "task already in terminal state",
		}, nil
	}

	// Trigger interrupt token (this cancels the context for in-flight jobs)
	reason := InterruptReason(params.Reason)
	if reason == "" {
		reason = ReasonUserCancelled
	}
	msgText := params.Message
	if msgText == "" {
		msgText = "Cancelled by user"
	}

	if err := h.registry.interruptMgr.Trigger(params.ID, reason, msgText); err != nil {
		h.logger.Warn("Failed to trigger interrupt", KeyTaskID, params.ID, "error", err)
	}

	// Update task state
	oldState := task.State
	task.SetState(StateCancelled)
	if err := h.registry.Update(ctx, task); err != nil {
		return nil, err
	}

	// Cancel notification path runs OUTSIDE the registry mutex (Get/Update
	// each take it internally), so use the self-locking gate reader.
	h.registry.publishTaskStateLocked(params.ID, oldState, StateCancelled, kanban.EventReasonCancel)

	// Publish cancellation event. MUST go through taskEventTopic: a raw
	// "task.cancelled" lacks the task.ev. notification prefix and publishEvent's
	// self-replication guard refuses it, so the cancel notification was dropped
	// with an Error log while every sibling publish in this file used the helper.
	h.registry.publishEvent(taskEventTopic("task.cancelled"), map[string]any{
		KeyTaskID: params.ID,
		"reason":  reason,
		"message": msgText,
	})

	return map[string]any{
		KeyStatus: "cancelled",
		"state":   string(task.State),
		"reason":  reason,
	}, nil
}

func (h *Handler) handleLink(ctx context.Context, msg *models.BusMessage) (any, error) {
	var params struct {
		TaskID    string `json:"task_id"`
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	if err := h.registry.LinkSession(ctx, params.TaskID, params.SessionID); err != nil {
		return nil, err
	}

	return map[string]string{KeyStatus: "linked"}, nil
}

func (h *Handler) handleUnlink(ctx context.Context, msg *models.BusMessage) (any, error) {
	var params struct {
		TaskID    string `json:"task_id"`
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	if err := h.registry.UnlinkSession(ctx, params.TaskID, params.SessionID); err != nil {
		return nil, err
	}

	return map[string]string{KeyStatus: "unlinked"}, nil
}

func (h *Handler) handleSteps(_ context.Context, msg *models.BusMessage) (any, error) {
	var params struct {
		TaskID string `json:"task_id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, err
	}

	stepStore := h.registry.StepStore()
	if stepStore == nil {
		return map[string]any{"steps": []any{}}, nil
	}

	steps, err := stepStore.ListByTaskID(params.TaskID)
	if err != nil {
		return nil, err
	}

	return map[string]any{"steps": steps}, nil
}

func (h *Handler) sendResponse(replyTo, topic string, response any, err error) {
	var payload []byte

	if err != nil {
		payload, _ = json.Marshal(map[string]string{"error": err.Error()})
	} else {
		payload, _ = json.Marshal(response)
	}

	msg := &models.BusMessage{
		ID:        id.Generate("task-resp-"),
		Type:      models.MessageTypeResponse,
		Topic:     topic,
		Source:    "task-handler",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
		ReplyTo:   replyTo,
	}

	h.bus.Publish(topic, msg)
}
