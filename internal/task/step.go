package task

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/kanban"
	sid "github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/models"
)

// ErrStepNotFound is returned when a step cannot be found by ID.
var ErrStepNotFound = errors.New("step not found")

// ReviewReasonMaxChars bounds the persisted review reason (and, in
// ReviewVerdictsForSession, the step description) so a bounded critic read
// can never regrow the prompt (tiered-iteration leaf 03).
const ReviewReasonMaxChars = 200

// truncateRunes truncates s to at most limit runes INCLUSIVE (the limit
// counts a trailing "…" when one is appended: the returned string is never
// longer than limit runes). Rune-safe: no multi-byte character is split.
func truncateRunes(s string, limit int) string {
	if limit <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	if limit == 1 {
		return "…"
	}
	return string(r[:limit-1]) + "…"
}

// truncateReason bounds a review reason / step description to
// ReviewReasonMaxChars runes.
func truncateReason(s string) string {
	return truncateRunes(strings.TrimSpace(s), ReviewReasonMaxChars)
}

// ReviewVerdictSummary is the bounded, per-step review outcome the critic's
// evidence assembler reads back from the step store (tiered-iteration
// leaf 03): {task_id, step description, verdict, reason}, each string
// bounded to reviewReasonMaxChars runes at read time.
type ReviewVerdictSummary struct {
	TaskID      string `json:"task_id"`
	Description string `json:"description"`
	Verdict     string `json:"verdict"`
	Reason      string `json:"reason"`
}

// CategorizedRecommendation represents a recommendation from an agent.
type CategorizedRecommendation struct {
	Category    string  `json:"category"` // "security", "performance", "maintainability", "follow-up"
	Priority    string  `json:"priority"` // "critical", "high", "medium", "low"
	Description string  `json:"description"`
	AgentID     string  `json:"agent_id"`
	Confidence  float64 `json:"confidence"`
}

// ChecklistItem represents a single checkbox item in a checklist.
type ChecklistItem struct {
	Text        string     `json:"text"`
	Completed   bool       `json:"completed"`
	CreatedAt   time.Time  `json:"created_at,omitzero"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}

// Checklist tracks explicit checkbox items for a task step.
type Checklist struct {
	Items []ChecklistItem `json:"items"`
}

// AddItem adds a new checklist item.
func (c *Checklist) AddItem(text string) {
	if c == nil {
		return
	}
	c.Items = append(c.Items, ChecklistItem{
		Text:      text,
		Completed: false,
		CreatedAt: time.Now().UTC(),
	})
}

// CompleteItem marks an item as completed by its text.
func (c *Checklist) CompleteItem(text string) bool {
	if c == nil {
		return false
	}
	now := time.Now().UTC()
	for i := range c.Items {
		if c.Items[i].Text == text && !c.Items[i].Completed {
			c.Items[i].Completed = true
			c.Items[i].CompletedAt = &now
			return true
		}
	}
	return false
}

// Remaining returns the number of incomplete items.
func (c *Checklist) Remaining() int {
	if c == nil {
		return 0
	}
	count := 0
	for _, item := range c.Items {
		if !item.Completed {
			count++
		}
	}
	return count
}

// IsComplete returns true if all items are completed (or checklist is nil/empty).
func (c *Checklist) IsComplete() bool {
	if c == nil || len(c.Items) == 0 {
		return true
	}
	for _, item := range c.Items {
		if !item.Completed {
			return false
		}
	}
	return true
}

// StepState represents the state of a task step.
type StepState string

const (
	StepPending   StepState = "pending"
	StepReady     StepState = "ready"
	StepScheduled StepState = "scheduled"
	StepRunning   StepState = "running"
	StepReviewing StepState = "reviewing"
	StepApproved  StepState = "approved"
	StepRejected  StepState = "rejected"
	StepCompleted StepState = "completed"
	StepFailed    StepState = "failed"
	StepSkipped   StepState = "skipped"
	// StepNeedsInfo is the terminal needs_info outcome of a review whose
	// verdict was "needs more info" (HI-1 D2, plan 20261218-review-hardening):
	// under agent.completion_strict the step terminalizes HERE instead of
	// being force-completed, and the parent task parks at awaiting_approval
	// for a human. States persist as plain TEXT columns, so no migration is
	// needed for the new enum value.
	StepNeedsInfo StepState = "needs_info"
)

func (s StepState) String() string {
	return string(s)
}

// IsTerminal returns true if the step is in a terminal state.
// Terminal states indicate no more direct work will be done on this step:
//   - Completed/Approved: work succeeded
//   - Failed/Skipped: work cannot proceed
//   - Rejected: work finished but failed review; a revision step handles the redo
//   - NeedsInfo: work finished but the review needs human input (HI-1 D2); the
//     parent task parks at awaiting_approval instead of completing
func (s StepState) IsTerminal() bool {
	return s == StepCompleted || s == StepApproved || s == StepFailed || s == StepSkipped || s == StepRejected || s == StepNeedsInfo
}

// IsSuccessfullyTerminal returns true if the step completed successfully.
// Used for task completion checks where rejected steps need revisions.
func (s StepState) IsSuccessfullyTerminal() bool {
	return s == StepCompleted || s == StepApproved
}

// revisionIDPattern matches the ID shape CreateRevision constructs:
//
//	step-<taskID>-rev-<n>-<hex>   (n = original.Sequence+1000+RevisionCount, n >= 1)
//
// The "-rev-<digits>-<token>" segment is anchored to the END of the ID. A
// bare strings.Contains(id, "-rev-") was a false-positive machine: any task
// whose ID merely contained "-rev-" (e.g. "task-rev-promo") made every one
// of its steps look like revisions, unlocking the rejected-dep promotion
// exception for normal steps.
var revisionIDPattern = regexp.MustCompile(`^step-.*-rev-\d+-[0-9A-Za-z]+$`)

// IsRevisionStep reports whether the step ID was created by CreateRevision
// (which stamps "-rev-<n>-<hex>" as the ID's trailing segment — see
// revisionIDPattern). Revision steps depend on their rejected original and
// are the only steps allowed to wait on that original during promotion.
// Non-revision step IDs — including steps of tasks whose task ID itself
// contains "-rev-" — do not match.
//
// Note the ID alone cannot name WHICH step a revision revises (it embeds the
// task ID, not the original step ID). The own original is identified via the
// DependsOn contract in PromoteReadySteps: CreateRevision appends
// original.ID as the last dependency.
func IsRevisionStep(id string) bool {
	return revisionIDPattern.MatchString(id)
}

// TaskStep represents a single step within a task's execution plan.
//
//nolint:revive // stutter with package name is intentional for API clarity
type TaskStep struct {
	ID            string    `json:"id"`
	TaskID        string    `json:"task_id"`
	Description   string    `json:"description"`
	DependsOn     []string  `json:"depends_on,omitempty"`
	ToolHint      string    `json:"tool_hint,omitempty"`
	AgentID       string    `json:"agent_id,omitempty"`
	JobID         string    `json:"job_id,omitempty"`
	State         StepState `json:"state"`
	Result        string    `json:"result,omitempty"`
	Sequence      int       `json:"sequence"`
	RevisionCount int       `json:"revision_count"` // Number of revision cycles
	// Recommendations holds categorized recommendations from the agent
	Recommendations []CategorizedRecommendation `json:"recommendations,omitempty"`
	// Evidence collected during step execution (file hashes, exit codes, etc.)
	Evidence []models.Evidence `json:"evidence,omitempty"`
	// Claims made by the agent about what was accomplished
	Claims []string `json:"claims,omitempty"`
	// Validated indicates whether evidence has been verified
	Validated bool `json:"validated"`
	// ValidationError contains the reason validation failed
	ValidationError string `json:"validation_error,omitempty"`
	// TokenUsage tracks tokens consumed by this step.
	TokenUsage int `json:"token_usage,omitempty"`
	// TokenUsageJSON carries the structured token/cost usage breakdown
	// (TokenUsage JSON object) persisted for this step's completion.
	TokenUsageJSON string `json:"token_usage_json,omitempty"`
	// MemoryRefs are memory IDs inherited from parent task or accumulated from prior steps.
	MemoryRefs []string `json:"memory_refs,omitempty"`
	// AccumulatedContext contains evidence/outputs from prior steps.
	AccumulatedContext string `json:"accumulated_context,omitempty"`
	// ValidationRetryCount tracks how many times this step has been re-queued for validation retry.
	ValidationRetryCount int `json:"validation_retry_count,omitempty"`
	// FilterRetryCount tracks how many times this step has been re-queued
	// because an output filter REJECTED its result (output-filters tree,
	// leaf 03; master.md Contract 3). Filter rejections are a retry class
	// fully independent from evidence-validation retries: the validation
	// retry path never writes this field, and the filter-retry path never
	// writes ValidationRetryCount.
	FilterRetryCount int `json:"filter_retry_count,omitempty"`
	// FilterError carries the last output-filter rejection Reason (the
	// machine-readable repair context) for audit/debug.
	FilterError string `json:"filter_error,omitempty"`
	// ReviewVerdict is the persisted outcome of the step's review
	// ("approved" | "rejected" | "needs_info"; tiered-iteration leaf 03).
	// Empty when the step has not been reviewed. Written by the review
	// pipeline at HandleReviewResult time and read back by the critic's
	// evidence assembler via ReviewVerdictsForSession.
	ReviewVerdict string `json:"review_verdict,omitempty"`
	// ReviewReason is the reviewer feedback accompanying ReviewVerdict,
	// bounded at write time by the review pipeline.
	ReviewReason string `json:"review_reason,omitempty"`
	// ReviewAt is the RFC3339 timestamp of the verdict write.
	ReviewAt string `json:"review_at,omitempty"`
	// SuggestedNextHint is the finished step's ADVISORY suggestion for who
	// works next (agent-routing tree leaf 03): copied from the step-job
	// envelope by OnJobCompleted and persisted for observability. Nothing
	// in this tree consumes it for routing — the only sanctioned next-step
	// channel remains request_handoff.
	SuggestedNextHint string `json:"suggested_next_hint,omitempty"`
	// Unreviewed records that the step reached its terminal success state
	// through a path that ran NO review/validation flow (HI-1 D1, plan
	// 20261218-review-hardening): review disabled, reviewer error, or
	// pair-managed hand-back. Stamped by the tactical terminalizer; under
	// agent.completion_strict an Unreviewed step carrying zero Evidence rows
	// blocks silent task completion.
	Unreviewed bool `json:"unreviewed,omitempty"`
	// ReviewWaived records (issue #293, HI-1 fix) that the no-review
	// terminalization happened because the review pipeline never had the
	// chance to run: review was DISABLED in this deployment (or no review
	// manager exists). Strict completion (HI-1) must not demand evidence
	// rows the review pipeline could never produce — a step stamped
	// Unreviewed AND ReviewWaived satisfies both strict gates by
	// construction (agent D1, task D3), while a bare Unreviewed step (a
	// no-review path inside a review-ENABLED deployment) keeps blocking.
	// Set only by the review-disabled terminalization branch; never cleared.
	ReviewWaived bool `json:"review_waived,omitempty"`
	// SessionID records the originating session for provenance (tree 04
	// leaf 02, audit R4): the tactical scheduler copies it into
	// StepJobPayload and uses it to evaluate the interactive stamp at
	// enqueue time. Empty for session-less tasks (stamps false by
	// construction).
	SessionID string    `json:"session_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// ModelOverride specifies a model to use for this step (overrides agent default)
	ModelOverride string `json:"model_override,omitempty"`
	// Checklist tracks explicit checkbox items for this step
	Checklist *Checklist `json:"checklist,omitempty"`
	// Phase identifies which phase/milestone this step belongs to
	Phase string `json:"phase,omitempty"`
	// CheckpointGate indicates if this step is a phase gate requiring validation
	CheckpointGate bool `json:"checkpoint_gate"`
	// IsHandoff indicates this step was created by the agent handoff system
	IsHandoff bool `json:"is_handoff,omitempty"`
	// ConversationID isolates LLM conversation per-step for phase context reset.
	// When a phase transition occurs, startNextPhase assigns a fresh
	// ConversationID so no raw history from prior phases bleeds through.
	ConversationID string `json:"conversation_id,omitempty"`
	// StartedAt is the RFC3339 timestamp when the step first entered
	// dispatch/execution (StepScheduled or StepRunning), set in the same
	// write as that state transition (IC3). Null for pending steps and
	// legacy rows; omitted from JSON when unset so the GUI never sees a zero
	// year.
	StartedAt *time.Time `json:"started_at,omitempty"`
	// CompletedAt is the RFC3339 timestamp when the step first reached a
	// terminal state (IC3 / FQ-1: terminal step durations = completed_at -
	// started_at). Stamped in the same SetState write as the terminal
	// transition; null for non-terminal steps and legacy rows and omitted
	// from JSON when unset.
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	// ToolCalls is the persisted per-step tool-call ledger (IC1). Written at
	// step-job completion from the executor's tool.execution.complete events.
	ToolCalls []StepToolCall `json:"tool_calls,omitempty"`
}

