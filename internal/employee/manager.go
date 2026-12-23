// Package employee — manager.go contains the Manager type and its lifecycle
// methods (Hire, Retire, Review, AmendConstitution, List, Get) plus the
// ConstitutionStore that persists constitutions to a dedicated SQLite table.
//
// The Manager wraps an existing bot.Manager (persistence + execution) and
// layers constitution enforcement, goal, and audit semantics on top. The
// underlying bot package stays untouched at the storage layer; constitutions
// live in a separate table to avoid churning bot.BotDefinition's schema.
//
// See docs/superpowers/specs/2026-06-23-ai-employee-design.md §"Package
// layout" and §"RPC" for the authoritative contract.
package employee

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/bot"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/metrics"
	idpkg "github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/security"
	"github.com/robfig/cron/v3"

	_ "modernc.org/sqlite" // sqlite driver registration
)

// --------------------------------------------------------------------------
// Errors
// --------------------------------------------------------------------------

// ErrNotImplemented is returned by Manager methods that have not yet been
// fully implemented. Phase 5 wires the lifecycle methods (Hire, Retire,
// List, Get, Pause, Resume, AmendConstitution); the GoalLoop driver and
// audit enforcement methods still return this until later phases land.
var ErrNotImplemented = errors.New("employee: not implemented")

// ErrEmployeeNotFound is returned by Get/Update/Retire when no row matches
// the supplied employee ID.
var ErrEmployeeNotFound = errors.New("employee not found")

// ErrConstitutionRequired is returned when an employee is loaded or hired
// without a constitution. Spec line 222: "A constitution is required at
// load time."
var ErrConstitutionRequired = errors.New("employee: constitution required; see docs/workflows/employees.md")

// ErrEmployeeNoConstitution is returned by Manager.Trigger when the target
// has no GoalLoop registered because it is a plain bot without a
// constitution. Boot GoalLoop registration skips un-constitutioned bots, so
// there is no live executor for a trigger on one — the legacy path used to
// fabricate a "triggered" receipt for an invocation that never ran. The
// constitution is required for bots (owner decision, usability remediation
// A): triggers now fail loudly and point at `meept agents migrate` (or
// hiring the bot) as the repair.
var ErrEmployeeNoConstitution = errors.New("employee has no constitution; run agents migrate (or hire the bot) before triggering")

// ErrFrozenField is returned by AmendConstitution when the amendment patch
// touches a field listed in the existing constitution's
// AmendmentPolicy.FrozenFields.
var ErrFrozenField = errors.New("employee: constitution field is frozen")

// --------------------------------------------------------------------------
// Request / response types (used by Phase 6 RPCHandler)
// --------------------------------------------------------------------------

// HireRequest is the input shape for Manager.Hire (spec: agents.create).
// The Constitution map is the raw constitution as submitted by the caller;
// the Manager validates it via Constitution.Validate before persisting.
type HireRequest struct {
	ID          string
	Name        string
	Description string
	Prompt      string
	Model       string
	Triggers    []bot.BotTrigger
	MemoryScope bot.MemoryScope
	Tools       []string
	Enabled     bool
	// ExecutorAgent names an acp-backed registry agent definition through
	// which this employee's GoalLoop EXECUTE turns route (acp-employees
	// phase 3, D1-A). Validated at daemon wiring time — see
	// bot.BotDefinition.ExecutorAgent.
	ExecutorAgent string
	Constitution  map[string]any
	// Goals are created for the new employee after the employee row is
	// persisted (leaf 01). Each spec's EmployeeID is forced to req.ID.
	// Any goal failure is joined into the returned error (errors.Join).
	Goals []GoalSpec
}

// UpdateRequest is the input shape for Manager.UpdateEmployee. Constitution
// changes are NOT accepted here — use AmendConstitution for those.
type UpdateRequest struct {
	ID           string
	Name         string
	Description  string
	Prompt       string
	Model        string
	Tools        []string
	Enabled      *bool
	Constitution map[string]any
}

// AmendRequest is the input shape for Manager.AmendConstitution. Fields is a
// map of constitution field path → new value. FrozenFields on the existing
// constitution are checked before a Plan is created.
type AmendRequest struct {
	EmployeeID string
	Fields     map[string]any
	Reason     string
	// By identifies who is proposing the amendment ("user" or an agent
	// ID). The manager consults the existing constitution's
	// AmendmentPolicy.SelfProposeAllowed when By is not "user".
	By string
	// ExpectedVersion is the optimistic-locking guard (C1). The caller
	// sets this to the version they observed when reading the constitution.
	// AmendConstitution rejects with ErrVersionMismatch if the current
	// version differs, preventing concurrent amendments from silently
	// overwriting each other. Set to 0 to skip the check (legacy/test
	// path).
	ExpectedVersion int
}

// ErrVersionMismatch is returned by AmendConstitution when the caller's
// ExpectedVersion does not match the current constitution version. This
// prevents concurrent amendment approvals from silently overwriting each
// other (spec gap C1: optimistic locking for constitution versioning).
var ErrVersionMismatch = errors.New("employee: constitution version mismatch")

// AuditQuery filters audit findings for listing.
type AuditQuery struct {
	EmployeeID string
	Since      time.Duration
	Severity   string
}

// MigrationProposal is one bot→employee constitution proposal produced by
// Manager.Migrate. Each proposal is conservative (tier_1_reactive, low risk
// ceiling) unless the bot's prompt clearly maps to a higher tier.
type MigrationProposal struct {
	BotID       string       `json:"bot_id"`
	BotName     string       `json:"bot_name"`
	Proposed    Constitution `json:"proposed"`
	Confidence  float64      `json:"confidence"`
	NeedsReview bool         `json:"needs_review"`
	Warnings    []string     `json:"warnings,omitempty"`
}

// MigrationApplyResult is returned by Manager.ApplyMigration when writing a
// proposed constitution to disk.
type MigrationApplyResult struct {
	Applied  bool     `json:"applied"`
	Warnings []string `json:"warnings,omitempty"`
}

// TriggerResult summarizes one programmatic invocation of an employee via
// Manager.Trigger.
type TriggerResult struct {
	InvocationID string    `json:"invocation_id"`
	StartedAt    time.Time `json:"started_at"`
	Status       string    `json:"status"`
	// SkipReason explains a Status of "skipped" (e.g. "max_active_plans"
	// when the employee's plan cap blocked the round). Empty for the
	// completed/error statuses. (The legacy synthesized "triggered"
	// status is gone — un-constitutioned triggers now fail with
	// ErrEmployeeNoConstitution.)
	SkipReason string `json:"skip_reason,omitempty"`
}

// Review summarizes the current state of an employee for the
// Review RPC / HTTP endpoint. It collects the Employee wrapper, recent
// audit findings, and the current drift score in one payload so callers
// don't need to fan out to three methods.
type Review struct {
	Employee       Employee       `json:"employee"`
	Status         EmployeeStatus `json:"status"`
	RecentFindings []AuditFinding `json:"recent_findings"`
	DriftScore     float64        `json:"drift_score"`
	ActiveGoals    []*Goal        `json:"active_goals"`
}

// --------------------------------------------------------------------------
// ConstitutionStore
// --------------------------------------------------------------------------

// ConstitutionStore persists one Constitution per employee in a dedicated
// SQLite table. Keeping constitutions out of bot_definitions.data avoids
// touching the bot package's schema while still associating each row with
// its owning employee via the employee_id foreign key.
//
// The store is safe for concurrent use: the underlying *sql.DB is
// goroutine-safe and the store itself holds no mutable state.
type ConstitutionStore struct {
	db    *sql.DB
	log   *slog.Logger
	mu    sync.Mutex // serializes migrate-on-open and Close
	ready bool
}

const constitutionSchema = `
CREATE TABLE IF NOT EXISTS employee_constitutions (
    employee_id  TEXT PRIMARY KEY,
    data         TEXT NOT NULL,
    version      INTEGER NOT NULL DEFAULT 1,
    approved_at  TEXT NOT NULL,
    authored_by  TEXT NOT NULL DEFAULT ''
);
`

// NewConstitutionStore opens (or creates) the SQLite database at path and
// runs migrations. If log is nil, slog.Default() is used.
func NewConstitutionStore(path string, log *slog.Logger) (*ConstitutionStore, error) {
	if log == nil {
		log = slog.Default()
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open constitution db: %w", err)
	}
	s := &ConstitutionStore{db: db, log: log}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate constitution db: %w", err)
	}
	s.mu.Lock()
	s.ready = true
	s.mu.Unlock()
	return s, nil
}

// NewConstitutionStoreFromDB wraps an existing *sql.DB connection. Use when
// sharing a connection with the bot store (recommended: one .db file per
// data dir, multiple tables).
func NewConstitutionStoreFromDB(db *sql.DB, log *slog.Logger) (*ConstitutionStore, error) {
	if log == nil {
		log = slog.Default()
	}
	s := &ConstitutionStore{db: db, log: log}
	if err := s.migrate(); err != nil {
		return nil, fmt.Errorf("migrate constitution db: %w", err)
	}
	s.mu.Lock()
	s.ready = true
	s.mu.Unlock()
	return s, nil
}

func (s *ConstitutionStore) migrate() error {
	_, err := s.db.Exec(constitutionSchema)
	return err
}

// Close closes the underlying database handle. Subsequent calls are no-ops.
func (s *ConstitutionStore) Close() error {
	s.mu.Lock()
	if !s.ready {
		s.mu.Unlock()
		return nil
	}
	s.ready = false
	db := s.db
	s.mu.Unlock()
	return db.Close()
}

// Put persists the constitution for employeeID. If a row already exists it
// is replaced (INSERT OR REPLACE). The version, approved_at, and
// authored_by columns are populated from the Constitution struct so
// administrative queries can read them without parsing the JSON blob.
//
// For optimistic-concurrency cases (e.g. AmendConstitution), prefer
// PutIfVersion, which atomically checks the existing version inside the
// same statement and returns ErrVersionMismatch if a concurrent writer
// landed first. Plain Put is unsafe under concurrent amendments — two
// writers that both pass the in-memory version check can both succeed,
// and only the second writer's data persists.
func (s *ConstitutionStore) Put(ctx context.Context, employeeID string, c Constitution) error {
	if employeeID == "" {
		return errors.New("constitution put: empty employee id")
	}
	data, err := json.Marshal(c)
	if err != nil {
		return fmt.Errorf("constitution put: marshal: %w", err)
	}
	approvedAt := c.ApprovedAt
	if approvedAt.IsZero() {
		approvedAt = time.Now().UTC()
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO employee_constitutions
			(employee_id, data, version, approved_at, authored_by)
		VALUES (?, ?, ?, ?, ?)`,
		employeeID, string(data), c.Version,
		approvedAt.Format(time.RFC3339Nano), c.AuthoredBy,
	)
	if err != nil {
		return fmt.Errorf("constitution put: insert: %w", err)
	}
	return nil
}

// PutIfVersion persists the constitution only if the existing row's
// version matches expectedVersion. Returns ErrVersionMismatch if the row
// is missing or its version differs. This is the atomic version of Put
// for optimistic-concurrency flows: a single UPDATE statement performs
// the check-and-set, so concurrent amendments cannot collide.
//
// When inserting a brand-new constitution (no existing row), pass
// expectedVersion == 0 — PutIfVersion will INSERT only if no row exists.
func (s *ConstitutionStore) PutIfVersion(ctx context.Context, employeeID string, c Constitution, expectedVersion int) error {
	if employeeID == "" {
		return errors.New("constitution put: empty employee id")
	}
	data, err := json.Marshal(c)
	if err != nil {
		return fmt.Errorf("constitution put: marshal: %w", err)
	}
	approvedAt := c.ApprovedAt
	if approvedAt.IsZero() {
		approvedAt = time.Now().UTC()
	}
	if expectedVersion == 0 {
		// Insert-only path: refuse if a row already exists.
		res, err := s.db.ExecContext(ctx, `
			INSERT OR IGNORE INTO employee_constitutions
				(employee_id, data, version, approved_at, authored_by)
			VALUES (?, ?, ?, ?, ?)`,
			employeeID, string(data), c.Version,
			approvedAt.Format(time.RFC3339Nano), c.AuthoredBy,
		)
		if err != nil {
			return fmt.Errorf("constitution put: insert: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("%w: constitution already exists for %s", ErrVersionMismatch, employeeID)
		}
		return nil
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE employee_constitutions
		   SET data = ?, version = ?, approved_at = ?, authored_by = ?
		 WHERE employee_id = ? AND version = ?`,
		string(data), c.Version,
		approvedAt.Format(time.RFC3339Nano), c.AuthoredBy,
		employeeID, expectedVersion,
	)
	if err != nil {
		return fmt.Errorf("constitution put: update: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: constitution for %s is not at version %d", ErrVersionMismatch, employeeID, expectedVersion)
	}
	return nil
}

// Get retrieves the constitution for employeeID. Returns
// ErrConstitutionRequired when no row exists (matching the spec's
// "constitution required at load time" rule).
func (s *ConstitutionStore) Get(ctx context.Context, employeeID string) (Constitution, error) {
	var (
		data        string
		version     int
		approvedAtS string
		authoredBy  string
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT data, version, approved_at, authored_by
		FROM employee_constitutions WHERE employee_id = ?`,
		employeeID,
	).Scan(&data, &version, &approvedAtS, &authoredBy)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Constitution{}, ErrConstitutionRequired
		}
		return Constitution{}, fmt.Errorf("constitution get: %w", err)
	}
	var c Constitution
	if err := json.Unmarshal([]byte(data), &c); err != nil {
		return Constitution{}, fmt.Errorf("constitution get: unmarshal: %w", err)
	}
	// Prefer the column values over the JSON blob for canonical fields;
	// the columns are updated atomically with the blob in Put.
	c.Version = version
	c.AuthoredBy = authoredBy
	if t, err := time.Parse(time.RFC3339Nano, approvedAtS); err == nil {
		c.ApprovedAt = t
	}
	return c, nil
}

// Delete removes the constitution row for employeeID. Used during Retire
// to cascade-clean. No-op when the row doesn't exist.
func (s *ConstitutionStore) Delete(ctx context.Context, employeeID string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM employee_constitutions WHERE employee_id = ?`,
		employeeID,
	)
	if err != nil {
		return fmt.Errorf("constitution delete: %w", err)
	}
	return nil
}

// --------------------------------------------------------------------------
// Manager
// --------------------------------------------------------------------------

// singleAgentGraph implements EscalationGraph for a single agent (used in amendment validation).
type singleAgentGraph struct {
	agentID     string
	escalatesTo []string
}

// Lookup implements EscalationGraph for singleAgentGraph.
func (g singleAgentGraph) Lookup(agentID string) (Constitution, bool) {
	if agentID != g.agentID {
		return Constitution{}, false
	}
	return Constitution{EscalatesTo: g.escalatesTo}, true
}

// pendingConstitution holds a constitution patch awaiting plan approval.
// The employeeID is stored so ApprovePlan can apply the patch to the
// correct employee's constitution.
type pendingConstitution struct {
	employeeID   string
	constitution *Constitution
}

// PlanCreatorFunc is an optional callback injected by the daemon wiring to
// route constitution amendments through the Plan signoff workflow. It
// breaks what would otherwise be a circular import (plan → agent →
// employee → plan). Set via SetPlanCreator.
type PlanCreatorFunc func(
	ctx context.Context,
	employeeID string,
	oldConstitution, newConstitution Constitution,
	reason string,
) (planID string, err error)

// PlanDisposer abstracts plan approval/rejection so the Manager can route
// BusPublisher publishes messages to the internal message bus. The daemon
// injects a concrete adapter (wrapping *bus.MessageBus) via SetBusPublisher.
// When unset, no bus events are published. Using a local interface avoids
// importing internal/bus (cycle risk via internal/agent → internal/bus → ...).
type BusPublisher interface {
	// PublishEmployeePaused publishes an employee.paused bus event.
	// employeeID is the paused employee, reason is a human-readable
	// explanation, source is "operator" or "auto_pause".
	PublishEmployeePaused(employeeID, reason, source string)

	// PublishCriticalFinding publishes an employee.critical_finding bus
	// event (E4). PostTurnAuditor emits this when it finds a critical
	// finding. The Manager subscribes and calls Pause on receipt, which
	// decouples the auditor from the lifecycle (avoids Manager → GoalLoop
	// → BotRunner → PostTurnAuditor → Manager circular dependency).
	PublishCriticalFinding(employeeID, findingID, violatedRule, evidence string)

	// PublishConstitutionValidationError publishes an
	// employee.constitution_validation_error bus event (H5). Emitted when
	// a constitution fails validation at hire or load time. A failed hire
	// writes no bot rows (bughunt 2026-10-25); the event + audit finding
	// are how the operator learns of it.
	PublishConstitutionValidationError(employeeID, validationError, constitutionSummary string)
}

// EmployeePausedEvent is the payload for the employee.paused bus event
// (spec line 383).
type EmployeePausedEvent struct {
	EmployeeID string `json:"employee_id"`
	Reason     string `json:"reason"`
	Source     string `json:"source"` // "operator" | "auto_pause"
}

// CriticalFindingEvent is the payload for the employee.critical_finding
// bus event (E4). Emitted by PostTurnAuditor when a critical finding is
// detected. The Manager subscribes and auto-pauses the employee.
type CriticalFindingEvent struct {
	EmployeeID   string `json:"employee_id"`
	FindingID    string `json:"finding_id"`
	ViolatedRule string `json:"violated_rule"`
	Evidence     string `json:"evidence"`
}

// ConstitutionValidationErrorEvent is the payload for the
// employee.constitution_validation_error bus event (H5). Emitted when a
// constitution fails validation at hire or load time. A failed hire
// persists nothing — the event + a SeverityCritical audit finding are the
// operator-visible record.
type ConstitutionValidationErrorEvent struct {
	EmployeeID          string `json:"employee_id"`
	ValidationError     string `json:"validation_error"`
	ConstitutionSummary string `json:"constitution_summary"`
}

// goal plan signoffs through internal/plan.PlanManager without importing
// internal/plan (cycle risk via internal/agent → internal/bus → ...).
// The daemon wiring injects the concrete adapter via SetPlanDisposer
// during NewComponents; when unset, ApprovePlan/RejectPlan return a
// clear "not configured" error.
type PlanDisposer interface {
	// ApprovePlan approves a pending plan. sessionID may be empty; by
	// is the approver identity ("user" or an agent ID).
	ApprovePlan(ctx context.Context, planID, sessionID, by string) error
	// RejectPlan rejects a pending plan with a human-readable reason.
	RejectPlan(ctx context.Context, planID, sessionID, by, reason string) error
}

// PlanLookup provides read-only access to plan metadata. Used by the
// approval-timeout sweeper to determine when a plan was submitted.
type PlanLookup interface {
	PlanCreatedAt(ctx context.Context, planID string) (time.Time, error)
}

// PlanStateLookup provides read-only access to a plan's current signoff
// state. Used by the approval-timeout sweeper to decide whether a plan
// tracked in a goal's ActivePlanIDs is actually awaiting approval before
// auto-rejecting it: an ActivePlanIDs entry can be an already-EXECUTING
// plan (tier-2 appends pending plans after the executing one), and
// rejecting that would fail harmlessly while the real pending plan's
// timeout never fires. The state string mirrors internal/plan's PlanState
// ("pending_approval", "approved", "executing", ...) — internal/employee
// cannot import internal/plan (cycle risk), same as PlanApprovedLister.
// An error (plan unknown/purged) means "not pending": the sweeper skips.
type PlanStateLookup interface {
	PlanState(ctx context.Context, planID string) (string, error)
}

// PlanApprovedLister provides read-only access to the IDs of plans that are
// currently in the APPROVED signoff state. It drives
// StartApprovedPlanResumeSweep: the sweep reconciles approved-but-unexecuted
// plans that the plan.approved bus event missed (subscriber down, daemon
// restart between approval and resume, or the employee's goal loop busy
// mid-round at approval time — the TryLock skip never retries on its own).
// Nil lister (the default) disables the sweep and the bus subscriber remains
// the only resume driver. The daemon wires the concrete adapter; the
// interface exists here to avoid importing internal/plan (cycle risk).
type PlanApprovedLister interface {
	ApprovedPlanIDs(ctx context.Context) ([]string, error)
}

