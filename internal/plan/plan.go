package plan

import (
	"time"

	"github.com/bhodgens/meept/pkg/id"
)

// PlanState represents the lifecycle state of a plan.
type PlanState string

const (
	StatePlanning        PlanState = "planning"
	StateDraft           PlanState = "draft"
	StatePendingApproval PlanState = "pending_approval"
	StateApproved        PlanState = "approved"
	// StateSynthesizing is a LEASE STATE, not a lifecycle stage: a plan is
	// claimed into it for the duration of PlanManager.Synthesize so a crash
	// mid-expansion cannot leave the plan looking untouched (bughunt 2026-10-08
	// runaway: 20.7M orphan tasks from 797 repeatedly re-expanded plans).
	// Synthesize creates the parent task BEFORE it can record task_id, so
	// "draft + empty task_id" was ambiguous between "never expanded" and
	// "expanded, then died". Claiming first removes the ambiguity.
	StateSynthesizing PlanState = "synthesizing"
	StateExecuting    PlanState = "executing"
	StateCompleted    PlanState = "completed"
	StateConfirmed    PlanState = "confirmed"
	StateCancelled    PlanState = "cancelled"
	StateFailed       PlanState = "failed"
)

func (s PlanState) IsTerminal() bool {
	return s == StateConfirmed || s == StateCancelled || s == StateFailed
}

// PhaseState represents the state of a plan phase.
type PhaseState string

const (
	PhasePending    PhaseState = "pending"
	PhaseInProgress PhaseState = "in_progress"
	PhaseCompleted  PhaseState = "completed"
	PhaseConfirmed  PhaseState = "confirmed"
	PhaseFailed     PhaseState = "failed"
)

func (s PhaseState) IsTerminal() bool {
	return s == PhaseConfirmed || s == PhaseFailed
}