// StepToolCall is one entry in the per-step tool-call ledger (IC1 frozen
// wire shape). Fields are additive JSON; Error is omitted when empty.
type StepToolCall struct {
	Tool        string `json:"tool"`
	ArgsSummary string `json:"args_summary"`
	ResultSize  int    `json:"result_size"`
	DurationMS  int64  `json:"duration_ms"`
	Error       string `json:"error,omitempty"`
	Timestamp   string `json:"timestamp"`
}

// NewTaskStep creates a new task step.
func NewTaskStep(taskID, description string, sequence int) *TaskStep {
	now := time.Now().UTC()
	return &TaskStep{
		ID:          fmt.Sprintf("step-%s-%d-%s", taskID, sequence, sid.Generate("")),
		TaskID:      taskID,
		Description: description,
		State:       StepPending,
		Sequence:    sequence,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
}

// WithDependsOn sets step dependencies.
func (s *TaskStep) WithDependsOn(deps []string) *TaskStep {
	s.DependsOn = deps
	return s
}

// WithToolHint sets the tool hint for agent selection.
func (s *TaskStep) WithToolHint(hint string) *TaskStep {
	s.ToolHint = hint
	return s
}

// WithAgentID sets the assigned agent.
func (s *TaskStep) WithAgentID(agentID string) *TaskStep {
	s.AgentID = agentID
	return s
}

// AddTokenUsage adds tokens to the step's running total.
func (s *TaskStep) AddTokenUsage(tokens int) {
	s.TokenUsage += tokens
	s.UpdatedAt = time.Now().UTC()
}

// AddMemoryRef adds a memory reference to the step.
func (s *TaskStep) AddMemoryRef(ref string) {
	if slices.Contains(s.MemoryRefs, ref) {
		return // Already exists
	}
	s.MemoryRefs = append(s.MemoryRefs, ref)
	s.UpdatedAt = time.Now().UTC()
}

// AppendToContext appends content to the accumulated context.
func (s *TaskStep) AppendToContext(content string) {
	if s.AccumulatedContext == "" {
		s.AccumulatedContext = content
	} else {
		s.AccumulatedContext += "\n\n---\n\n" + content
	}
	s.UpdatedAt = time.Now().UTC()
}

// IncrementRevision increments the revision count.
func (s *TaskStep) IncrementRevision() {
	s.RevisionCount++
}

// CreateRevisionWithContext creates a revision step with additional context
// from the review feedback. The revisionContext is prepended to the step's
// AccumulatedContext so the coder agent sees prior rejection feedback.
func CreateRevisionWithContext(original *TaskStep, feedback string, revisionContext string) *TaskStep {
	revision := CreateRevision(original, feedback)
	if revisionContext != "" {
		revision.AccumulatedContext = revisionContext
	}
	return revision
}

// CreateRevision creates a new revision step based on this step.
func CreateRevision(original *TaskStep, feedback string) *TaskStep {
	now := time.Now().UTC()
	revision := &TaskStep{
		ID:            fmt.Sprintf("step-%s-rev-%d-%s", original.TaskID, original.Sequence+1000+original.RevisionCount, sid.Generate("")),
		TaskID:        original.TaskID,
		Description:   fmt.Sprintf("[REVISION] %s\n\nFeedback: %s", original.Description, feedback),
		ToolHint:      original.ToolHint,
		State:         StepPending,
		Sequence:      original.Sequence + 1000 + original.RevisionCount,
		RevisionCount: original.RevisionCount + 1,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	// The revision depends on the original step
	if original.DependsOn == nil {
		revision.DependsOn = []string{original.ID}
	} else {
		revision.DependsOn = append(revision.DependsOn, original.DependsOn...)
		revision.DependsOn = append(revision.DependsOn, original.ID)
	}
	return revision
}

// StepStore provides SQLite persistence for task steps.
type StepStore struct {
	db             *sql.DB
	logger         *slog.Logger
	logTransitions bool // Enable transition logging

	// kanbanBus + kanbanEvents are the opt-in publisher seam (plan leaf
	// 02/04) for the typed kanban.event.step.state StateEvent on the
	// SetState / SetStateWithReason transition paths. Gate default false =
	// no publish at all = byte-identical behavior. Both fields sit under
	// kanbanMu (a dedicated lock: the store has no main mutex today and
	// the existing DB paths stay untouched); the publish runs outside the
	// lock after the DB write committed (mutexio). Wiring reaches these
	// through Store.StepStore() — no constructor signature changed.
	kanbanBus    *bus.MessageBus
	kanbanEvents bool
	kanbanMu     sync.RWMutex
}

// SetKanbanEventBus installs the optional bus the step machine publishes
// StateEvents on (plan leaf 02/04). A nil bus makes every publisher a
// silent no-op, matching the nil-bus tolerance of the kanban helpers.
// Nil-receiver guard: callers may hold a nil *StepStore on lite paths.
func (s *StepStore) SetKanbanEventBus(b *bus.MessageBus) {
	if s == nil {
		return
	}
	s.kanbanMu.Lock()
	defer s.kanbanMu.Unlock()
	s.kanbanBus = b
}

// SetKanbanEventPublishing arms the opt-in gate (plan leaf 02/04) for the
// typed kanban.event.step.state StateEvent publishers. Default false: the
// step store behaves byte-identically to pre-kanban builds — no StateEvent
// is ever constructed or published. The daemon wiring (leaf 07/01) turns
// it on (same gated-setter pattern as PersistentQueue's).
func (s *StepStore) SetKanbanEventPublishing(enabled bool) {
	if s == nil {
		return
	}
	s.kanbanMu.Lock()
	defer s.kanbanMu.Unlock()
	s.kanbanEvents = enabled
}

// publishStepState emits a step-machine StateEvent on
// kanban.event.step.state when (and only when) the opt-in gate is armed.
// Callers invoke it AFTER the SetState/SetStateWithReason transaction
// committed the write; lost races (affected==0) and same-state writes
// publish nothing. The gate bit and bus are snapshotted under kanbanMu,
// the publish runs outside it.
func (s *StepStore) publishStepState(id string, from, to StepState, reason string) {
	if from == "" || to == "" || from == to {
		return
	}
	s.kanbanMu.RLock()
	enabled := s.kanbanEvents
	b := s.kanbanBus
	s.kanbanMu.RUnlock()
	if !enabled {
		return
	}
	kanban.PublishStepState(b, kanban.StateEvent{
		Kind:   kanban.EventKindStep,
		ID:     id,
		From:   string(from),
		To:     string(to),
		Reason: reason,
	})
}

// StateTransition represents a state transition for a task step.
type StateTransition struct {
	ID        int64     `json:"id"`
	StepID    string    `json:"step_id"`
	FromState StepState `json:"from_state"`
	ToState   StepState `json:"to_state"`
	Reason    string    `json:"reason"`
	AgentID   string    `json:"agent_id"`
	Timestamp time.Time `json:"timestamp"`
}

// NewStepStore creates a new step store using an existing database connection.
func NewStepStore(db *sql.DB, logger *slog.Logger) (*StepStore, error) {
	if logger == nil {
		logger = slog.Default()
	}

	store := &StepStore{
		db:     db,
		logger: logger,
	}

	if err := store.migrate(); err != nil {
		return nil, fmt.Errorf("failed to migrate step store: %w", err)
	}

	logger.Info("Step store initialized")
	return store, nil
}

func (s *StepStore) migrate() error {
	schema := `
	CREATE TABLE IF NOT EXISTS task_steps (
		id             TEXT PRIMARY KEY,
		task_id        TEXT NOT NULL,
		description    TEXT NOT NULL,
		depends_on     TEXT,
		tool_hint      TEXT,
		agent_id       TEXT,
		job_id         TEXT,
		state          TEXT DEFAULT 'pending',
		result         TEXT,
		sequence       INTEGER DEFAULT 0,
		revision_count INTEGER DEFAULT 0,
		recommendations TEXT,
		evidence       TEXT,
		claims         TEXT,
		validated      BOOLEAN DEFAULT FALSE,
		validation_error TEXT,
		filter_retry_count INTEGER DEFAULT 0,
		filter_error   TEXT,
		review_verdict TEXT,
		review_reason  TEXT,
		review_at      TEXT,
		token_usage    INTEGER DEFAULT 0,
		memory_refs    TEXT,
		accumulated_context TEXT,
		model_override TEXT,
		checklist      TEXT,
		phase          TEXT,
		checkpoint_gate BOOLEAN DEFAULT FALSE,
		is_handoff     BOOLEAN DEFAULT FALSE,
		conversation_id TEXT,
		session_id     TEXT,
		-- Successor hint (agent-routing tree leaf 03): advisory
		-- suggested-next hint copied from the finished step-job
		-- envelope. Also added by registry migration 9 for databases
		-- whose CREATE predates the column.
		suggested_next_hint TEXT,
		-- Unreviewed stamp (HI-1 D1, plan 20261218-review-hardening):
		-- the step terminalized through a no-review path. Registry
		-- migration 32 adds it to pre-registry databases.
		unreviewed BOOLEAN DEFAULT FALSE,
		-- Review waiver stamp (issue #293, HI-1 fix): the no-review
		-- terminalization happened because review was DISABLED in this
		-- deployment (or no review manager exists) — evidence rows the
		-- strict gate demands could never have been produced. Registry
		-- migration 33 adds it to pre-registry databases.
		review_waived BOOLEAN DEFAULT FALSE,
		-- Execution start stamp (IC3), per-step tool-call ledger (IC1) and
		-- terminal completion stamp (IC3/FQ-1). Registry migrations 35, 36
		-- and 37 add them to pre-registry databases.
		started_at     TEXT,
		tool_calls     TEXT,
		completed_at   TEXT,
		-- Structured token/cost usage breakdown (TokenUsage JSON).
		-- Registry migration 39 adds it to pre-registry databases.
		token_usage_json TEXT NOT NULL DEFAULT '',
		created_at     TEXT NOT NULL,
		updated_at     TEXT NOT NULL,
		FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
	);

	CREATE TABLE IF NOT EXISTS task_state_transitions (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		step_id     TEXT,
		task_id     TEXT,
		from_state  TEXT NOT NULL,
		to_state    TEXT NOT NULL,
		reason      TEXT,
		agent_id    TEXT,
		timestamp   DATETIME DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (step_id) REFERENCES task_steps(id) ON DELETE CASCADE
	);

	CREATE INDEX IF NOT EXISTS idx_task_steps_task_id ON task_steps(task_id);
	CREATE INDEX IF NOT EXISTS idx_task_steps_state ON task_steps(state);
	CREATE INDEX IF NOT EXISTS idx_task_steps_job_id ON task_steps(job_id);
	CREATE INDEX IF NOT EXISTS idx_task_state_transitions_step_id ON task_state_transitions(step_id);
	CREATE INDEX IF NOT EXISTS idx_task_state_transitions_task_id ON task_state_transitions(task_id);
	CREATE INDEX IF NOT EXISTS idx_task_state_transitions_timestamp ON task_state_transitions(timestamp DESC);
	`

	if _, err := s.db.Exec(schema); err != nil {
		return err
	}

	// Column migrations live in the SHARED registry declared in
	// store.go (migrations()): tasks and task_steps share one database
	// file, and user_version is per-database, so both stores' migrations
	// form one contiguous history. On a fresh database those steps were
	// guard-skipped in Store.migrate (task_steps did not exist yet);
	// after this CREATE script the schema is already current, and a
	// legacy database had its columns added during Store.migrate.
	return nil
}

// Create inserts a new task step.
func (s *StepStore) Create(step *TaskStep) error {
	depsJSON := encodeStringSlice(step.DependsOn)
	recsJSON := encodeRecommendations(step.Recommendations)
	evidenceJSON := encodeEvidenceSlice(step.Evidence)
	claimsJSON := encodeStringSlice(step.Claims)
	memoryRefsJSON := encodeStringSlice(step.MemoryRefs)
	checklistJSON := encodeChecklist(step.Checklist)
	toolCallsJSON := encodeToolCalls(step.ToolCalls)

	_, err := s.db.Exec(`
		INSERT INTO task_steps (id, task_id, description, depends_on, tool_hint, agent_id,
		                        job_id, state, result, sequence, revision_count,
		                        recommendations, evidence, claims, validated, validation_error,
		                        filter_retry_count, filter_error,
		                        token_usage, memory_refs, accumulated_context, model_override,
		                        checklist, phase, checkpoint_gate, is_handoff, conversation_id,
		                        session_id, suggested_next_hint, unreviewed, review_waived,
		                        started_at, tool_calls, completed_at, created_at, updated_at, token_usage_json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		step.ID,
		step.TaskID,
		step.Description,
		nullableString(depsJSON),
		nullableString(step.ToolHint),
		nullableString(step.AgentID),
		nullableString(step.JobID),
		string(step.State),
		nullableString(step.Result),
		step.Sequence,
		step.RevisionCount,
		nullableString(recsJSON),
		nullableString(evidenceJSON),
		nullableString(claimsJSON),
		step.Validated,
		nullableString(step.ValidationError),
		step.FilterRetryCount,
		nullableString(step.FilterError),
		step.TokenUsage,
		nullableString(memoryRefsJSON),
		nullableString(step.AccumulatedContext),
		nullableString(step.ModelOverride),
		nullableString(checklistJSON),
		nullableString(step.Phase),
		step.CheckpointGate,
		step.IsHandoff,
		nullableString(step.ConversationID),
		nullableString(step.SessionID),
		nullableString(step.SuggestedNextHint),
		step.Unreviewed,
		step.ReviewWaived,
		nullableStartedAt(step.StartedAt),
		nullableString(toolCallsJSON),
		nullableCompletedAt(step.CompletedAt),
		step.CreatedAt.Format(time.RFC3339),
		step.UpdatedAt.Format(time.RFC3339),
		step.TokenUsageJSON,
	)

	if err != nil {
		s.logger.Error("Failed to create step", "id", step.ID, "error", err)
		return fmt.Errorf("failed to create step: %w", err)
	}

	s.logger.Debug("Step created", "id", step.ID, KeyTaskID, step.TaskID, "sequence", step.Sequence)
	return nil
}

// stepUpdateQuery is the full-width single-step UPDATE. stepPhaseUpdateQuery
// (UpdatePhaseSteps) MUST assign exactly the same columns in the same order:
// the batch path re-writes every column, so a column present in one statement
// and missing from the other is silently DROPPED on that path with no error
// (bughunt M11: `suggested_next_hint` was written by Update and dropped by
// UpdatePhaseSteps, so a hint adopted during a completion evaporated on the
// next phase transition). Both are package constants so a parity test can
// compare them directly — TestStepStore_UpdateAndUpdatePhaseStepsAgreeOnColumns.
const (
	stepUpdateQuery = `
		UPDATE task_steps
		SET description = ?, depends_on = ?, tool_hint = ?, agent_id = ?,
		    job_id = ?, state = ?, result = ?, sequence = ?, revision_count = ?,
		    recommendations = ?, evidence = ?, claims = ?, validated = ?,
		    validation_error = ?, filter_retry_count = ?, filter_error = ?,
		    token_usage = ?, memory_refs = ?, accumulated_context = ?,
		    model_override = ?, checklist = ?, phase = ?, checkpoint_gate = ?, is_handoff = ?,
		    conversation_id = ?, session_id = ?, suggested_next_hint = ?, unreviewed = ?, review_waived = ?, completed_at = ?, updated_at = ?, token_usage_json = ?
		WHERE id = ?`

	stepPhaseUpdateQuery = `
			UPDATE task_steps
			SET description = ?, depends_on = ?, tool_hint = ?, agent_id = ?,
			    job_id = ?, state = ?, result = ?, sequence = ?, revision_count = ?,
			    recommendations = ?, evidence = ?, claims = ?, validated = ?,
			    validation_error = ?, filter_retry_count = ?, filter_error = ?,
			    token_usage = ?, memory_refs = ?, accumulated_context = ?,
			    model_override = ?, checklist = ?, phase = ?, checkpoint_gate = ?, is_handoff = ?,
			    conversation_id = ?, session_id = ?, suggested_next_hint = ?, unreviewed = ?, review_waived = ?, completed_at = ?, updated_at = ?, token_usage_json = ?
			WHERE id = ?`
)

// Update updates an existing task step and records state transitions.
//
// A-09 FIX: The SELECT, UPDATE, and state-transition INSERT are wrapped in a
// single deferred transaction (default isolation). The UPDATE matches by
// `WHERE id = ?` (not a state CAS); concurrency safety comes from the
// transaction serializing the current-state SELECT with the write, so a
// concurrent transition between the read and the write is ordered by
// SQLite's write locking rather than detected via RowsAffected.
func (s *StepStore) Update(step *TaskStep) error {
	ctx := context.Background()

	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return fmt.Errorf("failed to begin transaction for step update %s: %w", step.ID, err)
	}
	// Safe to call after Commit; a no-op on a committed transaction.
	defer func() { _ = tx.Rollback() }() // rollback error is irrelevant after Commit/return

	// Fetch current state for transition recording (inside the transaction).
	var oldState StepState
	row := tx.QueryRowContext(ctx, "SELECT state FROM task_steps WHERE id = ?", step.ID)
	if err := row.Scan(&oldState); err != nil {
		return fmt.Errorf("failed to get current state for step %s: %w", step.ID, err)
	}

	depsJSON := encodeStringSlice(step.DependsOn)
	recsJSON := encodeRecommendations(step.Recommendations)
	evidenceJSON := encodeEvidenceSlice(step.Evidence)
	claimsJSON := encodeStringSlice(step.Claims)
	memoryRefsJSON := encodeStringSlice(step.MemoryRefs)
	checklistJSON := encodeChecklist(step.Checklist)
	now := time.Now().UTC().Format(time.RFC3339)

	_, err = tx.ExecContext(ctx, stepUpdateQuery,
		step.Description,
		nullableString(depsJSON),
		nullableString(step.ToolHint),
		nullableString(step.AgentID),
		nullableString(step.JobID),
		string(step.State),
		nullableString(step.Result),
		step.Sequence,
		step.RevisionCount,
		nullableString(recsJSON),
		nullableString(evidenceJSON),
		nullableString(claimsJSON),
		step.Validated,
		nullableString(step.ValidationError),
		step.FilterRetryCount,
		nullableString(step.FilterError),
		step.TokenUsage,
		nullableString(memoryRefsJSON),
		nullableString(step.AccumulatedContext),
		nullableString(step.ModelOverride),
		nullableString(checklistJSON),
		nullableString(step.Phase),
		step.CheckpointGate,
		step.IsHandoff,
		nullableString(step.ConversationID),
		nullableString(step.SessionID),
		nullableString(step.SuggestedNextHint),
		step.Unreviewed,
		step.ReviewWaived,
		nullableCompletedAt(step.CompletedAt),
		now,
		step.TokenUsageJSON,
		step.ID,
	)

	if err != nil {
		s.logger.Error("Failed to update step", "id", step.ID, "error", err)
		return fmt.Errorf("failed to update step: %w", err)
	}

	// Record transition when state actually changed (inside the same transaction).
	if oldState != step.State {
		_, tErr := tx.ExecContext(ctx, `
			INSERT INTO task_state_transitions (step_id, from_state, to_state, reason, agent_id, timestamp)
			VALUES (?, ?, ?, ?, ?, ?)`,
			step.ID,
			string(oldState),
			string(step.State),
			nullableString("update"),
			nullableString(""),
			time.Now().UTC().Format(time.RFC3339),
		)
		if tErr != nil {
			s.logger.Warn("Failed to record state transition", "step_id", step.ID, "error", tErr)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit step update %s: %w", step.ID, err)
	}
	return nil
}

// UpdatePhaseSteps updates multiple steps atomically in a single transaction.
// Used for phase transitions where all steps must be updated together or none.
// Unlike Update, this method does not record state transitions — it is intended
// for bulk field updates (ConversationID, AccumulatedContext, etc.) where the
// State field is not changing. If individual state transitions are needed,
// call Update per step.
//
// The SET list here is FULL WIDTH on purpose: it mirrors Update's column set
// exactly. This path re-writes every column, so any column missing here is
// SILENTLY dropped on a phase transition — a field set on one path (e.g. a
// `suggested_next_hint` adopted during a completion) evaporates on the phase
// path with no error. Adding a column to task_steps means adding it to BOTH
// statements plus this arg list; the placeholder and argument counts must stay
// equal (a mismatch surfaces as a runtime bind error on the first step).
func (s *StepStore) UpdatePhaseSteps(steps []*TaskStep) error {
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx for phase step update: %w", err)
	}
	// Safe to call after Commit; a no-op on a committed transaction.
	defer func() { _ = tx.Rollback() }() // rollback error is irrelevant after Commit/return

	now := time.Now().UTC().Format(time.RFC3339)
	for _, step := range steps {
		depsJSON := encodeStringSlice(step.DependsOn)
		recsJSON := encodeRecommendations(step.Recommendations)
		evidenceJSON := encodeEvidenceSlice(step.Evidence)
		claimsJSON := encodeStringSlice(step.Claims)
		memoryRefsJSON := encodeStringSlice(step.MemoryRefs)
		checklistJSON := encodeChecklist(step.Checklist)

		if _, err := tx.ExecContext(ctx, stepPhaseUpdateQuery,
			step.Description,
			nullableString(depsJSON),
			nullableString(step.ToolHint),
			nullableString(step.AgentID),
			nullableString(step.JobID),
			string(step.State),
			nullableString(step.Result),
			step.Sequence,
			step.RevisionCount,
			nullableString(recsJSON),
			nullableString(evidenceJSON),
			nullableString(claimsJSON),
			step.Validated,
			nullableString(step.ValidationError),
			step.FilterRetryCount,
			nullableString(step.FilterError),
			step.TokenUsage,
			nullableString(memoryRefsJSON),
			nullableString(step.AccumulatedContext),
			nullableString(step.ModelOverride),
			nullableString(checklistJSON),
			nullableString(step.Phase),
			step.CheckpointGate,
			step.IsHandoff,
			nullableString(step.ConversationID),
			nullableString(step.SessionID),
			nullableString(step.SuggestedNextHint),
			step.Unreviewed,
			step.ReviewWaived,
			nullableCompletedAt(step.CompletedAt),
			now,
			step.TokenUsageJSON,
			step.ID,
		); err != nil {
			return fmt.Errorf("update step %s in phase batch: %w", step.ID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit phase step updates: %w", err)
	}
	return nil
}

// GetByID retrieves a step by ID.
func (s *StepStore) GetByID(id string) (*TaskStep, error) {
	row := s.db.QueryRow(`
		SELECT id, task_id, description, depends_on, tool_hint, agent_id,
		       job_id, state, result, sequence, revision_count,
		       recommendations, evidence, claims, validated, validation_error,
		       filter_retry_count, filter_error,
		       token_usage, memory_refs, accumulated_context, model_override,
		       checklist, phase, checkpoint_gate, is_handoff, conversation_id,
		       session_id, suggested_next_hint, unreviewed, review_waived, started_at, tool_calls, completed_at, created_at, updated_at, token_usage_json
		       FROM task_steps WHERE id = ?`, id)

	return s.scanStep(row)
}

// GetByJobID retrieves a step by its associated job ID.
func (s *StepStore) GetByJobID(jobID string) (*TaskStep, error) {
	row := s.db.QueryRow(`
		SELECT id, task_id, description, depends_on, tool_hint, agent_id,
		       job_id, state, result, sequence, revision_count,
		       recommendations, evidence, claims, validated, validation_error,
		       filter_retry_count, filter_error,
		       token_usage, memory_refs, accumulated_context, model_override,
		       checklist, phase, checkpoint_gate, is_handoff, conversation_id,
		       session_id, suggested_next_hint, unreviewed, review_waived, started_at, tool_calls, completed_at, created_at, updated_at, token_usage_json
		       FROM task_steps WHERE job_id = ?`, jobID)

	return s.scanStep(row)
}

// ListByTaskID returns all steps for a task, ordered by sequence.
func (s *StepStore) ListByTaskID(taskID string) ([]*TaskStep, error) {
	rows, err := s.db.Query(`
		SELECT id, task_id, description, depends_on, tool_hint, agent_id,
		       job_id, state, result, sequence, revision_count,
		       recommendations, evidence, claims, validated, validation_error,
		       filter_retry_count, filter_error,
		       token_usage, memory_refs, accumulated_context, model_override,
		       checklist, phase, checkpoint_gate, is_handoff, conversation_id,
		       session_id, suggested_next_hint, unreviewed, review_waived, started_at, tool_calls, completed_at, created_at, updated_at, token_usage_json
		       FROM task_steps
		       WHERE task_id = ?
		ORDER BY sequence ASC`, taskID)
	if err != nil {
		return nil, fmt.Errorf("failed to list steps: %w", err)
	}
	defer rows.Close()

	var steps []*TaskStep
	for rows.Next() {
		step, err := s.scanStepRows(rows)
		if err != nil {
			s.logger.Error("Failed to scan step", "error", err)
			continue
		}
		steps = append(steps, step)
	}

	return steps, nil
}

// GetReadySteps returns steps that are ready to execute (all dependencies completed).
func (s *StepStore) GetReadySteps(taskID string) ([]*TaskStep, error) {
	// Load all steps for the task
	allSteps, err := s.ListByTaskID(taskID)
	if err != nil {
		return nil, err
	}

	// Build state map
	stateMap := make(map[string]StepState)
	for _, step := range allSteps {
		stateMap[step.ID] = step.State
	}

	// Find steps where state is "ready"
	var ready []*TaskStep
	for _, step := range allSteps {
		if step.State == StepReady {
			ready = append(ready, step)
		}
	}

	return ready, nil
}

// PromoteReadySteps moves pending steps to ready if all their dependencies are completed.
// Returns the list of newly promoted steps.
func (s *StepStore) PromoteReadySteps(taskID string) ([]*TaskStep, error) {
	allSteps, err := s.ListByTaskID(taskID)
	if err != nil {
		return nil, err
	}

	// Build state map
	stateMap := make(map[string]StepState)
	for _, step := range allSteps {
		stateMap[step.ID] = step.State
	}

	// Rejections already resolved by a successful revision (07-bench/12):
	// a successfully-terminal revision step resolves the rejection of its
	// OWN original (the LAST DependsOn entry -- the same CreateRevision
	// edge M5 keys on). Mirrors AreAllCompleted's resolution rule so
	// promotion and completion checks cannot disagree: without this set a
	// plain sibling step depending on the rejected original stays pending
	// forever after the revision is approved and the task never finalizes.
	resolvedRejected := make(map[string]bool)
	for _, step := range allSteps {
		if step.State.IsSuccessfullyTerminal() && IsRevisionStep(step.ID) && len(step.DependsOn) > 0 {
			resolvedRejected[step.DependsOn[len(step.DependsOn)-1]] = true
		}
	}

	var promoted []*TaskStep
	for _, step := range allSteps {
		if step.State != StepPending {
			continue
		}

		// Check if all dependencies are successfully completed.
		// Use IsSuccessfullyTerminal (Completed/Approved only) so that
		// failed, skipped, or rejected deps block promotion.
		//
		// Revision exception (2026-09-07): a revision step depends on its
		// rejected original BY DESIGN (CreateRevision appends original.ID).
		// AreAllCompleted already treats a rejected step as resolved once a
		// successful revision exists, so promotion must too -- otherwise the
		// revision waits on a dep that IsSuccessfullyTerminal never accepts
		// and the revision chain is unschedulable. Failed deps still block
		// everything, including revisions.
		//
		// M5: the exception is scoped to the revision's OWN original.
		// CreateRevision constructs "step-<taskID>-rev-<n>-<hex>" and
		// appends original.ID as the LAST DependsOn entry, so (with the
		// inherited parent deps in front) the last entry is the own
		// original: a revision may proceed past a rejected dep ONLY when
		// that dep is its own original. A revision blocked by a
		// DIFFERENT, unrelated rejected step stays blocked (per the M5
		// finding); AreAllCompleted likewise resolves only own-original
		// rejections. Failed deps still block everything.
		//
		// u-steer stall fix (07-bench/12, run 7 task 0008): M5's scoping
		// resolved the rejection for the REVISION ONLY. A PLAIN sibling
		// step whose dependency is a rejected original WITH a successful
		// revision stayed pending forever: IsSuccessfullyTerminal(rejected)
		// is false for every non-revision dependent, so the step never
		// promoted, AreAllCompleted stayed false (a pending step is not
		// terminal), allStepsTerminalWithFailures stayed false, and the
		// task never finalized -- the turn was reaped by the watchdog at
		// +10m. Live evidence: run 7 u-steer-midrun (plan steps 1/2 pending
		// on rejected step-0; rev-1001 approved 23:48:28; no Task
		// finalized; turn reaped 23:58:44). The rule now mirrors
		// AreAllCompleted exactly: a rejected dep is resolved when a
		// successful revision of THAT dep exists, for EVERY dependent.
		// resolvedRejected below is built from the same own-original edge
		// M5 uses (last DependsOn entry of a successfully-terminal
		// revision step), so an unrelated rejected step with no successful
		// revision still blocks everything, and failed deps still block
		// everything.
		// KNOWN LIMITATION (reported): a rev-of-rev chain (rev2 of orig
		// inherits deps [orig, rev1], both rejected) is blocked by orig —
		// the current review pipeline is single-shot so this shape does
		// not occur in-tree; if it ever does, M8 failure-finalization
		// (not a hang) is the outcome.
		allDepsCompleted := true
		isRevision := IsRevisionStep(step.ID)
		lastDep := ""
		if isRevision && len(step.DependsOn) > 0 {
			lastDep = step.DependsOn[len(step.DependsOn)-1]
		}
		for _, depID := range step.DependsOn {
			depState, ok := stateMap[depID]
			if !ok || !depState.IsSuccessfullyTerminal() {
				if depState == StepRejected {
					// A rejected dep is passable when a successful revision
					// of THAT dep exists (any dependent), or when THIS step
					// is the dep's own revision still waiting to run (the
					// M5 own-original rule; the revision itself has not
					// executed yet, so it cannot appear in resolvedRejected).
					if resolvedRejected[depID] || (isRevision && depID == lastDep) {
						continue
					}
				}
				allDepsCompleted = false
				break
			}
		}

		if allDepsCompleted {
			step.State = StepReady
			step.UpdatedAt = time.Now().UTC()
			if err := s.SetState(step.ID, StepReady); err != nil {
				s.logger.Error("Failed to promote step to ready", "id", step.ID, "error", err)
				continue
			}
			promoted = append(promoted, step)
		}
	}

	return promoted, nil
}

// SetState updates a step's state and records the transition.
//
// The SELECT, UPDATE, and transition INSERT are wrapped in a single
// transaction. The UPDATE guards on the oldState read within the same
// transaction so that concurrent transitions from the same starting
// state do not clobber each other: only the first writer's UPDATE
// succeeds (WHERE state = oldState), and the second writer sees the
// new state on its next read.
func (s *StepStore) SetState(id string, state StepState) error {
	ctx := context.Background()

	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return fmt.Errorf("failed to begin transaction for SetState %s: %w", id, err)
	}
	defer func() { _ = tx.Rollback() }()

	// SELECT inside the transaction to read the current state.
	var oldState StepState
	row := tx.QueryRowContext(ctx, "SELECT state FROM task_steps WHERE id = ?", id)
	if err := row.Scan(&oldState); err != nil {
		return fmt.Errorf("failed to get current state for step %s: %w", id, err)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	// IC3 + FQ-1: started_at stamps in the SAME write that enters dispatch/
	// execution (StepScheduled or StepRunning), completed_at stamps in the
	// SAME write that enters a terminal state; both COALESCE to keep the
	// first stamp while the step stays in flight. A transition back to
	// pending clears BOTH (attempt boundary — bughunt C-05), so a re-running
	// step never reports the previous attempt's stamps.
	query, args := buildStepStateUpdate(id, state, oldState, now)
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("failed to set step state: %w", err)
	}

	affected, _ := result.RowsAffected()
	if affected == 0 {
		// Another writer changed the state between our SELECT and UPDATE.
		// This is expected under concurrency; return nil since the step
		// has already transitioned away from oldState.
		return nil
	}

	// Record transition inside the same transaction when state changed.
	if oldState != state {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO task_state_transitions (step_id, from_state, to_state, reason, agent_id, timestamp)
			VALUES (?, ?, ?, ?, ?, ?)`,
			id, string(oldState), string(state),
			nullableString("state_change"), nullableString(""),
			time.Now().UTC().Format(time.RFC3339),
		); err != nil {
			s.logger.Warn("Failed to record state transition", "step_id", id, "error", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit SetState %s: %w", id, err)
	}
	// Committed write with a real state change: publish AFTER commit, never
	// inside the tx (plan leaf 02/04; gated no-op by default).
	if oldState != state {
		s.publishStepState(id, oldState, state, kanban.EventReasonStateChange)
	}
	return nil
}

// SetJobID sets the job ID for a step.
func (s *StepStore) SetJobID(id, jobID string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`
		UPDATE task_steps SET job_id = ?, updated_at = ? WHERE id = ?`,
		jobID, now, id)
	if err != nil {
		return fmt.Errorf("failed to set step job_id: %w", err)
	}
	return nil
}

// SetAgentID sets the assigned agent ID for a step.
func (s *StepStore) SetAgentID(id, agentID string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`
		UPDATE task_steps SET agent_id = ?, updated_at = ? WHERE id = ?`,
		agentID, now, id)
	if err != nil {
		return fmt.Errorf("failed to set step agent_id: %w", err)
	}
	return nil
}

// SetSessionID persists the originating-session provenance for a step
// (tree 04 leaf 02, audit R4). Written by the tactical scheduler when the
// origin is first resolved from Task.LinkedSessions, so later validation-
// retry jobs rebuild the payload with the same session context.
func (s *StepStore) SetSessionID(id, sessionID string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`
		UPDATE task_steps SET session_id = ?, updated_at = ? WHERE id = ?`,
		nullableString(sessionID), now, id)
	if err != nil {
		return fmt.Errorf("failed to set step session_id: %w", err)
	}
	return nil
}