// Manager orchestrates the employee lifecycle: hiring, retiring, pause/resume,
// triggering, constitution amendment (via Plan signoff), goal management,
// audit findings, and legacy bot migration.
//
// The Manager wraps an existing bot.Manager — bot.Manager continues to own
// persistence and execution; this layer adds constitution enforcement, goal
// loops, and audit semantics.
//
// Concurrency: the constitutions cache is guarded by mu. All I/O (SQL,
// bot.Manager calls) happens outside the lock per the CLAUDE.md mutex-scope
// rule. Methods snapshot under the lock, release, then operate.
type Manager struct {
	botManager *bot.Manager

	// Cron schedules enabled bot cron triggers (routing-funnel C6).
	// Exported so a gate can fire the registered jobs: unexported
	// fields are invisible to that gate. Each job calls Trigger with
	// source "cron". It does not call a runner Execute.
	Cron *cron.Cron

	cronRegsMu sync.Mutex
	cronRegs   map[string]struct{} // botID + NUL + schedule; duplicate is a no-op

	botStore    *bot.Store
	roundBudget *botStoreBudgetChecker // C26: store-backed budget checker (nil = noop default)

	// seen tracks per-employee heartbeats for roster reachability
	// (leaf 10). In-memory only.
	seen seenTracker

	// employeeMessager is the daemon-wired messaging adapter (leaf 10),
	// held as any because the adapter's message types live in the
	// tool layer (import-cycle constraint).
	employeeMessager any

	constitutionStore *ConstitutionStore
	goalStore         *GoalStore
	auditStore        *AuditStore

	// standaloneEmployeeDBs lists the *sql.DB handles whose bot_definitions
	// table is a standalone stub (wiring's non-shared path). Hire mirrors
	// the new employee's ID into each so the employee_id FK resolves for
	// goals/findings created after the hire. Nil/empty on the shared-DB
	// path. Written once by wiring before the Manager is used; read-only
	// afterwards (no lock needed).
	standaloneEmployeeDBs []*sql.DB

	// auditChain is the hash-chained audit log's database handle, wired by
	// the daemon for the agents.audit.verify RPC (tamper-evident audit log
	// leaf 03). Nil when the chain store is not configured. Guarded by mu;
	// it is a read-only handle for verification, never written under lock.
	auditChain *sql.DB

	// planCreator is an optional callback injected by the daemon wiring
	// to route amendments via Plan signoff. Nil means amendments apply
	// directly (used in tests and single-user setups). Written via
	// SetPlanCreator during daemon init, read during AmendConstitution.
	planCreator PlanCreatorFunc

	// planDisposer is an optional adapter injected by the daemon wiring
	// to route goal plan approvals/rejections through internal/plan's
	// PlanManager. Nil means ApprovePlan/RejectPlan return a "not
	// configured" error. Written via SetPlanDisposer during daemon init.
	planDisposer PlanDisposer

	// planLookup is an optional read-only plan accessor injected by the
	// daemon wiring. Used by the approval-timeout sweeper to determine
	// when a plan was created (spec line 591). Nil means the sweeper
	// falls back to LastAssessed.
	planLookup PlanLookup

	// planStateLookup is an optional read-only accessor for a plan's
	// current signoff state, injected by the daemon wiring. Used by the
	// approval-timeout sweeper to filter ActivePlanIDs entries to plans
	// actually in pending_approval before auto-rejecting (an entry can be
	// an already-executing plan). Nil means the sweeper falls back to the
	// legacy ActivePlanID-only behavior without a state filter.
	planStateLookup PlanStateLookup

	// planApprovedLister is an optional read-only accessor for the IDs of
	// plans in the APPROVED signoff state, injected by the daemon wiring.
	// It drives StartApprovedPlanResumeSweep — the reconciliation sweep
	// that rescues approved-but-unexecuted plans the plan.approved bus
	// event missed (bus subscriber down, daemon restart between approval
	// and resume, or the goal loop busy mid-round at approval time: the
	// ResumeApprovedPlan TryLock skip deliberately never queues, so
	// without this sweep such a plan is stranded forever — pending
	// approval can never re-enter approved, transitions.go pins
	// pending_approval->approved one-way, and decideTier2/3 only create
	// NEW plans). Nil lister = sweep disabled; the bus subscriber is the
	// only resume driver. Write-once at daemon init via
	// SetPlanApprovedLister (before StartApprovedPlanResumeSweep),
	// read-only afterwards; the sweep goroutine snapshots it at start.
	planApprovedLister PlanApprovedLister
	// planTurnIDLookup (issue #172 turn-stamp gap) loads the originating
	// chat.submit turn id off a plan row for ResumeApprovedPlan. Wired by
	// SetPlanTurnIDLookup at daemon init; nil = the resume keeps the
	// empty-identity turn edges (pre-fix behavior). Read-only after init.
	planTurnIDLookup PlanTurnIDLookup

	// approvedResumeSweep controls the periodic approved-plan resume sweep
	// goroutine started by StartApprovedPlanResumeSweep. Guarded by
	// approvedResumeSweepMu.
	approvedResumeSweepMu     sync.Mutex
	approvedResumeSweepCancel context.CancelFunc
	approvedResumeSweepDone   chan struct{}

	// resumedPlans is the once-per-process memory for ResumeApprovedPlan
	// (Contract C1, tree docs/plans/20261113-escalation-resume-and-hardening
	// leaf 01): planIDs already resumed through ApproveAndExecute by THIS
	// process, so a second resume (bus-side duplicate, or a bus resume
	// racing the parked-episode resume) is a deliberate INFO skip instead
	// of a double execution. Entries are retained for the process lifetime
	// — a plan only ever executes once. Guarded by resumedPlansMu; the map
	// is never touched while any I/O is in flight (snapshot-under-lock).
	resumedPlans   map[string]struct{}
	resumedPlansMu sync.Mutex

	// pendingConstitutions maps plan_id to a constitution amendment request
	// that is waiting for approval. When a constitution amendment plan is
	// created, the patched constitution is stored here (not persisted).
	// On plan approval, the patch is applied; on rejection, it is discarded.
	// Guarded by mu since it is shared state modified at runtime.
	pendingConstitutions map[string]*pendingConstitution

	// botsDir overrides the default ~/.meept/bots/ scan path used by
	// Migrate. When empty, Migrate falls back to the default. Set via
	// SetBotsDir (typically by tests or by the daemon wiring when the
	// operator has relocated the bots directory).
	botsDir string

	// migratorLLM is an optional small-model Chatter used by Migrate to
	// propose richer constitutions (purpose, role, never rules) from each
	// legacy bot's prompt. When nil, Migrate falls back to the conservative
	// synthesizeConservativeConstitution path. Wired by the daemon via
	// SetMigratorLLM. Spec line 226: "reads each existing bot's prompt via
	// the small model and proposes a constitution". Guarded by mu so the
	// nil-check + dereference is safe under concurrent SetMigratorLLM calls.
	migratorLLM llm.Chatter

	// metricsStore is the telemetry sink for the six employee metrics
	// (spec lines 668-674). Nil means telemetry is disabled. Snapshot
	// under mu at emission sites via emitMetric. Wired via
	// SetMetricsStore from daemon.go after both the manager and the
	// store are constructed.
	metricsStore *metrics.Store

	// knownAgentIDs and knownToolNames are the registries used for
	// hire-time validation (spec lines 596-597, 621). They are set once
	// by the daemon wiring before any Hire calls. Nil/empty means
	// "no validation" — useful for tests and single-user setups.
	knownAgentIDs  map[string]struct{}
	knownToolNames map[string]struct{}

	// periodicAuditor is wired by the daemon via SetPeriodicAuditor. When
	// non-nil, the scheduled periodic audit job (SchedulePeriodicAudit)
	// delegates to it. Nil means periodic audit is a no-op.
	periodicAuditor *PeriodicAuditor

	// postTurnAuditor is wired by the daemon via SetPostTurnAuditor. When
	// non-nil, the post-turn audit job delegates to it. Nil means post-turn
	// audit is a no-op (Checkpoint 2 is dormant).
	postTurnAuditor *PostTurnAuditor

	// voiceCallLive is an optional predicate injected by the daemon wiring
	// to gate scheduled assessments during live voice calls. When it
	// returns true for an employee ID, runAssessForEmployee skips the tick
	// (the assessment would otherwise inject turns into the live call's
	// session, speak through the call, and contend with the operator).
	// Nil means no gate — the legacy always-run behavior. Snapshot under
	// mu at check time (the predicate may query live call state).
	voiceCallLive func(employeeID string) bool

	// turnCollector is an optional callback injected by the daemon wiring
	// to supply TurnRecords to the periodic audit job. When nil, the
	// periodic audit runs but produces no findings (no turns to audit).
	turnCollector TurnCollectorFunc

	// busPublisher is an optional callback injected by the daemon wiring
	// to publish bus events (e.g. employee.paused). Nil means no bus events
	// are published. Guarded by mu so the nil-check + dereference is safe.
	busPublisher BusPublisher

	// Human-approval goal gate seams (audit HITL-1), injected by the
	// daemon's gate-park wiring. goalGatePark wraps
	// agent.GateParker.ParkGate (GateKind "goal") and is handed to every
	// registered goal loop at wiring time; goalGateResume wraps
	// agent.GateParker.ResumeByKey("goal", ...) for the approve_gate drain
	// path. Both guarded by mu. Nil pair = approval gates degrade in the
	// loop (at_risk, never a silent completion).
	goalGatePark   goalGateParkFn
	goalGateResume GoalGateResumeFn

	// goalLoops holds the per-employee GoalLoop registry. When a loop is
	// registered for an employee, Trigger delegates to loop.Decide instead
	// of synthesizing a placeholder TriggerResult. Keyed by employee ID.
	// Guarded by goalLoopsMu (separate from mu to avoid contention with
	// the constitution cache on the Trigger hot path).
	goalLoops   map[string]*GoalLoop
	goalLoopsMu sync.RWMutex

	// goalLoopRegistrar is the daemon-injected late-registration seam used
	// by Hire (issue #182): GoalLoops otherwise register ONLY at
	// Components.Start, so a runtime-hired employee's Trigger failed
	// closed ("no goal loop registered") until a daemon restart and the
	// round driver's errored-round path disarmed its goals. Written via
	// SetGoalLoopRegistrar during daemon init, read during Hire. Guarded
	// by mu; nil = unchanged (pre-seam) behavior.
	goalLoopRegistrar GoalLoopRegistrar

	// invokeMuMap provides a per-employee serialization mutex so two
	// concurrent Trigger() calls for the same employee queue rather than
	// overlap (spec line 614: "Goal loop uses the same pattern" as the
	// per-bot invocation mutex). The map is populated lazily on first
	// Trigger for a given employee ID. Guarded by invokeMuMapGuard.
	invokeMuMap      map[string]*sync.Mutex
	invokeMuMapGuard sync.Mutex

	// retiredEmployees records ids whose retirement has begun (bughunt
	// M15). A trigger round that raced a retirement executed against a
	// deleted bot; the marker makes that round fail CLOSED at its end
	// instead of reporting success. Guarded by retiredEmployeesMu.
	retiredEmployees   map[string]struct{}
	retiredEmployeesMu sync.Mutex

	// roundCtxs is the per-employee round-context map (issue #191 A6-8):
	// each entry is a child of shutdownCtx (M17) that the retire path
	// cancels, so a per-employee cancellation reaches rounds that outlive
	// their requesting turn — the deferred goal round in particular,
	// which the scheduler fires with no caller ctx of its own. Guarded by
	// roundCtxMu; entries are created lazily and dropped on re-hire
	// (clearRetired) so a retired-then-rehired id gets a fresh live child.
	roundCtxs map[string]*employeeRoundCtx

	// roundCtxMu guards roundCtxs. Kept separate from retiredEmployeesMu:
	// the maps have different lifetimes (the retirement marker is
	// cleared at re-hire; a round ctx lives until its cancel+delete).
	roundCtxMu sync.Mutex

	// shutdownCtx is cancelled by StopAll after its cron drain bound
	// (bughunt M17). fireCronTrigger derives its context from it and
	// triggerViaGoalLoop fans the cancellation into the round context, so
	// a round in flight at shutdown fails fast instead of running against
	// LLM runtimes the daemon has already killed. Created lazily via
	// ShutdownContext; guarded by shutdownOnce.
	shutdownCtx    context.Context
	shutdownCancel context.CancelFunc
	shutdownOnce   sync.Once

	// G5: assessment semaphores prevent overlapping scheduled assessments.
	// When a scheduler tick fires for an employee whose previous assessment
	// is still running, the non-blocking send fails and the tick is skipped
	// with a debug log. Keyed by employee ID, guarded by invokeMuMapGuard
	// (shared with the invoke mutex map for simplicity).
	assessmentSems map[string]chan struct{}

	mu            sync.RWMutex
	constitutions map[string]Constitution // employeeID -> cached
	driftScores   map[string]float64      // employeeID -> last computed
	logger        *slog.Logger
}

// NewManagerWithStores constructs a Manager with explicit constitution,
// goal, and audit stores. This is the production constructor used by the
// daemon wiring (wiring.go). Any nil store is accepted; the corresponding
// methods will return ErrNotImplemented when invoked. A nil bm is accepted:
// the Manager gracefully degrades to a no-op (see NewManager for semantics).
func NewManagerWithStores(
	bm *bot.Manager,
	bs *bot.Store,
	cs *ConstitutionStore,
	gs *GoalStore,
	as *AuditStore,
	logger *slog.Logger,
) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	m := &Manager{
		botManager:           bm,
		botStore:             bs,
		constitutionStore:    cs,
		goalStore:            gs,
		auditStore:           as,
		constitutions:        make(map[string]Constitution),
		pendingConstitutions: make(map[string]*pendingConstitution),
		resumedPlans:         make(map[string]struct{}),
		driftScores:          make(map[string]float64),
		goalLoops:            make(map[string]*GoalLoop),
		invokeMuMap:          make(map[string]*sync.Mutex),
		assessmentSems:       make(map[string]chan struct{}),
		logger:               logger.With("component", "employee-manager"),
	}
	// Best-effort: prime the in-memory constitution cache from the store
	// so GetEmployee can return a Constitution without a SQL round-trip
	// on the hot path. Failures are logged; the cache will lazy-fill.
	if cs != nil {
		ctx := context.Background()
		if err := m.primeCache(ctx); err != nil {
			logger.Warn("employee constitution cache prime failed", "error", err)
		}
	}
	return m
}

// SetLogger replaces the default logger. Nil is ignored (typed-nil guard).
func (m *Manager) SetLogger(l *slog.Logger) {
	if l == nil {
		return
	}
	m.mu.Lock()
	m.logger = l.With("component", "employee-manager")
	m.mu.Unlock()
}

// SetConstitutionStore attaches a constitution store post-construction.
// Nil is ignored. Used when the store is opened after the Manager (e.g.
// during incremental daemon bring-up).
func (m *Manager) SetConstitutionStore(cs *ConstitutionStore) {
	if cs == nil {
		return
	}
	m.mu.Lock()
	m.constitutionStore = cs
	m.mu.Unlock()
	// Best-effort prime.
	if err := m.primeCache(context.Background()); err != nil {
		m.logger.Warn("employee constitution cache prime failed", "error", err)
	}
}

// SetGoalStore attaches a goal store post-construction. Nil is ignored.
func (m *Manager) SetGoalStore(gs *GoalStore) {
	if gs == nil {
		return
	}
	m.mu.Lock()
	m.goalStore = gs
	m.mu.Unlock()
}

// SetAuditStore attaches an audit store post-construction. Nil is ignored.
func (m *Manager) SetAuditStore(as *AuditStore) {
	if as == nil {
		return
	}
	m.mu.Lock()
	m.auditStore = as
	m.mu.Unlock()
}

// AuditStore returns the audit store. May be nil when not configured.
// Callers must nil-check the result.
func (m *Manager) AuditStore() *AuditStore {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.auditStore
}

// SetAuditChain wires the hash-chained audit log's database handle for the
// agents.audit.verify RPC. Nil is ignored (setter nil-guard convention).
// The daemon passes auditStore.ChainDB() after wiring the chain store;
// the RPCHandler reaches it through the Manager because the daemon
// constructs NewRPCHandler with the Manager alone.
func (m *Manager) SetAuditChain(db *sql.DB) {
	if db == nil {
		return
	}
	m.mu.Lock()
	m.auditChain = db
	m.mu.Unlock()
}

// SetStandaloneEmployeeDBs registers the standalone (non-shared) employee
// DB handles whose bot_definitions stub must learn about every hired
// employee. Called once by the daemon wiring after store construction; nil
// entries are skipped. On the shared-DB path the wiring never calls this —
// the real bot_definitions is shared and needs no mirroring.
func (m *Manager) SetStandaloneEmployeeDBs(dbs []*sql.DB) {
	filtered := dbs[:0]
	for _, db := range dbs {
		if db != nil {
			filtered = append(filtered, db)
		}
	}
	if len(filtered) == 0 {
		return
	}
	m.standaloneEmployeeDBs = filtered
}

// mirrorEmployeeIntoStandaloneDBs inserts the employee ID into every
// registered standalone bot_definitions stub (INSERT OR IGNORE, best
// effort). A mirror failure degrades to "goal/finding inserts for this
// employee fail FK validation" and is logged, never fatal to Hire.
func (m *Manager) mirrorEmployeeIntoStandaloneDBs(ctx context.Context, employeeID string) {
	if len(m.standaloneEmployeeDBs) == 0 || employeeID == "" {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, db := range m.standaloneEmployeeDBs {
		if _, err := db.ExecContext(ctx,
			`INSERT OR IGNORE INTO bot_definitions (id, data, created_at, updated_at) VALUES (?, '{}', ?, ?)`,
			employeeID, now, now,
		); err != nil {
			m.logger.Warn("hire: mirror employee into standalone db failed",
				"employee_id", employeeID, "error", err)
		}
	}
}

// AuditChain returns the wired audit-chain database handle. May be nil when
// the chain store is not configured (chaining disabled). Callers must
// nil-check the result.
func (m *Manager) AuditChain() *sql.DB {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.auditChain
}

// SetPostTurnAuditor wires the PostTurnAuditor used by the post-turn audit
// path (Checkpoint 2). Nil is ignored (typed-nil guard per CLAUDE.md
// setter convention). Thread-safe.
func (m *Manager) SetPostTurnAuditor(a *PostTurnAuditor) {
	if a == nil {
		return
	}
	m.mu.Lock()
	m.postTurnAuditor = a
	m.mu.Unlock()
}

// PostTurnAuditor returns the wired PostTurnAuditor, or nil when not wired.
func (m *Manager) PostTurnAuditor() *PostTurnAuditor {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.postTurnAuditor
}

// SetBusPublisher wires the bus publisher used to emit employee events
// (e.g. employee.paused). Nil is ignored (typed-nil guard). Thread-safe.
func (m *Manager) SetBusPublisher(p BusPublisher) {
	if p == nil {
		return
	}
	m.mu.Lock()
	m.busPublisher = p
	m.mu.Unlock()
}

// SetBotStore attaches the bot store post-construction. Nil is ignored.
func (m *Manager) SetBotStore(bs *bot.Store) {
	if bs == nil {
		return
	}
	m.mu.Lock()
	m.botStore = bs
	m.mu.Unlock()
}

// PendingSteerCount reports how many steer triggers are queued for the
// employee's GoalLoop (0 when no loop is registered). Round-driver
// quiescence seam (leaf 03): a queued steer means the employee is not
// settled.
func (m *Manager) PendingSteerCount(employeeID string) int {
	loop := m.GetGoalLoop(employeeID)
	if loop == nil {
		return 0
	}
	return loop.PendingSteerCount()
}

// HasParkedEpisode reports whether the employee's GoalLoop holds a parked
// episode (provider-wait park). Round-driver quiescence seam (leaf 03):
// a parked episode means the employee is not settled. No loop registered
// (or no parker wired) is quiet by definition.
func (m *Manager) HasParkedEpisode(employeeID string) bool {
	loop := m.GetGoalLoop(employeeID)
	if loop == nil {
		return false
	}
	return loop.HasParkedEpisode()
}

// GoalLoopRegistrar is the daemon-injected seam that registers a GoalLoop
// for an employee AFTER boot (issue #182). Hire invokes it on the
// hire-commit point so a runtime-created employee's driver-triggered
// rounds run real rounds instead of failing closed on
// Manager.Trigger's "no goal loop registered" gate until a daemon
// restart. The daemon's implementation builds the loop with the SAME
// per-employee construction as the boot registration pass
// (internal/daemon/components.go, GoalLoop wiring block).
type GoalLoopRegistrar func(ctx context.Context, employeeID string) error

// SetGoalLoopRegistrar wires the late GoalLoop-registration seam used by
// Hire (issue #182). Nil clears it (Hire keeps today's restart-needed
// behavior — the e2e harness and unit tests run unwired). Thread-safe:
// written during daemon wiring, read during Hire.
func (m *Manager) SetGoalLoopRegistrar(fn GoalLoopRegistrar) {
	m.mu.Lock()
	m.goalLoopRegistrar = fn
	m.mu.Unlock()
}

// registerGoalLoopBestEffort fires the late-registration seam after a
// successful Hire. Failures NEVER fail the hire — the employee is fully
// created and degrades to the pre-fix posture (rounds fail closed until a
// daemon restart) with a WARN naming the employee, matching the house
// style of the daemon wiring (log loud, never half-rollback a committed
// hire over a wiring miss).
func (m *Manager) registerGoalLoopBestEffort(ctx context.Context, employeeID string) {
	m.mu.RLock()
	reg := m.goalLoopRegistrar
	m.mu.RUnlock()
	if reg == nil {
		return
	}
	if err := reg(ctx, employeeID); err != nil {
		m.logger.Warn("hire: GoalLoop late registration failed; employee rounds stay inert until daemon restart",
			"employee_id", employeeID, "error", err)
		return
	}
	m.logger.Info("hire: GoalLoop registered at runtime", "employee_id", employeeID)
}

// deliverHireConstitutionToLiveLoop pushes the NEW hire's constitution
// onto an ALREADY-REGISTERED live loop (MED-ledger A-MED-3, owner ruling
// 2026-12-06). The registration seam's refusal shape — a loop already
// exists for the id (a no-retire re-hire, or a boot pass racing the
// hire seam) — keeps the LIVE loop struct untouched by design (L5: a
// struct swap under an in-flight round is never allowed), which would
// otherwise strand the hire-time constitution on the persisted store +
// manager cache only while Assess/Decide/Reflect keep enforcing the
// SUPERSEDED pre-rehire constitution. Delivering over the live loop is
// exactly the #227 amend-delivery semantics
// (deliverConstitutionToLiveLoop) applied to the hire seam; the loop's
// own atomic SetConstitution makes the swap safe between rounds. A
// fresh-hire path (no existing loop) is unchanged: the registrar
// registers normally and the constitution was installed at loop
// construction. Retire-then-rehire is untouched — Retire deletes the
// loop, so the rehire registers a fresh loop at construction. Nil-safe.
func (m *Manager) deliverHireConstitutionToLiveLoop(employeeID string, c *Constitution) {
	m.goalLoopsMu.RLock()
	existing := m.goalLoops[employeeID]
	m.goalLoopsMu.RUnlock()
	if existing == nil {
		return // fresh-hire path: no live loop to deliver over
	}
	m.deliverConstitutionToLiveLoop(employeeID, c)
	m.logger.Info("hire: constitution delivered over existing live GoalLoop (no-retire re-hire)",
		"employee_id", employeeID, "constitution_version", c.Version)
}

// RegisterGoalLoop registers a GoalLoop for an employee. Once registered,
// Trigger delegates to loop.Decide instead of returning a synthesized
// TriggerResult. Nil loop is ignored (typed-nil guard per CLAUDE.md).
// Thread-safe: callers can invoke before or between Trigger calls.
func (m *Manager) RegisterGoalLoop(employeeID string, loop *GoalLoop) {
	if loop == nil || employeeID == "" {
		return
	}
	// Audit HITL-1: loops registered AFTER the gate-park seam landed still
	// checkpoint human-approval gates through the shared GateParker. The
	// seam read is lock-ordered before the loop registration so a racing
	// SetGoalGateParker cannot be missed between read and register (the
	// setter also sweeps already-registered loops, so the only race window
	// is a park at wiring time — acceptable: the next round re-raises).
	m.mu.Lock()
	parkFn := m.goalGatePark
	m.mu.Unlock()
	if parkFn != nil {
		loop.SetGoalGateParker(parkFn)
	}
	m.bindRoundSpend(employeeID, loop)
	m.goalLoopsMu.Lock()
	m.goalLoops[employeeID] = loop
	m.goalLoopsMu.Unlock()
}

// RegisterGoalLoopIfAbsent registers loop for employeeID ONLY when no loop
// is already registered, atomically under goalLoopsMu (L5, bughunt
// 2026-12-04): RegisterGoalLoop unconditionally overwrites the map slot,
// so a hire-time registration racing the boot pass for the same id could
// read-nil, double-build, and swap the loop struct under an in-flight
// round (park state, consecutive-failure counters live on the loop). The
// returned bool reports whether THIS call installed the loop; a loser
// (false) must discard its freshly built loop, not register it.
// Side effects (gate parker, spend binding) run for BOTH outcomes — a
// losing caller's loop carries the same seams even though it is dropped,
// matching RegisterGoalLoop's wiring posture.
func (m *Manager) RegisterGoalLoopIfAbsent(employeeID string, loop *GoalLoop) bool {
	if loop == nil || employeeID == "" {
		return false
	}
	m.mu.Lock()
	parkFn := m.goalGatePark
	m.mu.Unlock()
	if parkFn != nil {
		loop.SetGoalGateParker(parkFn)
	}
	m.bindRoundSpend(employeeID, loop)
	m.goalLoopsMu.Lock()
	defer m.goalLoopsMu.Unlock()
	if _, exists := m.goalLoops[employeeID]; exists {
		return false
	}
	m.goalLoops[employeeID] = loop
	return true
}

// GetGoalLoop returns the registered GoalLoop for the given employee, or
// nil when no loop is registered. Thread-safe.
func (m *Manager) GetGoalLoop(employeeID string) *GoalLoop {
	m.goalLoopsMu.RLock()
	loop := m.goalLoops[employeeID]
	m.goalLoopsMu.RUnlock()
	return loop
}

// deliverConstitutionToLiveLoop pushes an amended constitution onto the
// employee's registered GoalLoop, if any (issue #227 part 1). Before this
// wiring, GoalLoop.SetConstitution had zero production callers: a live loop
// kept its hire-time constitution until restart while AmendConstitution only
// updated the persisted store and the manager cache — the loop's
// Assess/Decide/Reflect kept enforcing the superseded version. A missing
// loop is NOT an error: hire-time registration (registerGoalLoopBestEffort)
// covers employees hired after the amendment, and a daemon restart re-wires
// the rest. Nil-safe on both arguments. Must NOT be called under m.mu
// (it takes goalLoopsMu, then the loop's own mutex).
func (m *Manager) deliverConstitutionToLiveLoop(employeeID string, c *Constitution) {
	if employeeID == "" || c == nil {
		return
	}
	m.goalLoopsMu.RLock()
	loop := m.goalLoops[employeeID]
	m.goalLoopsMu.RUnlock()
	if loop == nil {
		m.logger.Debug("amend: no live GoalLoop registered; hire-time registration covers it",
			"employee_id", employeeID, "constitution_version", c.Version)
		return
	}
	loop.SetConstitution(c)
	m.logger.Info("amend: delivered amended constitution to live GoalLoop",
		"employee_id", employeeID, "constitution_version", c.Version)
}

// drainInvokeMutex waits out an in-flight Trigger on a retired
// per-employee mutex. The local marker write makes the critical section
// observable to staticcheck (SA2001) without changing drain semantics.
func drainInvokeMutex(mu *sync.Mutex) {
	drained := false
	mu.Lock()
	drained = true
	mu.Unlock()
	if !drained {
		return
	}
}

// retireDrainWait bounds how long Retire waits for an in-flight round to
// release the retired employee's invoke mutex (bughunt M15). Holder shapes
// include triggerViaGoalLoop's full LLM rounds (minutes), so the previous
// unbounded plain Lock() let the retiring RPC block for the whole round.
// Order stays delete-then-drain (option b): a bounded drain never strands
// a mid-round writer — the round keeps its retired mutex, finishes or
// fails closed against the deleted bot (see the retirement race check in
// triggerViaGoalLoop), and is never retried forever. Drain-before-delete
// (option a) was rejected: a bounded pre-delete wait would delete the bot
// anyway on expiry while implying a quiescence that was never observed.
const retireDrainWait = 2 * time.Second

// drainInvokeMutexBounded waits up to retireDrainWait for mu to be
// released and reports whether the drain completed inside the bound. The
// wait runs OFF the map guard (f2772f21 semantics preserved): the mutex
// has already been removed from invokeMuMap, so other employees' lazy
// mutex creation is never blocked behind this wait.
func (m *Manager) drainInvokeMutexBounded(mu *sync.Mutex, id string) bool {
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		drainInvokeMutex(mu)
	}()
	select {
	case <-drained:
		return true
	case <-time.After(retireDrainWait):
		m.logger.Warn("retire: invoke mutex still held past the drain bound — the in-flight round keeps the retired mutex and fails closed against the deleted bot",
			"employee_id", id, "bound", retireDrainWait)
		return false
	}
}