// Plan represents a project-scoped plan with a plan.md source of truth.
type Plan struct {
	ID          string     `json:"id"`
	Title       string     `json:"title"`
	Description string     `json:"description,omitempty"`
	FilePath    string     `json:"file_path"`
	ProjectID   string     `json:"project_id,omitempty"`
	State       PlanState  `json:"state"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	ApprovedAt  *time.Time `json:"approved_at,omitempty"`
	ConfirmedAt *time.Time `json:"confirmed_at,omitempty"`
	ApprovedBy  string     `json:"approved_by,omitempty"`
	ConfirmedBy string     `json:"confirmed_by,omitempty"`
	TaskID      string     `json:"task_id,omitempty"`
	// GoalID is the owning goal; implicit-goal ID when chat-created. Empty
	// on legacy rows ("no goal" is legacy-legal); new writes always set it
	// when the owning goal is known (SHARED-CONVENTIONS C3).
	GoalID string `json:"goal_id,omitempty"`
	// SynthesisAttempts counts failed Synthesize passes. It bounds the retry
	// loop: a plan that cannot be expanded is parked after
	// MaxSynthesisAttempts rather than re-expanded forever.
	SynthesisAttempts int `json:"synthesis_attempts,omitempty"`
	// SynthesisLeaseUntil is when a StateSynthesizing claim expires. A claim
	// older than this is treated as abandoned (the daemon died mid-expansion)
	// and may be re-claimed, so one dead claim cannot strand a plan forever.
	SynthesisLeaseUntil *time.Time `json:"synthesis_lease_until,omitempty"`
	// Prompt is the candidate goal prompt captured at plan-creation time
	// (issue #148 resume-prompt-loss). The GoalLoop's Assess produces a
	// CandidatePlan whose Prompt is the EXACT execution user message; the
	// resume path hands ApproveAndExecute a PlanRef{ID} only, so the
	// prompt must live on the plan record — Execute's brief lookup reads
	// it back and a resumed execution carries the SAME prompt as a
	// same-process approve would. Empty on legacy rows (the title/
	// description mandate fallback stays byte-identical).
	Prompt string `json:"prompt,omitempty"`
	// ResultTopic is the execution-result bus topic stamped when the round
	// starts (routing-funnel C1). Empty on legacy rows means employee.result.
	// The only other legal value is bot.result. A load miss must not invent
	// bot.result.
	ResultTopic string `json:"result_topic,omitempty"`
	// SynthesisError records the most recent Synthesize failure for this
	// plan (issue #148 per-goal outcome marking): an approved plan whose
	// expansion failed carries WHY here until a re-drive succeeds (which
	// clears it). Empty means no outstanding synthesis failure.
	SynthesisError string `json:"synthesis_error,omitempty"`
	// Kind stamps the lane that minted the plan row. Empty is a plain
	// docs/plan-machine plan; QuickPlanKind marks a row created by the
	// quick_plan dispatch lane (issue #177 owner ruling B). The lane
	// identity must survive the park: an operator plan.approve branches
	// on it to route a parked brief into execution instead of the
	// zero-phase Synthesize tail (which would complete the brief without
	// ever running it — the M11 lie at approve time). Legacy rows and
	// non-quick-plan parks keep "" (the pre-column NULL scans to empty).
	Kind          string `json:"kind,omitempty"`
	SourceSession string `json:"source_session,omitempty"`
	// TurnID is the originating chat.submit turn id for rows minted on the
	// chat dispatch path (issue #172). The approval_requested quick-plan
	// park acks the turn BEFORE any task exists; the deferred execution
	// (approve resumer) reads it back here so the resumed task carries the
	// task→turn registry edge and the terminal relay reaches the ORIGINAL
	// turn. Empty on legacy rows and non-chat lanes.
	TurnID        string `json:"turn_id,omitempty"`
	RevisionCount int    `json:"revision_count,omitempty"`
	// WorktreePath/WorktreeBranch bind the plan to the isolated `git
	// worktree` it acquired when its first phase was provisioned
	// (Contract D, internal/agent/orchestrator_phases.go startPhase).
	// WorktreePath is the FIRST provisioned phase worktree — a multi-phase
	// plan keeps the first acquisition as its plan-level binding; later
	// phase worktrees are phase-scoped. WorktreeBranch records the ACTUAL
	// state of that worktree: the branch it is on — normally the named phase
	// branch meept/phase/<task>/<phase> it was created on (see
	// PhaseWorktreeBranch), which is what makes a plan's work inspectable and
	// mergeable — else, for a legacy row or a genuinely detached pre-existing
	// worktree, the explicit marker "detached at <sha>"
	// (DetachedWorktreeRef). It is never the project repo's HEAD branch, and
	// never the literal "HEAD".
	// Both are empty on plans that never provisioned a worktree (serial
	// mode, non-git project, provisioning failure) and on legacy rows —
	// scans of the pre-column shape yield "". The branches drawer consumes
	// WorktreeBranch to mark the plan's branch; an empty value keeps its
	// session-derived fallback and honest scope line.
	WorktreePath    string           `json:"worktree_path,omitempty"`
	WorktreeBranch  string           `json:"worktree_branch,omitempty"`
	Phases          []PlanPhase      `json:"phases,omitempty"`
	PlanningContext *PlanningContext `json:"planning_context,omitempty"`
}

// QuickPlanKind is the Plan.Kind stamp for rows created by the quick_plan
// dispatch lane (issue #177 ruling B). The value deliberately matches
// IntentQuickPlan's SuggestedMode string so surfaces can correlate a plan row
// with the mode that minted it without a second lookup.
const QuickPlanKind = "quick_plan"

// PlanPhase represents a named phase within a plan.
type PlanPhase struct {
	ID             string     `json:"id" db:"id"`
	PlanID         string     `json:"plan_id" db:"plan_id"`
	Name           string     `json:"name" db:"name"`
	Sequence       int        `json:"sequence" db:"sequence"`
	TotalSteps     int        `json:"total_steps" db:"total_steps"`
	CompletedSteps int        `json:"completed_steps" db:"completed_steps"`
	FailedSteps    int        `json:"failed_steps" db:"failed_steps"`
	State          PhaseState `json:"state" db:"state"`
	TaskID         string     `json:"task_id,omitempty" db:"task_id"`
	// Produces/Consumes declare phase artifacts. Serialized as JSON in SQLite
	// (db:"-" because sqlx StructScan cannot bind JSON columns directly; the
	// store layer handles these via explicit marshal/unmarshal).
	Produces []Artifact `json:"produces,omitempty" db:"-"`
	Consumes []Artifact `json:"consumes,omitempty" db:"-"`
}

