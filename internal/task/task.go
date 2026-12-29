// Package task provides task management for multi-agent orchestration.
package task

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync/atomic"
	"time"
)

// TaskState represents the current state of a task.
//
//nolint:revive // stutter with package name is intentional for API clarity
type TaskState string

const (
	StatePending          TaskState = "pending"
	StatePlanning         TaskState = "planning"
	StateAwaitingApproval TaskState = "awaiting_approval"
	StateExecuting        TaskState = "executing"
	StateTesting          TaskState = "testing"
	// StateBlocked is HI-4 (plan 20261218-review-hardening, leaf 12): a
	// first-class, NON-terminal parked state for work that cannot proceed
	// until an external condition clears (dependency/gate wait). The legal
	// edges are frozen by the G-RTS F10 gate: pending/planning -> blocked
	// in, blocked -> executing|cancelled|failed out. completed -> blocked is
	// deliberately ILLEGAL (completed's only out-edge stays the C4
	// evaluator reopen to executing).
	StateBlocked   TaskState = "blocked"
	StateCompleted TaskState = "completed"
	StateFailed    TaskState = "failed"
	StateRejected  TaskState = "rejected"
	StateCancelled TaskState = "cancelled"
)

func (s TaskState) String() string {
	return string(s)
}

// IsTerminal returns true if the task is in a terminal state.
func (s TaskState) IsTerminal() bool {
	return s == StateCompleted || s == StateFailed || s == StateCancelled || s == StateRejected
}

// Task represents a unit of work that may spawn multiple jobs.
//
//nolint:revive // stutter with package name is intentional for API clarity
type Task struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Description  string          `json:"description,omitempty"`
	ProjectDir   string          `json:"project_dir,omitempty"`
	WorkspaceDir string          `json:"workspace_dir,omitempty"`
	State        TaskState       `json:"state"`
	GitRepo      string          `json:"git_repo,omitempty"`
	MemvidZone   string          `json:"memvid_zone,omitempty"`
	Metadata     json.RawMessage `json:"metadata,omitempty"`
	CreatedAt    time.Time       `json:"created_at"`
	StartedAt    time.Time       `json:"started_at,omitempty,omitzero"` //nolint:modernize // omitzero already applied
	UpdatedAt    time.Time       `json:"updated_at"`

	// Linked sessions
	LinkedSessions []string `json:"linked_sessions,omitempty"`

	// Job tracking
	TotalJobs     int `json:"total_jobs"`
	CompletedJobs int `json:"completed_jobs"`
	FailedJobs    int `json:"failed_jobs"`

	// Memory context for agent continuity
	// MemoryRefs are explicit memory IDs passed to the agent.
	MemoryRefs []string `json:"memory_refs,omitempty"`
	// ContextQuery is an auto-search query for additional context.
	ContextQuery string `json:"context_query,omitempty"`
	// InheritedFrom is the parent task ID this task was derived from.
	InheritedFrom string `json:"inherited_from,omitempty"`
	// GoalID is the owning goal this task fulfills; implicit-goal ID when
	// chat-created. Empty on legacy rows ("no goal" is legacy-legal); new
	// writes always set it when the owning goal is known (SHARED-CONVENTIONS C3).
	GoalID string `json:"goal_id,omitempty"`
	// CreatedMemories are memory IDs created during task execution.
	CreatedMemories []string `json:"created_memories,omitempty"`
	// AssignedAgent is the agent ID assigned to this task.
	AssignedAgent string `json:"assigned_agent,omitempty"`
	// TurnID is the originating chat.submit turn id (issue #172). Resume
	// seams that mint a task long after the RPC turn acked "parked" (the
	// quick-plan approve resumer) carry it so the dispatch funnel registers
	// the task→turn registry edge and the task terminal relay re-broadcasts
	// the outcome under the ORIGINAL turn id. Empty on chat-dispatched
	// tasks (the handler's registry claim owns the edge there) and on
	// legacy rows. Metadata-only today: not a persisted column — the
	// registry edge is in-memory and lives no longer than the resume seam.
	TurnID string `json:"turn_id,omitempty"`
	// TokenUsage tracks total tokens consumed during task execution.
	TokenUsage int `json:"token_usage,omitempty"`
	// TokenUsageJSON carries the structured token/cost usage breakdown
	// (TokenUsage JSON object) accumulated across the task's steps.
	TokenUsageJSON string `json:"token_usage_json,omitempty"`
	// PlanID / PlanName are additive read-only join fields (IC2, tasks-
	// visualization-fidelity): resolved from Plan.GoalID == Task.GoalID by
	// the task list paths (RPC task.list_extended and the HTTP task list).
	// Never persisted; omitted when no plan matches or no lister is wired.
	PlanID   string `json:"plan_id,omitempty"`
	PlanName string `json:"plan_name,omitempty"`

	// pendingAudit is an in-memory Reopen audit note (from/to/reason) awaiting
	// the next persist through Registry.Update, which writes the
	// task_state_transitions row. Not a persisted column, not serialized;
	// consumed via takePendingReopenAudit. See internal/task/reopen.go.
	pendingAudit *taskAuditNote

	// stepSource is the in-memory step-store handle stamped by the Store
	// scans (never serialized, never a column): it lets a loaded Task grade
	// its own step evidence for HI-1 D3 strict completion
	// (AllStepsHaveTerminalEvidence, plan 20261218-review-hardening).
	// A Task built bare (no store round-trip) has no visible step rows and
	// the predicate falls back to the legacy jobs-only rule.
	stepSource *StepStore
}