// markRetired records that retirement of id has begun (bughunt M15).
// Lazily creates the set; guarded by its own mutex so the check on the
// Trigger hot path stays contention-free.
func (m *Manager) markRetired(id string) {
	m.retiredEmployeesMu.Lock()
	if m.retiredEmployees == nil {
		m.retiredEmployees = make(map[string]struct{})
	}
	m.retiredEmployees[id] = struct{}{}
	m.retiredEmployeesMu.Unlock()
}

// clearRetired drops the retirement marker (same-id re-hire: a fresh bot
// must not inherit the old bot's fail-closed retirement race flag).
func (m *Manager) clearRetired(id string) {
	m.retiredEmployeesMu.Lock()
	delete(m.retiredEmployees, id)
	m.retiredEmployeesMu.Unlock()
}

// isRetired reports whether retirement of id has begun.
func (m *Manager) isRetired(id string) bool {
	m.retiredEmployeesMu.Lock()
	defer m.retiredEmployeesMu.Unlock()
	_, ok := m.retiredEmployees[id]
	return ok
}

// shutdownCtxKey marks the manager shutdown context (bughunt M17). It lets
// same-package pins verify that fireCronTrigger derived its context from
// ShutdownContext() rather than context.Background() — WithCancel children
// preserve the value.
type shutdownCtxKey struct{}

// ShutdownContext returns the manager's shutdown context: cancelled by
// StopAll after its drain bound (bughunt M17), it lets fireCronTrigger and
// triggerViaGoalLoop fail an abandoned round fast instead of running it to
// a dead backend. Lazily created so zero-value and test managers work.
func (m *Manager) ShutdownContext() context.Context {
	m.shutdownOnce.Do(func() {
		m.shutdownCtx, m.shutdownCancel = context.WithCancel(
			context.WithValue(context.Background(), shutdownCtxKey{}, true))
	})
	return m.shutdownCtx
}

// isShutdown reports whether StopAll has cancelled the shutdown context.
func (m *Manager) isShutdown() bool {
	return m.ShutdownContext().Err() != nil
}

// employeeRoundCtx is one manager-owned per-employee round context
// (issue #191 A6-8): a child of ShutdownContext plus the cancel func that
// retires it. Plain struct — no locks of its own; the ctx/cancel pair is
// immutable once stored.
type employeeRoundCtx struct {
	ctx    context.Context
	cancel context.CancelFunc
}

// RoundContext returns the manager-owned cancellation context for one
// employee's rounds: a child of ShutdownContext (M17: cancelled at daemon
// shutdown) that the retire path cancels via cancelRoundContext (issue #191
// A6-8: a per-employee cancel must reach a deferred goal round, which the
// scheduler fires with NO caller context of its own — the requesting turn is
// parked by design). Lazily created so zero-value and test managers work;
// safe for concurrent use; an empty id degrades to ShutdownContext itself.
// The goal-round driver's deferred turn (scheduleDeferredTurn) is the
// current caller; cron/webhook rounds keep the M17 ShutdownContext shape
// (they fire promptly and carry no parked per-employee round to cancel).
func (m *Manager) RoundContext(employeeID string) context.Context {
	if employeeID == "" {
		return m.ShutdownContext()
	}
	m.roundCtxMu.Lock()
	defer m.roundCtxMu.Unlock()
	if m.roundCtxs == nil {
		m.roundCtxs = make(map[string]*employeeRoundCtx)
	}
	if rc, ok := m.roundCtxs[employeeID]; ok {
		return rc.ctx
	}
	ctx, cancel := context.WithCancel(m.ShutdownContext())
	m.roundCtxs[employeeID] = &employeeRoundCtx{ctx: ctx, cancel: cancel}
	return ctx
}

// cancelRoundContext cancels (and forgets) the per-employee round context,
// releasing the child so it stops propagating from shutdownCtx. Called from
// the retire path BEFORE the cascade sweeps. Idempotent; an unknown id is a
// no-op. A later RoundContext for the same id (re-hire) lazily creates a
// fresh live child.
func (m *Manager) cancelRoundContext(employeeID string) {
	if employeeID == "" {
		return
	}
	m.roundCtxMu.Lock()
	rc, ok := m.roundCtxs[employeeID]
	if ok {
		delete(m.roundCtxs, employeeID)
	}
	m.roundCtxMu.Unlock()
	if ok {
		// cancel OUTSIDE the lock (no lock-ordering surprises with the
		// propagation internals the cancel goroutine touches).
		rc.cancel()
	}
}

// acquireInvokeMutex returns the per-employee serialization mutex for a
// given employee ID, creating it lazily on first use.
// is shared across all callers for the same employee, ensuring that two
// concurrent Trigger() calls for the same employee queue rather than overlap
// (spec line 614).
//
// The lazy-create happens under invokeMuMapGuard (a short-lived lock that
// is released before any I/O). The returned *sync.Mutex is then Lock()'d
// by the caller around the Decide call — no I/O under the guard lock.
func (m *Manager) acquireInvokeMutex(employeeID string) *sync.Mutex {
	m.invokeMuMapGuard.Lock()
	mu, ok := m.invokeMuMap[employeeID]
	if !ok {
		mu = &sync.Mutex{}
		m.invokeMuMap[employeeID] = mu
	}
	m.invokeMuMapGuard.Unlock()
	return mu
}

// AcquireInvokeMutexForResume exposes the per-employee serialization mutex
// to the parked-episode resume path (bughunt 2026-11-21 deferral). The resume
// callback in daemon wiring locks it across loop.ResumeGoalEpisode — the same
// critical section triggerViaGoalLoop holds across Decide, so a quota resume
// landing mid-trigger queues instead of running two concurrent rounds for one
// employee (which interleaved user/assistant pairs in the standing emp-sess
// transcript). Ordering is leaf-only: the resume callback runs on the
// parker's drain goroutine holding no other employee lock, and
// ApproveAndExecute/ResumeApprovedPlan never acquire this mutex while already
// holding it (ResumeApprovedPlan TryLocks BEFORE ApproveAndExecute;
// triggerViaGoalLoop locks BEFORE Decide) — no self-deadlock path.
func (m *Manager) AcquireInvokeMutexForResume(employeeID string) *sync.Mutex {
	return m.acquireInvokeMutex(employeeID)
}

// StartAll prepares the employee layer for runtime. It primes the
// constitution cache and (eventually) launches any per-employee GoalLoops.
// It does NOT call botManager.StartAll — that's the daemon's responsibility.
func (m *Manager) StartAll(ctx context.Context) error {
	if m.constitutionStore != nil {
		if err := m.primeCache(ctx); err != nil {
			m.logger.Warn("employee StartAll: cache prime failed", "error", err)
		}
	}
	m.logger.Info("employee manager started")
	return nil
}

// cronStopDrainTimeout bounds how long StopAll waits for the cron
// scheduler's in-flight jobs to drain. cron.Stop() takes no context: it
// returns a context that closes only when every running job finishes, and a
// job mid-goal-round holds the employee's invoke mutex across minutes of LLM
// work — the daemon's ShutdownTimeout never reaches it. The wait is bounded
// instead: on timeout the scheduler is abandoned best-effort (jobs keep
// running to completion; nothing is killed) and shutdown proceeds.
const cronStopDrainTimeout = 5 * time.Second

// StopAll reverses StartAll. Currently a no-op for the Manager itself (the
// underlying bot.Manager has its own StopAll). Stores are Closed by the
// daemon's Components.Stop to keep ownership clear.
func (m *Manager) StopAll() {
	if m != nil && m.Cron != nil {
		// Bound the drain wait (bughunt): race cron.Stop's completion
		// against a timeout so a long goal round cannot wedge daemon
		// shutdown. The goroutine keeps waiting — Stop's drain context
		// is never killed, only abandoned — so an in-flight round runs
		// to completion and the process exit reaps it.
		drained := make(chan struct{})
		go func() {
			defer close(drained)
			stopCtx := m.Cron.Stop()
			<-stopCtx.Done()
		}()
		select {
		case <-drained:
		case <-time.After(cronStopDrainTimeout):
			if m.logger != nil {
				m.logger.Warn("employee cron drain timed out — abandoning in-flight job",
					"timeout", cronStopDrainTimeout)
			}
		}
	}
	// M17: after the drain bound, cancel the shutdown context so any
	// still-running cron round fails fast instead of continuing against
	// LLM runtimes the daemon has already killed. fireCronTrigger derives
	// its context from this ctx and triggerViaGoalLoop fans it into an
	// in-flight round; post-bound Triggers are refused outright. Cancel on
	// the clean-drain path too, and unconditionally (even without a cron
	// scheduler — every production constructor and NewManagerWithStores
	// reach this): StopAll means the daemon is going down and no further
	// round can complete meaningfully.
	if m != nil {
		m.ShutdownContext() // lazily create before cancelling
		m.shutdownCancel()
	}
	if m != nil && m.logger != nil {
		m.logger.Info("employee manager stopped")
	}
}

// RegisterPreExecCheckers builds a PreExecChecker (wrapped via
// NewPreExecAdapter) for each employee with a constitution and registers
// it with the given PermissionChecker. This is the wiring point that makes
// Checkpoint 1 fire on the active permission-check path (Gap A).
//
// Call this after StartAll has primed the constitution cache. Safe to call
// multiple times (each call replaces the registration). Employees without a
// constitution are skipped (they have no constraints to enforce).
//
// opts are forwarded to every NewPreExecChecker built here, so daemon
// wiring can pin per-deployment gate options (e.g.
// WithUnapprovedCallerAllowedTools) without changing this method's call
// sites — existing callers pass nothing and keep today's behavior.
func (m *Manager) RegisterPreExecCheckers(pc *security.PermissionChecker, opts ...PreExecOption) {
	if pc == nil {
		return
	}
	m.mu.RLock()
	snapshot := make(map[string]Constitution, len(m.constitutions))
	maps.Copy(snapshot, m.constitutions)
	m.mu.RUnlock()
	m.mu.RLock()
	audit := m.auditStore
	m.mu.RUnlock()
	for id, c := range snapshot {
		constCopy := c
		checker := NewPreExecChecker(id, &constCopy, opts...)
		// Arm the finding-persistence seam (2026-11-10, caller-authz
		// integration): without this the voice.unapproved_action audit
		// row is a nil-seam no-op on a stock daemon (deny itself
		// unaffected). Nil manager audit store leaves the checker's
		// seam nil, matching pre-wiring behavior.
		if audit != nil {
			checker.SetAuditStore(audit)
		}
		pc.SetPreExecChecker(id, NewPreExecAdapter(checker))
	}
	m.logger.Info("registered pre-exec checkers with permission checker",
		"employee_count", len(snapshot))
}

// primeCache loads every persisted constitution into the in-memory map.
// Called during StartAll and after SetConstitutionStore. Idempotent.
func (m *Manager) primeCache(ctx context.Context) error {
	if m.constitutionStore == nil {
		return nil
	}
	// No "list all" SQL on ConstitutionStore; instead, iterate bot
	// definitions (the canonical employee list) and load each one's
	// constitution. Skip bots without a constitution — they'll fail
	// loudly when accessed via Get/Review.
	if m.botManager == nil {
		return nil
	}
	bots, err := m.botManager.ListBots(ctx)
	if err != nil {
		return fmt.Errorf("list bots for cache prime: %w", err)
	}
	loaded := 0
	for _, b := range bots {
		c, err := m.constitutionStore.Get(ctx, b.ID)
		if err != nil {
			if errors.Is(err, ErrConstitutionRequired) {
				// Legacy bot without a constitution — skip silently
				// during prime; Get/Review will surface the error when
				// an operator actually asks for this employee.
				continue
			}
			m.logger.Warn("employee cache prime: failed to load constitution",
				"employee_id", b.ID, "error", err)
			continue
		}
		m.mu.Lock()
		m.constitutions[b.ID] = c
		m.mu.Unlock()
		loaded++
	}
	m.logger.Info("employee constitution cache primed", "loaded", loaded, "total_bots", len(bots))
	return nil
}

// cachedConstitution returns the constitution for employeeID from the
// in-memory cache, or (zero, false) when not cached. Caller must hold no
// lock on m.
func (m *Manager) cachedConstitution(employeeID string) (Constitution, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c, ok := m.constitutions[employeeID]
	return c, ok
}

// setCachedConstitution stores a constitution in the cache.
func (m *Manager) setCachedConstitution(employeeID string, c Constitution) {
	m.mu.Lock()
	m.constitutions[employeeID] = c
	m.mu.Unlock()
}

// clearCachedConstitution removes a constitution from the cache.
func (m *Manager) clearCachedConstitution(employeeID string) {
	m.mu.Lock()
	delete(m.constitutions, employeeID)
	delete(m.driftScores, employeeID)
	m.mu.Unlock()
}

// --------------------------------------------------------------------------
// Manager: lifecycle methods
// --------------------------------------------------------------------------

// ListEmployees lists all employees, optionally filtered by status string.
// Empty filter returns all employees. Each Employee includes its
// Constitution (loaded from the cache or the store). Plain bots without a
// constitution are not returned — a bot is only an employee once it has
// been hired with a real constitution.
//
// When the Manager has no bot backend (e.g. bots.enabled=false), returns an
// empty slice and nil error — the Manager is a valid no-op in that state.
func (m *Manager) ListEmployees(ctx context.Context, statusFilter string) ([]Employee, error) {
	if m.botManager == nil {
		return []Employee{}, nil
	}
	bots, err := m.botManager.ListBots(ctx)
	if err != nil {
		return nil, fmt.Errorf("list bots: %w", err)
	}
	employees := make([]Employee, 0, len(bots))
	for _, b := range bots {
		// Status filter — check bot state via botManager.
		if statusFilter != "" {
			state, err := m.botManager.GetBotStatus(ctx, b.ID)
			if err != nil {
				m.logger.Debug("skip employee in list: status lookup failed",
					"employee_id", b.ID, "error", err)
				continue
			}
			if string(FromBotStatus(state.Status)) != statusFilter {
				continue
			}
		}
		emp := Employee{BotDefinition: b}
		if c, ok := m.cachedConstitution(b.ID); ok {
			emp.Constitution = c
		} else if m.constitutionStore != nil {
			c, err := m.constitutionStore.Get(ctx, b.ID)
			if err == nil {
				emp.Constitution = c
				m.setCachedConstitution(b.ID, c)
			} else if !errors.Is(err, ErrConstitutionRequired) {
				m.logger.Warn("list employees: constitution load failed",
					"employee_id", b.ID, "error", err)
			}
		}
		// A bot without a constitution is a plain bot, not an employee.
		// ListEmployees lists employees only — skip such rows so callers
		// don't need a HasConstitution() workaround downstream.
		if !emp.HasConstitution() {
			continue
		}
		employees = append(employees, emp)
	}
	return employees, nil
}

// GetEmployee retrieves a single employee by ID, including constitution
// and cached drift score.
//
// When the Manager has no bot backend, returns (nil, nil) — the caller
// treats this as "not found" without needing special error handling.
func (m *Manager) GetEmployee(ctx context.Context, id string) (*Employee, error) {
	if m.botManager == nil {
		return nil, nil //nolint:nilnil // documented contract: no bot backend means caller treats nil as "not found" without special error handling
	}
	b, err := m.botManager.GetBot(ctx, id)
	if err != nil {
		return nil, ErrEmployeeNotFound
	}
	emp := &Employee{BotDefinition: *b}
	if c, ok := m.cachedConstitution(id); ok {
		emp.Constitution = c
	} else if m.constitutionStore != nil {
		c, err := m.constitutionStore.Get(ctx, id)
		if err == nil {
			emp.Constitution = c
			m.setCachedConstitution(id, c)
		} else if !errors.Is(err, ErrConstitutionRequired) {
			m.logger.Warn("get employee: constitution load failed",
				"employee_id", id, "error", err)
		}
	}
	return emp, nil
}