// PlanSignoff records an approval, rejection, or confirmation action.
type PlanSignoff struct {
	ID        string    `json:"id"`
	PlanID    string    `json:"plan_id"`
	PhaseID   string    `json:"phase_id,omitempty"`
	SessionID string    `json:"session_id"`
	By        string    `json:"by"`
	Action    string    `json:"action"` // "approved", "rejected", "confirmed", "revision_requested"
	Comment   string    `json:"comment,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// generatePlanID creates a unique, unpredictable plan ID using crypto/rand
// (S2-19). This replaces the previous timestamp+counter approach whose IDs
// could collide across restarts.
func generatePlanID() string {
	return id.Generate("plan-")
}

// generatePhaseID creates a unique phase ID (S2-19).
func generatePhaseID() string {
	return id.Generate("phase-")
}

// generateSignoffID creates a unique signoff ID (S2-19).
func generateSignoffID() string {
	return id.Generate("signoff-")
}

// PlanningContext holds the result of a Prometheus-style pre-decomposition
// interview. It captures ambiguities, constraints, and clarifications so
// that downstream agents have verified context before touching code.
type PlanningContext struct {
	// Questions asked during the interview phase.
	InterviewQuestions []string `json:"interview_questions,omitempty"`
	// User answers to interview questions.
	InterviewAnswers []string `json:"interview_answers,omitempty"`
	// Ambiguities identified before decomposition.
	Ambiguities []string `json:"ambiguities,omitempty"`
	// Constraints extracted from conversation (time, scope, dependencies).
	Constraints map[string]string `json:"constraints,omitempty"`
	// Requirements distilled from the request.
	Requirements []string `json:"requirements,omitempty"`
	// InterviewCompleted is true when the interview phase finished.
	InterviewCompleted bool `json:"interview_completed"`
	// UserApproved is true when the user explicitly confirmed the plan.
	UserApproved bool `json:"user_approved"`
	// Raw context from TrueIntentAnalysis if available.
	TrueGoal string `json:"true_goal,omitempty"`
}

// NewPlan creates a Plan in the planning state.
func NewPlan(title, description, projectID, filePath, sourceSession string) *Plan {
	now := time.Now().UTC()
	return &Plan{
		ID:            generatePlanID(),
		Title:         title,
		Description:   description,
		FilePath:      filePath,
		ProjectID:     projectID,
		State:         StatePlanning,
		CreatedAt:     now,
		UpdatedAt:     now,
		SourceSession: sourceSession,
	}
}

// NewPlanPhase creates a PlanPhase in the pending state.
func NewPlanPhase(planID, name string, sequence, totalSteps int) *PlanPhase {
	return &PlanPhase{
		ID:         generatePhaseID(),
		PlanID:     planID,
		Name:       name,
		Sequence:   sequence,
		TotalSteps: totalSteps,
		State:      PhasePending,
	}
}

// NewPlanSignoff creates a PlanSignoff record.
func NewPlanSignoff(planID, phaseID, sessionID, by, action, comment string) *PlanSignoff {
	return &PlanSignoff{
		ID:        generateSignoffID(),
		PlanID:    planID,
		PhaseID:   phaseID,
		SessionID: sessionID,
		By:        by,
		Action:    action,
		Comment:   comment,
		CreatedAt: time.Now().UTC(),
	}
}

// TotalSteps returns the sum of all phase step counts.
func (p *Plan) TotalSteps() int {
	total := 0
	for _, ph := range p.Phases {
		total += ph.TotalSteps
	}
	return total
}

// CompletedSteps returns the sum of all phase completed step counts.
func (p *Plan) CompletedSteps() int {
	total := 0
	for _, ph := range p.Phases {
		total += ph.CompletedSteps
	}
	return total
}

// FailedSteps returns the sum of all phase failed step counts.
func (p *Plan) FailedSteps() int {
	total := 0
	for _, ph := range p.Phases {
		total += ph.FailedSteps
	}
	return total
}