// SetResult sets the result for a step.
func (s *StepStore) SetResult(id, result string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`
		UPDATE task_steps SET result = ?, updated_at = ? WHERE id = ?`,
		result, now, id)
	if err != nil {
		return fmt.Errorf("failed to set step result: %w", err)
	}
	return nil
}

// SetToolCalls persists the per-step tool-call ledger (IC1). Written by the
// tactical scheduler at step-job completion from the executor event stream;
// an empty ledger clears the column. Unknown step ids fail with
// ErrStepNotFound.
func (s *StepStore) SetToolCalls(id string, calls []StepToolCall) error {
	if id == "" {
		return fmt.Errorf("SetToolCalls: empty step id")
	}
	encoded := encodeToolCalls(calls)
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.Exec(`
		UPDATE task_steps SET tool_calls = ?, updated_at = ? WHERE id = ?`,
		nullableString(encoded), now, id)
	if err != nil {
		return fmt.Errorf("failed to set step tool_calls: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to read affected rows for step tool_calls: %w", err)
	}
	if affected == 0 {
		return ErrStepNotFound
	}
	return nil
}

// SetReviewVerdict persists the review pipeline's verdict for a step
// (tiered-iteration leaf 03). reason is bounded to ReviewReasonMaxChars
// at write time so the critic's bounded read (ReviewVerdictsForSession)
// can rely on per-verdict bounds. The verdict columns ride beside the
// step row, so they survive process restarts with the rest of the step.
func (s *StepStore) SetReviewVerdict(id, verdict, reason string) error {
	if id == "" {
		return fmt.Errorf("SetReviewVerdict: empty step id")
	}
	if strings.TrimSpace(verdict) == "" {
		return fmt.Errorf("SetReviewVerdict: empty verdict for step %s", id)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`
		UPDATE task_steps
		SET review_verdict = ?, review_reason = ?, review_at = ?, updated_at = ?
		WHERE id = ?`,
		verdict, truncateReason(reason), now, now, id)
	if err != nil {
		return fmt.Errorf("failed to set step review verdict: %w", err)
	}
	return nil
}