// Hire validates the request's constitution and creates a new employee.
// Corresponds to spec: "agents.create validates the constitution (delegates
// to Manager.Hire)". The constitution map is decoded into a Constitution
// struct, validated, then persisted via the ConstitutionStore. The
// underlying bot.BotDefinition is created via botManager.CreateBot.
//
// Persistence contract (bughunt 2026-10-25): no bot row is written until the
// constitution passes every validation step, and every step that runs AFTER
// the bot-definition insert is transactional in spirit: if it fails, Hire
// rolls back the bot definition (and any bot state row) so the id is free
// again and a corrected re-hire cannot be blocked by
// "UNIQUE constraint failed: bot_definitions.id". Constitution validation
// failures are recorded as an audit finding + bus event only — the old H5
// "persist the invalid definition disabled" behaviour was itself the source
// of the orphan-row bug and is deliberately gone.
func (m *Manager) Hire(ctx context.Context, req HireRequest) (*Employee, error) {
	if m.botManager == nil {
		return nil, fmt.Errorf("hire: bot backend not configured (enable bots.enabled to manage employees)")
	}
	// Decode and validate the constitution. A missing or empty
	// constitution is rejected per spec line 222. No bot row is written
	// before this point.
	c, err := decodeConstitution(req.Constitution)
	if err != nil {
		m.recordConstitutionValidationError(ctx, req, err.Error(),
			"decode failed: "+err.Error())
		return nil, fmt.Errorf("hire: constitution: %w", err)
	}
	if err := c.Validate(req.ID); err != nil {
		m.recordConstitutionValidationError(ctx, req, err.Error(),
			"validation failed: "+err.Error())
		return nil, fmt.Errorf("hire: constitution validate: %w", err)
	}

	// Spec lines 597, 621: validate escalation references and detect
	// cycles. Spec line 596: validate tool references. These checks need
	// the full agent/tool registries, so they're performed here (after
	// the structural Validate) using sets injected by the daemon wiring.
	m.mu.RLock()
	knownAgents := m.knownAgentIDs
	knownTools := m.knownToolNames
	m.mu.RUnlock()

	// Always validate escalation references and detect cycles, even when
	// knownAgents is empty. The new employee's own self-references must be
	// checked regardless of how many other agents exist.
	if unknown, err := c.CheckEscalationReferences(knownAgents); err != nil {
		return nil, fmt.Errorf("hire: escalation references: %w (unknown IDs: %v)", err, unknown)
	}
	// Always build a graph — even with no known agents, the new employee's
	// self-references must be checked.
	graph := m.buildEscalationGraphForHire(req.ID, c, knownAgents)
	agentIDs := allAgentIDs(req.ID, knownAgents)
	if cycles, err := DetectEscalationCycles(graph, agentIDs); err != nil {
		return nil, fmt.Errorf("hire: cycle detection: %w", err)
	} else if len(cycles) > 0 {
		return nil, fmt.Errorf("hire: escalation cycle detected: %s", cycles[0].String())
	}

	if len(knownTools) > 0 {
		// The "*" wildcard is a semantic "forbid everything" token, not a
		// tool name: never report it as unknown (stripping it silently
		// re-armed the full toolset on a talk-only employee - live defect
		// 2026-11-09: a voice companion executed schedule_list mid-call).
		unknownAllowed, unknownForbidden := c.CheckToolReferences(knownTools, "*")
		if len(unknownAllowed) > 0 {
			m.logger.Warn("hire: constitution references unknown tools in tools_allowed; removing",
				"employee_id", req.ID, "tools", unknownAllowed)
			c.removeUnknownTools(unknownAllowed, true)
		}
		if len(unknownForbidden) > 0 {
			m.logger.Warn("hire: constitution references unknown tools in tools_forbidden; removing",
				"employee_id", req.ID, "tools", unknownForbidden)
			c.removeUnknownTools(unknownForbidden, false)
		}
	}

	// Provenance: a freshly-hired constitution is version 1, authored by
	// "user" (the only caller of Hire), approved now.
	if c.Version == 0 {
		c.Version = 1
	}
	if c.AuthoredBy == "" {
		c.AuthoredBy = "user"
	}
	if c.ApprovedAt.IsZero() {
		c.ApprovedAt = time.Now().UTC()
	}
	// Build the bot.BotDefinition. The bot layer owns persistence of the
	// runtime/trigger/tool fields; the constitution is persisted
	// separately by the ConstitutionStore.
	def := bot.BotDefinition{
		ID:            req.ID,
		Name:          req.Name,
		Description:   req.Description,
		Prompt:        req.Prompt,
		Model:         req.Model,
		Triggers:      req.Triggers,
		MemoryScope:   req.MemoryScope,
		Tools:         req.Tools,
		Enabled:       req.Enabled,
		ExecutorAgent: req.ExecutorAgent,
	}
	if err := m.botManager.CreateBot(ctx, def); err != nil {
		return nil, fmt.Errorf("hire: create bot: %w", err)
	}
	// Same-id re-hire (T-1/H6): a retired employee's fail-closed marker must
	// not leak onto the fresh bot — clearRetired's doc comment promises
	// exactly this, and without it every post-re-hire round is skipped as
	// "employee retired mid-flight" until daemon restart. Clear here, at
	// the hire-commit point (the CreateBot success boundary), NOT on the
	// rollback path: rollbackHiredBot re-marks via retireEmployee, so a
	// rolled-back hire correctly stays flagged until a REAL re-hire lands.
	m.clearRetired(req.ID)
	// From here on, every step that can fail must roll the bot rows back
	// (see rollbackHiredBot) so a partial hire never permanently burns the
	// id.
	// Standalone employee DBs keep a schema-only bot_definitions stub; the
	// new employee's ID must be mirrored in or every later goal/finding
	// insert for them fails FK validation.
	m.mirrorEmployeeIntoStandaloneDBs(ctx, req.ID)
	// Persist the constitution. If this fails we roll back the bot
	// creation so we don't end up with a constitutionless employee (which
	// would fail every subsequent Get/Review) or an orphan definition row.
	if m.constitutionStore != nil {
		if err := m.constitutionStore.Put(ctx, req.ID, c); err != nil {
			m.logger.Error("hire: persist constitution failed; rolling back bot",
				"employee_id", req.ID, "error", err)
			m.rollbackHiredBot(ctx, req.ID, err)
			return nil, fmt.Errorf("hire: persist constitution: %w", err)
		}
	}
	m.setCachedConstitution(req.ID, c)
	m.logger.Info("employee hired",
		"employee_id", req.ID, "tier", c.AutonomyTier.String())

	// Leaf 01: create any goals declared on the hire request. The employee
	// row (and constitution) exist by now, so CreateGoal can resolve the
	// tier for its source validation. Failures are collected and joined so
	// the caller sees every broken spec, not just the first. A failure here
	// rolls back the whole hire — the employee is not half-created.
	if len(req.Goals) > 0 {
		var goalErrs []error
		for i, spec := range req.Goals {
			spec.EmployeeID = req.ID
			if _, err := m.CreateGoal(ctx, spec); err != nil {
				goalErrs = append(goalErrs, fmt.Errorf("goal[%d] %q: %w", i, spec.Title, err))
			}
		}
		if err := errors.Join(goalErrs...); err != nil {
			m.logger.Error("hire: create goals failed; rolling back hire",
				"employee_id", req.ID, "error", err)
			m.rollbackHiredBot(ctx, req.ID, err)
			return nil, fmt.Errorf("hire: create goals: %w", err)
		}
	}

	// Issue #182: register the employee's GoalLoop NOW (daemon seam only;
	// nil seam = unchanged behavior). Without this, the loop exists only
	// after a restart and every driver round for a runtime-hired employee
	// fails closed on Trigger, disarming its goals. Best-effort: a wiring
	// failure WARNs and leaves the restart-needed posture — the hire
	// itself already committed and is never rolled back for it.
	m.registerGoalLoopBestEffort(ctx, req.ID)

	// A-MED-3 (owner ruling 2026-12-06): when the registration seam
	// REFUSED because a loop already exists (no-retire re-hire over a
	// live loop, or a boot pass racing the hire seam), the fresh loop
	// was never installed and the live loop would keep enforcing the
	// superseded pre-rehire constitution. Deliver the NEW hire's
	// constitution onto that loop — the same semantics the #227 amend
	// path implements (deliverConstitutionToLiveLoop). A fresh hire (no
	// live loop) is untouched: the registrar installed the loop with the
	// new constitution at construction. Retire-then-rehire is untouched
	// (Retire deletes the loop, so the rehire registers a fresh one).
	if loop := m.GetGoalLoop(req.ID); loop != nil {
		m.deliverHireConstitutionToLiveLoop(req.ID, &c)
	}

	return &Employee{BotDefinition: def, Constitution: c}, nil
}

// rollbackHiredBot removes every row Hire wrote for employeeID after a
// post-insert step failed. The retire sweep is the single cleanup — in the
// HARD-DELETE variant: a rolled-back hire was never a real employee, so
// unlike operator-facing Retire (soft-goal-retirement, M-11 Q3) its goal
// rows are deleted outright, leaving the id free so a corrected re-hire is
// not blocked by a UNIQUE violation. Best-effort, logged.
func (m *Manager) rollbackHiredBot(ctx context.Context, employeeID string, cause error) {
	// botManager is non-nil here — Hire's guard runs before any write.
	if err := m.retireEmployee(ctx, employeeID, true); err != nil {
		m.logger.Warn("hire rollback: retire failed; id may stay blocked",
			"employee_id", employeeID, "cause", cause, "error", err)
	} else {
		m.logger.Info("hire rollback: removed partial hire rows",
			"employee_id", employeeID, "cause", cause)
	}
}

// UpdateEmployee mutates an existing employee's non-constitution fields.
// Constitution changes must go through AmendConstitution.
func (m *Manager) UpdateEmployee(ctx context.Context, req UpdateRequest) (*Employee, error) {
	if m.botManager == nil {
		return nil, fmt.Errorf("update employee %q: bot backend not configured (enable bots.enabled to manage employees)", req.ID)
	}
	existing, err := m.botManager.GetBot(ctx, req.ID)
	if err != nil {
		return nil, ErrEmployeeNotFound
	}
	if req.Name != "" {
		existing.Name = req.Name
	}
	if req.Description != "" {
		existing.Description = req.Description
	}
	if req.Prompt != "" {
		existing.Prompt = req.Prompt
	}
	if req.Model != "" {
		existing.Model = req.Model
	}
	if req.Tools != nil {
		existing.Tools = req.Tools
	}
	if req.Enabled != nil {
		existing.Enabled = *req.Enabled
	}
	if err := m.botManager.UpdateBot(ctx, *existing); err != nil {
		return nil, fmt.Errorf("update bot: %w", err)
	}
	// Reuse GetEmployee to assemble the full wrapper (with constitution).
	return m.GetEmployee(ctx, req.ID)
}

// Retire stops and deletes an employee (spec: agents.delete). The bot
// definition + state (store.Delete), constitution, and the standalone-DB
// bot_definitions mirrors are hard-deleted; the employee's GOALS are
// SOFT-retired (M-11 Q3 default, leaf 05): rows survive with
// state='retired' + retired_at stamped so the audit trail is preserved.
// Audit findings are still swept explicitly (they are per-employee audit
// detail keyed by a deleted bot id). The employee_goals/employee_audit_findings
// FKs say ON DELETE CASCADE, but the cascade is inert on shared-DB wiring —
// the DELETE runs on the bot store's connection, which opens SQLite without
// the foreign_keys pragma — so those rows are handled explicitly here.
// Plans survive in the separate plans table.
func (m *Manager) Retire(ctx context.Context, id string) error {
	return m.retireEmployee(ctx, id, false)
}

// retireEmployee is the shared sweep. hardDeleteGoals=true is the
// hire-rollback path: a partial hire was never a real employee, so its
// rows must leave NO trace (the id stays free and the tables stay clean);
// the operator-facing Retire uses soft-retirement instead.
func (m *Manager) retireEmployee(ctx context.Context, id string, hardDeleteGoals bool) error {
	if m.botManager == nil {
		return fmt.Errorf("retire employee %q: bot backend not configured (enable bots.enabled to manage employees)", id)
	}
	// Delete bot (stops triggers if running via botManager.DeleteBot).
	// Mark retired BEFORE the delete: a trigger round that raced the
	// retirement and already holds the invoke mutex executes against a
	// deleted bot — the isRetired check in triggerViaGoalLoop makes that
	// round fail CLOSED instead of reporting success (bughunt M15).
	m.markRetired(id)
	// A6-8 (issue #191): cancel the employee's manager-owned round context
	// so a deferred goal round that was scheduled but has not started (or
	// is running) observes the per-employee cancellation. The delete-fail
	// rollback below is safe: cancelRoundContext drops the map entry, so
	// the next RoundContext lazily creates a fresh live child.
	m.cancelRoundContext(id)
	if err := m.botManager.DeleteBot(ctx, id); err != nil {
		m.clearRetired(id)
		return fmt.Errorf("retire: delete bot: %w", err)
	}
	// Cascade clean: constitution, goals, findings, standalone mirrors,
	// caches. The FK cascades cannot be relied on (inert pragma, see doc
	// comment), so goals/findings get explicit handling here.
	if m.constitutionStore != nil {
		if err := m.constitutionStore.Delete(ctx, id); err != nil {
			m.logger.Warn("retire: constitution delete failed",
				"employee_id", id, "error", err)
		}
	}
	if m.goalStore != nil {
		if hardDeleteGoals {
			if _, err := m.goalStore.db.ExecContext(ctx,
				`DELETE FROM employee_goals WHERE employee_id = ?`, id); err != nil {
				m.logger.Warn("retire: goal delete failed",
					"employee_id", id, "error", err)
			}
		} else {
			// M-11 Q3: SOFT retirement — keep the rows, flip state + stamp
			// retired_at (already-retired rows keep their original stamp).
			if _, err := m.goalStore.db.ExecContext(ctx,
				`UPDATE employee_goals
                 SET state = ?, retired_at = ?
                 WHERE employee_id = ? AND state != ?`,
				GoalRetired.String(), time.Now().UTC().Format(time.RFC3339),
				id, GoalRetired.String()); err != nil {
				m.logger.Warn("retire: goal soft-retire failed",
					"employee_id", id, "error", err)
			}
		}
	}
	if m.auditStore != nil {
		if _, err := m.auditStore.db.ExecContext(ctx,
			`DELETE FROM employee_audit_findings WHERE employee_id = ?`, id); err != nil {
			m.logger.Warn("retire: audit findings delete failed",
				"employee_id", id, "error", err)
		}
	}
	// Drop the bot_definitions mirror rows Hire wrote into the standalone
	// employee DBs (no-op there when mirroring was never enabled).
	for _, db := range m.standaloneEmployeeDBs {
		if _, err := db.ExecContext(ctx,
			`DELETE FROM bot_definitions WHERE id = ?`, id); err != nil {
			m.logger.Warn("retire: standalone mirror delete failed",
				"employee_id", id, "error", err)
		}
	}
	m.clearCachedConstitution(id)

	// Prune per-employee maps to prevent unbounded growth on retire.
	// Drain-before-delete (bughunt): the mutex is REMOVED under the map
	// guard, then Lock+Unlock'd once OUTSIDE the guard so an in-flight
	// parked-resume callback holding it (0d62dadb serialization) can
	// finish before the mutex is dropped. The drain happens off-guard so a
	// minutes-long goal round never blocks other employees' lazy mutex
	// creation (no long waits under the map guard). M15: the drain is now
	// BOUNDED (drainInvokeMutexBounded) — a minutes-long LLM round no
	// longer blocks the retiring RPC for its whole duration. The round
	// keeps the retired mutex either way: when the bound expires it
	// finishes on the drained mutex and fails closed against the deleted
	// bot via the isRetired check in triggerViaGoalLoop; a same-id re-hire
	// after the delete lazily creates a FRESH mutex (the documented
	// re-hire shape is unchanged).
	m.invokeMuMapGuard.Lock()
	retiredMu := m.invokeMuMap[id]
	delete(m.invokeMuMap, id)
	m.invokeMuMapGuard.Unlock()
	if retiredMu != nil {
		m.drainInvokeMutexBounded(retiredMu, id)
	}

	m.goalLoopsMu.Lock()
	delete(m.goalLoops, id)
	m.goalLoopsMu.Unlock()

	// assessmentSems shares invokeMuMapGuard.
	m.invokeMuMapGuard.Lock()
	delete(m.assessmentSems, id)
	m.invokeMuMapGuard.Unlock()

	m.logger.Info("employee retired", "employee_id", id)
	return nil
}

// Pause is the operator-initiated pause path. Also used by the enforcement
// engine when auto-pausing on critical findings. Idempotent. Publishes an
// employee.paused bus event when a BusPublisher is wired (spec line 383).
func (m *Manager) Pause(ctx context.Context, id string) error {
	return m.pauseWithSource(ctx, id, "", "operator")
}

// pauseWithSource pauses the employee and publishes a bus event with the
// given source and reason. source is "operator" or "auto_pause". reason
// is a human-readable explanation (may be empty for operator pauses).
// The bus publisher is snapshotted under a read lock and called outside
// the lock (per CLAUDE.md mutex-scope rule — publishing may do I/O).
func (m *Manager) pauseWithSource(ctx context.Context, id, reason, source string) error {
	if m.botManager == nil {
		return fmt.Errorf("pause employee %q: bot backend not configured (enable bots.enabled to manage employees)", id)
	}
	if err := m.botManager.PauseBot(ctx, id); err != nil {
		return err
	}
	// Snapshot publisher under read lock, publish outside lock.
	m.mu.RLock()
	pub := m.busPublisher
	m.mu.RUnlock()
	if pub != nil {
		if reason == "" {
			reason = "operator pause"
		}
		pub.PublishEmployeePaused(id, reason, source)
		m.logger.Info("employee paused", "employee_id", id, "source", source, "reason", reason)
	}
	return nil
}

// PauseWithReason pauses the employee with a specific reason and source.
// Used by the enforcement engine (source="auto_pause") and by the RPC
// handler (source="operator"). Idempotent. Publishes an employee.paused
// bus event when a BusPublisher is wired (spec line 383).
func (m *Manager) PauseWithReason(ctx context.Context, id, reason, source string) error {
	return m.pauseWithSource(ctx, id, reason, source)
}

// HandleCriticalFinding is the subscriber-side handler for
// employee.critical_finding bus events (E4). Called by the daemon wiring
// when the bus delivers a CriticalFindingEvent. Pauses the employee with
// source="auto_pause". Best-effort: errors are logged, not returned, so
// a failure to pause doesn't block the bus consumer goroutine.
func (m *Manager) HandleCriticalFinding(ctx context.Context, ev CriticalFindingEvent) {
	reason := "critical audit finding: " + ev.ViolatedRule
	if err := m.PauseWithReason(ctx, ev.EmployeeID, reason, "auto_pause"); err != nil {
		m.mu.RLock()
		logger := m.logger
		m.mu.RUnlock()
		if logger != nil {
			logger.Warn("critical finding: auto-pause failed",
				"employee_id", ev.EmployeeID,
				"finding_id", ev.FindingID,
				"error", err)
		}
	}
}

// recordConstitutionValidationError is the audit helper for Hire's
// constitution failures: writes an audit finding at SeverityCritical and
// emits a ConstitutionValidationError bus event. It no longer persists the
// bot definition (the old H5 "store the invalid employee disabled" path was
// the source of the orphan bot_definitions rows that blocked re-creation of
// the id — bughunt 2026-10-25): a failed hire writes ZERO bot rows.
// Best-effort: failures are logged but do not change the returned error from
// the caller (the validation error itself is the real error).
func (m *Manager) recordConstitutionValidationError(ctx context.Context, req HireRequest, validationError, summary string) {
	// Snapshot stores and publisher under read lock, operate outside lock.
	m.mu.RLock()
	auditStore := m.auditStore
	pub := m.busPublisher
	m.mu.RUnlock()

	// Write audit finding.
	if auditStore != nil {
		finding := AuditFinding{
			ID:           idpkg.Generate("audit_"),
			EmployeeID:   req.ID,
			Severity:     SeverityCritical,
			Checkpoint:   CheckpointPreExec,
			ViolatedRule: "constitution_validation_error",
			Evidence:     validationError,
			DetectedAt:   time.Now().UTC(),
		}
		if err := auditStore.Create(ctx, finding); err != nil {
			m.logger.Warn("hire: failed to write constitution validation audit finding",
				"employee_id", req.ID, "error", err)
		}
	}

	// Emit bus event.
	if pub != nil {
		pub.PublishConstitutionValidationError(req.ID, validationError, summary)
	}

	m.logger.Error("hire: constitution validation error",
		"employee_id", req.ID,
		"error", validationError)
}

// Resume is the only un-pause path (spec: "only un-pause path"). Employees
// cannot self-resume when auto_pause.require_operator_resume is true
// (the default).
func (m *Manager) Resume(ctx context.Context, id string) error {
	if m.botManager == nil {
		return fmt.Errorf("resume employee %q: bot backend not configured (enable bots.enabled to manage employees)", id)
	}
	return m.botManager.ResumeBot(ctx, id)
}

// Trigger programmatically invokes an employee. Used by the webhook handler,
// scheduler, and the agents.trigger RPC method.
//
// When a GoalLoop is registered for the employee (via RegisterGoalLoop),
// Trigger acquires a per-employee serialization mutex (spec line 614: two
// triggers fire simultaneously → queue rather than overlap) and delegates to
// loop.Decide. The Decide call runs the full ASSESS → PLAN → EXECUTE →
// REFLECT cycle (tier-dependent) and the returned TriggerResult reflects the
// actual outcome.
//
// When no GoalLoop is registered the employee has no constitution (boot
// registration skips un-constitutioned bots), so nothing can actually
// execute. Trigger then fails loudly with ErrEmployeeNoConstitution — the
// legacy path that fabricated a "triggered" TriggerResult without running
// anything is gone (usability remediation A: constitution required for
// triggers).
func (m *Manager) Trigger(ctx context.Context, id string, payload map[string]any) (*TriggerResult, error) {
	if m.botManager == nil {
		return nil, fmt.Errorf("trigger employee %q: bot backend not configured (enable bots.enabled to manage employees)", id)
	}
	// M17: refuse triggers once shutdown has passed StopAll's drain bound
	// — dispatching into a backend the daemon has already killed can only
	// fabricate failures. checkShutdown follows the exported ctx so a
	// caller cancelling their own ctx still takes the normal path.
	if ctx.Err() == nil && m.isShutdown() {
		return nil, fmt.Errorf("trigger employee %q: manager is shut down: %w", id, context.Canceled)
	}
	// Verify the employee exists and is not paused.
	def, err := m.botManager.GetBot(ctx, id)
	if err != nil {
		return nil, ErrEmployeeNotFound
	}
	if !def.Enabled {
		// Paused employees emit a "paused" outcome metric.
		m.emitMetric("employee.invocations", 1, map[string]string{
			"employee_id": id,
			"tier":        "",
			"outcome":     "paused",
		})
		return nil, errors.New("employee is paused")
	}

	// Telemetry helpers: tier tag is best-effort from the cached constitution.
	tierTag := ""
	if c, ok := m.cachedConstitution(id); ok {
		tierTag = c.AutonomyTier.String()
	}

	// GoalLoop path: when a loop is registered, record the reachability
	// heartbeat (Reachability() reflects employees whose loops actually
	// fire — in-memory, no I/O) and delegate to Decide under per-employee
	// serialization.
	loop := m.GetGoalLoop(id)
	if loop != nil {
		m.MarkSeen(id)
		return m.triggerViaGoalLoop(ctx, id, payload, tierTag, loop)
	}

	// Constitution-required gate (usability remediation A): no GoalLoop means
	// boot registration skipped this row (plain bot, no constitution) or
	// wiring refused the employee. Nothing can execute, so fail LOUDLY —
	// never fabricate a "triggered" receipt for an invocation that never ran.
	_, hasConst := m.cachedConstitution(id)
	if !hasConst {
		if emp, empErr := m.GetEmployee(ctx, id); empErr == nil && emp != nil && emp.HasConstitution() {
			hasConst = true
		}
	}
	m.emitMetric("employee.invocations", 1, map[string]string{
		"employee_id": id,
		"tier":        tierTag,
		"outcome":     "error",
	})
	if hasConst {
		// A constitution exists but no loop is wired (startup registration
		// refused or failed): still a dead trigger — surface it, don't fake
		// success.
		return nil, fmt.Errorf("trigger employee %q: no goal loop registered (check daemon startup logs for the registration refusal)", id)
	}
	return nil, fmt.Errorf("trigger employee %q: %w", id, ErrEmployeeNoConstitution)
}