// AllStepsHaveTerminalEvidence reports (HI-1 D3, plan
// 20261218-review-hardening) whether every step row of this task is BOTH
// terminal AND carries at least one tool-issued Evidence row — the
// integrity condition the strict Registry.CompleteJob auto-complete gates
// on. Semantics:
//   - no step source or zero step rows: true — the legacy jobs-only task
//     keeps today's count rule (leaf 02's documented fallback; the caller
//     marks the audit trail).
//   - any non-terminal step: false — counts satisfied while a step is
//     still open is itself a self-report that must not auto-complete.
//   - any terminal step without a meaningful Evidence row (Type/Subject/
//     Value all zero): false — a terminal, evidence-less step is exactly
//     the unverified self-report HI-1 closes. Structural check mirrors the
//     agent layer's hasMeaningfulEvidence zero-value-artifact rule: an
//     all-zero entry is NOT evidence.
//   - NO WAIVER EXEMPTION (issue #293 reconciliation, owner ruling
//     2026-12-21): an earlier draft exempted Unreviewed+ReviewWaived steps;
//     the owner chose option (b) "keep the approval gate, surface as
//     awaiting-approval" for review-disabled deployments, so a waived,
//     evidence-less step blocks like any bare Unreviewed one and the task
//     PARKS. ReviewWaived stays persisted as an audit marker only.
//   - a step-store read error fails CLOSED (false): the strict flag means
//     "do not complete without proof," and proof we could not read is not
//     proof.
func (t *Task) AllStepsHaveTerminalEvidence() bool {
	if t == nil {
		return true
	}
	if t.stepSource == nil {
		return true // bare Task: no step rows visible -> legacy jobs-only fallback
	}
	steps, err := t.stepSource.ListByTaskID(t.ID)
	if err != nil {
		return false
	}
	for _, s := range steps {
		if s == nil || !s.State.IsTerminal() {
			return false
		}
		if !stepEvidenceRowsPresent(s) {
			return false
		}
	}
	return true
}

// stepEvidenceRowsPresent reports whether the step carries at least one
// structurally meaningful evidence row. A zero-value entry (the daemon
// prose-envelope decode artifact — see the F8 comment in
// internal/agent/tactical.go) is not evidence.
func stepEvidenceRowsPresent(s *TaskStep) bool {
	for _, e := range s.Evidence {
		if e.Type != "" || e.Subject != "" || e.Value != "" {
			return true
		}
	}
	return false
}