// ReviewVerdictsForSession returns the last (most recently reviewed) count
// review verdicts for steps belonging to the given session, oldest first
// (tiered-iteration leaf 03). Empty sessionID returns a nil slice and no
// error — verdicts are session-scoped by construction, and a session-less
// step (empty session_id) never leaks across the boundary. A nil or closed
// store surfaces its error rather than pretending there were no verdicts.
func (s *StepStore) ReviewVerdictsForSession(sessionID string, count int) ([]ReviewVerdictSummary, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("review verdicts unavailable: step store not initialized")
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || count <= 0 {
		return nil, nil
	}

	rows, err := s.db.Query(`
		SELECT task_id, description, review_verdict, review_reason
		FROM task_steps
		WHERE session_id = ? AND review_verdict IS NOT NULL AND review_verdict != ''
		ORDER BY review_at DESC, rowid DESC
		LIMIT ?`, sessionID, count)
	if err != nil {
		return nil, fmt.Errorf("failed to query review verdicts for session: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			s.logger.Warn("failed to close review-verdict rows", "error", cerr)
		}
	}()

	var out []ReviewVerdictSummary
	for rows.Next() {
		var (
			taskID, description, verdict, reason sql.NullString
		)
		if err := rows.Scan(&taskID, &description, &verdict, &reason); err != nil {
			return nil, fmt.Errorf("failed to scan review verdict row: %w", err)
		}
		out = append(out, ReviewVerdictSummary{
			TaskID:      taskID.String,
			Description: truncateReason(description.String),
			Verdict:     verdict.String,
			Reason:      truncateReason(reason.String),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate review verdict rows: %w", err)
	}

	// Oldest-first so prompt assembly renders a chronological narrative.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// AreAllCompleted returns true if all steps for a task are in a terminal state
// and the task can be considered successfully completed.
//
// A task is complete when:
// - All steps are in a terminal state
// - No steps have failed (StepFailed)
// - All rejected steps have a successful revision (completed/approved)
//
// A task with zero steps (e.g., a plan's parent task that delegates all work
// to child/phase tasks) has nothing pending and is considered complete.
func (s *StepStore) AreAllCompleted(taskID string) (bool, error) {
	steps, err := s.ListByTaskID(taskID)
	if err != nil {
		return false, err
	}

	// A-02 FIX: A task with zero steps has nothing pending, so it's considered
	// complete. This allows the plan parent task (which has no steps of its
	// own — its steps belong to child/phase tasks) to auto-complete via the
	// standard step-completion polling path in OnJobCompleted.
	if len(steps) == 0 {
		return true, nil
	}

	// Build a map of step states and track which rejected steps have successful revisions
	stepStates := make(map[string]StepState)
	rejectedSteps := make(map[string]bool) // stepID -> has successful revision

	for _, step := range steps {
		stepStates[step.ID] = step.State
		if step.State == StepRejected {
			rejectedSteps[step.ID] = false // initially no successful revision
		}
	}

	// Check for successful revisions of rejected steps
	// A revision depends on the original step, so check DependsOn
	for _, step := range steps {
		if step.State.IsSuccessfullyTerminal() {
			for _, depID := range step.DependsOn {
				if _, isRejected := rejectedSteps[depID]; isRejected {
					rejectedSteps[depID] = true // this rejected step has a successful revision
				}
			}
		}
	}

	for _, step := range steps {
		if !step.State.IsTerminal() {
			return false, nil
		}
		if step.State == StepFailed {
			return false, nil
		}
		// Check rejected steps have successful revisions
		if step.State == StepRejected {
			if !rejectedSteps[step.ID] {
				return false, nil // rejected without successful revision
			}
		}
	}

	return true, nil
}

// HasFailures returns true if any step for a task has failed.
func (s *StepStore) HasFailures(taskID string) (bool, error) {
	var count int
	err := s.db.QueryRow(`
		SELECT COUNT(*) FROM task_steps WHERE task_id = ? AND state = ?`,
		taskID, string(StepFailed)).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("failed to check failures: %w", err)
	}
	return count > 0, nil
}

// CountByState returns a count of steps grouped by state for a task.
func (s *StepStore) CountByState(taskID string) (map[StepState]int, error) {
	rows, err := s.db.Query(`
		SELECT state, COUNT(*) FROM task_steps WHERE task_id = ? GROUP BY state`, taskID)
	if err != nil {
		return nil, fmt.Errorf("failed to count steps by state: %w", err)
	}
	defer rows.Close()

	counts := make(map[StepState]int)
	for rows.Next() {
		var state string
		var count int
		if err := rows.Scan(&state, &count); err != nil {
			continue
		}
		counts[StepState(state)] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to count steps by state: %w", err)
	}

	return counts, nil
}

// DeleteByTaskID removes all steps for a task.
func (s *StepStore) DeleteByTaskID(taskID string) error {
	_, err := s.db.Exec("DELETE FROM task_steps WHERE task_id = ?", taskID)
	if err != nil {
		return fmt.Errorf("failed to delete steps: %w", err)
	}
	return nil
}

// ReplaceWithSubSteps deletes the step identified by stepID and inserts the
// provided sub-steps in its place. This is used by the orchestrator's
// chunkToExecutorCapacity to atomically swap an oversized step for its
// sub-step decomposition.
func (s *StepStore) ReplaceWithSubSteps(stepID string, subSteps []*TaskStep) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin replace transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec("DELETE FROM task_steps WHERE id = ?", stepID); err != nil {
		return fmt.Errorf("delete original step %s: %w", stepID, err)
	}

	for _, ss := range subSteps {
		depsJSON := encodeStringSlice(ss.DependsOn)
		recsJSON := encodeRecommendations(ss.Recommendations)
		evidenceJSON := encodeEvidenceSlice(ss.Evidence)
		claimsJSON := encodeStringSlice(ss.Claims)
		memoryRefsJSON := encodeStringSlice(ss.MemoryRefs)
		checklistJSON := encodeChecklist(ss.Checklist)
		toolCallsJSON := encodeToolCalls(ss.ToolCalls)

		_, err := tx.Exec(`
			INSERT INTO task_steps (id, task_id, description, depends_on, tool_hint, agent_id,
			                        job_id, state, result, sequence, revision_count,
			                        recommendations, evidence, claims, validated, validation_error,
			                        filter_retry_count, filter_error,
			                        token_usage, memory_refs, accumulated_context, model_override,
			                        checklist, phase, checkpoint_gate, is_handoff, conversation_id,
			                        session_id, suggested_next_hint, unreviewed, review_waived,
			                        started_at, tool_calls, completed_at, created_at, updated_at, token_usage_json)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			ss.ID,
			ss.TaskID,
			ss.Description,
			nullableString(depsJSON),
			nullableString(ss.ToolHint),
			nullableString(ss.AgentID),
			nullableString(ss.JobID),
			string(ss.State),
			nullableString(ss.Result),
			ss.Sequence,
			ss.RevisionCount,
			nullableString(recsJSON),
			nullableString(evidenceJSON),
			nullableString(claimsJSON),
			ss.Validated,
			nullableString(ss.ValidationError),
			ss.FilterRetryCount,
			nullableString(ss.FilterError),
			ss.TokenUsage,
			nullableString(memoryRefsJSON),
			nullableString(ss.AccumulatedContext),
			nullableString(ss.ModelOverride),
			nullableString(checklistJSON),
			nullableString(ss.Phase),
			ss.CheckpointGate,
			ss.IsHandoff,
			nullableString(ss.ConversationID),
			nullableString(ss.SessionID),
			nullableString(ss.SuggestedNextHint),
			ss.Unreviewed,
			ss.ReviewWaived,
			nullableStartedAt(ss.StartedAt),
			nullableString(toolCallsJSON),
			nullableCompletedAt(ss.CompletedAt),
			ss.CreatedAt.Format(time.RFC3339),
			ss.UpdatedAt.Format(time.RFC3339),
			ss.TokenUsageJSON,
		)
		if err != nil {
			return fmt.Errorf("insert sub-step %s: %w", ss.ID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit replace transaction: %w", err)
	}
	s.logger.Debug("Replaced step with sub-steps",
		"original_step_id", stepID,
		"sub_step_count", len(subSteps))
	return nil
}

func (s *StepStore) scanStep(row *sql.Row) (*TaskStep, error) {
	var (
		id, taskID, description, state      string
		dependsOn, toolHint                 sql.NullString
		agentID, jobID, result              sql.NullString
		sequence, revisionCount, tokenUsage int
		recommendations, evidence, claims   sql.NullString
		validated                           bool
		validationError                     sql.NullString
		filterRetryCount                    int
		filterError                         sql.NullString
		memoryRefs, accumulatedContext      sql.NullString
		modelOverride, checklist, phase     sql.NullString
		checkpointGate                      bool
		isHandoff                           bool
		conversationID, sessionID           sql.NullString
		suggestedNextHint                   sql.NullString
		unreviewed                          bool
		reviewWaived                        bool
		startedAt, toolCalls                sql.NullString
		completedAt                         sql.NullString
		tokenUsageJSON                      sql.NullString
		createdAt, updatedAt                string
	)

	err := row.Scan(&id, &taskID, &description, &dependsOn, &toolHint, &agentID,
		&jobID, &state, &result, &sequence, &revisionCount,
		&recommendations, &evidence, &claims, &validated, &validationError,
		&filterRetryCount, &filterError,
		&tokenUsage, &memoryRefs, &accumulatedContext, &modelOverride,
		&checklist, &phase, &checkpointGate, &isHandoff, &conversationID,
		&sessionID, &suggestedNextHint, &unreviewed, &reviewWaived,
		&startedAt, &toolCalls, &completedAt, &createdAt, &updatedAt, &tokenUsageJSON)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrStepNotFound
		}
		return nil, err
	}

	return buildStep(id, taskID, description, state, dependsOn, toolHint,
		agentID, jobID, result, sequence, revisionCount, tokenUsage,
		recommendations, evidence, claims, validated, validationError,
		filterRetryCount, filterError,
		memoryRefs, accumulatedContext, modelOverride, checklist, phase,
		checkpointGate, isHandoff, conversationID, sessionID, suggestedNextHint, unreviewed, reviewWaived,
		startedAt, toolCalls, completedAt, createdAt, updatedAt, tokenUsageJSON), nil
}

func (s *StepStore) scanStepRows(rows *sql.Rows) (*TaskStep, error) {
	var (
		id, taskID, description, state      string
		dependsOn, toolHint                 sql.NullString
		agentID, jobID, result              sql.NullString
		sequence, revisionCount, tokenUsage int
		recommendations, evidence, claims   sql.NullString
		validated                           bool
		validationError                     sql.NullString
		filterRetryCount                    int
		filterError                         sql.NullString
		memoryRefs, accumulatedContext      sql.NullString
		modelOverride, checklist, phase     sql.NullString
		checkpointGate                      bool
		isHandoff                           bool
		conversationID, sessionID           sql.NullString
		suggestedNextHint                   sql.NullString
		unreviewed                          bool
		reviewWaived                        bool
		startedAt, toolCalls                sql.NullString
		completedAt                         sql.NullString
		tokenUsageJSON                      sql.NullString
		createdAt, updatedAt                string
	)

	err := rows.Scan(&id, &taskID, &description, &dependsOn, &toolHint, &agentID,
		&jobID, &state, &result, &sequence, &revisionCount,
		&recommendations, &evidence, &claims, &validated, &validationError,
		&filterRetryCount, &filterError,
		&tokenUsage, &memoryRefs, &accumulatedContext, &modelOverride,
		&checklist, &phase, &checkpointGate, &isHandoff, &conversationID,
		&sessionID, &suggestedNextHint, &unreviewed, &reviewWaived,
		&startedAt, &toolCalls, &completedAt, &createdAt, &updatedAt, &tokenUsageJSON)
	if err != nil {
		return nil, err
	}

	return buildStep(id, taskID, description, state, dependsOn, toolHint,
		agentID, jobID, result, sequence, revisionCount, tokenUsage,
		recommendations, evidence, claims, validated, validationError,
		filterRetryCount, filterError,
		memoryRefs, accumulatedContext, modelOverride, checklist, phase,
		checkpointGate, isHandoff, conversationID, sessionID, suggestedNextHint, unreviewed, reviewWaived,
		startedAt, toolCalls, completedAt, createdAt, updatedAt, tokenUsageJSON), nil
}

func buildStep(id, taskID, description, state string,
	dependsOn, toolHint, agentID, jobID, result sql.NullString,
	sequence, revisionCount, tokenUsage int,
	recommendations, evidence, claims sql.NullString,
	validated bool, validationError sql.NullString,
	filterRetryCount int, filterError sql.NullString,
	memoryRefs, accumulatedContext, modelOverride, checklist, phase sql.NullString,
	checkpointGate bool,
	isHandoff bool,
	conversationID, sessionID, suggestedNextHint sql.NullString,
	unreviewed bool,
	reviewWaived bool,
	startedAt, toolCalls, completedAt sql.NullString,
	createdAt, updatedAt string,
	tokenUsageJSON sql.NullString) *TaskStep {

	step := &TaskStep{
		ID:                 id,
		TaskID:             taskID,
		Description:        description,
		State:              StepState(state),
		Sequence:           sequence,
		RevisionCount:      revisionCount,
		TokenUsage:         tokenUsage,
		TokenUsageJSON:     tokenUsageJSON.String,
		Validated:          validated,
		FilterRetryCount:   filterRetryCount,
		MemoryRefs:         decodeStringSlice(memoryRefs.String),
		AccumulatedContext: accumulatedContext.String,
		IsHandoff:          isHandoff,
		Unreviewed:         unreviewed,
		ReviewWaived:       reviewWaived,
	}

	if filterError.Valid {
		step.FilterError = filterError.String
	}

	if modelOverride.Valid {
		step.ModelOverride = modelOverride.String
	}
	if checklist.Valid {
		step.Checklist = decodeChecklist(checklist.String)
	}
	if phase.Valid {
		step.Phase = phase.String
	}
	if conversationID.Valid {
		step.ConversationID = conversationID.String
	}
	step.CheckpointGate = checkpointGate

	if dependsOn.Valid {
		step.DependsOn = decodeStringSlice(dependsOn.String)
	}
	if toolHint.Valid {
		step.ToolHint = toolHint.String
	}
	if agentID.Valid {
		step.AgentID = agentID.String
	}
	if jobID.Valid {
		step.JobID = jobID.String
	}
	if result.Valid {
		step.Result = result.String
	}
	if recommendations.Valid {
		_ = json.Unmarshal([]byte(recommendations.String), &step.Recommendations)
	}
	if evidence.Valid {
		_ = json.Unmarshal([]byte(evidence.String), &step.Evidence)
	}
	if claims.Valid {
		step.Claims = decodeStringSlice(claims.String)
	}
	if validationError.Valid {
		step.ValidationError = validationError.String
	}
	if sessionID.Valid {
		step.SessionID = sessionID.String
	}
	if suggestedNextHint.Valid {
		step.SuggestedNextHint = suggestedNextHint.String
	}
	if startedAt.Valid && startedAt.String != "" {
		if t, err := time.Parse(time.RFC3339, startedAt.String); err == nil {
			step.StartedAt = &t
		}
	}
	if toolCalls.Valid {
		step.ToolCalls = decodeToolCalls(toolCalls.String)
	}
	if completedAt.Valid && completedAt.String != "" {
		if t, err := time.Parse(time.RFC3339, completedAt.String); err == nil {
			step.CompletedAt = &t
		}
	}

	if t, err := time.Parse(time.RFC3339, createdAt); err == nil {
		step.CreatedAt = t
	}
	if t, err := time.Parse(time.RFC3339, updatedAt); err == nil {
		step.UpdatedAt = t
	}

	return step
}

// encodeRecommendations encodes recommendations as JSON.
func encodeRecommendations(recs []CategorizedRecommendation) string {
	if len(recs) == 0 {
		return ""
	}
	data, _ := json.Marshal(recs)
	return string(data)
}

// encodeEvidenceSlice encodes an evidence slice as JSON.
func encodeEvidenceSlice(evs []models.Evidence) string {
	if len(evs) == 0 {
		return ""
	}
	data, _ := json.Marshal(evs)
	return string(data)
}

// encodeChecklist encodes a checklist as JSON.
func encodeChecklist(c *Checklist) string {
	if c == nil || len(c.Items) == 0 {
		return ""
	}
	data, _ := json.Marshal(c)
	return string(data)
}

// encodeToolCalls encodes the per-step tool-call ledger as JSON.
func encodeToolCalls(calls []StepToolCall) string {
	if len(calls) == 0 {
		return ""
	}
	data, err := json.Marshal(calls)
	if err != nil {
		return ""
	}
	return string(data)
}

// decodeToolCalls decodes a JSON tool-call ledger. Malformed JSON degrades to
// an absent ledger rather than failing the step read.
func decodeToolCalls(s string) []StepToolCall {
	if s == "" {
		return nil
	}
	var calls []StepToolCall
	if err := json.Unmarshal([]byte(s), &calls); err != nil {
		return nil
	}
	return calls
}

// nullableStartedAt formats a step's execution start stamp for persistence
// (NULL when unset, RFC3339 UTC otherwise).
func nullableStartedAt(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}

// nullableCompletedAt formats a step's terminal completion stamp for
// persistence (NULL when unset, RFC3339 UTC otherwise).
func nullableCompletedAt(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}

// decodeChecklist decodes a JSON checklist.
func decodeChecklist(s string) *Checklist {
	if s == "" {
		return nil
	}
	var c Checklist
	if err := json.Unmarshal([]byte(s), &c); err != nil {
		return nil
	}
	return &c
}

// buildStepStateUpdate builds the guarded state-transition UPDATE shared by
// SetState and SetStateWithReason. It stamps started_at in the SAME write
// when the new state enters dispatch/execution (StepScheduled or StepRunning
// — StepScheduled is the de-facto in-flight state the scheduler writes on
// dispatch) and completed_at when the new state is terminal; COALESCE keeps
// the first stamp while the step stays in flight.
//
// A transition back to StepPending ENDS the attempt (the boot-sweep
// failed->pending sibling reset, a requeue-then-promote cycle): BOTH stamps
// are cleared, so the next dispatch starts a fresh attempt instead of
// inheriting the previous one's terminal stamp (bughunt C-05: a re-running
// step reported the OLD attempt's completed_at, and the GUI's terminal
// duration spanned the whole retry gap). Clearing here — rather than
// overwriting at the next dispatch — also keeps the scheduled->running
// re-entry idempotent through the COALESCE above.
func buildStepStateUpdate(id string, state, oldState StepState, now string) (string, []any) {
	setClause := "state = ?, updated_at = ?"
	args := []any{string(state), now}
	if state == StepPending {
		// Attempt boundary: nothing describes the attempt that just ended.
		setClause += ", started_at = NULL, completed_at = NULL"
	} else {
		if state == StepScheduled || state == StepRunning {
			setClause += ", started_at = COALESCE(started_at, ?)"
			args = append(args, now)
		}
		if state.IsTerminal() {
			setClause += ", completed_at = COALESCE(completed_at, ?)"
			args = append(args, now)
		}
	}
	args = append(args, id, string(oldState))
	return "UPDATE task_steps SET " + setClause + " WHERE id = ? AND state = ?", args
}

// SetStateWithReason updates a step's state and records the transition with a reason.
//
// Like SetState, this wraps the SELECT, UPDATE, and transition INSERT in a
// single transaction. The UPDATE guards on the oldState read so concurrent
// callers cannot clobber each other's transitions.
func (s *StepStore) SetStateWithReason(id string, state StepState, reason string) error {
	ctx := context.Background()

	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return fmt.Errorf("failed to begin transaction for SetStateWithReason %s: %w", id, err)
	}
	defer func() { _ = tx.Rollback() }()

	// SELECT inside the transaction. If the step does not exist, return
	// an error rather than silently inserting a phantom transition.
	var currentStepState StepState
	row := tx.QueryRowContext(ctx, "SELECT state FROM task_steps WHERE id = ?", id)
	if err := row.Scan(&currentStepState); err != nil {
		if err == sql.ErrNoRows {
			return fmt.Errorf("failed to get current state for step %s: %w", id, ErrStepNotFound)
		}
		return fmt.Errorf("failed to get current state for step %s: %w", id, err)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	// IC3 + FQ-1: same transition write as SetState — first dispatch/
	// execution entry (scheduled or running) stamps started_at, first
	// terminal transition stamps completed_at; COALESCE keeps existing
	// stamps while the step stays in flight, and a reset to pending clears
	// both (bughunt C-05).
	query, args := buildStepStateUpdate(id, state, currentStepState, now)
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("failed to set step state: %w", err)
	}

	affected, _ := result.RowsAffected()
	if affected == 0 {
		// Another writer changed the state between our SELECT and UPDATE.
		return nil
	}

	if currentStepState != state {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO task_state_transitions (step_id, from_state, to_state, reason, agent_id, timestamp)
			VALUES (?, ?, ?, ?, ?, ?)`,
			id, string(currentStepState), string(state),
			nullableString(reason), nullableString(""),
			time.Now().UTC().Format(time.RFC3339),
		); err != nil {
			s.logger.Warn("Failed to record state transition", "step_id", id, "error", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit SetStateWithReason %s: %w", id, err)
	}
	// Committed write with a real state change: publish AFTER commit, never
	// inside the tx (plan leaf 02/04). The caller-supplied reason rides the
	// StateEvent verbatim when non-empty; an empty reason falls back to the
	// generic state_change label.
	if currentStepState != state {
		evReason := reason
		if evReason == "" {
			evReason = kanban.EventReasonStateChange
		}
		s.publishStepState(id, currentStepState, state, evReason)
	}
	return nil
}

// RecordTransition records a state transition in the database.
func (s *StepStore) RecordTransition(transition *StateTransition) error {
	_, err := s.db.Exec(`
		INSERT INTO task_state_transitions (step_id, from_state, to_state, reason, agent_id, timestamp)
		VALUES (?, ?, ?, ?, ?, ?)`,
		transition.StepID,
		string(transition.FromState),
		string(transition.ToState),
		nullableString(transition.Reason),
		nullableString(transition.AgentID),
		transition.Timestamp.Format(time.RFC3339),
	)
	if err != nil {
		return fmt.Errorf("failed to record transition: %w", err)
	}
	return nil
}

// GetTransitions returns all state transitions for a step, ordered by timestamp.
func (s *StepStore) GetTransitions(stepID string) ([]*StateTransition, error) {
	rows, err := s.db.Query(`
		SELECT id, step_id, from_state, to_state, reason, agent_id, timestamp
		FROM task_state_transitions
		WHERE step_id = ?
		ORDER BY timestamp ASC`, stepID)
	if err != nil {
		return nil, fmt.Errorf("failed to get transitions: %w", err)
	}
	defer rows.Close()

	var transitions []*StateTransition
	for rows.Next() {
		var t StateTransition
		var reason, agentID sql.NullString
		var timestamp string

		if err := rows.Scan(&t.ID, &t.StepID, &t.FromState, &t.ToState, &reason, &agentID, &timestamp); err != nil {
			continue
		}

		if reason.Valid {
			t.Reason = reason.String
		}
		if agentID.Valid {
			t.AgentID = agentID.String
		}
		if ts, err := time.Parse(time.RFC3339, timestamp); err == nil {
			t.Timestamp = ts
		}

		transitions = append(transitions, &t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to get transitions: %w", err)
	}

	return transitions, nil
}

// GetTransitionsByTask returns all state transitions for all steps in a task.
func (s *StepStore) GetTransitionsByTask(taskID string) ([]*StateTransition, error) {
	rows, err := s.db.Query(`
		SELECT st.id, st.step_id, st.from_state, st.to_state, st.reason, st.agent_id, st.timestamp
		FROM task_state_transitions st
		JOIN task_steps ts ON st.step_id = ts.id
		WHERE ts.task_id = ?
		ORDER BY st.timestamp ASC`, taskID)
	if err != nil {
		return nil, fmt.Errorf("failed to get task transitions: %w", err)
	}
	defer rows.Close()

	var transitions []*StateTransition
	for rows.Next() {
		var t StateTransition
		var reason, agentID sql.NullString
		var timestamp string

		if err := rows.Scan(&t.ID, &t.StepID, &t.FromState, &t.ToState, &reason, &agentID, &timestamp); err != nil {
			continue
		}

		if reason.Valid {
			t.Reason = reason.String
		}
		if agentID.Valid {
			t.AgentID = agentID.String
		}
		if ts, err := time.Parse(time.RFC3339, timestamp); err == nil {
			t.Timestamp = ts
		}

		transitions = append(transitions, &t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to get task transitions: %w", err)
	}

	return transitions, nil
}

// SetTransitionLogging enables or disables transition logging.
func (s *StepStore) SetTransitionLogging(enabled bool) {
	s.logTransitions = enabled
}

// TransitionLoggingEnabled returns whether transition logging is enabled.
func (s *StepStore) TransitionLoggingEnabled() bool {
	return s.logTransitions
}

// GetCheckpointGates returns all steps that are checkpoint gates for a task.
func (s *StepStore) GetCheckpointGates(taskID string) ([]*TaskStep, error) {
	steps, err := s.ListByTaskID(taskID)
	if err != nil {
		return nil, err
	}

	var gates []*TaskStep
	for _, step := range steps {
		if step.CheckpointGate {
			gates = append(gates, step)
		}
	}
	return gates, nil
}

// AreCheckpointGatesPassed returns true if all checkpoint gates for a task are completed.
func (s *StepStore) AreCheckpointGatesPassed(taskID string) (bool, error) {
	gates, err := s.GetCheckpointGates(taskID)
	if err != nil {
		return false, err
	}

	if len(gates) == 0 {
		return true, nil // No gates, all passed
	}

	for _, gate := range gates {
		if !gate.State.IsSuccessfullyTerminal() {
			return false, nil
		}
	}
	return true, nil
}

// GetPhaseSteps returns all steps for a specific phase.
func (s *StepStore) GetPhaseSteps(taskID, phase string) ([]*TaskStep, error) {
	steps, err := s.ListByTaskID(taskID)
	if err != nil {
		return nil, err
	}

	var phaseSteps []*TaskStep
	for _, step := range steps {
		if step.Phase == phase {
			phaseSteps = append(phaseSteps, step)
		}
	}
	return phaseSteps, nil
}

// IsPhaseComplete returns true if all steps in a phase are completed.
func (s *StepStore) IsPhaseComplete(taskID, phase string) (bool, error) {
	phaseSteps, err := s.GetPhaseSteps(taskID, phase)
	if err != nil {
		return false, err
	}

	if len(phaseSteps) == 0 {
		return true, nil // No steps in phase, considered complete
	}

	for _, step := range phaseSteps {
		if !step.State.IsSuccessfullyTerminal() {
			return false, nil
		}
	}
	return true, nil
}