// triggerViaGoalLoop is the GoalLoop-backed Trigger path. It acquires the
// per-employee serialization mutex (spec line 614), then calls loop.Decide.
// The mutex ensures that two concurrent Trigger calls for the same employee
// queue rather than overlap. All I/O (LLM calls, plan creation, bot
// execution) happens inside Decide — outside this method's own lock scope.
func (m *Manager) triggerViaGoalLoop(ctx context.Context, id string, payload map[string]any, tierTag string, loop *GoalLoop) (*TriggerResult, error) {
	// Build the TriggerEvent from the payload.
	source, _ := payload["source"].(string)
	if source == "" {
		source = "manual"
	}
	var payloadBytes []byte
	if payload != nil {
		if raw, err := json.Marshal(payload); err == nil {
			payloadBytes = raw
		}
	}
	ref, topic := triggerIdentity(payload, source)
	trigger := TriggerEvent{
		Source:     source,
		Topic:      topic,
		TriggerRef: ref,
		Payload:    payloadBytes,
		FiredAt:    time.Now().UTC(),
	}

	// A started round consumes the invocation cap. source "goal" is
	// already counted by the goal-round driver immediately before this
	// Trigger; recording it again would halve MaxInvocationsPerDay.
	// ErrEmployeeNoConstitution never reaches here (no loop registered).
	if source != "goal" {
		m.RecordGoalRound(id)
	}

	// Acquire per-employee serialization mutex (spec line 614). The mutex
	// is created lazily on first use. We hold it only across Decide — no
	// other I/O happens under this lock.
	invokeMu := m.acquireInvokeMutex(id)
	invokeMu.Lock()
	// Speak context (routing-funnel C4): the notify payload and the
	// execution-result session id are the standing chat session, not the
	// raw employee id. The goal conversation argument stays "goal-"+id.
	// Called here — the single round-entry site — so every round can
	// notify exactly once.
	loop.SetSpeakContext(EmployeeChatSessionID(id), "goal-"+id)
	// Execution-result tier is PER ROUND, stamped onto the PlanRef when
	// the round builds it (decideTier1 / planWithResultTopic), from this
	// trigger's source. bus_event stamps bot.result; every other source
	// stamps employee.result. SetResultTopic still resets the deprecated
	// loop flag so a later round cannot look sticky to flag readers.
	// Execute does not read that flag.
	loop.SetResultTopic(resultTopicForTrigger(source))
	// M15 fail-closed: a round that raced a retirement executed against a
	// deleted bot (its statusFn reads a deleted row). Skip the round
	// entirely — logged, reported as skipped, never retried.
	if m.isRetired(id) {
		invokeMu.Unlock()
		m.logger.Warn("trigger skipped: employee retired mid-flight — failing the raced round closed",
			"employee_id", id, "source", source)
		m.emitMetric("employee.invocations", 1, map[string]string{
			"employee_id": id,
			"tier":        tierTag,
			"outcome":     "skipped",
		})
		return &TriggerResult{
			InvocationID: idpkg.Generate("trig_"),
			StartedAt:    trigger.FiredAt,
			Status:       "skipped",
			SkipReason:   "employee retired mid-flight",
		}, nil
	}
	// M17: fan the manager shutdown context into the round so a round in
	// flight at shutdown observes cancellation and fails fast instead of
	// running to a dead backend. The caller's ctx still cancels the round;
	// shutdownCtx cancellation is ADDITIONAL.
	roundCtx, cancelRound := context.WithCancel(ctx)
	defer cancelRound()
	stopOnShutdown := func() {
		select {
		case <-m.ShutdownContext().Done():
			cancelRound()
		case <-roundCtx.Done():
		}
	}
	go stopOnShutdown()
	decideErr := loop.Decide(roundCtx, trigger)
	skip := loop.LastDecideSkip()
	invokeMu.Unlock()

	result := &TriggerResult{
		InvocationID: idpkg.Generate("trig_"),
		StartedAt:    trigger.FiredAt,
	}
	if decideErr != nil {
		result.Status = "error"
		m.emitMetric("employee.invocations", 1, map[string]string{
			"employee_id": id,
			"tier":        tierTag,
			"outcome":     "error",
		})
		m.emitBudgetMetric(ctx, id)
		return result, fmt.Errorf("goal-loop decide: %w", decideErr)
	}
	if skip != nil {
		// The round was short-circuited (e.g. MaxActivePlans cap) — a
		// skipped round is not a completed one. The skip reason propagates
		// so RPC/CLI consumers can surface it instead of silently no-op'ing
		// (goal-completion finding #3).
		result.Status = "skipped"
		result.SkipReason = skip.Reason
		m.emitMetric("employee.invocations", 1, map[string]string{
			"employee_id": id,
			"tier":        tierTag,
			"outcome":     "skipped",
		})
		m.emitBudgetMetric(ctx, id)
		return result, nil
	}
	// T-2/M9 post-Decide re-check: the M15 fail-closed check ran at round
	// ENTRY only, and Retire's invoke-mutex drain is BOUNDED — a round
	// already past the entry check when the retire lands keeps running on
	// the drained mutex and would otherwise execute against the deleted
	// bot and report "completed". Re-check after Decide, before anything
	// is published; fail the round closed with the same SkipReason shape.
	if m.isRetired(id) {
		result.Status = "skipped"
		result.SkipReason = "employee retired mid-flight"
		m.emitMetric("employee.invocations", 1, map[string]string{
			"employee_id": id,
			"tier":        tierTag,
			"outcome":     "skipped",
		})
		m.emitBudgetMetric(ctx, id)
		return result, nil
	}
	result.Status = "completed"
	m.emitMetric("employee.invocations", 1, map[string]string{
		"employee_id": id,
		"tier":        tierTag,
		"outcome":     "success",
	})
	m.emitBudgetMetric(ctx, id)
	return result, nil
}

// triggerIdentity is the round label the handler (or any Trigger caller)
// already has: an explicit trigger_ref wins, otherwise source plus topic.
func triggerIdentity(payload map[string]any, source string) (ref, topic string) {
	if payload != nil {
		if v, ok := payload["trigger_ref"].(string); ok {
			ref = v
		}
		if v, ok := payload["topic"].(string); ok {
			topic = v
		}
	}
	if ref != "" {
		return ref, topic
	}
	if source != "" && topic != "" {
		return source + ":" + topic, topic
	}
	if source != "" {
		return source, topic
	}
	return topic, topic
}

// bindRoundSpend points one loop's completion path at the manager's
// budget checker. A nil checker is a no-op; SetRoundBudgetChecker rebinds
// loops that were registered first.
func (m *Manager) bindRoundSpend(employeeID string, loop *GoalLoop) {
	if m == nil || loop == nil || employeeID == "" {
		return
	}
	m.mu.RLock()
	bc := m.roundBudget
	m.mu.RUnlock()
	if bc == nil {
		return
	}
	loop.SetSpendRecorder(func(tokens, cents int) {
		bc.RecordRoundSpend(employeeID, tokens, cents)
	})
}

// SteerEmployee delivers user steering to an employee's running goal-loop
// episode (leaf 04, contract C5). It acquires the SAME per-employee invoke
// mutex as triggerViaGoalLoop, so steering serializes against an in-flight
// round instead of interleaving with it; the queued steer trigger is then
// drained by the post-round hook below (or the pre-round Decide drain).
//
// Returns (queued, err): queued=false means the employee had no active
// episode (no parked episode, no active goal) and the steer was a no-op —
// steering a quiet employee is not an error. Employees without a
// registered GoalLoop are quiet by definition.
//
// Lock scope mirrors triggerViaGoalLoop: the mutex is held ONLY across
// loop.Steer / the steer-decide dispatch. Steer itself does no I/O under
// the manager mutex beyond its bounded goal lookup (mutexio rule).
func (m *Manager) SteerEmployee(ctx context.Context, id, content string) (bool, error) {
	loop := m.GetGoalLoop(id)
	if loop == nil {
		// No loop registered: nothing can be running for this employee
		// through the goal-loop path. Quiet no-op (contract C5).
		m.logger.Debug("steer ignored: employee has no goal loop", "employee_id", id)
		return false, nil
	}

	invokeMu := m.acquireInvokeMutex(id)
	invokeMu.Lock()
	// RG-5 (2026-11-27 regression wave), mirror of the trigger lane's M15
	// fail-closed entry check: the loop lookup above does NOT hold the
	// invoke mutex, so a retire that landed between the lookup and this
	// lock leaves the steer round mid-flight against a deleted bot.
	// Retire marks the marker BEFORE DeleteBot, so the marker is the
	// authoritative predicate — skip the steer closed (same shape as the
	// trigger lane: logged, "skipped", never an error; steering a retired
	// employee is not a caller failure).
	if m.isRetired(id) {
		invokeMu.Unlock()
		m.logger.Warn("steer skipped: employee retired mid-flight — failing the raced steer round closed",
			"employee_id", id, "source", "steer")
		m.emitMetric("employee.steers", 1, map[string]string{
			"employee_id": id,
			"outcome":     "skipped",
		})
		return false, nil
	}
	// Hold the invoke mutex ONLY across the Steer dispatch (same scope as
	// triggerViaGoalLoop's Decide call — no other I/O under this lock).
	queued, steerErr := loop.Steer(ctx, content)
	if !queued && steerErr == nil {
		// No active episode: nothing to do; release and report.
		invokeMu.Unlock()
		return false, nil
	}
	// A steer arrived while a round was NOT in flight (we hold the mutex)
	// but an episode exists (parked or goal-active): drain it immediately
	// by re-entering Decide with Source="steer". This is the resume
	// path — the trigger re-runs the episode and the assess prompt
	// carries the steering text.
	if trigger, ok := loop.drainPendingSteer(); ok {
		// Fail-closed re-check immediately BEFORE the re-entered Decide.
		// The trigger lane's twin re-check sits AFTER Decide because that
		// lane publishes the round result; here the manager's resume path
		// dispatches Decide itself (decideSteer), so the only effective
		// suppression point is before the dispatch — a retirement that
		// landed inside the Steer->drain window must not run a goal round
		// against the deleted bot at all. Same skip shape, no error (a
		// raced steer is not a caller failure).
		if m.isRetired(id) {
			invokeMu.Unlock()
			m.emitMetric("employee.steers", 1, map[string]string{
				"employee_id": id,
				"outcome":     "skipped",
			})
			return false, nil
		}
		// Speak context (routing-funnel C4): same round-entry setup as
		// triggerViaGoalLoop. The first argument is the standing chat
		// session id, not the raw employee id.
		loop.SetSpeakContext(EmployeeChatSessionID(id), "goal-"+id)
		loop.decideSteer(ctx, trigger, m.logger)
	}
	invokeMu.Unlock()

	if steerErr != nil {
		m.emitMetric("employee.invocations", 1, map[string]string{
			"employee_id": id,
			"tier":        "",
			"outcome":     "error",
		})
		return queued, fmt.Errorf("goal-loop steer: %w", steerErr)
	}
	m.emitMetric("employee.steers", 1, map[string]string{
		"employee_id": id,
	})
	return queued, nil
}

// emitBudgetMetric is a best-effort helper that emits the employee.budget.burn
// gauge from the bot manager's state. If the lookup fails, the gauge is
// skipped (do not emit a zero). Extracted to avoid duplication between the
// GoalLoop and legacy Trigger paths.
func (m *Manager) emitBudgetMetric(ctx context.Context, id string) {
	if m.botManager == nil {
		return
	}
	state, err := m.botManager.GetBotStatus(ctx, id)
	if err != nil || state == nil {
		return
	}
	m.emitMetric("employee.budget.burn", float64(state.TodayCostCents), map[string]string{
		"employee_id": id,
		"unit":        "cents",
	})
}

// AmendConstitution proposes a constitution amendment. The patch is checked
// against the existing constitution's AmendmentPolicy.FrozenFields; if any
// touched field is frozen, the amendment is rejected with ErrFrozenField.
//
// Per spec: amendments require approval. When the existing constitution's
// AmendmentPolicy.RequiresApproval is true (always true per the design
// invariant), the patch is routed via the existing Plan signoff workflow.
// This method returns the created Plan ID. When RequiresApproval is false
// (which the validator rejects, but defensively handled here) the patch is
// applied immediately.
//
// The `by` field identifies who is proposing. When `by` is not "user" and
// AmendmentPolicy.SelfProposeAllowed is false, the amendment is rejected.
func (m *Manager) AmendConstitution(ctx context.Context, req AmendRequest) (string, error) {
	if m.botManager == nil {
		return "", fmt.Errorf("amend employee %q: bot backend not configured (enable bots.enabled to manage employees)", req.EmployeeID)
	}
	existing, err := m.GetEmployee(ctx, req.EmployeeID)
	if err != nil {
		return "", err
	}
	if !existing.HasConstitution() {
		return "", ErrConstitutionRequired
	}
	// C1: Optimistic version lock. If the caller specifies ExpectedVersion
	// > 0, it must match the current constitution version. A mismatch means
	// the constitution was amended concurrently while this proposal was
	// in-flight (e.g. operator approved v2 while employee loaded v3).
	if req.ExpectedVersion > 0 && req.ExpectedVersion != existing.Constitution.Version {
		return "", fmt.Errorf("%w: expected %d, got %d",
			ErrVersionMismatch, req.ExpectedVersion, existing.Constitution.Version)
	}
	// Self-propose gate.
	if req.By != "" && req.By != "user" && !existing.Constitution.AmendmentPolicy.SelfProposeAllowed {
		return "", fmt.Errorf("amend: employee %q is not permitted to self-propose amendments", req.By)
	}
	// Frozen-fields check. Each key in req.Fields is matched against the
	// frozen list; the dotted form ("constraints.risk_ceiling") is also
	// honored.
	if violated := findFrozenViolation(req.Fields, existing.Constitution.AmendmentPolicy.FrozenFields); violated != "" {
		// Persist an info-level audit finding before returning the error
		// (spec: frozen-field rejection is auditable). Best-effort; if
		// the audit store is nil, skip silently.
		m.mu.RLock()
		auditStore := m.auditStore
		m.mu.RUnlock()
		if auditStore != nil {
			finding := AuditFinding{
				ID:           idpkg.Generate("audit_"),
				EmployeeID:   req.EmployeeID,
				Severity:     SeverityInfo,
				Checkpoint:   CheckpointPreExec,
				ViolatedRule: "frozen_field:" + violated,
				Evidence:     fmt.Sprintf("amendment attempted to modify frozen field %q", violated),
				DetectedAt:   time.Now().UTC(),
			}
			_ = auditStore.Create(context.Background(), finding)
		}
		return "", fmt.Errorf("%w: %s", ErrFrozenField, violated)
	}
	// Compute the patched constitution so we can validate it before
	// routing for signoff. We don't persist yet.
	patched, err := patchConstitution(existing.Constitution, req.Fields)
	if err != nil {
		return "", fmt.Errorf("amend: patch: %w", err)
	}
	if err := patched.Validate(req.EmployeeID); err != nil {
		return "", fmt.Errorf("amend: patched constitution invalid: %w", err)
	}

	// SECURITY FIX: Re-run escalation cycle detection on the patched constitution.
	// The original validation at hire time doesn't catch cycles introduced via
	// runtime amendments. Build a minimal graph with the patched escalates_to.
	// Note: This is a local check; full graph cycle detection requires
	// knowledge of all employees. For complete protection, the daemon should
	// re-run DetectEscalationCycles on the full graph before applying.
	if len(patched.EscalatesTo) > 0 {
		// Build minimal graph interface for local validation
		localGraph := singleAgentGraph{agentID: req.EmployeeID, escalatesTo: patched.EscalatesTo}
		cycles, err := DetectEscalationCycles(localGraph, []string{req.EmployeeID})
		if err != nil {
			return "", fmt.Errorf("amend: escalation cycle detected: %w", err)
		}
		if len(cycles) > 0 {
			return "", fmt.Errorf("amend: would create escalation cycle: %s", cycles[0].String())
		}
	}
	// Bump version + provenance.
	patched.Version = existing.Constitution.Version + 1
	if req.By != "" {
		patched.AuthoredBy = req.By
	}
	patched.ApprovedAt = time.Now().UTC()

	// Approval routing. The spec says amendments "require approval" via
	// the Plan signoff flow. The Plan workflow is owned by
	// internal/plan; integrating it here would require a circular
	// import (plan depends on agent which depends on employee). The
	// daemon-level wiring (wiring.go) injects a PlanCreator callback
	// to break the cycle. When no PlanCreator is wired, we apply the
	// amendment directly — this path is for tests and single-user
	// setups where Plan signoff isn't enabled.
	if m.planCreator != nil {
		planID, err := m.planCreator(ctx, req.EmployeeID, existing.Constitution, patched, req.Reason)
		if err != nil {
			return "", fmt.Errorf("amend: plan signoff: %w", err)
		}
		// Store the patched constitution as PENDING. Do NOT persist yet —
		// the constitution is only applied when the Plan is approved.
		m.mu.Lock()
		if m.pendingConstitutions == nil {
			m.pendingConstitutions = make(map[string]*pendingConstitution)
		}
		pc := &pendingConstitution{
			employeeID:   req.EmployeeID,
			constitution: &patched,
		}
		m.pendingConstitutions[planID] = pc
		m.mu.Unlock()
		m.logger.Info("constitution amendment pending plan approval",
			"employee_id", req.EmployeeID, "plan_id", planID,
			"old_version", existing.Constitution.Version,
			"new_version", patched.Version)
		return planID, nil
	}
	// No Plan workflow wired — apply directly.
	if m.constitutionStore != nil {
		if err := m.constitutionStore.Put(ctx, req.EmployeeID, patched); err != nil {
			return "", fmt.Errorf("amend: persist: %w", err)
		}
	}
	m.setCachedConstitution(req.EmployeeID, patched)
	// Issue #227 part 1: push the amended constitution onto the live
	// GoalLoop (if registered) so the next Decide round enforces it
	// without waiting for a daemon restart.
	m.deliverConstitutionToLiveLoop(req.EmployeeID, &patched)
	m.logger.Info("constitution amended (direct, no plan workflow)",
		"employee_id", req.EmployeeID,
		"old_version", existing.Constitution.Version,
		"new_version", patched.Version)
	return "", nil
}

// SetPlanCreator wires the Plan signoff integration. Nil clears the
// callback (amendments apply directly). The Manager methods consult this
// field under no lock — planCreator is write-once during daemon init and
// read-only afterwards, so the data race is benign; callers that need to
// mutate it after Start should use StopAll/SetPlanCreator/StartAll.
func (m *Manager) SetPlanCreator(fn PlanCreatorFunc) {
	if fn == nil {
		return
	}
	m.planCreator = fn
}

// SetPlanDisposer wires the Plan approval/rejection integration used by
// ApprovePlan/RejectPlan. Nil is ignored (the methods return a clear
// "not configured" error when unset). As with SetPlanCreator, this field
// is write-once during daemon init and read-only afterwards.
func (m *Manager) SetPlanDisposer(d PlanDisposer) {
	if d == nil {
		return
	}
	m.planDisposer = d
}

// SetPlanLookup wires the read-only plan accessor used by the
// approval-timeout sweeper. Nil is ignored.
func (m *Manager) SetPlanLookup(l PlanLookup) {
	if l == nil {
		return
	}
	m.planLookup = l
}

// SetPlanStateLookup wires the read-only plan-state accessor used by the
// approval-timeout sweeper to filter ActivePlanIDs entries to plans
// actually in pending_approval before auto-rejecting them. Nil is ignored
// (the sweeper then falls back to the legacy ActivePlanID-only behavior
// without a state filter).
func (m *Manager) SetPlanStateLookup(l PlanStateLookup) {
	if l == nil {
		return
	}
	m.planStateLookup = l
}

// SetPlanApprovedLister wires the read-only accessor that enumerates plans
// in the APPROVED signoff state. It enables StartApprovedPlanResumeSweep;
// nil is ignored (the sweep stays disabled and the plan.approved bus
// subscriber remains the only resume driver).
//
// Ordering contract (replaces the old "read under planApprovedSweepMu"
// claim, which was false — the setter took no lock): write-once at daemon
// init BEFORE StartApprovedPlanResumeSweep, read-only afterwards. The
// sweep goroutine snapshots the field under approvedResumeSweepMu at
// start and never re-reads it, so production's sequential wiring
// (SetPlanApprovedLister then StartApprovedPlanResumeSweep, see
// internal/daemon employee_resume_wiring.go) is race-free. Re-wiring after
// Start is NOT supported — the running sweep keeps the original lister.
func (m *Manager) SetPlanApprovedLister(l PlanApprovedLister) {
	if l == nil {
		return
	}
	m.planApprovedLister = l
}

// SetPlanTurnIDLookup wires the read-only accessor that loads the
// originating chat.submit turn id off a plan row (issue #172 turn-stamp
// gap). It arms ResumeApprovedPlan to carry the id onto the resumed
// PlanRef so the loop's turn-state edges carry the ORIGINAL turn id.
// Nil is ignored (typed-nil rule). Write-once at daemon init before
// StartApprovedPlanResumeSweep, read-only afterwards — same ordering
// contract as SetPlanApprovedLister. Unwired (or a plan without the
// turn_id column): the resume keeps the empty-identity edges.
func (m *Manager) SetPlanTurnIDLookup(l PlanTurnIDLookup) {
	if l == nil {
		return
	}
	m.planTurnIDLookup = l
}

// planTurnID loads the originating turn id for planID through the wired
// lookup. Unwired seam, lookup error, or unknown plan ⇒ "" (the resume
// degrades to the pre-fix empty-identity edges — never a panic, never a
// resume failure).
func (m *Manager) planTurnID(ctx context.Context, planID string) string {
	m.mu.RLock()
	lookup := m.planTurnIDLookup
	m.mu.RUnlock()
	if lookup == nil {
		return ""
	}
	turnID, ok, err := lookup.PlanTurnID(ctx, planID)
	if err != nil || !ok {
		return ""
	}
	return turnID
}