// hasStepRows reports whether this task's store view has any step rows at
// all (the legacy jobs-only detection for the D3 audit marker). A read
// error is reported as "unknown" (false, nil) so callers keep the count
// rule rather than dead-locking on a transient DB failure.
func (t *Task) hasStepRows() (bool, error) {
	if t == nil || t.stepSource == nil {
		return false, nil
	}
	steps, err := t.stepSource.ListByTaskID(t.ID)
	if err != nil {
		return false, err
	}
	return len(steps) > 0, nil
}

// NewTask creates a new task with default values.
func NewTask(name, description string) *Task {
	now := time.Now().UTC()
	return &Task{
		ID:          generateTaskID(),
		Name:        name,
		Description: description,
		State:       StatePending,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
}

// WithProjectDir sets the project directory.
func (t *Task) WithProjectDir(dir string) *Task {
	t.ProjectDir = dir
	return t
}

// WithWorkspaceDir sets the workspace directory.
func (t *Task) WithWorkspaceDir(dir string) *Task {
	t.WorkspaceDir = dir
	return t
}

// WithGitRepo sets the git repository URL.
func (t *Task) WithGitRepo(repo string) *Task {
	t.GitRepo = repo
	return t
}

// WithMemvidZone sets the memvid zone name.
func (t *Task) WithMemvidZone(zone string) *Task {
	t.MemvidZone = zone
	return t
}

// WithMetadata sets task metadata.
func (t *Task) WithMetadata(metadata any) *Task {
	data, _ := json.Marshal(metadata)
	t.Metadata = data
	return t
}

// Progress returns the completion percentage (0-100).
func (t *Task) Progress() float64 {
	if t.TotalJobs == 0 {
		return 0
	}
	return float64(t.CompletedJobs) / float64(t.TotalJobs) * 100
}

// IsPending returns true if the task hasn't started.
func (t *Task) IsPending() bool {
	return t.State == StatePending
}

// IsActive returns true if the task is being worked on.
func (t *Task) IsActive() bool {
	return t.State == StatePlanning || t.State == StateExecuting || t.State == StateTesting
}

// IsComplete returns true if the task is finished (success or failure).
func (t *Task) IsComplete() bool {
	return t.State.IsTerminal()
}

// LinkSession links a session to this task.
func (t *Task) LinkSession(sessionID string) {
	if slices.Contains(t.LinkedSessions, sessionID) {
		return // Already linked
	}
	t.LinkedSessions = append(t.LinkedSessions, sessionID)
	t.UpdatedAt = time.Now().UTC()
}

// UnlinkSession removes a session link.
func (t *Task) UnlinkSession(sessionID string) {
	for i, s := range t.LinkedSessions {
		if s == sessionID {
			t.LinkedSessions = append(t.LinkedSessions[:i], t.LinkedSessions[i+1:]...)
			t.UpdatedAt = time.Now().UTC()
			return
		}
	}
}

// IncrementJobs updates job counters.
func (t *Task) IncrementJobs() {
	t.TotalJobs++
	t.UpdatedAt = time.Now().UTC()
}

// CompleteJob increments the completed job counter.
func (t *Task) CompleteJob() {
	t.CompletedJobs++
	t.UpdatedAt = time.Now().UTC()
}

// FailJob increments the failed job counter.
func (t *Task) FailJob() {
	t.FailedJobs++
	t.UpdatedAt = time.Now().UTC()
}

// SetStateChecked moves the task to `to` only when the edge is legal per
// taskTransitions; an illegal edge returns an ErrInvalidTransition-wrapped
// error WITHOUT mutating t.State. New callers should prefer this over
// SetState: plain SetState stays a legacy passthrough (leaf
// 02/01-task-transition-guard option (a)) so existing ~20 call sites keep
// their compile contract while migration proceeds incrementally.
func (t *Task) SetStateChecked(to TaskState) error {
	if !taskAllows(t.State, to) {
		return fmt.Errorf("%w: current state %s cannot transition to %s", ErrInvalidTransition, t.State, to)
	}
	t.SetState(to)
	return nil
}

// SetState updates the task state. Guarded callers use SetStateChecked.
func (t *Task) SetState(state TaskState) {
	// Set StartedAt when transitioning from pending to an active state
	if t.State == StatePending && (state == StatePlanning || state == StateExecuting || state == StateAwaitingApproval) {
		t.StartedAt = time.Now().UTC()
	}
	t.State = state
	t.UpdatedAt = time.Now().UTC()
}

// ExecutionTime returns the duration since task started executing.
// Returns zero duration if task hasn't started yet.
func (t *Task) ExecutionTime() time.Duration {
	if t.StartedAt.IsZero() {
		return 0
	}
	if t.State.IsTerminal() {
		return t.UpdatedAt.Sub(t.StartedAt)
	}
	return time.Since(t.StartedAt)
}

// TaskSummary provides a lightweight view of a task.
//
//nolint:revive // stutter with package name is intentional for API clarity
type TaskSummary struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	State          TaskState `json:"state"`
	Progress       float64   `json:"progress"`
	LinkedSessions int       `json:"linked_sessions"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// Summary returns a lightweight summary of the task.
func (t *Task) Summary() TaskSummary {
	return TaskSummary{
		ID:             t.ID,
		Name:           t.Name,
		State:          t.State,
		Progress:       t.Progress(),
		LinkedSessions: len(t.LinkedSessions),
		UpdatedAt:      t.UpdatedAt,
	}
}

// WithMemoryRefs sets explicit memory references for context.
func (t *Task) WithMemoryRefs(refs []string) *Task {
	t.MemoryRefs = refs
	return t
}

// WithContextQuery sets the auto-search query for additional context.
func (t *Task) WithContextQuery(query string) *Task {
	t.ContextQuery = query
	return t
}

// WithInheritedFrom sets the parent task ID.
func (t *Task) WithInheritedFrom(parentID string) *Task {
	t.InheritedFrom = parentID
	return t
}

// WithAssignedAgent sets the assigned agent.
func (t *Task) WithAssignedAgent(agentID string) *Task {
	t.AssignedAgent = agentID
	return t
}

// AddMemoryRef adds a memory reference to the task.
func (t *Task) AddMemoryRef(ref string) {
	if slices.Contains(t.MemoryRefs, ref) {
		return // Already exists
	}
	t.MemoryRefs = append(t.MemoryRefs, ref)
	t.UpdatedAt = time.Now().UTC()
}

// AddCreatedMemory records a memory created during execution.
func (t *Task) AddCreatedMemory(memoryID string) {
	if slices.Contains(t.CreatedMemories, memoryID) {
		return // Already exists
	}
	t.CreatedMemories = append(t.CreatedMemories, memoryID)
	t.UpdatedAt = time.Now().UTC()
}

// HasMemoryRefs returns true if the task has memory references.
func (t *Task) HasMemoryRefs() bool {
	return len(t.MemoryRefs) > 0
}

// HasContextQuery returns true if the task has a context query.
func (t *Task) HasContextQuery() bool {
	return t.ContextQuery != ""
}

// AddTokenUsage adds tokens to the task's running total.
func (t *Task) AddTokenUsage(tokens int) {
	t.TokenUsage += tokens
	t.UpdatedAt = time.Now().UTC()
}

var taskIDCounter atomic.Uint64

func generateTaskID() string {
	seq := taskIDCounter.Add(1)
	return fmt.Sprintf("task-%s-%04d", time.Now().UTC().Format("20060102150405.000000000"), seq)
}