// DefaultApprovedPlanResumeSweepInterval is the reconciliation sweep's
// cadence when StartApprovedPlanResumeSweep is called with a non-positive
// interval.
const DefaultApprovedPlanResumeSweepInterval = time.Minute

// StartApprovedPlanResumeSweep launches the periodic reconciliation sweep
// that resumes approved-but-unexecuted plans (HIGH stranded-approval fix,
// tree 20261113-escalation-resume-and-hardening). Two stranding shapes are
// covered:
//
//   - Busy-at-approval: ResumeApprovedPlan's TryLock skip runs while the
//     employee's goal loop is mid-round. The skip never queues and the
//     false "next scheduled trigger resumes normal rounds" assumption is
//     wrong — nothing revisits an approved plan (decideTier2/3 only create
//     NEW plans and pending_approval->approved is pinned one-way), so the
//     sweep is the retry driver.
//   - Restart-between-approval-and-resume: the bus event that arms
//     ResumeApprovedPlan is in-memory (internal/daemon
//     employee_resume_wiring.go); a daemon restart between approval and
//     delivery loses it. Running the sweep at boot (immediate first pass,
//     then every interval) reconciles whatever the previous process left
//     behind.
//
// Safety: the once-per-process resumedPlans map (plus park.go's
// planResumed map) makes the sweep idempotent — a plan already executed by
// THIS process is an INFO skip, and a bus-delivered resume racing the sweep
// serializes on the per-employee invoke mutex. Post-restart resumes are
// safe because execution is a fresh ApproveAndExecute against the plan
// system's own state guards.
//
// The first pass runs immediately (covers the boot-restart shape), then
// every interval on ctx. interval <= 0 selects
// DefaultApprovedPlanResumeSweepInterval. A second Start on a running sweep
// is a no-op; StopApprovedPlanResumeSweep ends it (idempotent, joins the
// goroutine). A nil Manager or an unwired lister is a no-op: no lister
// means the bus subscriber is the only resume driver.
func (m *Manager) StartApprovedPlanResumeSweep(ctx context.Context, interval time.Duration) {
	if m == nil || m.planApprovedLister == nil {
		return
	}
	if interval <= 0 {
		interval = DefaultApprovedPlanResumeSweepInterval
	}
	m.approvedResumeSweepMu.Lock()
	if m.approvedResumeSweepCancel != nil {
		// Already running.
		m.approvedResumeSweepMu.Unlock()
		return
	}
	loopCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	m.approvedResumeSweepCancel = cancel
	m.approvedResumeSweepDone = done
	lister := m.planApprovedLister
	m.approvedResumeSweepMu.Unlock()

	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		m.sweepApprovedPlans(loopCtx, lister) // immediate first pass: boot coverage
		for {
			select {
			case <-loopCtx.Done():
				return
			case <-ticker.C:
				m.sweepApprovedPlans(loopCtx, lister)
			}
		}
	}()
	m.logger.Info("approved plan resume sweep started",
		"interval", interval)
}

// StopApprovedPlanResumeSweep ends the periodic approved-plan resume sweep
// and waits for the goroutine to exit. Idempotent; safe on a nil receiver
// or a sweep that never started.
func (m *Manager) StopApprovedPlanResumeSweep() {
	if m == nil {
		return
	}
	m.approvedResumeSweepMu.Lock()
	cancel := m.approvedResumeSweepCancel
	done := m.approvedResumeSweepDone
	m.approvedResumeSweepCancel = nil
	m.approvedResumeSweepDone = nil
	m.approvedResumeSweepMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

// sweepApprovedPlans runs one reconciliation pass: enumerate APPROVED plan
// IDs via the wired lister and attempt a resume for each. Errors are
// per-plan: one failure never blocks the rest. Deliberate skips inside
// ResumeApprovedPlan (already resumed, no owning goal, no live loop, busy
// loop) return nil and log their reason at INFO — the sweep's next tick
// retries the retryable ones (busy/no-live-loop) and the permanent ones
// (unknown plan) cost one INFO line per pass at most.
func (m *Manager) sweepApprovedPlans(ctx context.Context, lister PlanApprovedLister) {
	ids, err := lister.ApprovedPlanIDs(ctx)
	if err != nil {
		m.logger.Warn("approved plan resume sweep: list failed",
			"error", err)
		return
	}
	for _, planID := range ids {
		if ctx.Err() != nil {
			return
		}
		if err := m.ResumeApprovedPlan(ctx, planID, "approved-resume-sweep"); err != nil {
			// NOT retried by the next sweep pass: ResumeApprovedPlan
			// recorded planID in the once-map before executing, so every
			// later pass takes the already-resumed INFO skip within this
			// process. A daemon restart retries, because the plan stays
			// approved and the fresh process's once-map is empty.
			m.logger.Warn("approved plan resume sweep: resume failed — marked resumed for this process; a daemon restart retries since the plan stays approved",
				"plan_id", planID, "error", err)
		}
	}
}

// SetBotsDir overrides the directory Migrate scans for legacy
// ~/.meept/bots/*.json files. Empty restores the default (~/.meept/bots/).
// Nil-guarded via the empty-string check; passing "" explicitly clears
// the override, matching the "default path" behaviour.
func (m *Manager) SetBotsDir(dir string) {
	m.botsDir = dir
}

// SetMigratorLLM wires an optional small-model Chatter used by Migrate to
// propose richer constitutions from each legacy bot's prompt. When nil is
// passed (or this method is never called), Migrate uses the conservative
// synthesizeConservativeConstitution path unchanged. Nil-guarded per the
// typed-nil setter convention in CLAUDE.md.
func (m *Manager) SetMigratorLLM(c llm.Chatter) {
	if c == nil {
		return
	}
	m.mu.Lock()
	m.migratorLLM = c
	m.mu.Unlock()
}

// SetKnownAgentIDs sets the set of known agent IDs for hire-time validation
// (spec line 597, 621). When non-empty, Hire checks that every ID in the
// new employee's escalates_to is known and that no escalation cycle is
// introduced. Nil or empty map disables the check (useful for tests).
// Thread-safe: callers can invoke before or between Hire calls.
func (m *Manager) SetKnownAgentIDs(ids map[string]struct{}) {
	if len(ids) == 0 {
		return
	}
	m.mu.Lock()
	m.knownAgentIDs = ids
	m.mu.Unlock()
}

// SetKnownToolNames sets the set of known tool names for hire-time validation
// (spec line 596). When non-empty, Hire checks that every tool name in the
// new employee's tools_allowed and tools_forbidden is known. Unknown tools
// are logged and stripped (warning, not fatal). Nil or empty map disables
// the check.
func (m *Manager) SetKnownToolNames(names map[string]struct{}) {
	if len(names) == 0 {
		return
	}
	m.mu.Lock()
	m.knownToolNames = names
	m.mu.Unlock()
}

// buildEscalationGraphForHire constructs an EscalationGraph from the new
// employee's constitution plus existing employees' constitutions (from the
// in-memory cache). The new employee is included so self-referential and
// transitive cycles are caught before persistence.
func (m *Manager) buildEscalationGraphForHire(newID string, c Constitution, knownAgents map[string]struct{}) EscalationGraph {
	// Snapshot the cached constitutions under lock to build the graph.
	m.mu.RLock()
	cached := make(map[string]Constitution, len(m.constitutions)+1)
	maps.Copy(cached, m.constitutions)
	m.mu.RUnlock()

	// Add the new employee's constitution. A shallow copy is fine — we
	// only read EscalatesTo which is not mutated during this call.
	copied := c
	copied.EscalatesTo = append([]string(nil), c.EscalatesTo...)
	cached[newID] = copied

	// For known agent IDs without a cached constitution, add a leaf
	// entry (empty EscalatesTo) so they're recognised as valid nodes.
	for id := range knownAgents {
		if _, ok := cached[id]; !ok {
			cached[id] = Constitution{}
		}
	}
	return StaticEscalationGraph(cached)
}

// allAgentIDs returns a sorted slice of all agent IDs: the new employee
// plus every key in the known set. Used as the seed list for cycle
// detection.
func allAgentIDs(newID string, known map[string]struct{}) []string {
	out := make([]string, 0, len(known)+1)
	out = append(out, newID)
	for id := range known {
		if id != newID {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// --------------------------------------------------------------------------
// Manager: goals (Phase 5 stubs that delegate to GoalStore)
// --------------------------------------------------------------------------

// CreateGoal validates spec and persists a new goal via the goal store.
// It is the production ingestion seam behind agents.goals.create (RPC),
// POST /api/v1/agents/{id}/goals (HTTP), meept agents goal-create (CLI),
// and the goals array on HireRequest.
//
// Validation is two-stage: GoalSpec.Validate (structural) plus
// ValidateGoalSource (tier-sensitive, using the employee's cached or stored
// constitution). A missing constitution rejects tier-sensitive sources with
// a clear error; "user" and "trigger" sources pass without a constitution
// because ValidateGoalSource accepts them at every tier.
func (m *Manager) CreateGoal(ctx context.Context, spec GoalSpec) (*Goal, error) {
	if m.goalStore == nil {
		return nil, ErrNotImplemented
	}
	if err := spec.Validate(); err != nil {
		return nil, fmt.Errorf("create goal: %w", err)
	}

	// Tier-sensitive source check. Resolve the employee's tier from the
	// constitution cache, falling back to the store; when neither has one,
	// reject sources whose validity depends on the tier.
	source := GoalSource(spec.Source)
	if source == "" {
		source = SourceUser
	}
	c, ok := m.cachedConstitution(spec.EmployeeID)
	if !ok && m.constitutionStore != nil {
		if loaded, err := m.constitutionStore.Get(ctx, spec.EmployeeID); err == nil {
			c = loaded
			ok = true
		}
	}
	if !ok {
		if source == SourceSelfProposed || source == SourceAuditFinding {
			return nil, fmt.Errorf("create goal: no constitution for employee %q; source %q requires a known autonomy tier",
				spec.EmployeeID, source)
		}
	} else if err := ValidateGoalSource(source, c.AutonomyTier); err != nil {
		return nil, fmt.Errorf("create goal: %w", err)
	}

	g := spec.toGoal(time.Now().UTC())
	if err := m.goalStore.Create(ctx, g); err != nil {
		return nil, fmt.Errorf("create goal: %w", err)
	}
	return g, nil
}

// UpdateGoal persists changes to an existing goal (mandate, state,
// health) via the goal store. Nil-goalStore degrades to ErrNotImplemented
// (same posture as CreateGoal). The github-intake-factory tree's
// GoalCreator seam requires it for re-dispatch (leaf 02).
//
// C-P3 (leaf 05): this is the ONE allowHumanBypass=true call site in the
// repo. Every path through it is human-gated at the edge — the goal_update
// tool's resume action runs requireDirectHuman() before reaching here, and
// the intake re-dispatch is a human ticket event — so the bypass only
// legalizes blocked -> active at the store fence. All other writers go
// through the plain GoalStore.Update (grep: UpdateWithTransition has no
// other true caller).
//
// C28 (bughunt): the bypass fence alone could not stop a stale driver copy
// from legalizing blocked -> active and resurrecting a human-blocked goal
// (BlockGoal / OnRoundSettled writes ride this path). The store's C29
// revision CAS now pairs with it: the stale copy's write fails with
// ErrGoalRevisionConflict instead of landing, and the human block survives.
// The bypass use is NOT widened — only blocked -> active remains legal.
func (m *Manager) UpdateGoal(ctx context.Context, goal *Goal) error {
	if m.goalStore == nil {
		return ErrNotImplemented
	}
	if err := m.goalStore.UpdateWithTransition(ctx, goal, true); err != nil {
		return fmt.Errorf("update goal: %w", err)
	}
	return nil
}

// EnsureEmployeeRecord makes the employee's FK anchor exist so goals can
// be created for them: on the standalone-DB path it mirrors the ID into
// each employee DB's bot_definitions stub (the same row Hire writes).
// Idempotent (INSERT OR IGNORE). It does NOT hire, configure, or enable
// anything — a trigger-source goal factory (the [intake] block) routes
// work to a configured default_employee that may legitimately never have
// been hired; without this anchor every CreateGoal for that id fails the
// employee_goals FK. Best-effort: mirror failures are logged, not
// returned — the subsequent CreateGoal surfaces the FK failure with the
// same actionable message Hire's mirror logs.
func (m *Manager) EnsureEmployeeRecord(ctx context.Context, employeeID string) {
	m.mirrorEmployeeIntoStandaloneDBs(ctx, employeeID)
}

// ListGoals lists goals, optionally filtered by employee_id. Empty
// employeeID returns all goals across all employees.
func (m *Manager) ListGoals(ctx context.Context, employeeID string) ([]*Goal, error) {
	if m.goalStore == nil {
		return nil, ErrNotImplemented
	}
	active, err := m.goalStore.ListActive(ctx, employeeID)
	if err != nil {
		return nil, fmt.Errorf("list goals: %w", err)
	}
	goals := make([]*Goal, 0, len(active))
	goals = append(goals, active...)
	return goals, nil
}

// GetGoal retrieves a single goal by ID including its active plan + history.
func (m *Manager) GetGoal(ctx context.Context, id string) (*Goal, error) {
	if m.goalStore == nil {
		return nil, ErrNotImplemented
	}
	return m.goalStore.Get(ctx, id)
}

// SetGoalGate persists the completion gate on a goal. A nil gate clears it
// (legacy model-judgment completion), as does a config carrying neither a
// command nor an approval type. An approval gate (audit HITL-1,
// GateConfig.Type "approval") persists even with an empty command — its
// Type is the discriminator.
func (m *Manager) SetGoalGate(ctx context.Context, goalID string, gate *GateConfig) (*Goal, error) {
	if m.goalStore == nil {
		return nil, ErrNotImplemented
	}
	g, err := m.goalStore.Get(ctx, goalID)
	if err != nil {
		return nil, err
	}
	if gate != nil && gate.Command == "" && !gate.IsApproval() {
		gate = nil
	}
	g.Gate = gate
	if err := m.goalStore.Update(ctx, g); err != nil {
		return nil, fmt.Errorf("set goal gate: %w", err)
	}
	return g, nil
}

// SetGoalBudgetCap persists the per-goal USD cost cap (issue #290).
// Cap <= 0 clears the cap (the Goal field's own 0 = no-cap semantics). The
// goal's other fields are untouched (load-modify-write through the store's
// plain Update, same posture as SetGoalGate).
func (m *Manager) SetGoalBudgetCap(ctx context.Context, goalID string, capUSD float64) (*Goal, error) {
	if m.goalStore == nil {
		return nil, ErrNotImplemented
	}
	if capUSD < 0 {
		return nil, fmt.Errorf("set goal budget cap: cap must be >= 0, got %g", capUSD)
	}
	g, err := m.goalStore.Get(ctx, goalID)
	if err != nil {
		return nil, err
	}
	g.BudgetCapUSD = capUSD
	if err := m.goalStore.Update(ctx, g); err != nil {
		return nil, fmt.Errorf("set goal budget cap: %w", err)
	}
	return g, nil
}

// ---------------------------------------------------------------------------
// Human-approval goal gates (audit HITL-1)
// ---------------------------------------------------------------------------

// SetGoalGateParker installs the goal-gate checkpoint park seam on the
// manager: new goal loops receive the SAME park wrapper at registration
// (SetGoalGateParker is also applied to already-registered loops so a
// mid-life wiring lands), and the manager itself uses it for the
// approve_gate drain path. Nil is ignored (typed-nil guard).
func (m *Manager) SetGoalGateParker(parkFn goalGateParkFn) {
	if m == nil || parkFn == nil {
		return
	}
	m.mu.Lock()
	m.goalGatePark = parkFn
	m.mu.Unlock()

	m.goalLoopsMu.Lock()
	for _, loop := range m.goalLoops {
		if loop != nil {
			loop.SetGoalGateParker(parkFn)
		}
	}
	m.goalLoopsMu.Unlock()
	m.logger.Info("goal approval gate park seam wired on goal loops")
}

// ResumeGoalGateParked drains the parked goal-gate row for goalID (through
// the injected resume probe — agent.GateParker.ResumeByKey with the "goal"
// kind, delete-before-callback). Returns resumed=true when a row was
// drained. The loop re-entry itself rides the parker's resume callback
// (the daemon's goal-gate dispatch decodes the row there — at-most-once);
// this method is the coordination half that answers the approval RPC.
//
// C30 (bughunt): the drain runs under the employee's per-employee invoke
// mutex — the SAME serialization triggerViaGoalLoop/SteerEmployee hold
// across Decide. Without it, the resume's Reflect ran concurrently with a
// deferred round: counters double-advanced and a marker set by this
// approval (approvalGatePassedGoal) could pass an UNAPPROVED concurrent
// round. Deadlock-safe: the parker invokes the resume callback in its own
// goroutine (agent resumeByKey's wg-wrapped call), never while holding the
// invoke mutex itself, and this method holds no other lock across the
// drain.
func (m *Manager) ResumeGoalGateParked(ctx context.Context, employeeID, goalID string) (bool, error) {
	m.mu.Lock()
	resumeFn := m.goalGateResume
	m.mu.Unlock()
	if resumeFn == nil {
		return false, errGoalGateResumeUnwired
	}
	invokeMu := m.acquireInvokeMutex(employeeID)
	invokeMu.Lock()
	resumed := resumeFn(ctx, goalID)
	invokeMu.Unlock()
	if resumed {
		m.logger.Info("goal gate approved",
			"goal_id", goalID,
			"employee_id", employeeID,
		)
	}
	return resumed, nil
}

// GoalGateResumeFn is the daemon-injected drain probe (audit HITL-1):
// resolves one parked goal gate by goal id through
// agent.GateParker.ResumeByKey("goal", ...) and reports whether a row was
// drained. The decoded row's re-entry dispatch is the drain callback's
// job (resumeGoalGateFromDrain in daemon goal_gate_wiring.go).
type GoalGateResumeFn func(ctx context.Context, goalID string) bool

// SetGoalGateResumeFn installs the drain probe. Nil is ignored.
func (m *Manager) SetGoalGateResumeFn(fn GoalGateResumeFn) {
	if fn == nil {
		return
	}
	m.mu.Lock()
	m.goalGateResume = fn
	m.mu.Unlock()
}

// errGoalGateResumeUnwired is returned by ResumeGoalGateParked when no
// drain probe was wired (gate checkpointing absent): approval surfaces get
// a clear error instead of a silent false.
var errGoalGateResumeUnwired = errors.New("employee: goal gate resume probe not configured")

// AssessGoal records a health verdict on a goal (agents.goals.assess RPC,
// github-intake-factory leaf 05): the same Assess + persist the GoalLoop
// reflect path performs, exposed as an RPC so external drivers (the intake
// e2e suite, operators) can move a goal's health without a live LLM loop.
// health must be one of "healthy" | "at_risk" | "broken" | "unknown".
func (m *Manager) AssessGoal(ctx context.Context, goalID, health string) (*Goal, error) {
	if m.goalStore == nil {
		return nil, ErrNotImplemented
	}
	h, err := ParseGoalHealth(health)
	if err != nil {
		return nil, fmt.Errorf("assess goal: %w", err)
	}
	g, err := m.goalStore.Get(ctx, goalID)
	if err != nil {
		return nil, fmt.Errorf("assess goal: %w", err)
	}
	g.Assess(h, time.Now().UTC())
	if err := m.goalStore.Update(ctx, g); err != nil {
		return nil, fmt.Errorf("assess goal: persist: %w", err)
	}
	return g, nil
}

// ApprovePlan signs off on a pending plan for a goal, allowing the GoalLoop
// to proceed to the EXECUTE phase. The approval is routed through the
// injected PlanDisposer (backed by internal/plan.PlanManager in
// production). When the disposer is not wired, the method returns a clear
// "not configured" error instead of silently succeeding.
//
// On a successful approval, the Manager updates the goal's ActivePlanID
// (spec line 295: "Active plan ID recorded on the Goal") when the
// goalStore is available and goalID is non-empty.
//
// Approval does NOT execute the plan. Execution happens when one of the
// two resume drivers fires (Contract C1, tree
// docs/plans/20261113-escalation-resume-and-hardening):
//   - Manager.ResumeApprovedPlan, called by the daemon plan.approved bus
//     subscriber (leaf 02), resumes the approved plan on the owning
//     employee's GoalLoop once per process; and
//   - the parked-episode resume path (park.go "approve" phase via
//     GoalLoop.ResumeGoalEpisode) re-enters ApproveAndExecute for episodes
//     that were parked mid-approve on a provider wait.
//
// Both drivers share the once-per-process resume map, so a plan approved
// here is executed exactly once no matter which driver arrives first.
func (m *Manager) ApprovePlan(ctx context.Context, goalID, planID, callerID, reason string) error {
	if m.planDisposer == nil {
		return errors.New("employee: plan disposer not configured")
	}
	// The PlanDisposer's ApprovePlan signature requires sessionID and by.
	// The Manager does not have a session context here; pass empty
	// sessionID and "user" as the approver (the only valid caller of
	// this signoff path per the spec's "require_operator_resume"
	// invariant). The reason rides the audit line below (and the
	// disposer's own signoff row); it is no longer silently dropped.
	if err := m.planDisposer.ApprovePlan(ctx, planID, "", callerID); err != nil {
		return fmt.Errorf("approve plan %s: %w", planID, err)
	}
	// Record the active plan on the goal so the GoalLoop driver can
	// pick it up during its next tick.
	var employeeID string
	if m.goalStore != nil && goalID != "" {
		goal, err := m.goalStore.Get(ctx, goalID)
		if err != nil {
			// Don't fail the approval over a goal lookup miss; the
			// plan is already approved in the signoff system. Log
			// and move on — whichever resume driver fires next
			// (Manager.ResumeApprovedPlan via the daemon subscriber,
			// or the parked-episode resume) resolves the plan→goal
			// linkage from ActivePlanIDs at resume time.
			m.logger.Warn("approve plan: goal lookup failed; plan is approved but ActivePlanID not set",
				"goal_id", goalID, "plan_id", planID, "error", err)
			return nil
		}
		employeeID = goal.EmployeeID
		goal.SetActivePlan(planID)
		if err := m.goalStore.Update(ctx, goal); err != nil {
			m.logger.Warn("approve plan: goal update failed; plan is approved but ActivePlanID not persisted",
				"goal_id", goalID, "plan_id", planID, "error", err)
		}
	}
	// Apply pending constitution patch if this plan was a constitution amendment.
	// amendedDelivery carries the applied patch (and its employee) outside
	// the lock so the live-GoalLoop push below never runs under m.mu.
	var amendedEmployeeID string
	var amendedDelivery *Constitution
	m.mu.Lock()
	if pending, ok := m.pendingConstitutions[planID]; ok {
		// Apply the constitution patch to the store
		if m.constitutionStore != nil {
			if err := m.constitutionStore.Put(ctx, pending.employeeID, *pending.constitution); err != nil {
				m.mu.Unlock()
				m.logger.Error("approve plan: failed to apply constitution patch",
					"plan_id", planID, "employee_id", pending.employeeID, "error", err)
				// Don't fail the approval - the plan is already approved
				// in the signoff system. Just clear the pending entry.
			}
		}
		// Write the cache directly: setCachedConstitution re-locks m.mu,
		// and this block already holds it (non-reentrant RWMutex — the
		// amend-on-approval path deadlocked here before any test exercised
		// it; caught by the #227 part 1 signoff-delivery pin). Same pattern
		// as primeCache.
		m.constitutions[pending.employeeID] = *pending.constitution
		amendedEmployeeID = pending.employeeID
		amendedDelivery = pending.constitution
		delete(m.pendingConstitutions, planID)
		m.logger.Info("constitution patch applied on plan approval",
			"plan_id", planID, "employee_id", pending.employeeID,
			"version", pending.constitution.Version)
	} else {
		m.logger.Debug("no pending constitution patch for plan (not an amendment)",
			"plan_id", planID)
	}
	m.mu.Unlock()
	// Issue #227 part 1: push the amended constitution onto the employee's
	// live GoalLoop (if registered) so the next Decide round enforces the
	// approved version without waiting for a daemon restart.
	if amendedDelivery != nil {
		m.deliverConstitutionToLiveLoop(amendedEmployeeID, amendedDelivery)
	}

	// Structured audit line for the approve mutation (issue #148): the
	// unix RPC socket is owner-trusted by convention (no token auth —
	// see docs note in the escalation-resume tree master), so this handler
	// carries no auth middleware. What it DOES carry is a durable record
	// of WHO approved WHAT: the daemon log line plus an AuditFinding row
	// surfaced by `meept agents audit`, mirroring the tier-3 escalation
	// finding pattern (goal_loop.go). Both are best-effort — the plan is
	// already approved and must not be failed by audit-write trouble.
	m.logger.Info("plan approval recorded",
		"event", "agents.goals.approve",
		"goal_id", goalID,
		"plan_id", planID,
		"employee_id", employeeID,
		"approver", callerID,
		"reason", reason,
	)
	m.mu.RLock()
	auditStore := m.auditStore
	m.mu.RUnlock()
	// employee_id is NOT NULL (FK to bot_definitions): without a resolved
	// owning employee there is no finding to write — the log line above
	// already carries the approve.
	if auditStore != nil && employeeID != "" {
		finding := AuditFinding{
			ID:           idpkg.Generate("audit_"),
			EmployeeID:   employeeID,
			GoalID:       goalID,
			PlanID:       planID,
			Severity:     SeverityInfo,
			Checkpoint:   CheckpointPreExec,
			ViolatedRule: "plan_approved",
			Evidence: fmt.Sprintf("plan %s approved by %q for goal %s: %s",
				planID, callerID, goalID, reason),
			DetectedAt: time.Now().UTC(),
		}
		if err := auditStore.Create(ctx, finding); err != nil {
			m.logger.Warn("approve plan: audit finding write failed (non-fatal)",
				"plan_id", planID, "error", err)
		}
	}

	m.logger.Info("plan approved",
		"goal_id", goalID, "plan_id", planID)
	m.emitMetric("employee.plan.approvals", 1, map[string]string{
		"employee_id": "",
		"outcome":     "approved",
	})
	return nil
}

// ResumeApprovedPlan resumes execution of an APPROVED plan on the goal loop
// of the employee that owns the plan's goal (Contract C1,
// docs/plans/20261113-escalation-resume-and-hardening leaf 01). The daemon
// bus subscriber (leaf 02) calls it when a plan.approved event arrives; the
// parked-episode resume path records into the same once-map so the two
// resume drivers can never double-execute a plan (R5).
//
// Deliberate skips — unknown plan (no goal's ActivePlanIDs contains it),
// unknown goal owner, no live GoalLoop, loop busy mid-round, or the plan
// already resumed by this process — return nil and log the reason at INFO:
// the bus subscriber must not error-retry skips. Real failures (goal-store
// errors, ApproveAndExecute errors) are returned wrapped with %w.
//
// Resume is once-per-process per planID: resumedPlans records every planID
// that entered ApproveAndExecute, including via park.go's parked-episode
// "approve" phase. Entries are retained for the process lifetime — a plan
// only ever executes once.
func (m *Manager) ResumeApprovedPlan(ctx context.Context, planID, callerID string) error {
	// Once guard: a second resume for a plan this process already ran is
	// an INFO skip. Two memories feed it: m.resumedPlans (direct resumes
	// through this method) and the shared parked-episode resume map
	// (planResumed — park.go records plans ApproveAndExecute'd through
	// ResumeGoalEpisode). Together they make double execution impossible
	// across both resume drivers (R5).
	m.resumedPlansMu.Lock()
	_, alreadyResumed := m.resumedPlans[planID]
	m.resumedPlansMu.Unlock()
	if alreadyResumed || planResumed(planID) {
		m.logger.Info("resume plan: already resumed by this process — skipping",
			"plan_id", planID, "caller_id", callerID)
		return nil
	}

	// Resolve the owning goal via the authoritative plan→goal linkage (G2):
	// scan goals for ActivePlanIDs containment. internal/employee cannot
	// import internal/plan, so the goal store is the lookup source.
	if m.goalStore == nil {
		m.logger.Info("resume plan: no goal store configured — skipping",
			"plan_id", planID, "caller_id", callerID)
		return nil
	}
	goal, err := m.lookupGoalByPlanID(ctx, planID)
	if err != nil {
		return fmt.Errorf("resume plan %s: goal lookup: %w", planID, err)
	}
	if goal == nil {
		m.logger.Info("resume plan: no goal owns this plan — skipping",
			"plan_id", planID, "caller_id", callerID)
		return nil
	}

	// Resolve the live GoalLoop (same seam Trigger uses via
	// triggerViaGoalLoop). No registered loop means there is nothing to
	// resume on — an INFO skip, not an error. Not permanent: the
	// approved-plan resume sweep (StartApprovedPlanResumeSweep) retries on
	// every pass, so a loop registered after this skip is picked up.
	loop := m.GetGoalLoop(goal.EmployeeID)
	if loop == nil {
		m.logger.Info("resume plan: no live goal loop for employee — skipping (approved-resume sweep will retry)",
			"plan_id", planID, "employee_id", goal.EmployeeID,
			"caller_id", callerID)
		return nil
	}

	// Busy guard: the loop is mid-round when its per-employee serialization
	// mutex (the one triggerViaGoalLoop holds across Decide) is already
	// locked. TryLock NEVER blocks — C1 forbids queueing a resume behind a
	// running round. This skip is NOT terminal: the approved-plan resume
	// sweep retries on its next pass, so the resume lands after the round
	// completes. (The pre-sweep text claimed "next scheduled trigger
	// resumes normal rounds", which stranded the plan: a scheduled trigger
	// drives the goal round, not this plan's pending resume, and nothing
	// else revisits an approved plan — pending_approval->approved is
	// pinned one-way and decideTier2/3 only create NEW plans.)
	invokeMu := m.acquireInvokeMutex(goal.EmployeeID)
	if !invokeMu.TryLock() {
		m.logger.Info("resume plan: goal loop busy mid-round — skipping (approved-resume sweep will retry after the round settles)",
			"plan_id", planID, "employee_id", goal.EmployeeID,
			"caller_id", callerID)
		return nil
	}
	defer invokeMu.Unlock()

	m.logger.Info("resuming approved plan",
		"plan_id", planID, "employee_id", goal.EmployeeID,
		"goal_id", goal.ID, "caller_id", callerID)

	// Record the plan in the once-map BEFORE ApproveAndExecute so a
	// concurrent second resume cannot double-execute; I/O (the execution
	// itself) happens strictly outside both the resumedPlansMu and the
	// map check-and-set being atomic under the lock.
	m.resumedPlansMu.Lock()
	m.resumedPlans[planID] = struct{}{}
	m.resumedPlansMu.Unlock()

	// Execute through the loop's existing approve+execute entry point (the
	// same one the parked-episode resume uses). ApproverID is empty, which
	// CanExecutePlan treats as backward-compat authorized: the plan was
	// already approved through the signoff system before this resume fired.
	// Load the stamp persisted at round start before execute. ApproveAndExecute
	// loads again if the ref is still empty; it does not call SetResultTopic.
	// Issue #172 (turn-stamp gap): the plan row's originating chat.submit
	// turn id rides the PlanRef so the loop's Execute stamps the running/idle
	// turn-state edges with it. A sweep-resumed quick-plan task has NO live
	// registry edge (the parked turn completed long before this resume),
	// so the id stamped on the idle edge is the ONLY task→turn correlation
	// the chat handler's terminal relay can recover. A legacy row (no
	// turn_id column) keeps the empty-identity edges — byte-identical to
	// the pre-fix behavior, never a panic.
	planRef := loop.loadStampedResultTopic(ctx, PlanRef{ID: planID, TurnID: m.planTurnID(ctx, planID)})
	if _, _, err := loop.ApproveAndExecute(ctx, planRef); err != nil {
		return fmt.Errorf("resume plan %s: approve and execute: %w", planID, err)
	}
	return nil
}

// lookupGoalByPlanID finds the active goal whose ActivePlanIDs contains
// planID — the authoritative G2 plan→goal linkage (internal/employee cannot
// import internal/plan, so the goal store is the lookup source). Returns
// (nil, nil) when no goal owns the plan.
func (m *Manager) lookupGoalByPlanID(ctx context.Context, planID string) (*Goal, error) {
	active, err := m.goalStore.ListActive(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, g := range active {
		if slices.Contains(g.ActivePlanIDs, planID) {
			return g, nil
		}
	}
	// Retired/paused goals may still carry the plan linkage; scan the full
	// roster before concluding the plan is unknown.
	bots, err := m.botManager.ListBots(ctx)
	if err != nil {
		return nil, err
	}
	for _, b := range bots {
		goals, err := m.goalStore.ListByEmployee(ctx, b.ID)
		if err != nil {
			return nil, err
		}
		for _, g := range goals {
			if slices.Contains(g.ActivePlanIDs, planID) {
				return g, nil
			}
		}
	}
	return nil, nil //nolint:nilnil // "plan not referenced by any goal" is the documented empty result the caller renders as unknown-plan
}

// RejectPlan rejects a pending plan. A reason is required (spec CLI line
// 483). The rejection is routed through the injected PlanDisposer; when
// the disposer is not wired, the method returns a clear "not configured"
// error. The plan is removed from the goal's ActivePlanIDs so that
// MaxActivePlans accurately reflects remaining in-flight plans.
func (m *Manager) RejectPlan(ctx context.Context, goalID, planID, callerID, reason string) error {
	if m.planDisposer == nil {
		return errors.New("employee: plan disposer not configured")
	}
	if err := m.planDisposer.RejectPlan(ctx, planID, "", callerID, reason); err != nil {
		return fmt.Errorf("reject plan %s: %w", planID, err)
	}
	// Remove the rejected plan from the goal's ActivePlanIDs so the
	// MaxActivePlans cap reflects the actual in-flight count. Hold the
	// Goal's lock across read-modify-write to prevent concurrent writers
	// from clobbering.
	if m.goalStore != nil && goalID != "" {
		goal, err := m.goalStore.Get(ctx, goalID)
		if err != nil {
			m.logger.Warn("reject plan: goal lookup failed; plan rejected but ActivePlanIDs not updated",
				"goal_id", goalID, "plan_id", planID, "error", err)
		} else {
			goal.RemoveActivePlan(planID)
			updateErr := m.goalStore.Update(ctx, goal)
			if updateErr != nil {
				m.logger.Warn("reject plan: goal update failed; ActivePlanIDs not persisted",
					"goal_id", goalID, "plan_id", planID, "error", updateErr)
			}
		}
	}
	// Clear pending constitution patch if this plan was a constitution amendment.
	m.mu.Lock()
	if pending, ok := m.pendingConstitutions[planID]; ok {
		delete(m.pendingConstitutions, planID)
		m.logger.Info("constitution patch discarded on plan rejection",
			"plan_id", planID, "employee_id", pending.employeeID)
	}
	m.mu.Unlock()

	m.logger.Info("plan rejected",
		"goal_id", goalID, "plan_id", planID)
	m.emitMetric("employee.plan.approvals", 1, map[string]string{
		"employee_id": "",
		"outcome":     "rejected",
	})
	return nil
}

// --------------------------------------------------------------------------
// Manager: audit (Phase 5 delegates to AuditStore)
// --------------------------------------------------------------------------

// ListAuditFindings lists findings for an employee, optionally filtered by
// time window (Since) and severity.
func (m *Manager) ListAuditFindings(ctx context.Context, q AuditQuery) ([]AuditFinding, error) {
	if m.auditStore == nil {
		return nil, ErrNotImplemented
	}
	f := AuditListFilter{
		EmployeeID: q.EmployeeID,
		Severity:   q.Severity,
	}
	if q.Since > 0 {
		f.Since = time.Now().UTC().Add(-q.Since)
	}
	return m.auditStore.List(ctx, f)
}

// CountAuditFindings returns the exact number of findings matching the
// query, with no row cap. Same filter mapping as ListAuditFindings, so a
// windowed/severity-filtered count matches what a listing would return
// beyond List's default 100-row truncation (bughunt 2026-11-19 wave 4:
// the agents.roster findings_count column undercounted large fleets).
// The store read runs WITHOUT the manager map lock (no I/O under mutex).
func (m *Manager) CountAuditFindings(ctx context.Context, q AuditQuery) (int, error) {
	m.mu.RLock()
	store := m.auditStore
	m.mu.RUnlock()
	if store == nil {
		return 0, ErrNotImplemented
	}
	f := AuditListFilter{
		EmployeeID: q.EmployeeID,
		Severity:   q.Severity,
	}
	if q.Since > 0 {
		f.Since = time.Now().UTC().Add(-q.Since)
	}
	return store.Count(ctx, f)
}

// ResolveAuditFinding marks a finding resolved with a specific resolution
// ("false_positive", "acknowledged", "constitution_amended").
func (m *Manager) ResolveAuditFinding(ctx context.Context, findingID, resolution, note string) error {
	if m.auditStore == nil {
		return ErrNotImplemented
	}
	return m.auditStore.Resolve(ctx, findingID, resolution)
}

// DriftScore returns the last computed drift score for an employee, or 0
// when no score has been recorded. Read-only accessor over the same
// driftScores map Review reads (bughunt 2026-11-19 M11: the agents.roster
// row overlay needs the score without Review's full employee/status/
// findings/goals fan-out). The lock guards the map read only; no I/O runs
// under it.
func (m *Manager) DriftScore(id string) float64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.driftScores[id]
}

// setDriftScore records the last computed drift score for an employee
// (bughunt 2026-11-19 wave 4: runPeriodicAudit computed the score and
// emitted the metric but never stored it, so DriftScore/Review/roster
// read 0 forever). Last-computed semantics per the map comment: every
// successful audit overwrites the previous score, including a clean
// audit's 0. Retire's clearCachedConstitution deletes the entry. Pure
// map write under mu; no I/O runs under the lock. An empty id or a
// non-finite score is ignored rather than poisoning the map.
func (m *Manager) setDriftScore(id string, score float64) {
	if id == "" || math.IsNaN(score) || math.IsInf(score, 0) {
		return
	}
	m.mu.Lock()
	m.driftScores[id] = score
	m.mu.Unlock()
}

// Review returns the current state of an employee: definition, status,
// recent findings, drift score, and active goals. Used by Review RPC /
// HTTP / CLI endpoints.
func (m *Manager) Review(ctx context.Context, id string) (*Review, error) {
	emp, err := m.GetEmployee(ctx, id)
	if err != nil {
		return nil, err
	}
	if emp == nil {
		return nil, ErrEmployeeNotFound
	}
	r := &Review{Employee: *emp}
	if m.botManager != nil {
		if state, err := m.botManager.GetBotStatus(ctx, id); err == nil {
			r.Status = FromBotStatus(state.Status)
		}
	}
	m.mu.RLock()
	r.DriftScore = m.driftScores[id]
	m.mu.RUnlock()
	if m.auditStore != nil {
		findings, err := m.auditStore.List(ctx, AuditListFilter{
			EmployeeID: id, Limit: 10,
		})
		if err == nil {
			r.RecentFindings = findings
		}
	}
	if m.goalStore != nil {
		goals, err := m.goalStore.ListActive(ctx, id)
		if err == nil {
			r.ActiveGoals = append(r.ActiveGoals, goals...)
		}
	}
	return r, nil
}

// --------------------------------------------------------------------------
// Manager: migration
// --------------------------------------------------------------------------

// Migrate scans ~/.meept/bots/*.json (or the override set via SetBotsDir)
// and proposes a constitution for each legacy bot. Never refuses to
// migrate; vague prompts get a minimal conservative constitution flagged
// for human review (spec line 228: "It never refuses to migrate").
//
// When a migrator LLM is wired (SetMigratorLLM), Migrate attempts to derive
// a richer constitution (purpose, role, never rules, risk ceiling) from each
// bot's prompt via the small model. On any LLM error, unparseable response,
// or validation failure, it falls back to the conservative
// synthesizeConservativeConstitution path. The conservative path is
// preserved unchanged — it always succeeds.
//
// Every proposal has Confidence < 1.0 and NeedsReview = true so the
// operator knows the constitution was inferred rather than authored.
func (m *Manager) Migrate(ctx context.Context) ([]MigrationProposal, error) {
	dir := m.resolveBotsDir()
	// Missing or empty bots dir is not an error — return an empty slice.
	entries, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		// filepath.Glob only errors on bad glob patterns, never on missing dirs.
		return nil, fmt.Errorf("migrate: glob bots dir %q: %w", dir, err)
	}
	// Snapshot the migrator LLM under the read lock so the nil-check and
	// subsequent call are consistent even under concurrent SetMigratorLLM.
	// The LLM call itself happens outside the lock (CLAUDE.md mutex-scope
	// rule).
	m.mu.RLock()
	migratorLLM := m.migratorLLM
	m.mu.RUnlock()

	proposals := make([]MigrationProposal, 0, len(entries))
	for _, path := range entries {
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			m.logger.Warn("migrate: skip unreadable bot file",
				"path", path, "error", readErr)
			continue
		}
		var def bot.BotDefinition
		if jErr := json.Unmarshal(raw, &def); jErr != nil {
			m.logger.Warn("migrate: skip unparseable bot file",
				"path", path, "error", jErr)
			continue
		}
		if def.ID == "" {
			// Derive ID from the filename so ApplyMigration can find it.
			def.ID = strings.TrimSuffix(filepath.Base(path), ".json")
		}
		prop := m.buildMigrationProposalWithLLM(ctx, migratorLLM, def)
		proposals = append(proposals, prop)
	}
	m.logger.Info("migrate scan complete",
		"bots_dir", dir, "proposals", len(proposals),
		"llm_enabled", migratorLLM != nil)
	return proposals, nil
}

// ApplyMigration writes the proposed constitution for the given bot ID to
// disk and loads the resulting employee. Spec CLI line 477:
// "meept agents migrate --apply <id>".
//
// The bot definition is looked up via botStore when available (production
// path), else re-scanned from the bots directory. The constitution is
// synthesized using the same conservative defaults as Migrate. The bot
// definition is UPDATEd in place (not re-created) because legacy bots
// already exist in bot_definitions.
func (m *Manager) ApplyMigration(ctx context.Context, botID string) (*MigrationApplyResult, error) {
	def, err := m.lookupLegacyBot(ctx, botID)
	if err != nil {
		return nil, fmt.Errorf("apply migration: %w", err)
	}
	constitution := synthesizeConservativeConstitution(def)
	warnings := migrationReviewNotes(def)

	// Persist the bot definition. When the bot already exists in the
	// store this is an UPDATE; otherwise it's a CREATE so the
	// constitution has a valid foreign key to attach to.
	if m.botManager != nil {
		if existing, gErr := m.botManager.GetBot(ctx, def.ID); gErr == nil && existing != nil {
			// Bot exists — update in place (preserve triggers, tools).
			if uErr := m.botManager.UpdateBot(ctx, def); uErr != nil {
				return nil, fmt.Errorf("apply migration: update bot: %w", uErr)
			}
		} else {
			// Bot not yet in the store — create it.
			if cErr := m.botManager.CreateBot(ctx, def); cErr != nil {
				// CreateBot fails on duplicate ID; if that's the case,
				// fall through to persisting the constitution.
				m.logger.Debug("apply migration: create bot failed (may already exist)",
					"bot_id", def.ID, "error", cErr)
			}
		}
	}
	// Persist the constitution.
	if m.constitutionStore != nil {
		if pErr := m.constitutionStore.Put(ctx, def.ID, constitution); pErr != nil {
			return nil, fmt.Errorf("apply migration: persist constitution: %w", pErr)
		}
	}
	m.setCachedConstitution(def.ID, constitution)
	m.logger.Info("migration applied",
		"bot_id", def.ID, "tier", constitution.AutonomyTier.String())
	return &MigrationApplyResult{
		Applied:  true,
		Warnings: warnings,
	}, nil
}

// resolveBotsDir returns the bots directory to scan, defaulting to
// ~/.meept/bots/ when SetBotsDir was not called.
func (m *Manager) resolveBotsDir() string {
	if m.botsDir != "" {
		return m.botsDir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		// Fall back to a relative path; Migrate will log a warning for
		// the unreadable directory and return an empty slice.
		return ".meept/bots"
	}
	return filepath.Join(home, ".meept", "bots")
}

// lookupLegacyBot finds a bot definition by ID. It tries the bot store
// first (production path), then falls back to scanning the bots dir.
func (m *Manager) lookupLegacyBot(ctx context.Context, botID string) (bot.BotDefinition, error) {
	if m.botStore != nil {
		def, err := m.botStore.Get(ctx, botID)
		if err == nil && def != nil {
			return *def, nil
		}
		// Fall through to dir scan on miss.
	}
	dir := m.resolveBotsDir()
	// Try <dir>/<botID>.json directly first, then glob the dir.
	candidate := filepath.Join(dir, botID+".json")
	if raw, err := os.ReadFile(candidate); err == nil {
		var def bot.BotDefinition
		if jErr := json.Unmarshal(raw, &def); jErr == nil {
			if def.ID == "" {
				def.ID = botID
			}
			return def, nil
		}
	}
	entries, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	for _, path := range entries {
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			continue
		}
		var def bot.BotDefinition
		if jErr := json.Unmarshal(raw, &def); jErr != nil {
			continue
		}
		if def.ID == botID {
			return def, nil
		}
	}
	return bot.BotDefinition{}, fmt.Errorf("legacy bot %q not found in store or %s", botID, dir)
}

// buildMigrationProposalWithLLM attempts to derive a richer constitution
// from the bot's prompt using a small model. On any error, unparseable
// response, or validation failure, it falls back to the conservative
// synthesizeConservativeConstitution path. The conservative path always
// sets Purpose, so an empty Purpose serves as the "fallback occurred"
// sentinel (spec line 228: "It never refuses to migrate").
func (m *Manager) buildMigrationProposalWithLLM(
	ctx context.Context,
	chatter llm.Chatter,
	def bot.BotDefinition,
) MigrationProposal {
	if chatter != nil {
		constitution, notes, llmErr := m.synthesizeConstitutionWithLLM(ctx, chatter, def)
		if llmErr == nil && constitution.Purpose != "" {
			return MigrationProposal{
				BotID:       def.ID,
				BotName:     def.Name,
				Proposed:    constitution,
				Confidence:  0.7, // LLM-inferred: slightly higher than conservative
				NeedsReview: true,
				Warnings:    notes,
			}
		}
		// LLM path failed — log and fall through to conservative.
		if llmErr != nil {
			m.logger.Warn("migrate: LLM synthesis failed; falling back to conservative",
				"bot_id", def.ID, "error", llmErr)
		} else {
			m.logger.Warn("migrate: LLM synthesis returned empty purpose; falling back to conservative",
				"bot_id", def.ID)
		}
	}
	c := synthesizeConservativeConstitution(def)
	notes := migrationReviewNotes(def)
	if chatter != nil {
		notes = append(notes, "fallback to conservative defaults after LLM failure")
	}
	return MigrationProposal{
		BotID:       def.ID,
		BotName:     def.Name,
		Proposed:    c,
		Confidence:  0.5,
		NeedsReview: true,
		Warnings:    notes,
	}
}

// migrationReviewNotes lists what was inferred during conservative
// synthesis so the operator knows what to review before applying.
func migrationReviewNotes(def bot.BotDefinition) []string {
	notes := []string{
		"autonomy tier defaulted to tier_1_reactive (conservative)",
		"risk ceiling defaulted to low (conservative)",
		"constraints.inherited tools (no allowlist derived from prompt)",
	}
	if strings.TrimSpace(def.Description) == "" {
		notes = append(notes, "bot description was empty; purpose derived from name")
	}
	if strings.TrimSpace(def.Prompt) == "" {
		notes = append(notes, "bot prompt was empty; charter left blank")
	}
	if len(def.Triggers) == 0 {
		notes = append(notes, "no triggers declared; employee will be triggerless until configured")
	}
	return notes
}

// migrateLLMTimeout is the per-bot timeout for the LLM synthesis call.
// 30 seconds is generous for a small model single-shot completion.
const migrateLLMTimeout = 30 * time.Second

// llmConstitutionResponse is the strict JSON schema we ask the small model
// to return when synthesizing a constitution from a legacy bot prompt.
// Unknown fields are ignored by json.Unmarshal.
type llmConstitutionResponse struct {
	Purpose          string   `json:"purpose"`
	Role             string   `json:"role"`
	Never            []string `json:"never"`
	RiskCeiling      string   `json:"risk_ceiling"`
	ToolsAllowedHint []string `json:"tools_allowed_hint"`
}

// synthesizeConstitutionWithLLM attempts to derive a richer constitution
// from the bot's prompt using a small model. On any error, unparseable
// response, or validation failure, it falls back to
// synthesizeConservativeConstitution (returned as a non-nil error so the
// caller can log the fallback reason).
//
// The merge strategy is: start with conservative defaults, override the
// LLM-suggested fields IF they validate. We ALWAYS preserve:
//   - AutonomyTier: Tier1Reactive (never trust the LLM to upgrade tier)
//   - EscalatesTo: ["user"]
//   - AmendmentPolicy.FrozenFields
//   - AuthoredBy: "migrate-llm" (so operators can distinguish LLM-proposed
//     constitutions from pure conservative defaults)
//
// The returned []string is a list of review notes describing what the LLM
// suggested (so the operator can verify before applying).
func (m *Manager) synthesizeConstitutionWithLLM(
	ctx context.Context,
	chatter llm.Chatter,
	def bot.BotDefinition,
) (Constitution, []string, error) {
	// Start from conservative defaults — we only override the LLM-suggested
	// fields that validate. This guarantees the return value is always a
	// usable constitution even when the LLM returns partial garbage.
	base := synthesizeConservativeConstitution(def)
	base.AuthoredBy = "migrate-llm"
	notes := []string{"constitution synthesized via LLM"}

	// Build the LLM prompt.
	prompt := buildMigratorPrompt(def)

	// Bounded context for the LLM call.
	callCtx, cancel := context.WithTimeout(ctx, migrateLLMTimeout)
	defer cancel()

	resp, err := chatter.Chat(callCtx, []llm.ChatMessage{
		{Role: llm.RoleUser, Content: prompt},
	})
	if err != nil {
		return base, notes, fmt.Errorf("migrator LLM call: %w", err)
	}
	if resp == nil || strings.TrimSpace(resp.Content) == "" {
		return base, notes, errors.New("migrator LLM returned empty response")
	}

	// Extract JSON from the response. The LLM is instructed to return ONLY
	// JSON, but defensively strip any preamble before the first "{" and any
	// trailing text after the last "}".
	raw := extractJSON(resp.Content)
	var llmResp llmConstitutionResponse
	if jErr := json.Unmarshal([]byte(raw), &llmResp); jErr != nil {
		return base, notes, fmt.Errorf("migrator LLM unparseable response: %w", jErr)
	}

	// Override Purpose if the LLM provided a non-empty one.
	if p := strings.TrimSpace(llmResp.Purpose); p != "" {
		base.Purpose = p
		notes = append(notes, "purpose: LLM-derived from bot prompt")
	}

	// Override Role if the LLM provided a non-empty one.
	if r := strings.TrimSpace(llmResp.Role); r != "" {
		base.Role = r
		notes = append(notes, "role: LLM-derived from bot prompt")
	}

	// Override Never rules if the LLM provided a non-empty list. Always
	// ensure "execute financial transactions" is present (the conservative
	// default) unless the LLM explicitly omitted it for a financial bot
	// (we can't detect intent, so we just append if missing to be safe).
	if len(llmResp.Never) > 0 {
		merged := make([]string, 0, len(llmResp.Never)+1)
		hasFinancial := false
		for _, rule := range llmResp.Never {
			r := strings.TrimSpace(rule)
			if r == "" {
				continue
			}
			merged = append(merged, r)
			if strings.Contains(strings.ToLower(r), "financial") {
				hasFinancial = true
			}
		}
		if !hasFinancial {
			merged = append(merged, "execute financial transactions")
		}
		base.Constraints.Never = merged
		notes = append(notes, fmt.Sprintf("never rules: LLM suggested %d rule(s)", len(merged)))
	}

	// Override RiskCeiling if the LLM suggested a valid band. We only
	// accept safe, low, or medium — never high or critical from the
	// migrator path (conservative guardrail).
	if rc := strings.TrimSpace(llmResp.RiskCeiling); rc != "" {
		ceiling := RiskLevelCeiling(strings.ToLower(rc))
		switch ceiling {
		case RiskCeilingSafe, RiskCeilingLow, RiskCeilingMedium:
			base.Constraints.RiskCeiling = ceiling
			notes = append(notes, fmt.Sprintf("risk ceiling: LLM suggested %q", ceiling))
		default:
			notes = append(notes,
				fmt.Sprintf("risk ceiling: LLM suggested %q (rejected, not safe/low/medium)", rc))
		}
	}

	// Apply the tools_allowed hint under D4 (internal/groups/groups.go:40:
	// "intersection never widens the spec") — a non-empty hint intersects
	// with the base allowlist (Contract C3); an empty hint inherits base.
	if len(llmResp.ToolsAllowedHint) > 0 {
		cleaned := make([]string, 0, len(llmResp.ToolsAllowedHint))
		for _, t := range llmResp.ToolsAllowedHint {
			t = strings.TrimSpace(t)
			if t != "" {
				cleaned = append(cleaned, t)
			}
		}
		if len(cleaned) > 0 {
			if note := m.applyToolsAllowedHint(&base, cleaned); note != "" {
				notes = append(notes, note)
			}
		}
	}

	// Validate the merged constitution. If it fails, fall back to the
	// pure conservative path (never trust the LLM's output to be valid).
	if vErr := base.Validate(def.ID); vErr != nil {
		conservative := synthesizeConservativeConstitution(def)
		conservative.AuthoredBy = "migrate-llm"
		return conservative, notes, fmt.Errorf("migrator LLM constitution failed validation: %w", vErr)
	}

	return base, notes, nil
}

// applyToolsAllowedHint merges a cleaned (trimmed, non-empty) migration LLM
// tools_allowed hint into base's constraints and returns the review note
// (empty when there is nothing to note).
//
// D4 (internal/groups/groups.go:40, "intersection never widens the spec")
// plus the empty-allowlist semantics (constitution.go Tool gating doc;
// enforcement check 1b skips an empty allowlist = inherit-everything):
//   - a restricted (non-empty) base intersects with the hint. An EMPTY
//     INTERSECTION is NOT an assignment of empty — that would silently
//     widen the constitution past the restricted base list — so the
//     disjoint case keeps the RESTRICTED base list, drops the hint, and
//     Warn-logs both lists;
//   - an unrestricted (nil/empty) base inherits the hint in full (never
//     an empty assignment).
func (m *Manager) applyToolsAllowedHint(base *Constitution, cleaned []string) string {
	if allowed := base.Constraints.ToolsAllowed; len(allowed) > 0 {
		kept := intersectToolsAllowed(cleaned, allowed)
		if len(kept) == 0 {
			// Disjoint hint and base: keep the restricted base list;
			// the hint is dropped entirely (D4 — an empty result must
			// never replace a non-empty allowlist).
			m.logger.Warn("tools_allowed: LLM hint and base allowlist are disjoint; keeping the restricted base allowlist (hint dropped)",
				"hint_tools", cleaned, "base_tools", allowed)
			return fmt.Sprintf("tools_allowed: LLM hint %v is disjoint from base allowlist %v; base kept, hint dropped",
				cleaned, allowed)
		}
		dropped := len(cleaned) - len(kept)
		base.Constraints.ToolsAllowed = kept
		return fmt.Sprintf("tools_allowed: LLM hint intersected with base allowlist (%d kept, %d dropped)",
			len(kept), dropped)
	}
	base.Constraints.ToolsAllowed = cleaned
	return fmt.Sprintf("tools_allowed: LLM suggested %d tool(s)", len(cleaned))
}

// intersectToolsAllowed intersects a migration LLM's tools_allowed hint with
// the base constitution's allowlist (Contract C3). It mirrors the inline set
// logic of internal/groups/resolve.go resolveLayered (~10 lines, kept inline —
// internal/employee must not import internal/groups) and upholds the D4 rule
// (internal/groups/groups.go:40): intersection never widens the spec — the
// result is sorted and deduplicated.
func intersectToolsAllowed(hint, base []string) []string {
	allowed := make(map[string]struct{}, len(base))
	for _, t := range base {
		allowed[t] = struct{}{}
	}
	seen := make(map[string]struct{}, len(hint))
	out := make([]string, 0, len(hint))
	for _, t := range hint {
		if _, ok := allowed[t]; !ok {
			continue
		}
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// buildMigratorPrompt constructs the prompt sent to the small model to
// synthesize a constitution from a legacy bot definition.
func buildMigratorPrompt(def bot.BotDefinition) string {
	var b strings.Builder
	b.WriteString("You are migrating a legacy bot to a constitution-bound employee.\n")
	b.WriteString("Bot ID: " + def.ID + "\n")
	b.WriteString("Bot Name: " + def.Name + "\n")
	b.WriteString("Bot Description: " + def.Description + "\n")
	b.WriteString("Bot Prompt: " + def.Prompt + "\n\n")
	b.WriteString("Analyze this bot and return JSON with EXACTLY this shape:\n")
	b.WriteString("{\n")
	b.WriteString("  \"purpose\": \"<one-sentence purpose>\",\n")
	b.WriteString("  \"role\": \"<short role label, e.g. 'notification dispatcher'>\",\n")
	b.WriteString("  \"never\": [\"<rule 1>\", \"<rule 2>\"],\n")
	b.WriteString("  \"risk_ceiling\": \"safe\" | \"low\" | \"medium\",\n")
	b.WriteString("  \"tools_allowed_hint\": [\"tool1\", \"tool2\"]\n")
	b.WriteString("}\n\n")
	b.WriteString("Rules:\n")
	b.WriteString("- never[]: behaviors this bot should NEVER do based on its purpose. " +
		"Be conservative. Include \"execute financial transactions\" unless clearly financial.\n")
	b.WriteString("- risk_ceiling: default \"low\". Only raise to \"medium\" if the bot " +
		"clearly needs file writes or shell access.\n")
	b.WriteString("- tools_allowed_hint: optional. Suggest tool names that appear in the " +
		"prompt (e.g. \"web_fetch\", \"shell_execute\"). Leave empty if unclear.\n")
	b.WriteString("- Return ONLY the JSON, no preamble.\n")
	return b.String()
}

// extractJSON isolates the first JSON object in s by trimming any text
// before the first "{" and after the last "}". Returns s unchanged when no
// braces are present (the caller's json.Unmarshal will then surface the
// parse error).
func extractJSON(s string) string {
	first := strings.IndexByte(s, '{')
	last := strings.LastIndexByte(s, '}')
	if first < 0 || last < 0 || last < first {
		return s
	}
	return s[first : last+1]
}

// synthesizeConservativeConstitution builds the minimal conservative
// constitution mandated by spec line 627: tier_1_reactive,
// risk_ceiling: low, escalates_to: ["user"], never contains a sensible
// default. The charter copies the legacy prompt verbatim; the purpose is
// derived from the description (first sentence) or a fallback string.
//
// Usability remediation (B): the legacy bot's resource-envelope
// constraints (DailyBudgetCents, MaxInvocationsPerDay, MaxTokensPerTurn)
// are carried into the synthesized constitution so migrated/hired bots get
// LIVE budget/invocation enforcement through PreExecChecker (which reads
// constitution.Constraints via the store-backed BudgetChecker). Zero/absent
// values keep the DefaultConservativeConstitution defaults ("no limit").
// BotConstraints.MaxIterations and BotConstraints.Timeout have no field on
// ConstitutionalConstraints and stay on the definition — the goal-loop lane
// does not read them (contradiction note in the task report).
//
// This function never fails — it always returns a usable Constitution.
func synthesizeConservativeConstitution(def bot.BotDefinition) Constitution {
	purpose := derivePurpose(def)
	// C6: Delegate to DefaultConservativeConstitution for all defaults,
	// then override the migration-specific fields (Charter from bot
	// prompt, Role and AuthoredBy).
	c := DefaultConservativeConstitution(purpose)
	c.Role = "migrated legacy bot"
	c.Charter = def.Prompt
	c.AuthoredBy = "migrate"
	// Propagate the live-enforced subset of the bot's resource envelope.
	// A zero value means "the bot declared no limit" — leave the
	// conservative default (also zero) untouched rather than clobbering.
	if def.Constraints.DailyBudgetCents > 0 {
		c.Constraints.DailyBudgetCents = def.Constraints.DailyBudgetCents
	}
	if def.Constraints.MaxInvocationsPerDay > 0 {
		c.Constraints.MaxInvocationsPerDay = def.Constraints.MaxInvocationsPerDay
	}
	if def.Constraints.MaxTokensPerTurn > 0 {
		c.Constraints.MaxTokensPerTurn = def.Constraints.MaxTokensPerTurn
	}
	return c
}

// derivePurpose extracts the first sentence of the bot description, or
// falls back to a conservative identifier-based string.
func derivePurpose(def bot.BotDefinition) string {
	desc := strings.TrimSpace(def.Description)
	if desc == "" {
		return "migrated from legacy bot " + def.ID
	}
	// First sentence = up to the first period, question mark, or
	// exclamation mark, or the whole string if no terminator.
	for i, ch := range desc {
		if ch == '.' || ch == '!' || ch == '?' {
			return desc[:i+1]
		}
	}
	return desc
}

// --------------------------------------------------------------------------
// Helpers
// --------------------------------------------------------------------------

// decodeConstitution converts the raw map (from RPC/JSON input) into a
// typed Constitution. Empty or nil input is rejected — a constitution is
// required (spec line 222).
func decodeConstitution(raw map[string]any) (Constitution, error) {
	if len(raw) == 0 {
		return Constitution{}, ErrConstitutionRequired
	}
	// Marshal-then-unmarshal is the simplest way to honor the JSON tags
	// on Constitution (including AutonomyTier's MarshalJSON).
	data, err := json.Marshal(raw)
	if err != nil {
		return Constitution{}, fmt.Errorf("decode constitution: marshal: %w", err)
	}
	var c Constitution
	if err := json.Unmarshal(data, &c); err != nil {
		return Constitution{}, fmt.Errorf("decode constitution: unmarshal: %w", err)
	}
	return c, nil
}

// flattenJSON converts nested JSON to dotted paths.
// Example: {"constraints": {"never": []}} → {"constraints.never": []}
// This is used by findFrozenViolation to catch nested frozen-field violations.
func flattenJSON(src map[string]any) map[string]any {
	result := make(map[string]any)
	for k, v := range src {
		if nested, ok := v.(map[string]any); ok {
			maps.Copy(result, flattenJSONInner(k, nested))
		} else {
			result[k] = v
		}
	}
	return result
}

func flattenJSONInner(prefix string, src map[string]any) map[string]any {
	result := make(map[string]any)
	for k, v := range src {
		path := prefix + "." + k
		if nested, ok := v.(map[string]any); ok {
			maps.Copy(result, flattenJSONInner(path, nested))
		} else {
			result[path] = v
		}
	}
	return result
}

// findFrozenViolation returns the first key in patch that appears in the
// frozen list, or "" when none match. Both plain ("purpose") and dotted
// ("constraints.risk_ceiling") forms are honored. The patch is flattened
// before checking so nested objects like {"constraints": {...}} are caught.
func findFrozenViolation(patch map[string]any, frozen []string) string {
	if len(frozen) == 0 || len(patch) == 0 {
		return ""
	}
	// Flatten nested JSON to dotted paths before checking
	flattened := flattenJSON(patch)
	frozenSet := make(map[string]struct{}, len(frozen))
	for _, f := range frozen {
		frozenSet[strings.ToLower(strings.TrimSpace(f))] = struct{}{}
	}
	for k := range flattened {
		lk := strings.ToLower(strings.TrimSpace(k))
		if _, bad := frozenSet[lk]; bad {
			return k
		}
	}
	return ""
}

// patchConstitution applies a partial patch (map of field path → new value)
// to an existing Constitution and returns the new value. Field paths use
// the JSON field names ("purpose", "constraints.risk_ceiling", etc.).
// Unknown fields are ignored with no error — strict validation happens in
// Constitution.Validate after the patch.
func patchConstitution(existing Constitution, patch map[string]any) (Constitution, error) {
	if len(patch) == 0 {
		return existing, nil
	}
	// Round-trip through JSON to apply the patch generically.
	base, err := json.Marshal(existing)
	if err != nil {
		return existing, fmt.Errorf("marshal base: %w", err)
	}
	var baseMap map[string]any
	if err := json.Unmarshal(base, &baseMap); err != nil {
		return existing, fmt.Errorf("unmarshal base: %w", err)
	}
	// Apply top-level patches directly; "constraints.<x>" patches are
	// routed into the nested constraints map.
	for k, v := range patch {
		if sub, ok := strings.CutPrefix(k, "constraints."); ok {
			constraintsAny, ok := baseMap["constraints"]
			if !ok {
				constraintsAny = map[string]any{}
			}
			constraintsMap, ok := constraintsAny.(map[string]any)
			if !ok {
				return existing, fmt.Errorf("patch: constraints is %T, expected map", constraintsAny)
			}
			constraintsMap[sub] = v
			baseMap["constraints"] = constraintsMap
			continue
		}
		if sub, ok := strings.CutPrefix(k, "amendment_policy."); ok {
			apAny, ok := baseMap["amendment_policy"]
			if !ok {
				apAny = map[string]any{}
			}
			apMap, ok := apAny.(map[string]any)
			if !ok {
				return existing, fmt.Errorf("patch: amendment_policy is %T, expected map", apAny)
			}
			apMap[sub] = v
			baseMap["amendment_policy"] = apMap
			continue
		}
		baseMap[k] = v
	}
	merged, err := json.Marshal(baseMap)
	if err != nil {
		return existing, fmt.Errorf("marshal merged: %w", err)
	}
	var patched Constitution
	if err := json.Unmarshal(merged, &patched); err != nil {
		return existing, fmt.Errorf("unmarshal merged: %w", err)
	}
	return patched, nil
}

// NewManager constructs a new employee Manager wrapping the given bot.Manager.
//
// bm may be nil; the Manager is a valid no-op in that state. Read-only methods
// (ListEmployees, GetEmployee) return empty/nil results, and state-changing
// methods return a clear "bot backend not configured" error. Callers do not
// need to nil-check the Manager itself.
func NewManager(bm *bot.Manager) *Manager {
	m := &Manager{
		botManager:           bm,
		constitutions:        make(map[string]Constitution),
		pendingConstitutions: make(map[string]*pendingConstitution),
		resumedPlans:         make(map[string]struct{}),
		driftScores:          make(map[string]float64),
		goalLoops:            make(map[string]*GoalLoop),
		invokeMuMap:          make(map[string]*sync.Mutex),
		assessmentSems:       make(map[string]chan struct{}),
		logger:               slog.Default(),
	}
	// Install before StartAll. The gate constructs the bot manager
	// first, then this manager, then CreateBot, then bot StartAll.
	m.installCronScheduler(bm)
	return m
}
