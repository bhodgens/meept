package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/errcls"
	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/internal/queue"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/validator"
	"github.com/bhodgens/meept/pkg/models"
)

// ErrNoExecutionSlot is returned when the semaphore blocks a step from executing.
var ErrNoExecutionSlot = errors.New("no available execution slot")

// DefaultQuotaDeferralPolicy bounds quota-aware job deferral: a
// quota-classified job failure re-queues the job instead of failing it, at
// most MaxDeferrals times and within MaxTotalDeferral of the FIRST deferral;
// past either bound the job fails with a "quota-deferred exhausted" error.
// Defaults follow the quota-resilience max-wait shape (10 attempts, 6h) —
// an agnes 5h quota park fits inside one deferral window.
func DefaultQuotaDeferralPolicy() QuotaDeferralPolicy {
	return QuotaDeferralPolicy{
		MaxDeferrals:      10,
		MaxTotalDeferral:  6 * time.Hour,
		UnknownResetDelay: 5 * time.Minute,
	}
}

// QuotaDeferralPolicy configures quota-aware job deferral in
// TacticalScheduler.OnJobFailed. A policy with MaxDeferrals<=0 or
// MaxTotalDeferral<=0 disables deferral (legacy failure behavior).
type QuotaDeferralPolicy struct {
	// MaxDeferrals caps how many times one step may be quota-deferred.
	MaxDeferrals int
	// MaxTotalDeferral caps the wall-clock span from the step's first
	// deferral; a reset scheduled past the span fails the step instead.
	MaxTotalDeferral time.Duration
	// UnknownResetDelay is the requeue delay when the quota reset time is
	// unknown (ErrAllModelsQuotaBlocked carries no schedule).
	UnknownResetDelay time.Duration
}

// tacticalSeq provides a monotonically increasing sequence counter for handoff steps,
// replacing the old time.Now().UnixNano()%1000 pattern that produced predictable IDs.
var tacticalSeq atomic.Uint64

// quotaResetPatterns extracts RFC3339 timestamps from quota error text for
// the scheduler's reset-time recovery. QuotaResetError.Error() renders
// "resets_at=RFC3339"; the daemon's job-level quota stamp renders
// "... rate-limited until RFC3339. ..."; bus JSON frequently carries the
// same timestamps in `"resets_at":"RFC3339"` shape. QuotaResetError.ResetAt
// itself never survives the message-bus stringification, so this regex IS
// the recovery path for OnJobFailed (which receives only a string).
var quotaResetPatterns = regexp.MustCompile(
	`resets_at[=:]\s*"?(\d{4}-\d{2}-\d{2}T[^\s",}]+)"?` +
		`|rate-limited until (\d{4}-\d{2}-\d{2}T[^\s",}]+)` +
		`|"resets_at"\s*:\s*"(\d{4}-\d{2}-\d{2}T[^"]+)"`)

// StepJobPayload is the payload stored in a queue job for a task step.
type StepJobPayload struct {
	StepID               string   `json:"step_id"`
	TaskID               string   `json:"task_id"`
	Description          string   `json:"description"`
	ToolHint             string   `json:"tool_hint,omitempty"`
	MemoryRefs           []string `json:"memory_refs,omitempty"`
	AccumulatedContext   string   `json:"accumulated_context,omitempty"`
	ValidationRetryCount int      `json:"validation_retry_count,omitempty"`
	// SessionID is the originating session (audit R4): recoverable only via
	// Task.LinkedSessions at schedule time, it rides the payload so the
	// interactive stamp is evaluable and auditable on the job itself.
	SessionID string `json:"session_id,omitempty"`
	// SuggestedNextHint is the finished step's ADVISORY successor hint
	// (agent-routing tree leaf 03): rides the payload round-trip so a
	// re-scheduled step keeps its persisted hint. Nothing consumes it for
	// routing — the adoption happens in OnJobCompleted.
	SuggestedNextHint string `json:"suggested_next_hint,omitempty"`
}

// TacticalScheduler schedules ready steps as queue jobs and handles completion callbacks.
type TacticalScheduler struct {
	stepStore         *task.StepStore
	taskStore         *task.Store
	queue             queue.Queue
	registry          *AgentRegistry
	bus               *bus.MessageBus
	pairManager       *PairManager
	reviewManager     *ReviewManager
	validatorManager  *validator.ValidatorManager
	escalationManager *EscalationManager
	logger            *slog.Logger
	// completionStrict resolves TacticalSchedulerConfig.CompletionStrict:
	// nil config = true (HI-1 strict completion is the shipped default,
	// owner ruling 2026-12-18, plan 20261218-review-hardening). When true:
	// an Unreviewed successfully-terminal step without evidence rows blocks
	// silent task completion (D1), and a needs_info review terminalizes the
	// step as task.StepNeedsInfo and parks the task at awaiting_approval
	// instead of force-completing it (D2).
	completionStrict bool
	globalSemaphore  chan struct{}            // Global execution limit
	agentSemaphore   map[string]chan struct{} // Per-agent concurrency slots
	semaphoreMu      sync.Mutex               // Protects agentSemaphore map
	// slotLeases maps a step ID to the execution slot scheduleStep
	// acquired for that step. Release returns only that lease, once.
	// Retry requeues keep the lease so the continuation still occupies
	// the slot; the terminal completion or failure releases it.
	slotLeases map[string]*slotLease
	// agentLeases is the acquireSlots/releaseSlots stack. releaseSlots
	// pops one lease this agent acquired; an empty stack is a no-op and
	// does not drain a token another execution still holds.
	agentLeases            map[string][]*slotLease
	slotLeaseMu            sync.Mutex
	validationGateInterval int                // Run validation gate every N steps
	validationGateCounter  map[string]int     // Per-task validation gate counter
	validationGateMu       sync.Mutex         // Protects validationGateCounter
	maxHandoffSteps        int                // Max handoff steps per task (0 = unlimited)
	handoffUseAmendment    bool               // Route handoffs through amendment system
	amendmentMgr           AmendmentSubmitter // Optional: enables amendment-based step creation

	// Quota deferral (quota-aware job deferral): when a step job's failure
	// is quota-class, the step is DEFERRED instead of failed — the job is
	// requeued to pending (no retry consumed) with a not-before gate at the
	// quota reset time, so it survives multi-hour provider quota parks.
	// Counters are per step ID; cleaned up on terminal completion/failure.
	quotaDeferrals      map[string]int       // step ID -> deferral count
	quotaDeferralFirst  map[string]time.Time // step ID -> first deferral time
	quotaDeferralPolicy QuotaDeferralPolicy

	// quotaDeferralMu protects the two quota-deferral counters.
	quotaDeferralMu sync.Mutex

	// telemetry records routing decisions as fire-and-forget bus events
	// (agent-routing tree leaf 05). Constructed in NewTacticalScheduler
	// when the bus is non-nil; every wire point nil-guards it.
	telemetry *RoutingTelemetry

	// validationRetries counts validation-retry attempts per step ID.
	// task.TaskStep.ValidationRetryCount has no DB column (StepStore.Update
	// never writes validation_retry_count), so the value reloaded with
	// every job completion is always 0: the validation-retry branch would
	// re-queue forever and the exhaustion terminus (F51) was unreachable.
	// Same in-memory bookkeeping pattern as the quota-deferral counters,
	// and the effective count is max(in-memory, persisted field).
	validationRetries map[string]int
	validationRetryMu sync.Mutex

	// filterRetryLimiter, when set, supplies the filter-retry cap
	// (output-filters tree leaf 03). Nil falls back to
	// defaultMaxFilterRetries so the exhaustion terminus is always
	// reachable. Leaf 04's config snapshot is the production
	// implementation.
	filterRetryLimiter filterRetryLimiter

	// filterChain holds the milter-style output-filter chain wired by the
	// daemon (output-filters tree, leaf 03). Nil means the filter stage is
	// skipped entirely: the completion path is byte-identical to the
	// pre-filter completion path.
	filterChain *validator.FilterChain

	// filterRetries counts filter-retry attempts per step ID (in-memory
	// half; the persisted FilterRetryCount column is authoritative across
	// restarts, and the effective count is max(in-memory, persisted)).
	filterRetries map[string]int
	filterRetryMu sync.Mutex

	// handoffPropagator, when set, replaces propagateContextToNextStepsLegacy.
	// Set by the daemon when the orchestrator is wired with handoff deps
	// (templateReg + registry + LLM). Nil falls back to the legacy 500-char
	// truncation path.
	handoffPropagator func(ctx context.Context, completedStep *task.TaskStep) error

	// contextWindowProvider resolves the executor model's context window
	// per agent ID (allotment tree leaf 02). Set via SetContextWindowProvider.
	// Nil = unknown windows everywhere: allotment batching never engages.
	contextWindowProvider func(agentID string) int

	// allotmentCfg holds the allotment math parameters, defaulted in
	// NewTacticalScheduler to DefaultAllotmentConfig().
	allotmentCfg AllotmentConfig

	// sessionStore resolves Task.LinkedSessions → *session.Session for the
	// interactive stamp (tree 04 leaf 02, D11). Narrow interface so tests
	// don't implement the full session.Store. Nil = no session context; all
	// jobs then stamp Interactive=false by construction (R4 (c)).
	sessions sessionStoreReader

	// metricsStore, when non-nil, receives failure/replan outcome capture:
	// OnJobFailed's Escalate path marks the task's pending dispatch_log rows
	// 'failed_replan' (classifier-outcome-loop leaf 03, Signal B). Nil = no
	// capture; every no-metrics invariant is preserved.
	metricsStore *metrics.Store

	// turnRunCloser, when wired, closes the turn journal's run at TASK
	// terminalization (issue #257): the journal's run maps 1:1 to a turn
	// (task), never to a step-job round, so the run_closed row lands only
	// when the task reaches a terminal state. Park paths
	// (awaiting_approval / needs_info / quota) never call it — the run
	// stays open and rehydrate can resume the turn at its un-journaled
	// step. Satisfied structurally by *turnjournal.SQLiteJournal (the
	// daemon wires Components.TurnJournal); a one-method interface keeps
	// tests free of the store's full surface. Nil = no journaling change.
	turnRunCloser turnRunCloser

	// burstDetector, when non-nil and enabled, observes each hard step
	// failure as a 'failed_replan' outcome (F29, 2026-09-17 bughunt):
	// hard failures previously only flipped the dispatch_log row and
	// never reached the burst detector, which was fed exclusively by the
	// dispatcher's Signal-A resolution path (ok/corrected). Log-only
	// here: a burst logs one Info line and triggers nothing.
	burstDetector *metrics.BurstDetector

	// stepStoreReadHook, when set, is consulted before every
	// stepStore.GetByID/GetByJobID read. Returning a non-nil override
	// short-circuits the real read — the test seam that reproduces the
	// 2026-09-05 SQLITE_BUSY panic (GetByID returning (nil, err) at the
	// step-state refresh) deterministically. Production never sets it.
	stepStoreReadHook func(id string, byJob bool) (*task.TaskStep, error)

	// health, when non-nil, reports whether the routed agent's provider
	// endpoint is parked or cooling (agent-routing tree leaf 02). selectAgent
	// keeps the hint table's route regardless — the warning is advisory only,
	// never a re-route. Nil = byte-identical legacy routing.
	health AgentHealthSource

	// Bounded retry for blocked steps (usability remediation 02-routing/04,
	// W12/F-ORCH-28): semaphore-blocked steps stay ready and EVERY
	// reschedule caller is event-driven, so a wave that blocks with no
	// in-flight steps hangs forever. A ticker sweeps ready-but-unscheduled
	// steps of EXECUTING tasks on a bounded interval.
	// stepRetryInterval <= 0 means the ticker is not armed.
	stepRetryInterval time.Duration
	retryTickerMu     sync.Mutex
	retryTickerDone   chan struct{}

	// Lease accounting counters (I1 instrumentation, usability
	// 02-routing/04 T1): every acquireSlotLease success increments
	// leaseAcquired[agentID]; every slotLease.release() increments
	// leaseReleased[agentID]. The ledger balances iff
	// acquired == released + currently-held leases, so a finalize path
	// that drops a lease without releasing shows as a permanent
	// imbalance. Protected by leaseStatsMu.
	leaseStatsMu      sync.Mutex
	leaseAcquired     map[string]int
	leaseReleased     map[string]int
	leaseHoldRequests map[string]int
}

// LeaseLedger is a snapshot of the slot-lease accounting counters
// (usability 02-routing/04 T1). Held is the number of leases currently
// registered against steps; the ledger balances when
// Acquired == Released + Held for every agent.
type LeaseLedger struct {
	Acquired map[string]int
	Released map[string]int
	Held     map[string]int
}

// LeaseLedgerSnapshot returns the current lease accounting. Pure read;
// safe under concurrency (I1, usability 02-routing/04).
func (ts *TacticalScheduler) LeaseLedgerSnapshot() LeaseLedger {
	ts.leaseStatsMu.Lock()
	acquired := maps.Clone(ts.leaseAcquired)
	released := maps.Clone(ts.leaseReleased)
	ts.leaseStatsMu.Unlock()

	ts.slotLeaseMu.Lock()
	held := make(map[string]int, len(ts.slotLeases))
	for _, lease := range ts.slotLeases {
		if lease != nil {
			held[lease.agentID]++
		}
	}
	ts.slotLeaseMu.Unlock()
	return LeaseLedger{Acquired: acquired, Released: released, Held: held}
}

// sessionStoreReader is the narrow session lookup the scheduler needs.
// Mirrors handler.go's SessionStoreReader rationale: a local interface keeps
// tests free of the 30+ method session.Store.
type sessionStoreReader interface {
	Get(id string) *session.Session
}

// SetSessionStore installs the session lookup used for the interactive stamp.
// nil is ignored (leaves session-less stamping active).
func (ts *TacticalScheduler) SetSessionStore(store sessionStoreReader) {
	if store != nil {
		ts.sessions = store
	}
}

// turnRunCloser is the narrow seam that closes the turn journal's run at
// TASK terminalization (issue #257). turnjournal.JournalStore satisfies it
// structurally — a CloseRun(ctx, turnID) error method — so the daemon wires
// Components.TurnJournal straight in without this package importing
// turnjournal. A one-method interface keeps tests free of the store's
// full surface.
type turnRunCloser interface {
	CloseRun(ctx context.Context, turnID string) error
}

// SetTurnRunCloser wires the turn-journal run closer (issue #257). The
// daemon passes the CONCRETE *turnjournal.SQLiteJournal, which boxes into
// this interface parameter — the typed-nil trap (internal/daemon/
// AGENTS.md): a nil concrete pointer boxes as non-nil and the first close
// derefs it. The assignment is therefore accepted only after a reflection
// nil check on the CONCRETE value; a nil is ignored and the scheduler
// keeps the pre-#257 shape.
func (ts *TacticalScheduler) SetTurnRunCloser(closer turnRunCloser) {
	if closer == nil {
		return
	}
	if v := reflect.ValueOf(closer); v.Kind() == reflect.Ptr && v.IsNil() {
		return
	}
	ts.turnRunCloser = closer
}

// closeTurnRun closes the turn journal's run for taskID at task
// terminalization (issue #257): the run maps 1:1 to the TURN, so the
// single close row lands exactly once, when the task reaches a terminal
// state — never per step-job round. Best-effort like every journal write:
// a failure logs and the task's outcome is unaffected (the boot rehydrate
// re-attempts closes for settled turns). Park paths never reach this
// helper: awaiting_approval / needs_info / quota parks keep the run open
// so the turn stays resumable (leaf T4, generalized).
func (ts *TacticalScheduler) closeTurnRun(ctx context.Context, taskID string) {
	if ts.turnRunCloser == nil || taskID == "" {
		return
	}
	if err := ts.turnRunCloser.CloseRun(ctx, taskID); err != nil {
		ts.logger.Warn("turn journal: task-terminal close run failed (boot rehydrate retries)",
			"task_id", taskID, "error", err)
	}
}

// SetMetricsStore installs the metrics store used for failure/replan outcome
// capture (classifier-outcome-loop leaf 03, Signal B). nil is ignored: with
// no store the scheduler behaves exactly as before (no dispatch_log writes).
func (ts *TacticalScheduler) SetMetricsStore(store *metrics.Store) {
	if store != nil {
		ts.metricsStore = store
	}
}

// SetBurstDetector wires the tool-failure burst detector (issue #43) into
// the task-failure path (F29, 2026-09-17 bughunt). nil is ignored. The
// daemon composition sets this alongside the dispatcher's detector so hard
// step failures reach the detector; without it the detector only ever saw
// ok/corrected resolutions and real failure bursts were invisible.
func (ts *TacticalScheduler) SetBurstDetector(det *metrics.BurstDetector) {
	if det != nil {
		ts.burstDetector = det
	}
}

// getStepByID fetches a step by ID through the optional test read hook.
// The hook short-circuits with its override when set (test-only fault
// injection); production never sets it and always hits the real store.
func (ts *TacticalScheduler) getStepByID(id string) (*task.TaskStep, error) {
	if ts.stepStoreReadHook != nil {
		if step, err := ts.stepStoreReadHook(id, false); step != nil || err != nil {
			return step, err
		}
	}
	return ts.stepStore.GetByID(id)
}

// getStepByJobID is getStepByID's by-job-ID counterpart.
func (ts *TacticalScheduler) getStepByJobID(jobID string) (*task.TaskStep, error) {
	if ts.stepStoreReadHook != nil {
		if step, err := ts.stepStoreReadHook(jobID, true); step != nil || err != nil {
			return step, err
		}
	}
	return ts.stepStore.GetByJobID(jobID)
}

// resolveStepSession backfills step.SessionID from the task's linked sessions
// (audit R4 (b)): the job payload carries no origin today, so TaskID →
// LinkedSessions is the only recovery path. First linked session wins; tasks
// linked to no session leave the field empty (stamps false by construction).
func (ts *TacticalScheduler) resolveStepSession(step *task.TaskStep) {
	if ts.taskStore == nil || step.TaskID == "" {
		return
	}
	sessions, err := ts.taskStore.GetLinkedSessions(step.TaskID)
	if err != nil {
		ts.logger.Warn("Failed to resolve linked sessions for step session provenance",
			"step_id", step.ID,
			"task_id", step.TaskID,
			"error", err,
		)
		return
	}
	if len(sessions) == 0 {
		return
	}
	step.SessionID = sessions[0]
	// Persist so validation-retry jobs (which rebuild the payload from the
	// stored step) inherit the same origin.
	if err := ts.stepStore.SetSessionID(step.ID, step.SessionID); err != nil {
		ts.logger.Warn("Failed to persist step session provenance",
			"step_id", step.ID,
			"error", err,
		)
	}
}

// stepJobPayloadFromStep builds the queue payload for a step, carrying the
// persisted session provenance through to the job.
func stepJobPayloadFromStep(step *task.TaskStep) StepJobPayload {
	return StepJobPayload{
		StepID:               step.ID,
		TaskID:               step.TaskID,
		Description:          step.Description,
		ToolHint:             step.ToolHint,
		MemoryRefs:           step.MemoryRefs,
		AccumulatedContext:   step.AccumulatedContext,
		ValidationRetryCount: step.ValidationRetryCount,
		SessionID:            step.SessionID,
		SuggestedNextHint:    step.SuggestedNextHint,
	}
}

// stampInteractive sets job.Interactive from the originating session's live
// signal (D11: recent user message within the window OR foreground flag).
// The window comes from the queue config; failures fall back to the Q1 5m
// default via the config getter, and a missing store/session stamps false.
func (ts *TacticalScheduler) stampInteractive(job *queue.Job, sessionID string) {
	if sessionID == "" || ts.sessions == nil {
		return // leaves Interactive=false (R4 (c): session-less by construction)
	}
	sess := ts.sessions.Get(sessionID)
	if sess == nil {
		return
	}
	window := config.DefaultConfig().InteractiveWindow()
	job.WithInteractive(session.IsInteractive(sess, time.Now(), window))
	if job.Interactive {
		ts.logger.Debug("Step job stamped interactive",
			"job_id", job.ID,
			"session_id", sessionID,
		)
	}
}

// SetHandoffPropagator installs a callback that replaces the legacy
// 500-char truncation propagation. nil is ignored (leaves the legacy path active).
func (ts *TacticalScheduler) SetHandoffPropagator(fn func(ctx context.Context, completedStep *task.TaskStep) error) {
	if fn != nil {
		ts.handoffPropagator = fn
	}
}

// SetContextWindowProvider installs the executor model's context-window
// lookup (allotment tree leaf 02). nil is ignored (allotment batching stays
// disabled; legacy scheduling behavior), mirroring SetHandoffPropagator.
func (ts *TacticalScheduler) SetContextWindowProvider(fn func(agentID string) int) {
	if fn != nil {
		ts.contextWindowProvider = fn
	}
}

// SetAgentHealthSource installs the optional endpoint-park/cooldown probe
// consulted by selectAgent (agent-routing tree leaf 02). nil is ignored
// (leaves legacy routing active), mirroring SetHandoffPropagator.
func (ts *TacticalScheduler) SetAgentHealthSource(src AgentHealthSource) {
	if src != nil {
		ts.health = src
	}
}

// contextWindowFor resolves the executor model's context window for an
// agent ID. A nil provider yields 0 (unknown window = legacy behavior).
func (ts *TacticalScheduler) contextWindowFor(agentID string) int {
	if ts.contextWindowProvider == nil {
		return 0
	}
	return ts.contextWindowProvider(agentID)
}

// AmendmentSubmitter is the interface for submitting amendment requests.
// Implemented by *task.AmendmentManager.
type AmendmentSubmitter interface {
	Submit(ctx context.Context, req *task.AmendmentRequest) error
	Process(ctx context.Context, requestID string) (*task.AmendmentReply, error)
}

// TacticalSchedulerConfig holds configuration for the tactical scheduler.
type TacticalSchedulerConfig struct {
	StepStore              *task.StepStore
	TaskStore              *task.Store
	Queue                  queue.Queue
	Registry               *AgentRegistry
	Bus                    *bus.MessageBus
	PairManager            *PairManager
	ReviewManager          *ReviewManager
	ValidatorManager       *validator.ValidatorManager
	EscalationManager      *EscalationManager
	Logger                 *slog.Logger
	MaxConcurrentJobs      int                // Global concurrent job limit (default: 10)
	MaxConcurrentPerAgent  int                // Per-agent concurrent job limit (default: 3)
	ValidationGateInterval int                // Run validation gate every N steps (default: 3, 0 to disable)
	MaxHandoffSteps        int                // Max handoff steps per task (0 = unlimited, default: 5)
	HandoffUseAmendment    bool               // Route handoffs through amendment system (default: true)
	AmendmentManager       AmendmentSubmitter // Optional: enables amendment-based step creation

	// QuotaDeferral, when non-nil, overrides the default quota-deferral
	// policy (10 deferrals, 6h total). A policy with MaxDeferrals<=0 or
	// MaxTotalDeferral<=0 disables deferral entirely (legacy behavior).
	QuotaDeferral *QuotaDeferralPolicy

	// ContextWindowProvider resolves the executor model's context window
	// (tokens) for an agent ID; 0 = unknown. Wired by the daemon from the
	// LLM resolver. When nil (or the window is unknown), scheduling behaves
	// byte-identically to the pre-allotment legacy path (allotment tree
	// leaf 02).
	ContextWindowProvider func(agentID string) int

	// AllotmentCfg controls the allotment math. Zero value is defaulted to
	// DefaultAllotmentConfig() in NewTacticalScheduler.
	AllotmentCfg AllotmentConfig

	// CompletionStrict mirrors agent.completion_strict (HI-1, plan
	// 20261218-review-hardening): nil = STRICT (the unconfigured default,
	// owner ruling 2026-12-18) — an Unreviewed terminal step with no
	// evidence rows blocks silent task completion, and a needs_info review
	// terminalizes the step as StepNeedsInfo and parks the task at
	// awaiting_approval instead of force-completing it. A pointer to false
	// restores the pre-HI-1 behavior byte-identically (rollback flag).
	CompletionStrict *bool
}

// NewTacticalScheduler creates a new tactical scheduler.
func NewTacticalScheduler(cfg TacticalSchedulerConfig) *TacticalScheduler {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}

	// Set defaults for concurrency limits
	maxConcurrentJobs := cfg.MaxConcurrentJobs
	if maxConcurrentJobs <= 0 {
		maxConcurrentJobs = 10
	}
	maxConcurrentPerAgent := cfg.MaxConcurrentPerAgent
	if maxConcurrentPerAgent <= 0 {
		maxConcurrentPerAgent = 3
	}
	// Set default validation gate interval (every 3 steps)
	validationGateInterval := cfg.ValidationGateInterval
	if validationGateInterval <= 0 {
		validationGateInterval = 3
	}
	// Quota-deferral policy: explicit override, else the defaults
	// (10 deferrals / 6h). MaxDeferrals<=0 or MaxTotalDeferral<=0 disables
	// deferral entirely.
	quotaDeferralPolicy := DefaultQuotaDeferralPolicy()
	if cfg.QuotaDeferral != nil {
		quotaDeferralPolicy = *cfg.QuotaDeferral
	}

	// Allotment config (allotment tree leaf 02). Field-by-field defaulting
	// (audit L7): a partial override — e.g. only UsableRatio set — keeps its
	// set values and defaults ONLY the zero fields, instead of reverting
	// every other knob when any single field is non-zero. Note UsableRatio
	// has no zero sentinel: UsableRatio==0 means "default 0.75"; an explicit
	// 0 is not expressible (and would zero every allotment anyway, which
	// AllotmentTokens/SplitStepsByAllotment treat as "no batching").
	allotmentCfg := applyAllotmentDefaults(cfg.AllotmentCfg)

	// Initialize semaphores
	globalSemaphore := make(chan struct{}, maxConcurrentJobs)
	agentSemaphore := make(map[string]chan struct{})

	// Pre-initialize semaphores for known agents
	knownAgents := []string{config.AgentIDCoder, config.AgentIDDebugger, config.AgentIDPlanner, config.AgentIDAnalyst, config.AgentIDCommitter, config.AgentIDScheduler, config.AgentIDChat}
	for _, agentID := range knownAgents {
		agentSemaphore[agentID] = make(chan struct{}, maxConcurrentPerAgent)
	}

	return &TacticalScheduler{
		stepStore:         cfg.StepStore,
		taskStore:         cfg.TaskStore,
		queue:             cfg.Queue,
		registry:          cfg.Registry,
		bus:               cfg.Bus,
		pairManager:       cfg.PairManager,
		reviewManager:     cfg.ReviewManager,
		validatorManager:  cfg.ValidatorManager,
		escalationManager: cfg.EscalationManager,
		logger:            cfg.Logger,
		// HI-1: unconfigured = strict (owner ruling 2026-12-18); an explicit
		// &false is the agent.completion_strict rollback.
		completionStrict:       cfg.CompletionStrict == nil || *cfg.CompletionStrict,
		globalSemaphore:        globalSemaphore,
		agentSemaphore:         agentSemaphore,
		semaphoreMu:            sync.Mutex{},
		slotLeases:             make(map[string]*slotLease),
		agentLeases:            make(map[string][]*slotLease),
		validationGateInterval: validationGateInterval,
		validationGateCounter:  make(map[string]int),
		validationGateMu:       sync.Mutex{},
		quotaDeferrals:         make(map[string]int),
		quotaDeferralFirst:     make(map[string]time.Time),
		quotaDeferralPolicy:    quotaDeferralPolicy,
		maxHandoffSteps:        cfg.MaxHandoffSteps,
		handoffUseAmendment:    cfg.HandoffUseAmendment,
		amendmentMgr:           cfg.AmendmentManager,
		contextWindowProvider:  cfg.ContextWindowProvider,
		allotmentCfg:           allotmentCfg,
		filterRetries:          make(map[string]int),
		telemetry:              NewRoutingTelemetry(cfg.Bus, cfg.Logger),
	}
}

// SetStepRetryInterval arms (or re-arms) the bounded retry ticker for
// semaphore-blocked steps (usability 02-routing/04 T2, W12/F-ORCH-28).
// interval > 0 starts a sweep every interval; interval <= 0 stops the
// ticker and disables retry. Idempotent: re-arming with a running
// ticker is a no-op. Default production interval comes from
// orchestrator.step_retry_interval (15s); the constructor does NOT
// auto-start, so schedulers that never opt in behave byte-identically
// to the pre-ticker event-driven-only reschedule shape.
func (ts *TacticalScheduler) SetStepRetryInterval(interval time.Duration) {
	ts.retryTickerMu.Lock()
	defer ts.retryTickerMu.Unlock()
	ts.stepRetryInterval = interval
	if interval <= 0 {
		if ts.retryTickerDone != nil {
			close(ts.retryTickerDone) //nolint:channil // sentinel checked via != nil below
			// retryTickerDone doubles as the armed-sentinel: the two
			// != nil guards above/below read it, so disarming MUST
			// re-open the sentinel. Idempotent by the guard, closed
			// exactly once per arming.
			ts.retryTickerDone = nil
		}
		return
	}
	if ts.retryTickerDone != nil {
		return // already running
	}
	done := make(chan struct{})
	ts.retryTickerDone = done
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				ts.sweepReadyStepsForRetry()
			case <-done:
				return
			}
		}
	}()
	ts.logger.Info("step retry ticker armed", "interval", interval)
}

// StopStepRetryTicker stops the bounded retry sweep. Safe to call when
// no ticker is running.
func (ts *TacticalScheduler) StopStepRetryTicker() {
	ts.SetStepRetryInterval(0)
}

// sweepReadyStepsForRetry re-runs ScheduleReadySteps for every task in
// StateExecuting that still holds ready steps. This is the safety net
// for the event-driven-only reschedule gap (W12): a wave that blocks on
// the semaphore with NO in-flight steps left never receives a
// completion event, so nothing else ever retries it.
//
// C7 exempt states are honored by construction: the sweep only lists
// EXECUTING tasks, never planning or awaiting_approval ones, so parked
// work is never nudged into execution by the ticker.
func (ts *TacticalScheduler) sweepReadyStepsForRetry() {
	if ts.taskStore == nil || ts.stepStore == nil || ts.queue == nil {
		return
	}
	executing := task.StateExecuting
	tasks, err := ts.taskStore.List(&executing, 200)
	if err != nil {
		ts.logger.Warn("step retry sweep: task list failed", "error", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, t := range tasks {
		if t == nil {
			continue
		}
		ready, readyErr := ts.stepStore.GetReadySteps(t.ID)
		if readyErr != nil || len(ready) == 0 {
			continue
		}
		ts.logger.Info("step retry sweep: rescheduling ready steps",
			"task_id", t.ID,
			"ready_steps", len(ready),
		)
		if err := ts.ScheduleReadySteps(ctx, t.ID); err != nil {
			ts.logger.Warn("step retry sweep: reschedule failed",
				"task_id", t.ID,
				"error", err,
			)
		}
	}
}

// GetJobByID retrieves a job from the queue by ID.
func (ts *TacticalScheduler) GetJobByID(ctx context.Context, jobID string) (*queue.Job, error) {
	return ts.queue.Get(ctx, jobID)
}

// ScheduleReadySteps finds ready steps for a task and enqueues them as jobs.
// Steps that cannot be scheduled due to semaphore limits remain in "ready" state
// and will be retried on the next scheduling cycle.
func (ts *TacticalScheduler) ScheduleReadySteps(ctx context.Context, taskID string) error {
	// Nil-queue posture (matches sweepReadyStepsForRetry): a scheduler
	// wired without a queue (validation-gate/review harnesses drive
	// OnJobCompleted semantics directly) degrades to a no-op here, never
	// a nil deref in scheduleStep's Enqueue. The revision-promotion path
	// (handleReviewResult) reaches this on every rejection, so a
	// Queue-less scheduler panicking there turned every review rejection
	// in such a harness into a crash.
	if ts.queue == nil {
		ts.logger.Debug("No queue wired - skipping step scheduling", "task_id", taskID)
		return nil
	}
	readySteps, err := ts.stepStore.GetReadySteps(taskID)
	if err != nil {
		return fmt.Errorf("failed to get ready steps: %w", err)
	}

	if len(readySteps) == 0 {
		ts.logger.Debug("No ready steps to schedule", "task_id", taskID)
		return nil
	}

	ts.logger.Info("Scheduling ready steps",
		"task_id", taskID,
		"count", len(readySteps),
	)

	// Allotment batching (allotment tree leaf 02): when the executor
	// model's context window is known, split the phase's ready wave into
	// allotment-sized batches. Batches beyond the first are rewritten in
	// place as continuation steps ([continuation k/N] prefix, DependsOn
	// chained to the previous batch's last step). scheduleStep's
	// dependency gate (deps must be terminal) then holds each continuation
	// batch until the previous batch drains. With a nil provider or an
	// unknown window the allotment is 0 and this whole block is skipped:
	// legacy behavior is byte-identical.
	if agentID := allotmentAgentID(readySteps); agentID != "" {
		allot := AllotmentTokens(ts.contextWindowFor(agentID), ts.allotmentCfg)
		if allot > 0 {
			batches := SplitStepsByAllotment(readySteps, allot, ts.allotmentCfg)
			if len(batches) > 1 {
				flattenWithContinuations(batches, ts.allotmentCfg)
				if err := ts.persistContinuations(taskID, readySteps); err != nil {
					ts.logger.Error("Failed to persist continuation steps",
						"task_id", taskID,
						"error", err,
					)
					return err
				}
			}
		}
	}

	scheduledCount := 0
	semaphoreBlockedCount := 0

	for _, step := range readySteps {
		// Skip steps managed by a pair session -- the PairManager drives them
		if ts.pairManager != nil {
			if _, isPair := ts.pairManager.GetSessionByStep(step.ID); isPair {
				ts.logger.Debug("Skipping pair-managed step in tactical scheduling",
					"step_id", step.ID,
					KeyTaskID, taskID,
				)
				continue
			}
		}

		if err := ts.scheduleStep(ctx, step); err != nil {
			// Check if this was a semaphore block (expected, not an error)
			if errors.Is(err, ErrNoExecutionSlot) {
				semaphoreBlockedCount++
				ts.logger.Debug("Step blocked due to execution limit",
					"step_id", step.ID,
					"task_id", taskID,
					"agent_id", step.AgentID,
				)
				continue
			}
			ts.logger.Error("Failed to schedule step",
				"step_id", step.ID,
				"task_id", taskID,
				"error", err,
			)
			continue
		}
		scheduledCount++
	}

	ts.logger.Debug("Scheduling complete",
		"task_id", taskID,
		"scheduled", scheduledCount,
		"blocked_by_semaphore", semaphoreBlockedCount,
		"total_ready", len(readySteps),
	)

	// Publish progress event with current step info (chat_visible=true so UI displays in chat)
	currentStepDesc := ""
	if scheduledCount > 0 {
		for _, step := range readySteps {
			if step.State == task.StepScheduled {
				// Gate C-5 (07-scaffolding-payload-strip): live progress
				// lines render in chat, so the current_step payload is
				// display-stripped at the composer (planner
				// session-context block + "## Your Task" header are
				// internal machinery).
				currentStepDesc = StripPromptScaffolding(step.Description)
				break
			}
		}
	}
	// Progress visibility (usability 02-routing/04 T2, W12): the blocked
	// count rides the SAME chat-visible task.progress event, so a
	// semaphore-blocked wave is never invisible -- previously a Debug-only
	// line, and the user saw a task "silently stop".
	ts.publishEvent("task.progress", map[string]any{
		KeyTaskID:              taskID,
		"scheduled_steps":      scheduledCount,
		"current_step":         currentStepDesc,
		"blocked_by_semaphore": semaphoreBlockedCount,
		KeyChatVisible:         true,
		KeyTokenUsage:          0, // No token data available at scheduling time
	})

	return nil
}

// allotmentAgentID picks the agent whose context window sizes the batch
// split. An explicit step.AgentID wins over the hint-table selection; the
// hint fallback consults config.ToolHintAgent so this helper cannot drift
// from the authoritative table (2026-09-10 audit M8). Empty when no signal
// is available (then no window is resolvable and batching is skipped).
//
// Heterogeneous waves (2026-09-10 audit M9): assignStepAgent documents that
// explicit AgentIDs may differ within a wave (pair actor/reviewer steps).
// Sizing such a wave by one agent's window can overflow a smaller-window
// sibling, so a mixed wave returns "" and takes the legacy single-batch
// path (no flattening) — a conservative, deterministic degradation.
// Per-agent split batching is deliberately out of scope here.
func allotmentAgentID(steps []*task.TaskStep) string {
	// Empty/nil wave guard first (audit L6): it must precede any steps[0]
	// dereference or it is dead. The only production caller pre-checks
	// len==0, but this helper is package-reachable and must not panic.
	if len(steps) == 0 || steps[0] == nil {
		return ""
	}
	first := steps[0]
	agentID := ""
	for _, step := range steps {
		if step == nil {
			continue
		}
		if step.AgentID != "" {
			if agentID == "" {
				agentID = step.AgentID
			} else if step.AgentID != agentID {
				return "" // mixed explicit agents: skip allotment batching
			}
		}
	}
	if agentID != "" {
		return agentID
	}
	if first != nil && first.ToolHint != "" {
		// Side-effect-free table lookup mirroring selectAgent's terminal
		// default: fall back to chat only when the hint has no route.
		if agentID, ok := config.ToolHintAgent(first.ToolHint); ok {
			return agentID
		}
		return config.AgentIDChat
	}
	return ""
}

// flattenWithContinuations rewrites a batched ready wave in place: batch 0
// keeps its original descriptions; batch k (1-indexed) gets its
// descriptions wrapped with ContinuationDescription(desc, k, N) where
// N = len(batches) (the full batch count; a wave of 3 batches yields
// [continuation 1/3]..[continuation 3/3] markers), and each step
// DependsOn the previous batch's last step ID. The input slice order is
// preserved so the caller's scheduling loop walks the same steps;
// Sequence numbers stay untouched (the wave was already contiguously
// numbered, and rewritings do not reorder it).
//
// A step whose description already carries the continuationMarker is not
// re-prefixed: the dep gate lives in scheduleStep, not GetReadySteps, so a
// blocked continuation step re-appears in later scheduling waves and would
// otherwise stack one marker per re-batch (2026-09-10 audit H1). Its
// DependsOn is still re-chained — the previous batch's last step ID is
// wave-local, so the edge must point at THIS wave's predecessor.
func flattenWithContinuations(batches [][]*task.TaskStep, cfg AllotmentConfig) {
	n := len(batches)
	if n < 2 {
		return // nothing beyond batch 0: no continuations to add
	}
	for k := 1; k < len(batches); k++ {
		prev := batches[k-1]
		if len(prev) == 0 {
			continue
		}
		prevLast := prev[len(prev)-1]
		for _, step := range batches[k] {
			if !strings.Contains(step.Description, continuationMarker) {
				step.Description = ContinuationDescription(step.Description, k, n)
			}
			// Replace any prior dependency set with the chain edge: the
			// step's own original deps were already satisfied (it was
			// ready), so its only outstanding gate is the previous batch.
			step.DependsOn = []string{prevLast.ID}
		}
	}
}

// persistContinuations rewrites the ready wave's continuation markers
// (description + DependsOn edits made by flattenWithContinuations) back to
// the step store so the scheduled jobs and later scheduling cycles read the
// same chained shape.
func (ts *TacticalScheduler) persistContinuations(taskID string, steps []*task.TaskStep) error {
	store := ts.stepStore
	if store == nil {
		return fmt.Errorf("step store unavailable for continuation persistence (task %s)", taskID)
	}
	for _, step := range steps {
		if err := store.Update(step); err != nil {
			return fmt.Errorf("failed to persist continuation step %s: %w", step.ID, err)
		}
	}
	return nil
}

// scheduleStep creates a queue job for a single step.
// It validates that all dependencies are satisfied before scheduling.
// Returns errSemaphoreUnavailable if no semaphore slot is available.
func (ts *TacticalScheduler) scheduleStep(ctx context.Context, step *task.TaskStep) error {
	// Validate dependencies before scheduling (defense in depth)
	if len(step.DependsOn) > 0 {
		allSteps, err := ts.stepStore.ListByTaskID(step.TaskID)
		if err != nil {
			return fmt.Errorf("failed to list steps for dependency check: %w", err)
		}

		stateMap := make(map[string]task.StepState)
		for _, s := range allSteps {
			stateMap[s.ID] = s.State
		}

		for _, depID := range step.DependsOn {
			depState, ok := stateMap[depID]
			if !ok {
				ts.logger.Warn("Step dependency not found, skipping schedule",
					"step_id", step.ID,
					"missing_dep", depID,
				)
				return fmt.Errorf("dependency %s not found", depID)
			}
			if !depState.IsTerminal() {
				ts.logger.Warn("Step dependency not terminal, skipping schedule",
					"step_id", step.ID,
					"dep_id", depID,
					"dep_state", depState,
				)
				return fmt.Errorf("dependency %s not terminal (state: %s)", depID, depState)
			}
			if depState == task.StepFailed {
				ts.logger.Warn("Step dependency failed, skipping schedule",
					"step_id", step.ID,
					"dep_id", depID,
				)
				return fmt.Errorf("dependency %s failed", depID)
			}
		}
	}

	// Select agent based on tool hint. An explicitly assigned step.AgentID
	// (pair-session actor/reviewer steps are stamped by the strategist)
	// wins — the hint table is a fallback, not an override. (2026-09-08
	// audit LOW: scheduleStep clobbered pair-session reviewer assignments
	// because "review" has no hint-table entry and fell through to chat.)
	ts.assignStepAgent(step)
	agentID := step.AgentID

	// Acquire semaphore slots (non-blocking). The lease is held against
	// the step until a terminal completion or failure — not released on
	// the job-create/enqueue error paths below, which return these tokens
	// directly because the step never started.
	lease, ok := ts.acquireSlotLease(agentID)
	if !ok {
		return fmt.Errorf("%w: for agent %s", ErrNoExecutionSlot, agentID)
	}

	// Recover session provenance from the persisted step (audit R4): the
	// only reliable origin source is Task.LinkedSessions, resolved at
	// schedule time and persisted on the step so validation-retry jobs can
	// rebuild it. Session-less tasks leave it empty → stamp false (R4 (c)).
	if step.SessionID == "" {
		ts.resolveStepSession(step)
	}

	payload := stepJobPayloadFromStep(step)

	job, err := queue.NewJob(queue.JobTypeProjectTask, payload)
	if err != nil {
		lease.release()
		return fmt.Errorf("failed to create job: %w", err)
	}

	// Interactive stamp (tree 04 leaf 02, D11): evaluated ONCE at enqueue
	// from the originating session's live signal. Jobs enqueued while the
	// session is quiet never upgrade — accepted R4 semantics.
	ts.stampInteractive(job, step.SessionID)

	job.WithTaskID(step.TaskID).
		WithAgentID(agentID)

	// Enqueue the job. A nil queue is a valid degraded seam (tests and
	// partial wiring): with no job processor attached there is nothing to
	// enqueue into, so scheduling is a no-op rather than a nil deref.
	// Release the lease because the step will never run.
	if ts.queue == nil {
		ts.logger.Debug("scheduleStep: no queue wired; skipping enqueue",
			"step_id", step.ID, "task_id", step.TaskID)
		lease.release()
		return nil
	}
	if err := ts.queue.Enqueue(ctx, job); err != nil {
		lease.release()
		return fmt.Errorf("failed to enqueue job: %w", err)
	}
	ts.holdStepSlot(step.ID, lease)

	// Update step state, agent, and job reference
	if err := ts.stepStore.SetAgentID(step.ID, agentID); err != nil {
		ts.logger.Error("Failed to set step agent_id", "step_id", step.ID, "error", err)
	}
	if err := ts.stepStore.SetJobID(step.ID, job.ID); err != nil {
		ts.logger.Error("Failed to set step job_id", "step_id", step.ID, "error", err)
	}
	if err := ts.stepStore.SetState(step.ID, task.StepScheduled); err != nil {
		ts.logger.Error("Failed to set step state to scheduled", "step_id", step.ID, "error", err)
	}

	ts.logger.Info("ASSIGN step scheduled",
		"step_id", step.ID,
		"job_id", job.ID,
		"agent_id", agentID,
		"task_id", step.TaskID,
		"tool_hint", step.ToolHint,
		"description", truncateString(step.Description, 80),
	)

	return nil
}

// slotLease is one successful acquire of the global and per-agent
// semaphores. release returns exactly those two tokens, once. A second
// call is a no-op, so a release that does not own a lease cannot drain
// a token another job still holds.
type slotLease struct {
	once    sync.Once
	global  chan struct{}
	agent   chan struct{}
	agentID string
	owner   *TacticalScheduler
}

func (l *slotLease) release() {
	if l == nil {
		return
	}
	l.once.Do(func() {
		<-l.agent
		<-l.global
		if l.owner != nil {
			l.owner.recordLeaseRelease(l.agentID)
		}
	})
}

// recordLeaseRelease increments the per-agent released counter (I1
// lease instrumentation, usability 02-routing/04 T1).
func (ts *TacticalScheduler) recordLeaseRelease(agentID string) {
	ts.leaseStatsMu.Lock()
	defer ts.leaseStatsMu.Unlock()
	if ts.leaseReleased == nil {
		ts.leaseReleased = make(map[string]int)
	}
	ts.leaseReleased[agentID]++
}

// acquireSlots attempts to acquire both global and per-agent semaphore slots.
// Returns true if both acquired, false otherwise (no blocking).
// The lease is recorded so releaseSlots can return only those tokens.
func (ts *TacticalScheduler) acquireSlots(agentID string) bool {
	lease, ok := ts.acquireSlotLease(agentID)
	if !ok {
		return false
	}
	ts.pushAgentLease(agentID, lease)
	return true
}

// acquireSlotLease takes one global token and one per-agent token.
// The returned lease is the only handle that can put those tokens back.
func (ts *TacticalScheduler) acquireSlotLease(agentID string) (*slotLease, bool) {
	// Get or create per-agent semaphore under lock, then release the lock
	// before performing channel operations. The channels themselves are
	// concurrency-safe; holding the mutex across channel sends both violates
	// the "no I/O under mutex" rule and serializes all acquire attempts
	// behind a single holder even when slots are independently available.
	ts.semaphoreMu.Lock()
	agentSem, ok := ts.agentSemaphore[agentID]
	if !ok {
		// Create semaphore for unknown agents
		maxPerAgent := cap(ts.globalSemaphore) / 3 // Rough heuristic
		if maxPerAgent < 1 {
			maxPerAgent = 3
		}
		agentSem = make(chan struct{}, maxPerAgent)
		ts.agentSemaphore[agentID] = agentSem
	}
	ts.semaphoreMu.Unlock()

	// Try to acquire global slot (non-blocking)
	select {
	case ts.globalSemaphore <- struct{}{}:
		// Got global slot
	default:
		return nil, false // Global semaphore full
	}

	// Try to acquire per-agent slot (non-blocking)
	select {
	case agentSem <- struct{}{}:
		// Got agent slot
	default:
		<-ts.globalSemaphore // Release the global token this attempt just took
		return nil, false    // Agent semaphore full
	}

	lease := &slotLease{global: ts.globalSemaphore, agent: agentSem, agentID: agentID, owner: ts}
	ts.leaseStatsMu.Lock()
	if ts.leaseAcquired == nil {
		ts.leaseAcquired = make(map[string]int)
	}
	ts.leaseAcquired[agentID]++
	ts.leaseStatsMu.Unlock()
	return lease, true
}

// releaseSlots releases one global and one per-agent slot this agent
// acquired via acquireSlots. A call with no outstanding lease is a no-op:
// it must not drain a token another execution still holds.
func (ts *TacticalScheduler) releaseSlots(agentID string) {
	if lease := ts.popAgentLease(agentID); lease != nil {
		lease.release()
	}
}

func (ts *TacticalScheduler) pushAgentLease(agentID string, lease *slotLease) {
	ts.slotLeaseMu.Lock()
	defer ts.slotLeaseMu.Unlock()
	if ts.agentLeases == nil {
		ts.agentLeases = make(map[string][]*slotLease)
	}
	ts.agentLeases[agentID] = append(ts.agentLeases[agentID], lease)
}

func (ts *TacticalScheduler) popAgentLease(agentID string) *slotLease {
	ts.slotLeaseMu.Lock()
	defer ts.slotLeaseMu.Unlock()
	stack := ts.agentLeases[agentID]
	if len(stack) == 0 {
		return nil
	}
	n := len(stack) - 1
	lease := stack[n]
	stack[n] = nil
	if n == 0 {
		delete(ts.agentLeases, agentID)
	} else {
		ts.agentLeases[agentID] = stack[:n]
	}
	return lease
}

// holdStepSlot records the lease scheduleStep acquired for stepID.
// A step already holding a slot keeps that lease; the new tokens are
// returned immediately so a second schedule cannot leak a slot or
// overwrite the live one.
func (ts *TacticalScheduler) holdStepSlot(stepID string, lease *slotLease) {
	if lease == nil {
		return
	}
	if stepID == "" {
		lease.release()
		return
	}
	ts.slotLeaseMu.Lock()
	if ts.slotLeases == nil {
		ts.slotLeases = make(map[string]*slotLease)
	}
	if ts.slotLeases[stepID] != nil {
		ts.slotLeaseMu.Unlock()
		lease.release()
		return
	}
	ts.slotLeases[stepID] = lease
	ts.slotLeaseMu.Unlock()
	ts.leaseStatsMu.Lock()
	if ts.leaseHoldRequests == nil {
		ts.leaseHoldRequests = make(map[string]int)
	}
	ts.leaseHoldRequests[lease.agentID]++
	ts.leaseStatsMu.Unlock()
}

// releaseStepSlot returns the slot this step acquired, once. A step with
// no outstanding lease is a no-op — the call must not steal another job's
// token. Retry requeues leave the lease in place so the continuation
// still occupies the slot.
func (ts *TacticalScheduler) releaseStepSlot(stepID string) {
	if stepID == "" {
		return
	}
	ts.slotLeaseMu.Lock()
	lease := ts.slotLeases[stepID]
	delete(ts.slotLeases, stepID)
	ts.slotLeaseMu.Unlock()
	if lease != nil {
		lease.release()
	}
}

// clearQuotaDeferrals drops the step's quota-deferral counters. Called on
// any terminal step outcome (completion or final failure) so the map does
// not grow unbounded.
func (ts *TacticalScheduler) clearQuotaDeferrals(stepID string) {
	ts.quotaDeferralMu.Lock()
	defer ts.quotaDeferralMu.Unlock()
	delete(ts.quotaDeferrals, stepID)
	delete(ts.quotaDeferralFirst, stepID)
}

// quotaResetAtFromMessage extracts the earliest quota reset time from a
// serialized quota error message. The bus delivers OnJobFailed an error
// STRING; structured QuotaResetError.ResetAt never survives that hop, but
// QuotaResetError.Error() embeds "resets_at=<RFC3339>" and the
// daemon's quota-wait stamp embeds "until <RFC3339>". Returns the zero time
// when no future reset time can be recovered.
//
// M1: the pattern is a three-alternative regex (resets_at= / rate-limited
// until / JSON "resets_at"), so each match's timestamp lives in a different
// capture group. Iterate m[1:] and take the first non-empty group — testing
// only m[1] left the daemon stamp and JSON shapes dead (5h parks degraded to
// +5min UnknownResetDelay polls and exhausted at ~50min).
//
// M1 follow-up: the capture classes ([^\s\",}]+) do not exclude '.', so the
// daemon stamp's trailing sentence period is swallowed
// ("...until 2026-09-09T09:23:31Z."), and RFC3339 parse fails on the extra
// text. Trim trailing sentence punctuation before parsing (a fractional
// second's '.' is interior, never trailing, so this is safe).
func quotaResetAtFromMessage(errMsg string) time.Time {
	var earliest time.Time
	for _, m := range quotaResetPatterns.FindAllStringSubmatch(errMsg, -1) {
		var raw string
		for _, g := range m[1:] {
			if g != "" {
				raw = g
				break
			}
		}
		if raw == "" {
			continue
		}
		raw = strings.TrimRight(strings.TrimSpace(raw), ".,;:!?)\"'")
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
		if err != nil || !t.After(time.Now()) {
			continue // unparseable or already past — no wait worth scheduling
		}
		if earliest.IsZero() || t.Before(earliest) {
			earliest = t
		}
	}
	return earliest
}

// quotaDeferralScheduled decides whether the step may be deferred for this
// quota failure and, if so, when to requeue it. Mirrors the worker's
// provider-wait give-up logic (internal/worker requeueOnProviderWait): an
// unknown reset waits UnknownResetDelay; a reset beyond the policy's total
// span from the FIRST deferral, or an exhausted deferral count, gives up.
// Returns (resumeAt, true) to defer or (zero, false) to keep the legacy
// failure path.
func (ts *TacticalScheduler) quotaDeferralScheduled(stepID string, errMsg string, now time.Time) (time.Time, bool) {
	policy := ts.quotaDeferralPolicy
	if policy.MaxDeferrals <= 0 || policy.MaxTotalDeferral <= 0 {
		return time.Time{}, false // deferral disabled
	}

	ts.quotaDeferralMu.Lock()
	count := ts.quotaDeferrals[stepID]
	first, hasFirst := ts.quotaDeferralFirst[stepID]
	ts.quotaDeferralMu.Unlock()

	if count >= policy.MaxDeferrals {
		return time.Time{}, false
	}
	deadline := now.Add(policy.MaxTotalDeferral)
	if hasFirst && now.Sub(first) >= policy.MaxTotalDeferral {
		return time.Time{}, false
	}
	if hasFirst {
		deadline = first.Add(policy.MaxTotalDeferral)
	}

	resumeAt := quotaResetAtFromMessage(errMsg)
	if resumeAt.IsZero() {
		if policy.UnknownResetDelay <= 0 {
			return time.Time{}, false
		}
		resumeAt = now.Add(policy.UnknownResetDelay)
	}
	if resumeAt.After(deadline) {
		return time.Time{}, false
	}
	return resumeAt, true
}

// validationRetryCount returns the effective validation-retry count for a
// step: the in-memory counter (authoritative; see the field comment) or the
// persisted struct field, whichever is larger.
func (ts *TacticalScheduler) validationRetryCount(step *task.TaskStep) int {
	ts.validationRetryMu.Lock()
	defer ts.validationRetryMu.Unlock()
	if ts.validationRetries == nil {
		ts.validationRetries = make(map[string]int)
	}
	n := ts.validationRetries[step.ID]
	return max(n, step.ValidationRetryCount)
}

// bumpValidationRetry records one consumed validation retry for the step.
func (ts *TacticalScheduler) bumpValidationRetry(stepID string) int {
	ts.validationRetryMu.Lock()
	defer ts.validationRetryMu.Unlock()
	if ts.validationRetries == nil {
		ts.validationRetries = make(map[string]int)
	}
	ts.validationRetries[stepID]++
	return ts.validationRetries[stepID]
}

// clearValidationRetries drops the retry counter for a step that reached a
// validation verdict (pass or exhaustion).
func (ts *TacticalScheduler) clearValidationRetries(stepID string) {
	ts.validationRetryMu.Lock()
	defer ts.validationRetryMu.Unlock()
	delete(ts.validationRetries, stepID)
}

// recordQuotaDeferral persists the deferral counters for a step AFTER the
// requeue has been accepted.
func (ts *TacticalScheduler) recordQuotaDeferral(stepID string, now time.Time) int {
	ts.quotaDeferralMu.Lock()
	defer ts.quotaDeferralMu.Unlock()
	ts.quotaDeferrals[stepID]++
	if _, ok := ts.quotaDeferralFirst[stepID]; !ok {
		ts.quotaDeferralFirst[stepID] = now
	}
	return ts.quotaDeferrals[stepID]
}

// terminalizeStepCompleted marks a step completed for callers that reached a
// successful execution outcome through a path that runs NO validation or
// review flow (pair-managed, reviewer error, review disabled), and records
// the explicit reason in the log.
//
// F3 (2026-09-12 bughunt): once the daemon wires a ValidatorManager, the old
// task-level gate flagged every successfully-terminal step with
// Validated=false, so these three paths — which never run a validation flow
// — returned "task validation incomplete" and blocked finalization forever
// (a reviewer ERROR alone was enough). The fix is the gate scoping chosen in
// OnJobCompleted: a missing flag is not a failure signal, only an explicit
// verdict (ValidationError) is. Validated stays FALSE here — nothing was
// validated — and the in-memory state is assigned so a later full-row write
// cannot serialize the pre-review state back over this one.
//
// HI-1 D1 (plan 20261218-review-hardening): callers whose path ran NO review
// flow AT ALL (the review-disabled branch) pass unreviewed=true; the stamp is
// persisted alongside the terminalization so the strict completion gate can
// see the gap. The reviewer-error and pair-managed callers keep the flag
// false — the frozen pins (TestTacticalScheduler_ReviewerErrorDoesNotBlockTask)
// hold their completion semantics, and the D1 scope in the leaf doc names the
// review-disabled branch only.
func (ts *TacticalScheduler) terminalizeStepCompleted(step *task.TaskStep, reason string, unreviewed bool) {
	step.State = task.StepCompleted
	if unreviewed {
		// Assign-then-persist (the F2/F7 order rule): Update serializes
		// unreviewed by value at call time.
		step.Unreviewed = true
		if err := ts.stepStore.Update(step); err != nil {
			ts.logger.Warn("failed to persist unreviewed stamp",
				"step_id", step.ID, "reason", reason, "error", err)
		}
	}
	if err := ts.stepStore.SetState(step.ID, task.StepCompleted); err != nil {
		ts.logger.Error("Failed to set step completed",
			"step_id", step.ID, "reason", reason, "error", err)
	}
	ts.logger.Info("Step terminalized without a validation flow",
		"step_id", step.ID, "reason", reason)
}

// filterRetryLimiter is the seam for the filter-retry cap (output-filters
// tree, leaf 03). The production implementation is leaf 04's config
// snapshot; tests supply fixed values. Nil limiter = default cap so the
// exhaustion terminus stays reachable without wiring.
type filterRetryLimiter interface {
	MaxFilterRetries() int
}

// defaultMaxFilterRetries is the filter-rejection requeue cap when no
// limiter is wired (master.md Contract 3: default 2).
const defaultMaxFilterRetries = 2

// maxFilterRetries returns the effective filter-retry cap.
func (ts *TacticalScheduler) maxFilterRetries() int {
	if ts.filterRetryLimiter == nil {
		return defaultMaxFilterRetries
	}
	if n := ts.filterRetryLimiter.MaxFilterRetries(); n > 0 {
		return n
	}
	return defaultMaxFilterRetries
}

// filtersEnabledFor reports whether the output-filter stage applies to this
// step. Leaf 04 owns the config snapshot (output_filters.enabled +
// filters); until it lands, the stage is scoped by whether the chain can
// meaningfully judge the step - a step with no tool hint gets no filter
// pass, mirroring the evidence gate's per-hint validator lookup. This
// predicate is the single place leaf 04 narrows with the config snapshot;
// a nil chain already means the stage is skipped entirely.
//
// Conversational intents are excluded from the script linters' blast
// radius (runs 33-35: a chat/recall/status reply narrating work inside a
// ```js fence fails node --check and the whole turn collapses to the
// checker error). The linters judge CODE-PRODUCING steps: code, debug,
// review, plan/quickplan. json_format and language_en still apply to
// every step with a hint — but the lint stage is skipped for chat-shaped
// intents by the lint filters' own Applies gate below (lintGuard).
func filtersEnabledFor(step *task.TaskStep) bool {
	return step != nil && step.ToolHint != ""
}

// lintIntentSet is the intent set the script linters (lint_go, lint_python,
// lint_js) are allowed to judge. Anything else (chat, recall, status,
// platform, report, unknown) produces prose, and a prose reply inside a
// code fence is a labeling mistake — not a syntax error to fail a turn on.
var lintIntentSet = map[string]bool{
	string(IntentCode):      true,
	string(IntentDebug):     true,
	string(IntentReview):    true,
	string(IntentPlan):      true,
	string(IntentQuickPlan): true,
}

// lintGuard reports whether a step's intent permits script-lint filtering.
// Steps without a recognized conversational hint keep the legacy behavior
// (linted) so unknown integrations do not silently lose coverage.
func lintGuard(step *task.TaskStep) bool {
	if step == nil {
		return false
	}
	hint := step.ToolHint
	if lintIntentSet[hint] {
		return true
	}
	switch IntentType(hint) {
	case IntentChat, IntentRecall, IntentStatus, IntentPlatform, IntentReport, IntentUnknown:
		return false
	}
	return true
}

// SetFilterChain wires the milter-style output-filter chain into the
// step-completion path (output-filters tree, leaf 03). The nil guard follows
// the repo's typed-nil convention for *Set methods: a nil pointer (including
// a typed-nil *validator.FilterChain arriving through an interface) is
// IGNORED, leaving the stage disabled - a disabled chain must mean
// byte-identical legacy behavior, not a panic at the call site.
func (ts *TacticalScheduler) SetFilterChain(fc *validator.FilterChain) {
	if fc != nil {
		ts.filterChain = fc
	}
}

// SetFilterRetryLimiter wires the filter-retry cap source (output-filters
// tree, leaf 04: the production implementation is the config snapshot
// satisfying MaxFilterRetriesOrDefault). Nil-guarded per the repo's
// typed-nil convention: a nil limiter leaves the defaultMaxFilterRetries
// fallback in place.
func (ts *TacticalScheduler) SetFilterRetryLimiter(limiter filterRetryLimiter) {
	if limiter != nil {
		ts.filterRetryLimiter = limiter
	}
}

// filterRetryCount returns the effective filter-retry count for a step:
// max(in-memory counter, persisted FilterRetryCount field). Same defensive
// shape as validationRetryCount; the persisted column (leaf 03 Task 1)
// makes the field authoritative across daemon restarts.
func (ts *TacticalScheduler) filterRetryCount(step *task.TaskStep) int {
	ts.filterRetryMu.Lock()
	defer ts.filterRetryMu.Unlock()
	return ts.filterRetries[step.ID]
}

// bumpFilterRetry increments the in-memory filter-retry counter for a step
// and returns the new value.
func (ts *TacticalScheduler) bumpFilterRetry(stepID string) int {
	ts.filterRetryMu.Lock()
	defer ts.filterRetryMu.Unlock()
	ts.filterRetries[stepID]++
	return ts.filterRetries[stepID]
}

// clearFilterRetries drops the filter-retry counter for a step that reached
// a terminal verdict (exhaustion or a clean pass), so a later re-created
// step ID reuse cannot inherit stale accounting.
func (ts *TacticalScheduler) clearFilterRetries(stepID string) {
	ts.filterRetryMu.Lock()
	defer ts.filterRetryMu.Unlock()
	delete(ts.filterRetries, stepID)
}

// terminalizeStepFailedAfterFilter finishes the terminalization of a step
// that exhausted its filter retries: terminal event, failed-jobs counter,
// and task finalization (the same duties the validation-exhaustion branch
// gets from the completion flow it falls through to). A filter-exhausted
// step must not ride the rest of the completion invocation - review would
// re-process a FAILED step - so this helper owns everything terminal here.
func (ts *TacticalScheduler) terminalizeStepFailedAfterFilter(step *task.TaskStep) {
	// Terminal event with the step's failed state (never "completed").
	ts.publishEvent("task.step_completed", map[string]any{
		KeyTaskID: step.TaskID,
		KeyStepID: step.ID,
		"state":   string(task.StepFailed),
		"result":  truncateString(step.FilterError, 200),
	})

	// Failure-seam mirror (statemachine-remediation follow-on to a94995c8):
	// task.step_failed is the producer the plan handler's OnStepFailed
	// (PhaseFailed writer, audit M-6) subscribes to. Same payload keys as
	// the completed publish above — the failure reason rides `result`, the
	// completed payload's analog; no schema invention.
	ts.publishEvent("task.step_failed", map[string]any{
		KeyTaskID: step.TaskID,
		KeyStepID: step.ID,
		"state":   string(task.StepFailed),
		"result":  truncateString(step.FilterError, 200),
	})

	if err := ts.taskStore.IncrementFailedJobs(step.TaskID); err != nil {
		ts.logger.Error("Failed to increment failed jobs after filter exhaustion",
			"step_id", step.ID, "error", err)
	}

	// Recount and finalize the task honestly: any failed step fails the
	// task (2026-09-04 finding F2). Same shape as the completion-flow
	// finalization the validation-exhaustion branch relies on.
	if _, _, _, recountErr := ts.taskStore.RecountJobs(step.TaskID); recountErr != nil {
		ts.logger.Error("Failed to recount jobs after filter exhaustion",
			"task_id", step.TaskID, "error", recountErr)
	}
	t, terr := ts.taskStore.GetByID(step.TaskID)
	if terr != nil || t == nil {
		ts.logger.Error("Failed to reload task after filter exhaustion",
			"task_id", step.TaskID, "error", terr)
		return
	}
	if !t.State.IsTerminal() {
		t.SetState(task.StateFailed)
		if err := ts.taskStore.Update(t); err != nil {
			ts.logger.Error("Failed to set task failed after filter exhaustion", "error", err)
		}
		// Issue #272 dep-cascade producer: this task just terminalized
		// FAILED — park its still-pending dependent tasks at blocked.
		ts.blockPendingDependents(step.TaskID, "blocker task failed (output-filter exhaustion)")
	}
	ts.cleanupValidationGateCounter(step.TaskID)
	ts.publishEvent("task.failed", map[string]any{
		KeyTaskID:                step.TaskID,
		"name":                   t.Name,
		"failed_jobs":            t.FailedJobs,
		KeyCompletedJobs:         t.CompletedJobs,
		KeyTotalJobs:             t.TotalJobs,
		"failed_step":            step.ID,
		string(MessageTypeError): step.FilterError,
		"linked_sessions":        t.LinkedSessions,
	})
}

// completionFreshChecker is the optional queue capability the stale-completion
// guard probes for: "does this job still accept a completion presented for THIS
// execution attempt?"
//
// It is declared HERE, structurally, rather than in internal/queue, for two
// reasons. (1) Go interfaces are satisfied structurally, so a queue that grows
// the method satisfies this one with no edit on either side — the guard
// upgrades itself the moment the queue can answer the attempt question. (2)
// The queue owns the authoritative predicate (it folds in state AND the claim
// token/epoch); re-implementing that logic in internal/agent would create a
// second, driftable copy of the freshness rule — exactly the disagreement H5
// is about.
//
// ok=false means the job could not be read (deleted/dead row, store error).
// Callers must then fail OPEN, preserving the pre-existing behaviour: a dead
// job cannot be completed, so dropping it is neither correct nor necessary.
type completionFreshChecker interface {
	// CompletionIsFresh reports whether a completion for jobID presented on
	// behalf of claimToken should be treated as fresh. An empty claimToken
	// means "caller holds no attempt" and asks the state-only predicate.
	CompletionIsFresh(ctx context.Context, jobID, claimToken string) (fresh, ok bool)
}

// stepEnvelopeTokenUsage decodes the step-job completion envelope's
// token_usage key (C-D2): the structured contract object
// {input_tokens,output_tokens,cached_tokens,reasoning_tokens,cost_usd} or
// the pre-C-D2 bare integer total some legacy producers/tests still emit
// (decoded as legacyScalar, input=tokens so Total() is the scalar).
type stepEnvelopeTokenUsage struct {
	usage        task.TokenUsage
	legacyScalar bool
}

// UnmarshalJSON accepts both the C-D2 object shape and a bare integer.
func (u *stepEnvelopeTokenUsage) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] == '{' {
		if err := json.Unmarshal(trimmed, &u.usage); err != nil {
			return err
		}
		return nil
	}
	var total int64
	if err := json.Unmarshal(trimmed, &total); err != nil {
		return err
	}
	u.usage.InputTokens = total
	u.legacyScalar = true
	return nil
}

// applyEnvelopeTokenUsage records a completed step's token usage once via
// task.Store.ApplyStepTokenUsage (step + parent task in one transaction;
// idempotent per step). Structured envelopes carry the usage object; legacy
// scalar envelopes (pre-C-D2 bare integer total) carry it as InputTokens —
// both ride the SAME idempotent transaction, so a retried completion that
// reloads a step already carrying token_usage can never double-add to the
// task. When a structured envelope carries no usage, the step turn's own LLM
// ledger rows are summed from metrics by the step-scoped trace id
// ("stp-<stepID>", stepJobTraceContext in internal/daemon, stamped onto
// every request by loop_failover.go). Returns nil when the usage was recorded
// (or there was nothing to record) and a non-nil error when the store
// rejected the write — accounting never fails a completion, but the caller
// logs the gap instead of it vanishing (B-07: the old bool contract was
// documentation-only — both call sites discarded it — and a failed apply left
// step.TokenUsage == 0 with only a Warn no caller could observe).
func (ts *TacticalScheduler) applyEnvelopeTokenUsage(ctx context.Context, step *task.TaskStep, env stepEnvelopeTokenUsage) error {
	if step == nil {
		return nil
	}
	usage := env.usage
	fromMetrics := false
	if !env.legacyScalar && usage.Total() <= 0 {
		usage = ts.stepUsageFromMetrics(ctx, step.ID)
		fromMetrics = true
	}
	if usage.Total() <= 0 {
		return nil
	}
	if step.TokenUsage != 0 {
		// A retried attempt: the step still carries the earlier attempt's
		// usage (the C-05 attempt reset clears only the timestamps), so the
		// old blanket "already recorded" no-op silently dropped attempt 2's
		// spend from the step and task totals (B-03). Record only the
		// additional spend so the retry lands like a first attempt.
		delta := usage
		if fromMetrics {
			// The metrics sum is cumulative across the step's attempts;
			// subtract what is already recorded so a repeat is a no-op.
			recorded := task.TokenUsage{InputTokens: int64(step.TokenUsage)}
			if parsed, perr := task.ParseTokenUsageJSON(step.TokenUsageJSON); perr == nil && !parsed.IsZero() {
				recorded = parsed
			}
			delta = usage.Subtract(recorded)
		}
		if delta.Total() <= 0 {
			return nil
		}
		newTotal, newJSON, derr := ts.taskStore.ApplyStepTokenUsageDelta(step.ID, delta)
		if derr != nil {
			return fmt.Errorf("accrue retried step token usage for %s: %w", step.ID, derr)
		}
		step.TokenUsage = int(newTotal)
		step.TokenUsageJSON = newJSON
		ts.logger.Debug("Accrued retried step token usage",
			"step_id", step.ID,
			"delta_tokens", delta.Total(),
			"tokens", step.TokenUsage,
		)
		return nil
	}
	if err := ts.taskStore.ApplyStepTokenUsage(step.ID, usage); err != nil {
		return fmt.Errorf("apply step token usage for %s: %w", step.ID, err)
	}
	step.TokenUsage = int(usage.Total())
	if encoded, err := json.Marshal(usage); err != nil {
		ts.logger.Warn("Failed to marshal step token usage json",
			"step_id", step.ID, "error", err)
	} else {
		step.TokenUsageJSON = string(encoded)
	}
	ts.logger.Debug("Applied step token usage",
		"step_id", step.ID,
		"tokens", usage.Total(),
		"cost_usd", usage.CostUSD,
	)
	return nil
}

// stepUsageFromMetrics sums the LLM ledger rows for one step job's turn.
// Best-effort: a nil metrics store or a query error yields the zero usage
// (completion never fails on usage accounting).
func (ts *TacticalScheduler) stepUsageFromMetrics(ctx context.Context, stepID string) task.TokenUsage {
	if ts.metricsStore == nil || stepID == "" {
		return task.TokenUsage{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var usage task.TokenUsage
	err := ts.metricsStore.DB().QueryRowContext(ctx, `
		SELECT COALESCE(SUM(tokens_sent), 0),
		       COALESCE(SUM(tokens_received), 0),
		       COALESCE(SUM(tokens_cached), 0),
		       COALESCE(SUM(reasoning_tokens), 0),
		       COALESCE(SUM(cost_usd), 0)
		FROM llm_calls
		WHERE trace_id = ?`, "stp-"+stepID,
	).Scan(&usage.InputTokens, &usage.OutputTokens, &usage.CachedTokens, &usage.ReasoningTokens, &usage.CostUSD)
	if err != nil {
		ts.logger.Warn("Failed to sum step token usage from metrics",
			"step_id", stepID, "error", err)
		return task.TokenUsage{}
	}
	return usage
}

// OnJobCompleted handles a completed job by updating the step, promoting
// newly unblocked steps, and checking task completion.
// claimToken is the attempt token carried by the queue.job.completed event
// (bughunt H2). It is EMPTY on the token-less legacy shape, in which case the
// guard degrades to the state-only predicate — a weaker but still-correct check.
func (ts *TacticalScheduler) OnJobCompleted(ctx context.Context, jobID string, result json.RawMessage, claimToken ...string) error {
	startTime := time.Now()

	// Find step by job ID
	step, err := ts.getStepByJobID(jobID)
	if err != nil {
		return fmt.Errorf("failed to find step for job %s: %w", jobID, err)
	}
	if step == nil {
		ts.logger.Debug("No step found for completed job", "job_id", jobID)
		return nil // Not a step-backed job, ignore
	}

	// Issue #258: the boot-time RecoverStaleTasks sweep force-failed this
	// step (result daemon_shutdown) before the queue reclaim re-ran it. The
	// completion now arriving IS the resumed execution — the step's honest
	// state is whatever THIS execution produced, so clear the stale boot
	// artifact and let the normal completion flow (filters → validation →
	// review → terminalization → task finalization) decide the outcome.
	// Without this, "Step already terminal; skipping review
	// terminalization" kept the stale failed state and the task row read
	// failed while the work completed (the kill9-resume-01 e2e shape).
	// A stale-completion guard rejection below leaves the row untouched.
	if step.State == task.StepFailed && isBootAbandonedShutdownRow(step) {
		ts.logger.Info("clearing boot-sweep artifact on resumed step completion",
			"step_id", step.ID,
			"task_id", step.TaskID,
			"job_id", jobID,
		)
		step.State = task.StepRunning
		if err := ts.stepStore.SetState(step.ID, task.StepRunning); err != nil {
			ts.logger.Warn("failed to clear boot-sweep step state", "step_id", step.ID, "error", err)
		}
		if t, terr := ts.taskStore.GetByID(step.TaskID); terr == nil && t != nil && t.State == task.StateFailed {
			// The task row carries the same boot-sweep verdict (the sweep
			// force-fails the row too). The FROZEN transition table gives
			// failed NO out-edges (G-RTS F10), so this uses the M-3
			// registry precedent: a boot artifact, by definition written
			// while no execution owned the task, must not own the outcome
			// of the resumed run — set the state directly (SetState,
			// unchecked) and record why. A task failed by any OTHER path
			// keeps its state because only the sweep's daemon_shutdown
			// stamp (checked above) evidences the boot artifact; the
			// resumed completion that follows re-finalizes the row through
			// the ordinary finalization block (allDone -> completed/failed,
			// honest). Resurrecting a failed task whose reclaim resumed it
			// is exactly the resumed-mission shape issue #258 names.
			ts.logger.Info("resurrecting boot-sweep-failed task for resumed completion",
				"task_id", step.TaskID)
			t.SetState(task.StateExecuting)
			if uerr := ts.taskStore.Update(t); uerr != nil {
				ts.logger.Warn("boot-sweep task resurrect persist failed", "task_id", step.TaskID, "error", uerr)
			}
		}
		// The boot sweep also force-failed every OTHER non-terminal step of
		// this task (including steps that never started — the sweep's SQL is
		// per-task, not per-step-job). The reclaim re-runs only the resumed
		// turn's own job, so those sibling rows would stay StepFailed with
		// the sentinel forever and block AreAllCompleted's success-only
		// rule (the task would hang executing). A FAILED step whose result
		// is still the sentinel AND that never ran in this resumed turn is
		// the sweep's own blanket: reset it to pending so the scheduler's
		// ordinary promote path owns it. A step the resumed turn already
		// completed, or a real failure (any other result), is untouched.
		if steps, serr := ts.stepStore.ListByTaskID(step.TaskID); serr == nil {
			for _, sib := range steps {
				if sib == nil || sib.ID == step.ID {
					continue
				}
				if sib.State == task.StepFailed && isBootAbandonedShutdownRow(sib) {
					if rerr := ts.stepStore.SetState(sib.ID, task.StepPending); rerr != nil {
						ts.logger.Warn("boot-sweep sibling reset failed", "step_id", sib.ID, "error", rerr)
					} else {
						// The sweep's recount wrote the sibling into
						// failed_jobs; restore the total to include the
						// resurrected step so the completion gate's count
						// parity (CompletedJobs == TotalJobs) is honest.
						if ierr := ts.taskStore.IncrementTotalJobs(step.TaskID); ierr != nil {
							ts.logger.Warn("boot-sweep sibling total_jobs increment failed",
								"task_id", step.TaskID, "error", ierr)
						}
						ts.logger.Info("reset boot-sweep-failed sibling step to pending",
							"step_id", sib.ID, "task_id", step.TaskID)
					}
				}
			}
		}
	}

	// B2 stale-completion guard: jobs keep the same ID across Retry/Requeue,
	// so a completion event for a job that is no longer claimed/processing
	// (it was requeued for attempt 2, or already completed) is stale. The
	// step-state shape alone cannot discriminate — StepScheduled is the
	// de-facto in-flight state (dispatch sets it and StepRunning is never
	// set) — so the queue job's state is authoritative. Guard runs only
	// when a queue is wired (always the case in production).
	//
	// H5: job STATE alone is not sufficient once a cluster reclaim can reset
	// a still-executing job to 'pending' and another worker re-claim it under
	// a NEWER attempt. State then reads 'claimed' — "accept" — while the
	// in-flight worker holds the OLDER attempt, and its completion would be
	// processed as fresh, terminalizing the step with a result the queue has
	// already superseded. So the guard asks the ATTEMPT question, not the
	// state question, and keys on the claim token the worker carried.
	//
	// Layer 1 (attempt-aware): when the queue can answer "is this completion
	// fresh for THIS attempt" (completionFreshChecker), the queue's own
	// predicate decides — it already folds in state AND token, with the
	// token-less state-only fallback for callers that hold no attempt. Layer 2
	// (state-only): any queue without that capability falls back to the
	// original state test, so the guard is CORRECT UNDER BOTH SHAPES: an
	// epoch/token-aware queue is consulted and honoured; a state-only queue
	// keeps exactly the pre-H5 behaviour. Neither layer is ever weaker than
	// the other, and the original bug stays blocked on both: a requeued or
	// failed job reads 'pending'/'failed', which BOTH layers reject.
	if ts.queue != nil {
		if checker, isAttemptAware := ts.queue.(completionFreshChecker); isAttemptAware {
			// The queue owns the freshness verdict — never a local
			// re-implementation of the token/state rule. The token comes from
			// the event when the publisher carries one (queue.job.completed
			// publishes claim_token since bughunt H2); an older publisher
			// leaves it empty and the store's state-only predicate applies,
			// which is the weaker-but-correct fallback.
			attempt := ""
			if len(claimToken) > 0 {
				attempt = claimToken[0]
			}
			if fresh, ok := checker.CompletionIsFresh(ctx, jobID, attempt); ok && !fresh {
				ts.logger.Warn("stale completion event for superseded attempt",
					"job_id", jobID,
					"step_id", step.ID,
				)
				return nil // without processing: no result write, no events
			}
		} else if job, jobErr := ts.queue.Get(ctx, jobID); jobErr == nil && job != nil &&
			job.State != queue.StateClaimed && job.State != queue.StateProcessing &&
			job.State != queue.StateCompleted {
			// pending/failed = the job was requeued or failed after the
			// event's attempt: stale. (Dead jobs never reach this check:
			// moveToDead DELETES the row, so Get returns nil and the guard
			// fails open — acceptable, dead jobs cannot be completed.)
			// StateCompleted is FRESH, not stale — PersistentQueue.Complete
			// sets 'completed' BEFORE publishing the event, so every
			// legitimate completion observes 'completed' here.
			ts.logger.Warn("stale completion event for requeued job",
				"job_id", jobID,
				"step_id", step.ID,
				"state", string(job.State),
			)
			return nil // without processing: no result write, no events
		}
	}

	// Result decode + IC1 per-step tool-call ledger persist. Placed BEFORE
	// the pair-managed branch below so EVERY completion path (pair and
	// non-pair) records the ledger (UAC DM-5: the pair branch used to return
	// before the old IC1 block, so pair-managed steps never persisted the
	// tool_calls their job result carried).
	resultStr := ""
	if result != nil {
		resultStr = string(result)
	}

	// NEW: Extract evidence from result before validation. Decoded here (not in
	// the non-pair path) so the tool-call ledger below can persist on every
	// completion path.
	var execResult struct {
		Success bool   `json:"success"`
		Result  any    `json:"result,omitempty"`
		Error   string `json:"error,omitempty"`
		// Evidence is the legacy typed-evidence envelope (tool executors
		// that return models.Evidence arrays directly).
		Evidence []models.Evidence `json:"evidence,omitempty"`
		// ToolEvidence is the tool-issued evidence projection from the
		// daemon job processor (e2e run 7 rkl3Th): collected from
		// tool.execution.complete bus events, so it reflects what tools
		// ACTUALLY did rather than what the model narrates. Unlike the
		// narrated "evidence" array in a report, this cannot be
		// hallucinated without a real execution behind it.
		ToolEvidence []models.Evidence `json:"tool_evidence,omitempty"`
		// Claims are the parsed report's accomplished entries — the
		// model's narration, checked against ToolEvidence below.
		Claims []string `json:"claims,omitempty"`
		// TokenUsage is the step-job envelope's token usage (C-D2):
		// {input_tokens,output_tokens,cached_tokens,reasoning_tokens,
		// cost_usd}. A bare integer (pre-C-D2) still decodes as the
		// legacy scalar total.
		TokenUsage stepEnvelopeTokenUsage `json:"token_usage,omitempty"`
		// SuggestedNextHint is the finished step's ADVISORY successor
		// suggestion (agent-routing tree leaf 03), placed on the envelope
		// by the daemon's step-job processor. Adopted below: persisted onto
		// the step and measured via one routing.telemetry event. Nothing
		// consumes it for routing in this tree.
		SuggestedNextHint string `json:"suggested_next_hint,omitempty"`
		// ToolCalls is the IC1 per-step tool-call ledger drained by the
		// daemon's step-job processor from tool.execution.complete events.
		// Persisted onto the step row via SetToolCalls below.
		ToolCalls []task.StepToolCall `json:"tool_calls,omitempty"`
	}
	// AGENT-14 FIX: Guard against nil result passed to json.Unmarshal,
	// which can return a misleading error or panic depending on the decoder.
	if result != nil {
		if err := json.Unmarshal(result, &execResult); err != nil {
			ts.logger.Debug("Failed to parse execution result", "step_id", step.ID, "error", err)
		}
	}

	// IC1 per-step tool-call ledger: persist the ordered call records
	// drained from the executor's tool.execution.complete stream. Dedicated
	// SetToolCalls writer (the full-width Update path does not touch
	// tool_calls), so later Updates in this flow cannot erase it. Runs for
	// the pair-managed path too (DM-5) — those steps' jobs carry the same
	// tool_calls from the daemon processor.
	if len(execResult.ToolCalls) > 0 {
		if err := ts.stepStore.SetToolCalls(step.ID, execResult.ToolCalls); err != nil {
			ts.logger.Warn("Failed to persist step tool calls", "step_id", step.ID, "error", err)
		} else {
			step.ToolCalls = execResult.ToolCalls
			ts.logger.Debug("Persisted step tool-call ledger",
				"step_id", step.ID,
				"call_count", len(execResult.ToolCalls),
			)
		}
	}

	// Check if this step belongs to a pair session
	if ts.pairManager != nil {
		if session, isPair := ts.pairManager.GetSessionByStep(step.ID); isPair {
			ts.logger.Info("Pair-managed step completed, delegating to PairManager",
				"step_id", step.ID,
				KeyTaskID, step.TaskID,
				"session_id", session.ID,
			)

			// Release the slot scheduleStep acquired for this step, if any.
			// Pair steps are not scheduled through scheduleStep, so a step
			// with no lease is a no-op and cannot steal another job's token.
			ts.releaseStepSlot(step.ID)

			// Store result
			if err := ts.stepStore.SetResult(step.ID, resultStr); err != nil {
				ts.logger.Error("Failed to set pair step result", "step_id", step.ID, "error", err)
			}

			// Token usage (C-D2): pair steps return before the shared
			// completion aggregation below, so record the envelope usage
			// here (idempotent per step, step + task in one transaction).
			if uerr := ts.applyEnvelopeTokenUsage(ctx, step, execResult.TokenUsage); uerr != nil {
				ts.logger.Warn("Failed to apply step token usage",
					"step_id", step.ID, "error", uerr)
			}

			// Mark step completed. F3 (2026-09-12 bughunt): the
			// pair-managed path hands the step straight back to the
			// PairManager without any validation/review flow; the
			// task-level gate no longer blocks a missing Validated flag
			// (see the gate scoping in the finalize block).
			ts.terminalizeStepCompleted(step, "pair-managed step handed back to PairManager", false)

			// Run next pair round asynchronously. The error return is
			// deliberately discarded: this is a fire-and-forget round with
			// no caller to receive it (RunRound logs failures on its own
			// session path). The detached context is intentional: the round
			// must outlive the step job's request context.
			//nolint:errcheck,gosec // fire-and-forget round + detached context, see comment above
			go ts.pairManager.RunRound(context.Background(), session.ID)

			return nil
		}
	}

	// Release the slot scheduleStep acquired for this step, unless a
	// retry requeue below keeps it. The retried job does not acquire
	// again; releasing here and again on the later completion steals
	// another job's token. Capture the ID before step is reassigned.
	heldStepID := step.ID
	releaseSlot := true
	defer func() {
		if releaseSlot {
			ts.releaseStepSlot(heldStepID)
		}
	}()

	// Terminal completion: drop any quota-deferral counters for this step.
	ts.clearQuotaDeferrals(step.ID)

	// Store the result (already decoded above, before the pair branch).
	if err := ts.stepStore.SetResult(step.ID, resultStr); err != nil {
		ts.logger.Error("Failed to set step result", "step_id", step.ID, "error", err)
	} else {
		step.Result = resultStr
	}

	// Update step with evidence before validation. Tool-issued evidence
	// wins over the legacy envelope when both are present.
	if len(execResult.ToolEvidence) > 0 {
		step.Evidence = execResult.ToolEvidence
		if err := ts.stepStore.Update(step); err != nil {
			ts.logger.Error("Failed to persist tool evidence", "step_id", step.ID, "error", err)
		}
		ts.logger.Info("Extracted tool-issued evidence from execution result",
			"step_id", step.ID,
			"evidence_count", len(execResult.ToolEvidence),
		)
	} else if hasMeaningfulEvidence(execResult.Evidence) {
		step.Evidence = execResult.Evidence
		// Persist evidence to step store
		if err := ts.stepStore.Update(step); err != nil {
			ts.logger.Error("Failed to persist step evidence", "step_id", step.ID, "error", err)
		}
		ts.logger.Debug("Extracted evidence from execution result",
			"step_id", step.ID,
			"evidence_count", len(execResult.Evidence),
		)
	} else if len(execResult.Evidence) > 0 {
		// F8 (2026-09-12 bughunt): the daemon's step-job envelope encodes
		// `evidence` as a []string of prose (components.go buildStepResult),
		// so decoding into []models.Evidence leaves a one-element slice
		// holding a ZERO-VALUE Evidence (Go keeps the element and reports
		// an UnmarshalTypeError). Persisting that artifact stored `[{}]` as
		// the step's evidence and defeated every len(step.Evidence)==0
		// guard downstream. Drop it instead of storing it.
		ts.logger.Debug("Discarding zero-value evidence decode artifact",
			"step_id", step.ID,
			"entries", len(execResult.Evidence),
		)
	}

	// Token usage (C-D2): envelope usage (structured object OR legacy
	// scalar total) is applied to the step and parent task in ONE
	// idempotent transaction later, after every requeue branch has
	// returned, so a validation-retried step's turn trace rows all land
	// once and a retried legacy completion cannot double-add a step's
	// already-recorded token_usage to the task.

	// Successor hint adoption (agent-routing tree leaf 03): a non-empty
	// advisory suggested_next_hint on the completion envelope is persisted
	// onto the step and measured with ONE routing.telemetry event. Purely
	// observability — nothing in this tree reads the field for routing; the
	// sanctioned next-step channel remains request_handoff.
	if execResult.SuggestedNextHint != "" {
		step.SuggestedNextHint = execResult.SuggestedNextHint
		if err := ts.stepStore.Update(step); err != nil {
			// Log-only, matching the neighboring evidence-persist error
			// handling: a failed advisory write must never fail the step.
			ts.logger.Warn("Failed to persist step successor hint", "step_id", step.ID, "error", err)
		}
		ts.publishEvent("routing.telemetry", map[string]any{
			"step_id":             step.ID,
			"task_id":             step.TaskID,
			"suggested_next_hint": step.SuggestedNextHint,
		})
		ts.logger.Debug("Adopted successor hint from step result",
			"step_id", step.ID,
			"suggested_next_hint", step.SuggestedNextHint,
		)
	}

	// Claim-vs-evidence contract (e2e run 7 rkl3Th): the step claims file
	// side-effects ("Created file hello.txt") but carries NO tool-issued
	// evidence — the narration is unverified; mark it rather than let a
	// fabricated report ride forward as ground truth. Complements the
	// loop-layer anti-hallucination nudge (which retried the turn): this
	// is the record-level backstop for whatever still arrives.
	//
	// F8: the predicate is the structural one — `len(step.Evidence) == 0`
	// was never true for a daemon step job (zero-value decode artifact),
	// so this whole branch was unreachable in production.
	claimMarked := false
	if len(execResult.Claims) > 0 && !hasMeaningfulEvidence(step.Evidence) && ts.claimsFileSideEffects(execResult.Claims) {
		step.Validated = false
		step.ValidationError = "file side-effect claims without tool-issued evidence (unverified narration)"
		claimMarked = true
		if err := ts.stepStore.Update(step); err != nil {
			ts.logger.Warn("failed to persist unverified step", "step_id", step.ID, "error", err)
		}
		ts.logger.Warn("Step claims file side-effects with no tool evidence; marking unverified",
			"step_id", step.ID,
			"claims", len(execResult.Claims),
		)
		// Do NOT fail the step (the work may genuinely be done by
		// non-file tools or already-present artifacts); mark it so
		// downstream consumers can tell unverified narration from a
		// validated result, and let the normal completion flow proceed.
		//
		// F4/F50 (2026-09-12 bughunt): this used to `return nil` here,
		// which skipped the step state transition, the step_completed
		// publish, IncrementCompletedJobs, PromoteReadySteps and the whole
		// task-finalization block — the step stayed non-terminal forever
		// and the task never left executing. Fall through instead; the
		// standing ValidationError is what the task-level gate acts on.
	}

	// ------------------------------------------------------------------
	// OUTPUT FILTER CHAIN (stage 3 of the frozen post-step pipeline,
	// output-filters tree leaf 03, master.md Contract 4). Order is FROZEN:
	//
	//   1. step job result arrives
	//   2. claim-vs-evidence marking (above)
	//   3. OUTPUT FILTER CHAIN (here)
	//   4. evidence validation gate (below)
	//   5. ReviewStep policy/reviewer
	//   6. adversarial verification
	//
	// The filter chain validates/repairs RESULT CONTENT (JSON shape,
	// language, lint); the evidence gate below validates SIDE-EFFECTS.
	// Neither substitutes for the other and the order never swaps: filters
	// must repair content BEFORE the evidence gate reads the result, and a
	// rejection must requeue without consuming a validation retry (the
	// two retry classes are independent - master.md Contract 3).
	//
	// Disabled path (no chain wired, leaf 04 owns the config): skipped
	// entirely - zero invocations, zero log lines, byte-identical to the
	// pre-filter completion path.
	// ------------------------------------------------------------------
	if ts.filterChain != nil && filtersEnabledFor(step) && lintGuard(step) {
		chainResult := ts.filterChain.Run(ctx, step, step.Result)

		// Every filter action is logged with its stage so the ordering
		// contract is observable from logs alone (Contract 4: a rejection
		// that does not name its stage in the log is a bug). The Actions
		// slice is logged verbatim; rejections additionally Warn.
		if chainResult.Rejected == nil {
			ts.logger.Info("output filter action",
				"stage", "output_filter",
				"filter", "filter_chain",
				"pass", chainResult.Passes,
				"action", "pass",
				"step_id", step.ID,
				"actions", chainResult.Actions,
			)
		} else {
			ts.logger.Warn("output filter rejected step",
				"stage", "output_filter",
				"filter", chainResult.Rejected.Filter,
				"pass", chainResult.Passes,
				"action", "fail",
				"step_id", step.ID,
				"reason", chainResult.Rejected.Reason,
				"actions", chainResult.Actions,
			)
		}

		if chainResult.Rejected != nil {
			rejected := chainResult.Rejected

			// Independent filter retry accounting (master.md Contract 3):
			// a filter rejection consumes a FILTER retry, never a
			// validation retry, and vice versa. The requeue sequence below
			// mirrors the validation-retry block EXACTLY (bump ->
			// stepStore.Update with Warn-on-failure -> rebuild payload from
			// the persisted step -> enqueue -> SetState(scheduled) ->
			// SetJobID) so a filter-retry job re-stamps identically to the
			// first schedule.
			//
			// Unlike the persisted ValidationRetryCount (which the store
			// never writes, hence validationRetries' in-memory half being
			// load-bearing), FilterRetryCount HAS a store column, so
			// stepStore.Update below persists the bump durably: the
			// exhaustion terminus survives a process restart.
			maxRetries := ts.maxFilterRetries()
			retryCount := step.FilterRetryCount
			if mem := ts.filterRetryCount(step); mem > retryCount {
				retryCount = mem
			}
			if retryCount < maxRetries {
				step.FilterRetryCount = retryCount + 1
				step.FilterError = rejected.Reason
				ts.bumpFilterRetry(step.ID)
				if err := ts.stepStore.Update(step); err != nil {
					ts.logger.Warn("failed to persist step filter retry count", "step_id", step.ID, "error", err)
				}

				retryPayload := stepJobPayloadFromStep(step)
				retryJob, jobErr := queue.NewJob(queue.JobTypeProjectTask, retryPayload)
				if jobErr != nil {
					ts.logger.Error("Failed to create filter-retry job", "step_id", step.ID, "error", jobErr)
					return fmt.Errorf("output filter rejected step and retry job creation failed: %w", jobErr)
				}
				retryJob.WithTaskID(step.TaskID).WithAgentID(step.AgentID)

				if enqueueErr := ts.queue.Enqueue(ctx, retryJob); enqueueErr != nil {
					ts.logger.Error("Failed to enqueue filter-retry job", "step_id", step.ID, "error", enqueueErr)
					return fmt.Errorf("output filter rejected step and retry enqueue failed: %w", enqueueErr)
				}

				// Reset step state to scheduled for retry
				if err := ts.stepStore.SetState(step.ID, task.StepScheduled); err != nil {
					ts.logger.Error("Failed to reset step state for filter retry", "step_id", step.ID, "error", err)
				}
				if err := ts.stepStore.SetJobID(step.ID, retryJob.ID); err != nil {
					ts.logger.Error("Failed to update step job_id for filter retry", "step_id", step.ID, "error", err)
				}

				ts.logger.Info("output filter action",
					"stage", "output_filter",
					"filter", rejected.Filter,
					"pass", chainResult.Passes,
					"action", "fail",
					"step_id", step.ID,
					"reason", rejected.Reason,
					"retry_count", step.FilterRetryCount,
					"max_retries", maxRetries,
				)
				ts.publishEvent("task.filter_retry", map[string]any{
					KeyTaskID:                step.TaskID,
					KeyStepID:                step.ID,
					"retry_count":            step.FilterRetryCount,
					"max_retries":            maxRetries,
					string(MessageTypeError): rejected.Reason,
				})
				// The retry job occupies the slot acquired at schedule. Do not
				// release it here; the later terminal completion releases once.
				releaseSlot = false
				return nil // Don't proceed to completion; step will be retried
			}

			// Retry cap exhausted: the step finalizes FAILED with the
			// filter Reason as the error text (master.md Contract 3),
			// mirroring the validation-exhaustion terminus (F51 + F10):
			// persist the verdict, cascade the blockage, and STOP the
			// completion flow for this invocation.
			ts.logger.Warn("output filter action",
				"stage", "output_filter",
				"filter", rejected.Filter,
				"pass", chainResult.Passes,
				"action", "rejected_exhausted",
				"step_id", step.ID,
				"reason", rejected.Reason,
				"retry_count", step.FilterRetryCount,
				"max_retries", maxRetries,
			)
			// Terminal HERE, not fall-through: unlike validation
			// exhaustion (which relies on the completion flow below to
			// finalize the task), a filter-exhausted step must not ride
			// the rest of this invocation to completion - the review
			// stage would re-process a FAILED step and the task would
			// finalize as if the work succeeded. Return after the
			// terminalization block above.
			step.FilterError = rejected.Reason
			step.State = task.StepFailed
			ts.clearFilterRetries(step.ID)
			if err := ts.stepStore.Update(step); err != nil {
				ts.logger.Warn("failed to persist failed step after filter exhaustion",
					"step_id", step.ID, "error", err)
			}
			if err := ts.stepStore.SetState(step.ID, task.StepFailed); err != nil {
				ts.logger.Warn("failed to set step failed after filter exhaustion",
					"step_id", step.ID, "error", err)
			}
			// F10-style terminus: terminalize every transitively-blocked
			// pending dependent so the step is genuinely terminal and the
			// task finalizes as StateFailed (same cascade the
			// validation-exhaustion branch relies on).
			if err := ts.failBlockedDependents(step.TaskID, step.ID); err != nil {
				ts.logger.Warn("failed to terminalize pending dependents after filter exhaustion",
					"task_id", step.TaskID, "failed_step", step.ID, "error", err)
			}
			// Bookkeeping parity with validation exhaustion: the terminal
			// event and task finalization run through the shared
			// terminalization helper so the task cannot hang executing.
			ts.terminalizeStepFailedAfterFilter(step)
			// Terminal HERE: the completion flow below must never run for a
			// FAILED step (review would re-process it and the task would
			// finalize as if the work succeeded); the helper above already
			// published the terminal event and finalized the task.
			return nil
		} else if chainResult.Output != step.Result {
			// FilterRewrite: the chain's final output replaces the step
			// result. The rewrite is already logged above (Actions carry
			// action=rewrite); persist it so downstream gates - evidence
			// validation, review, task finalization - read the REPAIRED
			// content, and so a retry round never resurrects the
			// un-repaired text.
			step.Result = chainResult.Output
			if err := ts.stepStore.Update(step); err != nil {
				ts.logger.Warn("failed to persist filter-rewritten step result", "step_id", step.ID, "error", err)
			}
		}
		// A pass-through that rewrote nothing leaves step.Result untouched;
		// clear any in-memory filter-retry bookkeeping on a clean verdict.
		if chainResult.Rejected == nil {
			ts.clearFilterRetries(step.ID)
		}
	}

	// NEW: Validation gate - validate evidence before proceeding
	if ts.validatorManager != nil {
		validationErr := ts.validatorManager.ValidateStep(ctx, step)
		if validationErr != nil {
			ts.logger.Error("Validation failed", "step_id", step.ID, "error", validationErr)
			step.Validated = false
			step.ValidationError = validationErr.Error()

			// Determine max validation retries from policy (default 2)
			maxRetries := 2
			if ts.reviewManager != nil {
				policy := ts.reviewManager.GetValidationPolicy()
				if policy.MaxValidationLoops > 0 {
					maxRetries = policy.MaxValidationLoops - 1 // MaxValidationLoops is total attempts; retries = attempts - 1
				}
			}
			if maxRetries < 1 {
				maxRetries = 1
			}

			// Effective retry count: the persisted field plus the in-memory
			// counter (the persisted one is never written by the store —
			// see validationRetries). Without the in-memory half the retry
			// branch re-queued forever (the count reloaded as 0 every
			// round), so the exhaustion terminus below was unreachable.
			retryCount := ts.validationRetryCount(step)
			if retryCount < maxRetries {
				// Re-queue step for validation retry. The payload is rebuilt
				// from the step (which carries the persisted SessionID) so
				// the retry job re-stamps identically to the first schedule.
				step.ValidationRetryCount = retryCount + 1
				ts.bumpValidationRetry(step.ID)
				if err := ts.stepStore.Update(step); err != nil {
					ts.logger.Warn("failed to persist step retry count", "step_id", step.ID, "error", err)
				}

				retryPayload := stepJobPayloadFromStep(step)
				retryJob, jobErr := queue.NewJob(queue.JobTypeProjectTask, retryPayload)
				if jobErr != nil {
					ts.logger.Error("Failed to create validation-retry job", "step_id", step.ID, "error", jobErr)
					return fmt.Errorf("validation failed and retry job creation failed: %w", validationErr)
				}
				retryJob.WithTaskID(step.TaskID).WithAgentID(step.AgentID)

				if enqueueErr := ts.queue.Enqueue(ctx, retryJob); enqueueErr != nil {
					ts.logger.Error("Failed to enqueue validation-retry job", "step_id", step.ID, "error", enqueueErr)
					return fmt.Errorf("validation failed and retry enqueue failed: %w", validationErr)
				}

				// Reset step state to scheduled for retry
				if err := ts.stepStore.SetState(step.ID, task.StepScheduled); err != nil {
					ts.logger.Error("Failed to reset step state for validation retry", "step_id", step.ID, "error", err)
				}
				if err := ts.stepStore.SetJobID(step.ID, retryJob.ID); err != nil {
					ts.logger.Error("Failed to update step job_id for validation retry", "step_id", step.ID, "error", err)
				}

				ts.logger.Info("Validation retry enqueued",
					"step_id", step.ID,
					"retry_count", step.ValidationRetryCount,
					"max_retries", maxRetries,
				)
				ts.publishEvent("task.validation_retry", map[string]any{
					KeyTaskID:                step.TaskID,
					KeyStepID:                step.ID,
					"retry_count":            step.ValidationRetryCount,
					"max_retries":            maxRetries,
					string(MessageTypeError): validationErr.Error(),
				})
				// Same ownership rule as the filter retry: one acquire, held
				// across the requeue, released on the terminal outcome.
				releaseSlot = false
				return nil // Don't proceed to completion; step will be retried
			}

			// Max retries exceeded (F51, 2026-09-12 bughunt): this branch
			// promised a needs_info transition but set NO state, so the step
			// stayed StepScheduled forever and the error returned here is
			// only logged by orchestrator.handleJobCompleted — the task never
			// finalized (the sync reply degraded to its ceiling text). There
			// is no needs_info StepState, so terminalize as FAILED and fall
			// through: the completion flow below finalizes the task as a
			// failed task, which is honest and terminal.
			ts.logger.Warn("Validation max retries exceeded; failing step",
				"step_id", step.ID,
				"retry_count", step.ValidationRetryCount,
				"max_retries", maxRetries,
			)
			step.Validated = false
			step.State = task.StepFailed
			ts.clearValidationRetries(step.ID)
			if err := ts.stepStore.Update(step); err != nil {
				ts.logger.Warn("failed to persist failed step after validation exhaustion",
					"step_id", step.ID, "error", err)
			}
			if err := ts.stepStore.SetState(step.ID, task.StepFailed); err != nil {
				ts.logger.Warn("failed to set step failed after validation exhaustion",
					"step_id", step.ID, "error", err)
			}
			// F10 (2026-09-17 bughunt): the failed step's PENDING dependents
			// can never run (PromoteReadySteps requires successfully-terminal
			// deps), so they stayed pending forever and the task never
			// finalized — allStepsTerminalWithFailures returns false on any
			// non-terminal step. Terminalize every transitively-blocked
			// pending step as failed so the exhaustion terminus is genuinely
			// terminal and the task finalizes as StateFailed. Same cascade
			// the job-failure path relies on via PromoteReadySteps'
			// blocked-by-failed handling.
			if err := ts.failBlockedDependents(step.TaskID, step.ID); err != nil {
				ts.logger.Warn("failed to terminalize pending dependents after validation exhaustion",
					"task_id", step.TaskID, "failed_step", step.ID, "error", err)
			}
		} else {
			// Persist the verdict AFTER assigning it (F2/F7, 2026-09-12
			// bughunt): stepStore.Update serializes step.Validated and
			// validation_error by value at call time, so issuing it before
			// the two assignments persisted validated=false plus the stale
			// validation_error — b31c3f6e was a no-op and the task-level gate
			// below blocked every validated step with "step completed but not
			// validated". Assign first, then persist (the needs_info fix
			// further down this file already had the order right).
			//
			// F10: a validator that ran over zero/zero-value evidence reports
			// Valid ("no recognized evidence entry failed") without verifying
			// anything, so a pass is only recorded when the step carries
			// evidence a tool actually produced. With no meaningful evidence
			// there is nothing to verify: leave Validated=false so the record
			// cannot claim a verification that never happened.
			//
			// A PASS clears a STALE validator verdict: the field is the
			// validator's standing verdict, and this round's verdict is PASS.
			// Leaving a retry round's stale failure text in place made the
			// task gate's explicit-verdict arm fail the task with a reason
			// the validator no longer supports (the write happened inside the
			// evidence branch, so a vacuously-passing retry kept round 1's
			// error). Validated stays gated on evidence; the error does not.
			//
			// The one thing a PASS must NOT erase is the unverified-narration
			// marker the claim-vs-evidence backstop set EARLIER IN THIS SAME
			// invocation: that backstop fires precisely when there is no
			// tool-issued evidence, so the validator here is vacuous and its
			// PASS says nothing about the claim. Clearing it would let a
			// fabricated "Created file …" report ride forward as ground truth
			// (claimMarked).
			if !claimMarked {
				step.ValidationError = ""
			}
			if hasMeaningfulEvidence(step.Evidence) {
				step.Validated = true
			}
			ts.clearValidationRetries(step.ID)
			if err := ts.stepStore.Update(step); err != nil {
				ts.logger.Error("Failed to persist step validation verdict", "step_id", step.ID, "error", err)
			}
		}
	}

	// Publish step completed event with details. The state is reported
	// from the step when it is already terminal (the validation-exhaustion
	// and claim-marked paths terminalize before this publish) so the event
	// never claims "completed" for a failed step.
	stepEventState := task.StepCompleted
	if step.State.IsTerminal() {
		stepEventState = step.State
	}
	ts.publishEvent("task.step_completed", map[string]any{
		KeyTaskID:     step.TaskID,
		KeyStepID:     step.ID,
		"description": step.Description,
		KeyAgentID:    step.AgentID,
		"result":      truncateString(resultStr, 200),
		"state":       string(stepEventState),
		"duration":    time.Since(startTime).String(),
	})

	// Failure-seam mirror (statemachine-remediation follow-on to
	// a94995c8): when this terminal event reports a FAILED step (the
	// validation-exhaustion branch above terminalizes and falls through),
	// also publish task.step_failed so the plan handler's OnStepFailed
	// (PhaseFailed writer, audit M-6) sees the failure in production. The
	// validation-exhaustion payload has no duration analog in the failure
	// text, so keys stay task_id/step_id/result (the completed payload's
	// analog carries the failure reason) + state — no schema invention.
	if stepEventState == task.StepFailed {
		ts.publishEvent("task.step_failed", map[string]any{
			KeyTaskID: step.TaskID,
			KeyStepID: step.ID,
			"result":  truncateString(resultStr, 200),
			"state":   string(task.StepFailed),
		})
	}

	// Check if review is needed. A step already terminalized by the
	// validation-exhaustion branch above must NOT be pushed through the
	// review/completion terminalization (that would re-complete a failed
	// step); the task-finalization bookkeeping below still runs and
	// finalizes the task as failed.
	if step.State.IsTerminal() {
		ts.logger.Info("Step already terminal; skipping review terminalization",
			"step_id", step.ID, "state", string(step.State))
	} else if ts.reviewManager != nil && ts.reviewManager.GetPolicy().Enabled {
		// Trigger review process
		ts.logger.Debug("Triggering review for step", "step_id", step.ID)

		// Publish review request event
		ts.publishEvent("step.review_requested", map[string]any{
			KeyStepID:   step.ID,
			KeyTaskID:   step.TaskID,
			"tool_hint": step.ToolHint,
			KeyAgentID:  step.AgentID,
		})

		// Also publish under task.* prefix for backward compatibility with
		// subscribers (TUI, ChatHandler) that subscribe to task.* but not step.*.
		ts.publishEvent("task.review_requested", map[string]any{
			KeyStepID:   step.ID,
			KeyTaskID:   step.TaskID,
			"tool_hint": step.ToolHint,
			KeyAgentID:  step.AgentID,
		})

		// Load task to extract spec for spec-driven review
		var reviewSpec *TaskSpec
		if ts.taskStore != nil {
			if t, err := ts.taskStore.GetByID(step.TaskID); err == nil && t != nil {
				reviewSpec = ExtractSpecFromTask(t)
			}
		}

		// Perform review (synchronously for now)
		reviewResult, err := ts.reviewManager.ReviewStep(ctx, step, reviewSpec)
		if err != nil {
			ts.logger.Error("Review failed", "step_id", step.ID, "error", err)
			// Continue without review - mark as completed. F3
			// (2026-09-12 bughunt): the reviewer crashing must not
			// permanently block the task — the step executed
			// successfully, so terminalize it and record that no
			// validation/review flow ran.
			ts.terminalizeStepCompleted(step, "reviewer error: "+err.Error(), false)
		} else {
			// Handle review result
			if err := ts.handleReviewResult(ctx, step, reviewResult); err != nil {
				ts.logger.Error("Failed to handle review result", "error", err)
			}
		}
	} else {
		// No review manager or review disabled - mark completed directly.
		// F3: this path runs no validation/review flow either; the gate
		// below no longer treats a missing Validated flag as failure.
		// HI-1 D1: this is the review-disabled path the leaf names — stamp
		// Unreviewed so the strict completion gate below sees the gap.
		// Issue #293 reconciliation (owner ruling, 2026-12-21): the
		// ReviewWaived stamp marks that the review-DISABLED branch (or no
		// review manager) terminalized this step — an AUDIT record only
		// (migration 33). It does NOT exempt the step from either strict
		// gate (agent D1, registry D3): the owner chose option (b) "keep
		// the approval gate, surface as awaiting-approval", so a waived,
		// evidence-less step parks the task like any bare Unreviewed one.
		step.ReviewWaived = true
		ts.terminalizeStepCompleted(step, "review disabled or no review manager", true)
	}

	// Propagate context to next ready steps (handoff if wired, legacy fallback otherwise)
	if ts.handoffPropagator != nil {
		if err := ts.handoffPropagator(ctx, step); err != nil {
			ts.logger.Error("Handoff propagation failed",
				"step_id", step.ID, "error", err)
		}
	} else {
		if err := ts.propagateContextToNextStepsLegacy(ctx, step); err != nil {
			ts.logger.Error("Failed to propagate context to next steps",
				"step_id", step.ID,
				"error", err,
			)
		}
	}

	// NEW: Run validation gate if interval reached
	ts.runValidationGateIfDue(ctx, step.TaskID)

	// A-08 FIX: Use atomic store operations instead of Get → mutate → Update.
	// The previous RMW sequence lost increments when parallel step completions
	// both read CompletedJobs=N, both set N+1, and one overwrote the other.
	// IncrementCompletedJobs does `SET completed_jobs = completed_jobs + 1` in
	// a single SQL statement, eliminating the race.
	completedCount, err := ts.taskStore.IncrementCompletedJobs(step.TaskID)
	if err != nil {
		ts.logger.Error("Failed to increment completed jobs", "task_id", step.TaskID, "error", err)
	}

	// Token usage (C-D2): envelope usage — structured object or legacy
	// scalar total — is applied to the step and parent task in ONE
	// idempotent transaction here (ApplyStepTokenUsage), after every
	// requeue branch has returned, so a validation-retried step's turn
	// trace rows all land once and a retried legacy completion skips the
	// task add because the step already records its usage. The caller
	// must never re-add step.TokenUsage on top (the pre-C-D2 autocommit
	// AddTokenUsage fallback is gone: it double-counted on retries).
	// B-07: a store rejection is logged with the step id instead of being
	// swallowed inside the helper.
	if uerr := ts.applyEnvelopeTokenUsage(ctx, step, execResult.TokenUsage); uerr != nil {
		ts.logger.Warn("Failed to apply step token usage",
			"step_id", step.ID, "error", uerr)
	}

	// Publish token progress event using the atomically incremented counter.
	if step.TokenUsage > 0 || completedCount > 0 {
		if t, err := ts.taskStore.GetByID(step.TaskID); err == nil && t != nil {
			ts.publishTokenProgress(t)
		}
	}

	// Check for newly unblocked steps (only if step was approved/completed)
	//
	// BUG FIX (2026-09-05 daemon panic): GetByID returns (nil, err) on any
	// failure — including transient SQLITE_BUSY under parallel step jobs.
	// The previous code logged step.ID *after* reassigning step, so a nil
	// step dereferenced a nil pointer and panicked the daemon. Capture the
	// ID up front and guard the nil step.
	stepID := step.ID
	step, err = ts.getStepByID(stepID) // Refresh step state
	if err != nil {
		ts.logger.Error("Failed to refresh step state", "step_id", stepID, "error", err)
		return nil
	}
	if step == nil {
		// Store guarantees non-nil on success, but never deref a nil step.
		ts.logger.Error("Refreshed step state is nil", "step_id", stepID)
		return nil
	}
	if step.State == task.StepCompleted || step.State == task.StepApproved {
		promoted, err := ts.stepStore.PromoteReadySteps(step.TaskID)
		if err != nil {
			ts.logger.Error("Failed to promote ready steps", "error", err)
		}
		if len(promoted) > 0 {
			ts.logger.Info("Promoted newly unblocked steps",
				"task_id", step.TaskID,
				"count", len(promoted),
			)
		}
		// FIX #0024: Always schedule ready steps after job completion (not just newly promoted)
		// This ensures semaphore-blocked steps get re-scheduled when slots free up
		if err := ts.ScheduleReadySteps(ctx, step.TaskID); err != nil {
			ts.logger.Error("Failed to schedule ready steps", "error", err)
		}
	}

	// Check if all steps are completed/approved. A task whose steps are all
	// in terminal states but that contains failures must still reach the
	// finalization block below — AreAllCompleted is success-only by design
	// (it returns false on any StepFailed), so a terminal-with-failures
	// check is what lets the task finalize as StateFailed.
	allDone, err := ts.stepStore.AreAllCompleted(step.TaskID)
	if err != nil {
		ts.logger.Error("Failed to check task completion", "error", err)
		return nil
	}
	if !allDone {
		if terminal, terr := ts.allStepsTerminalWithFailures(step.TaskID); terr != nil {
			ts.logger.Error("Failed to check terminal state with failures", "task_id", step.TaskID, "error", terr)
		} else if terminal {
			allDone = true
		}
	}

	// Load task for state transition / progress reporting.
	t, err := ts.taskStore.GetByID(step.TaskID)
	if err != nil || t == nil {
		ts.logger.Error("Failed to get task for completion check", "task_id", step.TaskID, "error", err)
		return nil
	}

	if allDone {
		// F6 (2026-09-12 bughunt): another path — the ralph replan cap, a
		// cancellation, startup recovery — may have terminalized the task
		// while this step was still in flight. Never flip a terminal
		// task's state or emit a second task.completed: the orchestrator's
		// TaskOutcome-gated ralph Reset keys off the terminal state, so a
		// late step could otherwise resurrect a capped-failed task and
		// disarm the cap ("3→1→2→1").
		if t.State.IsTerminal() {
			ts.logger.Info("Task already terminal; skipping finalization",
				"task_id", step.TaskID, "state", string(t.State))
			return nil
		}

		// Task-level validation before marking complete.
		var validationBlock string
		steps, err := ts.stepStore.ListByTaskID(step.TaskID)
		if err != nil {
			ts.logger.Error("Failed to list steps for task validation", "error", err)
		} else {
			var validationErrors []string
			for _, s := range steps {
				// Only successfully-terminal steps participate: failed and
				// rejected steps finalize the task as a failure below and
				// their ValidationError is already the recorded reason.
				if !s.State.IsSuccessfullyTerminal() {
					continue
				}
				// F3 (2026-09-12 bughunt): a missing Validated flag is NOT
				// a failure signal — three terminalization paths
				// legitimately run no validation flow (pair-managed,
				// reviewer error, review disabled), and Validated=false is
				// also the honest record for a step whose validator had
				// nothing meaningful to check (F10). Only an EXPLICIT
				// verdict blocks, below. This arm is the residual safety
				// net: a validator was available for the step's hint and
				// the step carried tool-issued evidence, yet no verdict
				// was ever recorded. Shared with the interval gate via
				// stepValidationResidual so the two cannot drift.
				//
				// No production path writes this residual shape today: every
				// path that finds a validator for a step records a verdict or
				// a ValidationError, and the no-flow paths leave Evidence
				// empty. The arm is therefore defense-in-depth, kept armed so
				// a future terminalizer cannot silently skip validation; its
				// rule is pinned directly by
				// TestTacticalScheduler_ValidationResidualRule.
				if ts.stepValidationResidual(s) {
					validationErrors = append(validationErrors,
						fmt.Sprintf("step %s completed but not validated", s.ID))
				}
				// An explicit verdict on a successfully-terminal step is
				// the unverified-narration marker (claim-vs-evidence
				// backstop) or a validation failure that reached a success
				// state: the task must not be reported as completed.
				if s.ValidationError != "" {
					validationErrors = append(validationErrors,
						fmt.Sprintf("step %s has validation error: %s", s.ID, s.ValidationError))
				}
			}
			if len(validationErrors) > 0 {
				validationBlock = strings.Join(validationErrors, ", ")
				ts.logger.Error("Task validation incomplete - failing task",
					"task_id", step.TaskID,
					"errors", validationBlock)
			}
		}

		// Clean up validation gate counter for completed task
		ts.cleanupValidationGateCounter(step.TaskID)

		// Honest completion (2026-09-04 finding F2): any failed step fails
		// the task. The step error text becomes the user-visible result.
		// Counters are recounted from step rows first so completion events
		// carry true totals even after revision churn raced the counters
		// (2026-09-07: task finalized "2/1 completed, 200%").
		if _, _, _, recountErr := ts.taskStore.RecountJobs(step.TaskID); recountErr != nil {
			ts.logger.Error("Failed to recount jobs", "task_id", step.TaskID, "error", recountErr)
		}
		if rt, rerr := ts.taskStore.GetByID(step.TaskID); rerr == nil && rt != nil {
			t = rt
		}
		failedSteps, ferr := ts.failedStepsForTask(step.TaskID)
		if ferr != nil {
			ts.logger.Error("Failed to list failed steps", "task_id", step.TaskID, "error", ferr)
		}
		// A validation block is a task failure: every step is terminal but
		// the work is unverified, so the task cannot report success. This
		// used to return an error, which orchestrator.handleJobCompleted
		// only logs — the task sat in executing forever and the sync reply
		// degraded to its ceiling text. Failing it durably is honest and
		// terminal (and is the outcome the claim-vs-evidence backstop
		// needs, now that the branch is reachable).
		taskFailed := len(failedSteps) > 0 || validationBlock != ""
		switch {
		case taskFailed:
			t.SetState(task.StateFailed)
		case ts.completionStrict && t.State == task.StateAwaitingApproval:
			// The D2 needs_info park (handleReviewResult earlier in this
			// same invocation, or a sibling step's park) owns this task:
			// completion never overwrites a pending human decision.
			ts.logger.Info("Task parked at approval gate; skipping completion finalization",
				"task_id", step.TaskID)
			return nil
		case ts.completionStrict:
			// HI-1 D1 (plan 20261218-review-hardening): strict completion —
			// an Unreviewed, evidence-less successfully-terminal step (or an
			// unresolved needs_info step) blocks StateCompleted through this
			// check. Park the task at awaiting_approval instead (legal edge;
			// the existing task.approve/task.reject RPC cards + the
			// task.pending_approval listener are the escalation surface —
			// no new surface) and keep all bookkeeping that already landed.
			if reason := ts.strictCompletionBlock(step.TaskID); reason != "" {
				if err := t.SetStateChecked(task.StateAwaitingApproval); err != nil {
					// Illegal source edge: mirror the M-3 registry precedent —
					// keep the bookkeeping, block the TRANSITION; the task
					// stays non-terminal and the gap stays visible.
					ts.logger.Warn("strict completion: cannot park task at approval gate; leaving state untouched",
						"task_id", step.TaskID, "state", string(t.State), "reason", reason, "error", err)
					return nil
				}
				if err := ts.taskStore.Update(t); err != nil {
					ts.logger.Error("strict completion: failed to persist awaiting_approval park",
						"task_id", step.TaskID, "error", err)
					return nil
				}
				ts.logger.Warn("HI-1 strict completion: task parked at approval gate instead of completing",
					"task_id", step.TaskID, "reason", reason)
				// Existing approval-notification path (leaf 01 goal 5): the
				// TUI renders task.pending_approval as the approval card
				// (internal/tui/approval_card.go).
				ts.parkApprovalEvent(step.TaskID, reason, t)
				return nil
			}
			t.SetState(task.StateCompleted)
		default:
			// strict=false: pre-HI-1 behavior, byte-identical (rollback flag).
			t.SetState(task.StateCompleted)
		}
		if err := ts.taskStore.Update(t); err != nil {
			ts.logger.Error("Failed to set task completed", "error", err)
		}
		// Issue #257: the task just reached a terminal state — completed or
		// failed-terminal. Close the turn journal's run HERE (turn-terminal),
		// never per step-job round: the round-keyed close (the old writer
		// contract) left the journal with a run_closed after the FIRST job,
		// and a crash mid-job-2 made the turn invisible to OpenRuns — the
		// checkpoint gap (plans/20261218-review-hardening/14, seed 1, K2).
		ts.closeTurnRun(ctx, step.TaskID)

		// Clear escalation tracking for completed task
		if ts.escalationManager != nil {
			ts.escalationManager.ClearEscalation(step.TaskID)
		}

		// Build step summaries for the completion event
		stepSummaries := ts.buildStepSummaries(step.TaskID)
		executionTime := t.ExecutionTime().Round(time.Second).String()
		resultSummary := ts.buildResultSummary(stepSummaries)

		// Honest completion payload: "status" tells subscribers whether the
		// task actually succeeded, and a failed task's "result" carries the
		// failure reason instead of a success summary.
		completionStatus := "completed"
		if taskFailed {
			completionStatus = "failed"
			// The failure source: a validation block, else the first failed
			// step's result.
			failureSource := validationBlock
			if failureSource == "" && len(failedSteps) > 0 {
				failureSource = failedSteps[0].Result
			}
			// Issue #223: a repo-minted sentinel-prefixed machine verdict
			// must not lose its structured tail (resets_at=, provider=/model=,
			// est_input=/context_limit=) to the 400-char/first-line cut —
			// downstream relayCause restores the typed error from those
			// fields, so every failure shape keeps its ResetAt/quota
			// classification. Ordinary text keeps the display cut.
			resultSummary = relayFailureTextForPublish(failureSource)
		}

		// Extract unique agents used
		agentSet := make(map[string]struct{})
		for _, s := range stepSummaries {
			if agentID, ok := s["agent_id"].(string); ok && agentID != "" {
				agentSet[agentID] = struct{}{}
			}
		}
		agentsUsed := make([]string, 0, len(agentSet))
		for agent := range agentSet {
			agentsUsed = append(agentsUsed, agent)
		}

		ts.publishEvent("task.completed", map[string]any{
			KeyTaskID:         step.TaskID,
			"name":            t.Name,
			KeyCompletedJobs:  t.CompletedJobs,
			KeyTotalJobs:      t.TotalJobs,
			"linked_sessions": t.LinkedSessions,
			"steps":           stepSummaries,
			"execution_time":  executionTime,
			"result":          resultSummary,
			"status":          completionStatus,
			"agents_used":     agentsUsed,
			KeyTokenUsage:     t.TokenUsage,
		})

		ts.logger.Info("Task finalized",
			"task_id", step.TaskID,
			"status", completionStatus,
			"steps_completed", t.CompletedJobs,
			"steps_total", t.TotalJobs,
			"agents_used", agentsUsed,
			"duration", executionTime,
		)
	} else {
		// Get next step description for progress update
		nextStepDesc := ""
		readySteps, _ := ts.stepStore.GetReadySteps(step.TaskID)
		if len(readySteps) > 0 {
			// Gate C-5 (07-scaffolding-payload-strip): the live
			// task.progress payload is display-stripped at the composer
			// (planner session-context block + "## Your Task" header are
			// internal machinery; chat renders this line verbatim).
			nextStepDesc = StripPromptScaffolding(readySteps[0].Description)
		}

		// Publish progress update (chat_visible=true so UI shows in chat)
		ts.publishEvent("task.progress", map[string]any{
			KeyTaskID:        step.TaskID,
			KeyCompletedJobs: t.CompletedJobs,
			KeyTotalJobs:     t.TotalJobs,
			"current_step":   nextStepDesc,
			KeyChatVisible:   true,
		})
	}

	return nil
}

// handleReviewResult processes a review result and updates step state accordingly.
// It delegates the state-machine logic to ReviewManager.HandleReviewResult
// (the canonical implementation) and then adds tactical-specific side
// effects: promoting and scheduling revision steps through the proper
// dependency-checking flow, and forcing a NeedsInfo step into the completed
// state so the task can proceed while humans optionally intervene.
func (ts *TacticalScheduler) handleReviewResult(ctx context.Context, step *task.TaskStep, result *ReviewResult) error {
	if ts.reviewManager == nil {
		return fmt.Errorf("tactical scheduler has no ReviewManager")
	}

	// Load spec from task for feedback propagation
	var spec *TaskSpec
	if ts.taskStore != nil {
		if t, tErr := ts.taskStore.GetByID(step.TaskID); tErr == nil && t != nil {
			spec = ExtractSpecFromTask(t)
		}
	}

	revisions, err := ts.reviewManager.HandleReviewResult(ctx, step.ID, result, spec)
	if err != nil {
		return err
	}

	// NeedsInfo: tactical forces completion so the overall task can proceed;
	// humans can intervene out-of-band if needed.
	//
	// HI-1 D2 (plan 20261218-review-hardening): under completion_strict
	// (the unconfigured default) the verdict terminalizes the step as
	// task.StepNeedsInfo instead of StepCompleted and parks the TASK at
	// awaiting_approval via the legal executing -> awaiting_approval edge,
	// so an unresolved needs_info review can never ride into a silent task
	// completion; the existing task.approve/task.reject RPC cards are the
	// escalation surface. Strict=false keeps the legacy force-complete below
	// byte-identically.
	if result.Status == ReviewNeedsInfo {
		if ts.completionStrict {
			if err := ts.stepStore.SetState(step.ID, task.StepNeedsInfo); err != nil {
				ts.logger.Error("Failed to terminalize step as needs_info", "step_id", step.ID, "error", err)
			}
			step.State = task.StepNeedsInfo
			ts.logger.Info("Review needs_info: step terminalized, task parked at approval gate",
				"step_id", step.ID, "task_id", step.TaskID)
			ts.parkTaskForNeedsInfo(step.TaskID, step.ID, result.Feedback)
			return nil
		}
		if err := ts.stepStore.SetState(step.ID, task.StepCompleted); err != nil {
			ts.logger.Error("Failed to set step to completed", "error", err)
		}
		// F72 (2026-09-12 bughunt): refresh before writing. The in-memory
		// step is the pre-review copy (ReviewManager.HandleReviewResult
		// reloads its OWN copy), so a full-row Update here reverts the
		// StepCompleted state the SetState above just wrote — the same
		// stale-state pattern as the approval paths.
		if fresh, gerr := ts.stepStore.GetByID(step.ID); gerr == nil && fresh != nil {
			step = fresh
		}
		// Forced completion records validation only when the review had
		// tool-issued evidence to judge (e2e run 10 aPh6Yq added the
		// stamp because Validated=false blocked the task gate). With no
		// evidence nothing was validated, so the flag stays false; the
		// task-level gate no longer strands such steps (it is scoped to
		// steps whose hint has a validator AND that carry evidence). An
		// existing unverified marker is never cleared.
		if !step.Validated && hasMeaningfulEvidence(step.Evidence) {
			step.Validated = true
			if err := ts.stepStore.Update(step); err != nil {
				ts.logger.Warn("failed to persist validation-on-needs-info", "step_id", step.ID, "error", err)
			}
		}
	}

	// If revisions were created, use proper promotion flow to respect dependencies.
	// Revision steps depend on the rejected step (now terminal) and possibly other
	// dependencies from the original step that may not yet be complete.
	if len(revisions) > 0 {
		// Promote any steps that are now ready (all dependencies terminal)
		promoted, err := ts.stepStore.PromoteReadySteps(step.TaskID)
		if err != nil {
			ts.logger.Error("Failed to promote ready steps after review",
				"task_id", step.TaskID,
				"error", err,
			)
		} else if len(promoted) > 0 {
			ts.logger.Info("Promoted steps after review",
				"task_id", step.TaskID,
				"count", len(promoted),
			)
		}

		// Schedule any newly ready steps (may include revisions)
		if err := ts.ScheduleReadySteps(ctx, step.TaskID); err != nil {
			ts.logger.Error("Failed to schedule ready steps after review",
				"task_id", step.TaskID,
				"error", err,
			)
		}
	}

	return nil
}

// OnJobFailed handles a failed job by updating the step and potentially
// marking the task as failed.
func (ts *TacticalScheduler) OnJobFailed(ctx context.Context, jobID, jobErr string) error {
	step, err := ts.stepStore.GetByJobID(jobID)
	if err != nil {
		return fmt.Errorf("failed to find step for job %s: %w", jobID, err)
	}
	if step == nil {
		return nil // Not a step-backed job
	}

	// Check if this step belongs to a pair session
	if ts.pairManager != nil {
		if session, isPair := ts.pairManager.GetSessionByStep(step.ID); isPair {
			ts.logger.Warn("Pair-managed step failed",
				"step_id", step.ID,
				KeyTaskID, step.TaskID,
				"session_id", session.ID,
				"error", jobErr,
			)

			// Release the slot scheduleStep acquired for this step, if any.
			// Pair steps are not scheduled through scheduleStep, so a step
			// with no lease is a no-op and cannot steal another job's token.
			ts.releaseStepSlot(step.ID)

			// Mark step failed and session failed
			if err := ts.stepStore.SetResult(step.ID, jobErr); err != nil {
				ts.logger.Error("Failed to set pair step error", "step_id", step.ID, "error", err)
			}
			if err := ts.stepStore.SetState(step.ID, task.StepFailed); err != nil {
				ts.logger.Error("Failed to set pair step failed", "step_id", step.ID, "error", err)
			}
			session.MarkFailed()

			// Gate T8 (01-safety/05): the pair branch used to return here
			// SILENTLY -- step/session marked failed in the stores but no
			// task.failed, so the parent task and the user's turn never
			// terminalized. Terminalize the parent task loudly: failed
			// state + task.failed carrying the job error (the ChatHandler
			// relay turns it into a failed turn.terminal). Never flip an
			// already-terminal task (cancellation/recovery may have beaten
			// us) and never emit a second task.failed.
			if parent, perr := ts.taskStore.GetByID(step.TaskID); perr == nil && parent != nil && !parent.State.IsTerminal() {
				parent.SetState(task.StateFailed)
				if uerr := ts.taskStore.Update(parent); uerr != nil {
					ts.logger.Error("Failed to set pair parent task failed", KeyTaskID, step.TaskID, "error", uerr)
				}
				// Issue #272 dep-cascade producer: park still-pending
				// dependent tasks of this now-failed blocker at blocked.
				ts.blockPendingDependents(step.TaskID, "blocker task failed (pair-managed hard failure)")
				// Issue #257: a pair-managed hard failure terminalizes the
				// parent task — close the turn's journal run here
				// (turn-terminal), the same contract as the allDone and
				// no-live-steps finalizations.
				ts.closeTurnRun(ctx, step.TaskID)
				ts.publishEvent("task.failed", map[string]any{
					KeyTaskID:                step.TaskID,
					"name":                   parent.Name,
					"failed_step":            step.ID,
					string(MessageTypeError): jobErr,
					"linked_sessions":        parent.LinkedSessions,
				})
			}

			return nil
		}
	}

	// Release the slot scheduleStep acquired for this step, unless a
	// quota deferral or transient retry below keeps it. Those requeues
	// do not acquire again; releasing here and on the later terminal
	// outcome steals another job's token.
	heldStepID := step.ID
	releaseSlot := true
	defer func() {
		if releaseSlot {
			ts.releaseStepSlot(heldStepID)
		}
	}()

	// Quota-aware job deferral (quota-reset-resilience): a quota-classified
	// failure is a provider wait, NOT a step failure. If the queue supports
	// requeueing (queue.Requeueable — PersistentQueue does), reset the job
	// to pending with a not-before gate at the quota reset time without
	// consuming a retry, bounded by the deferral policy (max 10 deferrals /
	// 6h from the first). The step returns to "scheduled" and its error
	// result is cleared, so the task neither fails nor advances past work
	// that never ran. On re-claim after the gate elapses the job re-runs
	// normally. Bounds exhausted → fall through to the legacy failure path,
	// which surfaces a "quota-deferred exhausted" step result. Non-quota
	// errors never enter this branch.
	if isQuotaClassFailure(jobErr) {
		if rq, ok := ts.queue.(queue.Requeueable); ok {
			resumeAt, deferOK := ts.quotaDeferralScheduled(step.ID, jobErr, time.Now())
			if deferOK {
				if requeueErr := rq.Requeue(ctx, jobID, resumeAt); requeueErr != nil {
					ts.logger.Error("Failed to requeue job on quota wait",
						"job_id", jobID,
						"step_id", step.ID,
						"error", requeueErr,
					)
					// fall through to legacy failure path
				} else {
					deferralCount := ts.recordQuotaDeferral(step.ID, time.Now())
					// Reset step state to scheduled for the deferred re-run
					if err := ts.stepStore.SetState(step.ID, task.StepScheduled); err != nil {
						ts.logger.Error("Failed to reset step state for quota deferral", "step_id", step.ID, "error", err)
					}
					// Clear the error result — the step has not failed, it waits
					if err := ts.stepStore.SetResult(step.ID, ""); err != nil {
						ts.logger.Error("Failed to clear step result for quota deferral", "step_id", step.ID, "error", err)
					} else {
						step.Result = ""
					}
					ts.logger.Info("Quota-class failure: job deferred to quota reset",
						"job_id", jobID,
						"step_id", step.ID,
						"task_id", step.TaskID,
						"deferred_quota", true,
						"deferral_count", deferralCount,
						"resume_at", resumeAt.Format(time.RFC3339),
					)
					ts.publishEvent("queue.job.deferred_quota", map[string]any{
						"job_id":    jobID,
						"task_id":   step.TaskID,
						"step_id":   step.ID,
						"resume_at": resumeAt.Format(time.RFC3339),
						"deferrals": deferralCount,
					})
					// Deferred, not failed. The slot stays with the requeued job.
					releaseSlot = false
					return nil
				}
			}
			// Bounds exhausted (or the schedule exceeded them): stamp the
			// error so the surfaced step result says WHY, then fall through.
			if !deferOK {
				jobErr = "quota-deferred exhausted (" + strconv.Itoa(ts.quotaDeferralPolicy.MaxDeferrals) +
					" deferrals / " + ts.quotaDeferralPolicy.MaxTotalDeferral.String() + "): " + jobErr
			}
		}
	}

	// Publish error to chat immediately (not silent)
	ts.publishEvent("task.error", map[string]any{
		KeyTaskID:                step.TaskID,
		KeyStepID:                step.ID,
		string(MessageTypeError): jobErr,
		KeyChatVisible:           true, // Errors always visible
	})

	// Check if this is a retryable error (rate limit or transient failure)
	if ts.isRetryableError(jobErr) {
		// Get the job from queue
		job, err := ts.queue.Get(ctx, jobID)
		switch {
		case err != nil:
			ts.logger.Error("Failed to get job for retry", "job_id", jobID, "error", err)
		case job != nil && job.CanRetry():
			// Determine retry reason
			reason := "transient_error"
			if ts.isRateLimitError(jobErr) {
				reason = "rate_limit"
			}

			// Retry with exponential backoff
			ts.logger.Info("Retryable error detected, retrying job with backoff",
				"job_id", jobID,
				"step_id", step.ID,
				"retry_count", job.RetryCount+1,
				"reason", reason,
			)
			if err := ts.queue.Retry(ctx, jobID); err != nil {
				ts.logger.Error("Failed to retry job", "job_id", jobID, "error", err)
			} else {
				// Reset step state to scheduled for retry
				if err := ts.stepStore.SetState(step.ID, task.StepScheduled); err != nil {
					ts.logger.Error("Failed to reset step state for retry", "step_id", step.ID, "error", err)
				}
				// Clear error result since we're retrying
				if err := ts.stepStore.SetResult(step.ID, ""); err != nil {
					ts.logger.Error("Failed to clear step result for retry", "step_id", step.ID, "error", err)
				} else {
					step.Result = ""
				}
				// Publish retry event
				ts.publishEvent("queue.job.retry", map[string]any{
					"job_id": jobID,
					"reason": reason,
				})
				// The retry consumed the failure: a later completion (or the
				// eventual terminal outcome) re-arms the quota-deferral window.
				ts.clearQuotaDeferrals(step.ID)
				// Requeued, not failed. Keep the slot for the retry attempt.
				releaseSlot = false
				return nil // Job has been requeued, don't mark as failed
			}
		default:
			ts.logger.Warn("Job cannot be retried",
				"job_id", jobID,
				"step_id", step.ID,
				"can_retry", job != nil && job.CanRetry(),
				"error", jobErr,
			)
		}
	}

	// Mark step failed
	if err := ts.stepStore.SetResult(step.ID, jobErr); err != nil {
		ts.logger.Error("Failed to set step error result", "step_id", step.ID, "error", err)
	} else {
		step.Result = jobErr
	}
	if err := ts.stepStore.SetState(step.ID, task.StepFailed); err != nil {
		ts.logger.Error("Failed to set step state to failed", "step_id", step.ID, "error", err)
	}

	// Update parent task's failed jobs counter (atomic, A-08 pattern — the
	// previous Get→FailJob→Update RMW wrote back stale counters under
	// parallel completions).
	if err := ts.taskStore.IncrementFailedJobs(step.TaskID); err != nil {
		ts.logger.Error("Failed to update task after job failure", "task_id", step.TaskID, "error", err)
	}

	// Trigger escalation for failed step if escalation manager is configured.
	// The escalation manager may re-plan the task or request human intervention.
	if ts.escalationManager != nil {
		failureCtx := FailureContext{
			TaskID:    step.TaskID,
			StepID:    step.ID,
			AgentID:   step.AgentID,
			Error:     jobErr,
			Stage:     "execution",
			Timestamp: time.Now(),
		}
		if escalErr := ts.escalationManager.Escalate(ctx, failureCtx); escalErr != nil {
			ts.logger.Warn("Escalation failed",
				"task_id", step.TaskID,
				"step_id", step.ID,
				"error", escalErr,
			)
		}

		// Failure/replan outcome capture (classifier-outcome-loop leaf 03,
		// Signal B): the task was handed to the escalation manager for
		// re-planning, so the dispatch that routed it is a failure-replan
		// outcome. Nil-guarded: no store, no write.
		if ts.metricsStore != nil {
			if markErr := ts.metricsStore.MarkTaskFailedReplan(step.TaskID); markErr != nil {
				ts.logger.Warn("failed to mark failed_replan outcome",
					"task_id", step.TaskID, "error", markErr)
			}
		}

		// F29 (2026-09-17 bughunt): feed the hard failure to the burst
		// detector. MarkTaskFailedReplan only writes the dispatch_log
		// row; the detector itself is fed exclusively by the dispatcher's
		// Signal-A resolver, which resolves pending rows to ok/corrected
		// and never reports already-marked failed_replan rows — so real
		// hard failures were invisible to burst detection. Log-only: a
		// burst logs (inside the detector) and nothing else happens.
		if ts.burstDetector != nil && ts.burstDetector.Enabled() && step.SessionID != "" {
			if burst, score := ts.burstDetector.ObserveOutcome(step.SessionID, "failed_replan"); burst {
				ts.logger.Info("tool-failure burst signal at task-failure path (log-only; not acting)",
					"task_id", step.TaskID,
					"step_id", step.ID,
					"session", step.SessionID,
					"score", score,
					"threshold", ts.burstDetector.Threshold(),
				)
			}
		}
	}

	// Check if all paths are blocked (no more pending/ready steps that don't
	// transitively depend on the failed step)
	allSteps, err := ts.stepStore.ListByTaskID(step.TaskID)
	if err != nil {
		ts.logger.Error("Failed to list steps for failure check", "error", err)
		return nil
	}

	hasLiveSteps := false
	for _, s := range allSteps {
		if s.State == task.StepRunning || s.State == task.StepScheduled ||
			s.State == task.StepReady {
			hasLiveSteps = true
			break
		}
	}

	// Check if any pending steps can still be promoted
	if !hasLiveSteps {
		promoted, _ := ts.stepStore.PromoteReadySteps(step.TaskID)
		hasLiveSteps = len(promoted) > 0
	}

	if !hasLiveSteps {
		// No more work can be done, mark task as failed. Counters are
		// recounted from the step rows first so the payload reflects
		// reality (revision churn previously left stale snapshots here).
		_, _, _, recountErr := ts.taskStore.RecountJobs(step.TaskID)
		if recountErr != nil {
			ts.logger.Error("Failed to recount jobs", "task_id", step.TaskID, "error", recountErr)
		}
		t, terr := ts.taskStore.GetByID(step.TaskID)
		if terr != nil || t == nil {
			ts.logger.Error("Failed to reload task for finalization", "task_id", step.TaskID, "error", terr)
			return nil
		}
		// F6 posture (mirror of the allDone finalize above): another
		// path — a cancellation, startup recovery — may have terminalized
		// the task while this step was still in flight. Never flip a
		// terminal task's state or emit a second task.failed.
		if t.State.IsTerminal() {
			ts.logger.Info("Task already terminal; skipping failure finalization",
				"task_id", step.TaskID, "state", string(t.State))
			return nil
		}
		t.SetState(task.StateFailed)
		if err := ts.taskStore.Update(t); err != nil {
			ts.logger.Error("Failed to set task failed", "error", err)
		}
		// Issue #272 dep-cascade producer: this blocker task just
		// terminalized FAILED with no remaining live steps — park its
		// still-pending dependent tasks at blocked instead of leaving
		// them stuck pending forever.
		ts.blockPendingDependents(step.TaskID, "blocker task failed (no remaining live steps)")
		// Issue #257: failed-terminal is a terminal state — the journal run
		// closes here, not per step-job round. A hard step failure that
		// terminalizes the whole task ends the turn; nothing is resumable.
		ts.closeTurnRun(ctx, step.TaskID)

		// Clean up validation gate counter for failed task
		ts.cleanupValidationGateCounter(step.TaskID)

		ts.publishEvent("task.failed", map[string]any{
			KeyTaskID:                step.TaskID,
			"name":                   t.Name,
			"failed_jobs":            t.FailedJobs,
			KeyCompletedJobs:         t.CompletedJobs,
			KeyTotalJobs:             t.TotalJobs,
			"failed_step":            step.ID,
			string(MessageTypeError): jobErr,
			"linked_sessions":        t.LinkedSessions,
		})

		ts.logger.Info("Task failed - no remaining live steps",
			"task_id", step.TaskID,
			"failed", t.FailedJobs,
			"completed", t.CompletedJobs,
			"total", t.TotalJobs,
		)
	} else {
		// Task is still partially alive - get next step for progress
		nextStepDesc := ""
		readySteps, _ := ts.stepStore.GetReadySteps(step.TaskID)
		if len(readySteps) > 0 {
			// Gate C-5 (07-scaffolding-payload-strip): the live
			// task.progress payload is display-stripped at the composer
			// (planner session-context block + "## Your Task" header are
			// internal machinery; chat renders this line verbatim).
			nextStepDesc = StripPromptScaffolding(readySteps[0].Description)
		}

		// Reload counters atomically incremented above so progress events
		// don't carry stale snapshots.
		progressTask, perr := ts.taskStore.GetByID(step.TaskID)
		if perr != nil || progressTask == nil {
			ts.logger.Error("Failed to reload task for progress", "task_id", step.TaskID, "error", perr)
			return nil
		}
		ts.publishEvent("task.progress", map[string]any{
			KeyTaskID:        step.TaskID,
			"failed_jobs":    progressTask.FailedJobs,
			KeyCompletedJobs: progressTask.CompletedJobs,
			KeyTotalJobs:     progressTask.TotalJobs,
			"current_step":   nextStepDesc,
			KeyChatVisible:   true,
		})
	}

	return nil
}

// selectAgent maps a step's ToolHint to the executor agent via the shared
// config routing table (internal/config/tool_hints.go). The table covers
// every dialect-legal hint, roster intent hints, and historical aliases;
// unresolved hints fall back to chat as before. Keeping the table in
// config (not this switch) is what stops the compiler's validated hint set
// and this router from drifting apart again (2026-09-07: bash/writer/
// explore/researcher hints all fell through to the chat persona).
func (ts *TacticalScheduler) selectAgent(step *task.TaskStep) string {
	if agentID, ok := config.ToolHintAgent(step.ToolHint); ok {
		// Routing telemetry (agent-routing tree leaf 05): fire-and-forget
		// record of the hint-table hit, before any advisory checks below.
		if ts.telemetry != nil {
			ts.telemetry.RecordHintRoute(step.ID, agentID, "hint_table")
		}
		// Quota-aware routing (agent-routing tree leaf 02): the hint table
		// stays authoritative for capability matching — the route NEVER
		// changes here. When the health source is wired and the routed
		// agent's endpoint is parked/cooling, publish an advisory warning
		// so observers see why the step may stall. Nil source (or the chat
		// fallback branch below, which has no endpoint mapping) = silent,
		// byte-identical legacy behavior.
		if ts.health != nil && ts.health.AgentParkedOrCooling(agentID) {
			ts.publishEvent("routing.warning", map[string]any{
				"step_id":  step.ID,
				"agent_id": agentID,
				"reason":   "endpoint_parked_or_cooling",
			})
		}
		return agentID
	}
	// Routing telemetry (agent-routing tree leaf 05): the hint resolved to
	// nothing — record the miss plus the chat-fallback decision.
	if ts.telemetry != nil {
		ts.telemetry.RecordHintMiss(step.ID, step.ToolHint)
		ts.telemetry.RecordHintRoute(step.ID, config.AgentIDChat, "chat_fallback")
	}
	return config.AgentIDChat
}

// assignStepAgent applies the schedule-time agent-assignment policy:
// an explicitly assigned step.AgentID (pair-session actor/reviewer steps
// are stamped by the strategist) wins; the tool-hint table is a fallback,
// not an override. (2026-09-08 audit LOW: scheduleStep clobbered
// pair-session reviewer assignments because "review" has no hint-table
// entry and fell through to chat.)
//
// Named-agent fallback (acp-employees follow-up): when the step carries no
// explicit assignment, its description is scanned for an addressed roster
// agent name ("hand the task to bob via request_handoff") BEFORE the hint
// table consult. A user-named agent beats the capability table — the live
// defect was the planner prose naming bob while the "git"/code hint routed
// the step to committer. Registry-gated: a description that names no real
// roster agent is byte-identical to the previous hint-table path.
func (ts *TacticalScheduler) assignStepAgent(step *task.TaskStep) {
	if step.AgentID == "" {
		if named, ok := ts.namedAgentInText(step.Description); ok {
			step.AgentID = named
			if ts.telemetry != nil {
				ts.telemetry.RecordHintRoute(step.ID, named, "name_match")
			}
			ts.logger.Info("Step agent assigned from roster name in description",
				"step_id", step.ID,
				"agent", named,
			)
			return
		}
		step.AgentID = ts.selectAgent(step)
		return
	}
	// Routing telemetry (agent-routing tree leaf 05): the strategist's
	// explicit assignment wins — record it as an "explicit" decision.
	if ts.telemetry != nil {
		ts.telemetry.RecordHintRoute(step.ID, step.AgentID, "explicit")
	}
}

// namedAgentInText resolves a roster-agent name addressed inside text
// (step description, plan input) through the scheduler's registry. Nil
// registry (test schedulers without one) or no resolvable name = false:
// callers fall through to the hint table untouched.
func (ts *TacticalScheduler) namedAgentInText(text string) (string, bool) {
	if ts.registry == nil || text == "" {
		return "", false
	}
	resolve := resolveNamedRosterAgent(ts.registry.ListSpecs())
	return namedAgentInStepDescription(text, resolve)
}

// SelectAgentForHint exports selectAgent so the tactical orchestrator (and
// other callers outside the agent package) can pick an executor agent ID for
// a tool hint without constructing a full TaskStep.
func (ts *TacticalScheduler) SelectAgentForHint(toolHint string) string {
	return ts.selectAgent(&task.TaskStep{ToolHint: toolHint})
}

func (ts *TacticalScheduler) publishEvent(topic string, data map[string]any) {
	if ts.bus == nil {
		return
	}

	msg, err := models.NewBusMessage(models.MessageTypeEvent, "tactical-scheduler", data)
	if err != nil {
		ts.logger.Error("Failed to create bus message", "error", err)
		return
	}

	// C6 (01-safety/03): task terminals (completed/failed) are
	// per-task-once: losing one breaks every awaiting client's state
	// machine, so they publish blocking (5s bounded wait, Error-logged on
	// timeout). All other scheduler events stay non-blocking.
	if bus.IsCriticalTopic(topic) {
		ts.bus.PublishBlocking(topic, msg)
		return
	}
	ts.bus.Publish(topic, msg)
}

// publishTokenProgress publishes a task.progress event with token_usage data.
func (ts *TacticalScheduler) publishTokenProgress(t *task.Task) {
	ts.publishEvent("task.progress", map[string]any{
		KeyTaskID:        t.ID,
		KeyCompletedJobs: t.CompletedJobs,
		KeyTotalJobs:     t.TotalJobs,
		KeyTokenUsage:    t.TokenUsage,
	})
}

// isRateLimitError checks if an error message indicates a rate limit error.
// This is the string-based fallback used when the error has been serialized
// through the message bus (OnJobFailed receives event.Error as a string).
// For callers that have the original error value, prefer isRateLimitErrorFromErr.
// isRateLimitError checks if an error message indicates a rate limit error.
// This is the string-based fallback used when the error has been serialized
// through the message bus (OnJobFailed receives event.Error as a string).
// For callers that have the original error value, prefer isRateLimitErrorFromErr.
//
// SA1019 (deprecated) is suppressed: llm.IsRateLimitErrorMessage is explicitly
// preserved by its own deprecation notice for exactly this caller pattern —
// "errors deserialized from the message bus". Migrating to errcls.IsRateLimit
// requires threading the structured error value through the message bus, which
// is a cross-package refactor tracked in docs/20260618-checkreview.md D2.
func (ts *TacticalScheduler) isRateLimitError(errMsg string) bool {
	return errcls.IsRateLimitErrorMessage(errMsg)
}

// isQuotaClassFailure classifies a serialized step-job failure as
// quota-class, the trigger for quota-aware deferral. Two quota shapes
// survive the message-bus stringification:
//
//   - *llm.QuotaResetError ("quota limit exceeded: provider=... resets_at=...")
//   - the daemon's job-level quota stamp ("quota wait: p/m is rate-limited
//     until ...; your request is saved and will need a re-ask once the limit
//     resets.") wrapping the QuotaResetError
//
// llm.ErrAllModelsQuotaBlocked never escapes a step job as an error value
// (the loop's quota branch returns the original QuotaResetError when every
// candidate is blocked, and the daemon stamps THAT), so its text is not a
// trigger here — but the "all models ... quota-blocked" resolver wrap is
// matched defensively for direct queue consumers. There is deliberately no
// bare "rate limit" match: short-cycle RateLimitErrors keep the existing
// backoff-retry path.
func isQuotaClassFailure(errMsg string) bool {
	if strings.Contains(errMsg, "quota limit exceeded") ||
		strings.Contains(errMsg, "quota wait:") ||
		strings.Contains(errMsg, "quota-blocked") {
		return true
	}
	// Structured fingerprint: any error carrying a resets_at RFC3339 stamp
	// is quota-shaped by construction (no other error class renders one).
	return quotaResetAtFromMessage(errMsg) != time.Time{} ||
		strings.Contains(errMsg, "all models in alias are quota-blocked")
}

// isRetryableError checks if an error is transient and worth retrying.
// This is the string-based fallback used when the error has been serialized
// through the message bus (OnJobFailed receives event.Error as a string).
// For callers that have the original error value, prefer isRetryableErrorFromErr.
//
// This includes rate limits, timeouts, network errors, and other temporary failures.
func (ts *TacticalScheduler) isRetryableError(errMsg string) bool {
	// Non-retryable errors should never be retried (FIX #0042)
	if strings.Contains(errMsg, "token budget exceeded") ||
		strings.Contains(errMsg, "budget exceeded") ||
		strings.Contains(errMsg, "context size") ||
		strings.Contains(errMsg, "context window") {
		return false
	}

	// Always retry rate limits
	if ts.isRateLimitError(errMsg) {
		return true
	}

	// Check for transient error patterns
	transientPatterns := []string{
		"timeout",
		"deadline", // EC-3 fix: "context deadline exceeded" was a false negative
		"temporary",
		"connection refused",
		"connection reset",
		"broken pipe",
		"network",
		"busy",
		"lock",
		"deadlock",
		"unavailable",
		"try again later",
	}

	lowerErr := strings.ToLower(errMsg)
	for _, pattern := range transientPatterns {
		if strings.Contains(lowerErr, pattern) {
			return true
		}
	}

	return false
}

// runValidationGateIfDue increments the validation counter for a task and runs
// the validation gate if the interval has been reached.
// AGENT-13 FIX: Clean up entries for tasks that are no longer active to prevent
// unbounded map growth.
func (ts *TacticalScheduler) runValidationGateIfDue(ctx context.Context, taskID string) {
	ts.validationGateMu.Lock()
	defer ts.validationGateMu.Unlock()

	if ts.validationGateInterval <= 0 {
		return // Validation gate disabled
	}

	// Clean up stale entries (tasks that are completed or failed)
	if t, err := ts.taskStore.GetByID(taskID); err == nil && t != nil {
		if t.State.IsTerminal() {
			delete(ts.validationGateCounter, taskID)
			return
		}
	}

	ts.validationGateCounter[taskID]++
	if ts.validationGateCounter[taskID] >= ts.validationGateInterval {
		// Run validation gate
		if err := ts.runValidationGate(ctx, taskID); err != nil {
			ts.logger.Warn("Validation gate detected issues",
				"task_id", taskID,
				"error", err,
			)
			// Don't block execution - just log warning as per design
		}
		// Reset counter after running gate
		ts.validationGateCounter[taskID] = 0
	}
}

// stepValidationResidual reports whether a successfully-terminal step is a
// validation RESIDUAL: a validator exists for its tool hint, the step carries
// tool-issued evidence, yet no verdict was ever recorded (Validated=false and
// no explicit ValidationError). It is the one honest-blocking shape — a step
// with something to verify that was never verified.
//
// Both validation gates must use THIS predicate. The interval gate
// (runValidationGate) keyed on the old broad rule
// (`IsSuccessfullyTerminal() && !Validated`), which the 2026-09-12 wave made
// dishonest: Validated=false is now the correct record for three
// terminalization paths that legitimately run no validation flow
// (pair-managed, reviewer error, review disabled) and for a validator with
// nothing meaningful to check. The old predicate therefore warned on honest
// steps every gate interval ("validation gate: N completed steps not
// validated"). One shared helper keeps the two gates from drifting.
func (ts *TacticalScheduler) stepValidationResidual(step *task.TaskStep) bool {
	if step == nil || !step.State.IsSuccessfullyTerminal() {
		return false
	}
	if step.Validated || step.ValidationError != "" {
		return false
	}
	return ts.validatorManager != nil &&
		ts.validatorManager.HasValidator(step.ToolHint) &&
		hasMeaningfulEvidence(step.Evidence)
}

// runValidationGate checks all completed steps for a task are validated.
// Returns error if any completed step lacks validation.
func (ts *TacticalScheduler) runValidationGate(_ context.Context, taskID string) error {
	steps, err := ts.stepStore.ListByTaskID(taskID)
	if err != nil {
		return fmt.Errorf("failed to list steps for validation gate: %w", err)
	}

	var unvalidatedSteps []string
	for _, step := range steps {
		// Same residual rule as the task gate (stepValidationResidual): the
		// old broad `!step.Validated` warned on honest no-validation-flow
		// steps every interval.
		if ts.stepValidationResidual(step) {
			unvalidatedSteps = append(unvalidatedSteps, step.ID)
		}
		if step.ValidationError != "" {
			ts.logger.Warn("Step has validation error",
				"step_id", step.ID,
				"error", step.ValidationError,
			)
		}
	}

	if len(unvalidatedSteps) > 0 {
		return fmt.Errorf("validation gate: %d completed steps not validated: %v",
			len(unvalidatedSteps), unvalidatedSteps)
	}

	ts.logger.Debug("Validation gate passed",
		"task_id", taskID,
		"steps_checked", len(steps),
	)
	return nil
}

// parkApprovalEvent publishes the existing approval-notification surface for
// a HI-1-parked task (leaf 01 goal 5): the TUI renders task.pending_approval
// as the approval card (internal/tui/approval_card.go). The session_id key is
// OMITTED for unbound tasks on purpose: the card handler treats an explicit
// empty session_id as "belongs to no chat" and drops the event, while a
// missing key follows the legacy-publisher best-effort render path.
func (ts *TacticalScheduler) parkApprovalEvent(taskID, reason string, t *task.Task) {
	payload := map[string]any{
		KeyTaskID: taskID,
		"reason":  reason,
	}
	if sid := firstLinkedSession(t); sid != "" {
		payload["session_id"] = sid
	}
	ts.publishEvent("task.pending_approval", payload)
}

// strictCompletionBlock returns a human-readable reason when HI-1 blocks a
// task from reaching StateCompleted through the completion check
// (completion_strict=true), or "" when the task may complete:
//   - D1: any successfully-terminal step stamped Unreviewed with ZERO
//     meaningful Evidence rows — the step was terminalized by a path that
//     ran no review/validation flow and carries no independently observed
//     proof, so completing the task would be trusting a self-report.
//   - D2: any step terminalized as task.StepNeedsInfo — the review verdict
//     was never resolved.
//
// Issue #293 reconciliation (owner ruling, 2026-12-21): the earlier waiver
// exemption (Unreviewed+ReviewWaived satisfying D1) is REVERTED — the owner
// explicitly chose option (b) "keep the approval gate, surface as
// awaiting-approval" for review-disabled deployments, so a waived,
// evidence-less step is treated as UNREVIEWED and the task PARKS. The
// persisted ReviewWaived stamp is now an AUDIT marker only (it records that
// the review-disabled branch terminalized the step; migration 33 and the
// round-trip pin stay), never a strict-gate bypass.
//
// The evidence read mirrors ralph_loop's hasIndependentCapEvidence shape —
// the step.Evidence persisted JSON via the structural zero-value rule
// (hasMeaningfulEvidence) — without importing loop internals.
func (ts *TacticalScheduler) strictCompletionBlock(taskID string) string {
	steps, err := ts.stepStore.ListByTaskID(taskID)
	if err != nil {
		// Fail closed: the strict flag means "do not complete without
		// proof", and proof we could not read is not proof.
		ts.logger.Warn("strict completion: step listing failed; treating evidence as absent",
			"task_id", taskID, "error", err)
		return "steps unreadable under completion_strict"
	}
	for _, s := range steps {
		if s == nil {
			continue
		}
		if s.State == task.StepNeedsInfo {
			return fmt.Sprintf("step %s awaits human input (needs_info)", s.ID)
		}
		if s.Unreviewed && s.State.IsSuccessfullyTerminal() && !hasMeaningfulEvidence(s.Evidence) {
			return fmt.Sprintf("step %s terminalized without review and carries no evidence rows", s.ID)
		}
	}
	return ""
}

// parkTaskForNeedsInfo executes the HI-1 D2 task-side move: park the task at
// awaiting_approval via the legal edge and notify the existing approval
// surface. A task already awaiting_approval or terminal is left alone; an
// illegal source edge (e.g. testing) keeps today's bookkeeping and blocks
// the transition (M-3 precedent). Errors are logged, never returned: the
// step terminalization already landed and the caller's review handling must
// not fail on the task-side escalation.
func (ts *TacticalScheduler) parkTaskForNeedsInfo(taskID, stepID, feedback string) {
	if ts.taskStore == nil {
		return
	}
	t, err := ts.taskStore.GetByID(taskID)
	if err != nil || t == nil {
		ts.logger.Error("needs_info park: task read failed", "task_id", taskID, "error", err)
		return
	}
	if t.State == task.StateAwaitingApproval {
		return // already parked
	}
	if t.State.IsTerminal() {
		// F6 rule: never resurrect a terminalized task.
		ts.logger.Info("needs_info park: task already terminal; skipping",
			"task_id", taskID, "state", string(t.State))
		return
	}
	if err := t.SetStateChecked(task.StateAwaitingApproval); err != nil {
		ts.logger.Warn("needs_info park: illegal edge; leaving task state untouched",
			"task_id", taskID, "state", string(t.State), "error", err)
		return
	}
	if err := ts.taskStore.UpdateWithoutCounters(t); err != nil {
		ts.logger.Error("needs_info park: persist failed", "task_id", taskID, "error", err)
		return
	}
	ts.logger.Info("Task parked at approval gate after needs_info review",
		"task_id", taskID, "step_id", stepID)
	ts.parkApprovalEvent(taskID,
		fmt.Sprintf("step %s review needs more info: %s", stepID, truncateString(feedback, 200)), t)
}

// firstLinkedSession is the owning-session hint for approval cards
// (strategic.awaitUserApproval ships the same key); "" when unbound, which
// the TUI treats as belonging to the active transcript.
func firstLinkedSession(t *task.Task) string {
	if t == nil || len(t.LinkedSessions) == 0 {
		return ""
	}
	return t.LinkedSessions[0]
}

// allStepsTerminalWithFailures reports whether every step for a task is in a
// terminal state AND the task carries a failure-shaped outcome. AreAllCompleted
// is success-only (it returns false whenever any step is StepFailed), so this
// check is what lets a task with failures reach finalization — it must
// finalize as StateFailed instead of hanging in an active state forever.
//
// M8: "failure-shaped" covers TWO shapes —
//   - ≥1 StepFailed step (the original check), and
//   - ≥1 StepRejected step with no successful revision (AreAllCompleted
//     refuses such tasks too, but before this extension nothing else
//     finalized them: the task hung until RecoverStaleTasks force-marked
//     daemon_shutdown).
//
// The successful-revision lookup mirrors AreAllCompleted's rule: a revision
// (IsRevisionStep) that is successfully terminal and depends on the rejected
// step resolves it.
func (ts *TacticalScheduler) allStepsTerminalWithFailures(taskID string) (bool, error) {
	steps, err := ts.stepStore.ListByTaskID(taskID)
	if err != nil {
		return false, fmt.Errorf("failed to list steps: %w", err)
	}
	if len(steps) == 0 {
		return false, nil // Nothing to finalize here; AreAllCompleted already treats this as done.
	}
	hasFailed := false
	rejectedWithoutRevision := make(map[string]bool)
	for _, s := range steps {
		if s.State == task.StepRejected {
			rejectedWithoutRevision[s.ID] = false
		}
	}
	for _, s := range steps {
		if !s.State.IsTerminal() {
			return false, nil
		}
		if s.State == task.StepFailed && !isBootAbandonedShutdownRow(s) {
			hasFailed = true
		}
		// A successful revision resolves the rejected step it depends on.
		if s.State.IsSuccessfullyTerminal() && task.IsRevisionStep(s.ID) && len(s.DependsOn) > 0 {
			// CreateRevision appends the original's ID as the LAST dep.
			origID := s.DependsOn[len(s.DependsOn)-1]
			if _, ok := rejectedWithoutRevision[origID]; ok {
				rejectedWithoutRevision[origID] = true
			}
		}
	}
	if hasFailed {
		return true, nil
	}
	for _, unresolved := range rejectedWithoutRevision {
		if !unresolved {
			return true, nil // all terminal, but a rejection was never revised → failure-finalizable (M8)
		}
	}
	return false, nil
}

// failBlockedDependents terminalizes every PENDING step that is
// transitively blocked by the given failed step, marking each failed.
// A pending step whose dependencies can never reach
// IsSuccessfullyTerminal (a dep is StepFailed) is unrunnable —
// PromoteReadySteps will never promote it — so leaving it pending
// blocks finalization forever (F10, 2026-09-17 bughunt: validation
// exhaustion failed the step but its dependents stayed pending and
// allStepsTerminalWithFailures returned false indefinitely).
//
// Revision steps are skipped: a revision of a failed original is the
// sanctioned recovery lane and its readiness is governed by
// PromoteReadySteps' revision rules, not by this cascade.
func (ts *TacticalScheduler) failBlockedDependents(taskID, failedStepID string) error {
	steps, err := ts.stepStore.ListByTaskID(taskID)
	if err != nil {
		return fmt.Errorf("failed to list steps: %w", err)
	}

	// failedIDs accumulates every known-failed step; iterate to fixpoint
	// so a pending→failed marking unlocks its own dependents on the next
	// pass (handles diamond/graph shapes, not just direct dependents).
	failedIDs := map[string]bool{failedStepID: true}
	for {
		changed := false
		for _, s := range steps {
			if s.State != task.StepPending || failedIDs[s.ID] {
				continue
			}
			if task.IsRevisionStep(s.ID) {
				continue
			}
			blocked := false
			blockedBy := ""
			for _, dep := range s.DependsOn {
				if failedIDs[dep] {
					blocked = true
					blockedBy = dep
					break
				}
			}
			if !blocked {
				continue
			}
			if err := ts.stepStore.SetState(s.ID, task.StepFailed); err != nil {
				return fmt.Errorf("failed to mark dependent step %s failed: %w", s.ID, err)
			}
			s.State = task.StepFailed
			failedIDs[s.ID] = true
			changed = true
			ts.logger.Warn("Dependent step terminalized as failed (blocked by failed step)",
				"task_id", taskID,
				"step_id", s.ID,
				"failed_dep", blockedBy,
			)
		}
		if !changed {
			return nil
		}
	}
}

// blockedByMetadataKey is the task.Metadata key the dependency-cascade
// producer stamps on a parked dependent: the ID of the blocker task whose
// failure/rejection made this dependent unrunnable (issue #272). The
// sibling blocked_reason key carries the human-readable cause.
const blockedByMetadataKey = "blocked_by"

const blockedReasonMetadataKey = "blocked_reason"

// blockPendingDependents is the FIRST production StateBlocked producer
// (issue #272, HI-4 follow-up): when a blocker task terminalizes FAILED
// (or REJECTED via the failure finalization below), every still-PENDING
// dependent task (Task.InheritedFrom == blockerTaskID) is parked at
// StateBlocked through the LEGAL pending -> blocked edge, stamped with
// blocked_by: <blocker task id> metadata, and published through the
// task.ev.update notification (TopicTaskUpdate) — the same wire shape the
// registry emits on every state change — so state-driven consumers (kanban
// EventKindTask classifier, TUI, surfaces) see the park without a new
// event vocabulary.
//
// This is deliberately a TASK-level producer distinct from
// failBlockedDependents (the STEP cascade): the step cascade must keep
// terminalizing dependent STEPS as StepFailed or task finalization hangs
// (F10, and the recorded decision on #272). What it changes is the
// outcome of OTHER tasks that were waiting on this one: today they sit
// pending forever with no runnable path ("leaves them stuck"); with the
// producer they park honestly at blocked, survive restarts
// (RecoverStaleTasks' IN-list excludes blocked), and can be resolved by
// the same operator paths as any blocked task.
//
// Best-effort, mirrors the parkTaskForNeedsInfo posture: errors are
// logged, never returned — the blocker's failure terminalization already
// landed and must not fail on the dependents' escalation.
func (ts *TacticalScheduler) blockPendingDependents(blockerTaskID, reason string) {
	if ts.taskStore == nil {
		return
	}
	deps, err := ts.taskStore.ListPendingDependents(blockerTaskID)
	if err != nil {
		ts.logger.Warn("dep-cascade blocked producer: dependent listing failed",
			"blocker_task_id", blockerTaskID, "error", err)
		return
	}
	for _, dep := range deps {
		if dep == nil || dep.State != task.StatePending {
			// Defense in depth: the query already filters to pending;
			// anything else here is never transitioned. In particular
			// executing/completed dependents are untouched.
			continue
		}
		if err := dep.SetStateChecked(task.StateBlocked); err != nil {
			// Illegal edge: keep the row untouched and log — the M-3
			// registry precedent. pending -> blocked is legal per
			// taskTransitions, so this is a race-lost diagnostic only.
			ts.logger.Warn("dep-cascade blocked producer: illegal edge; leaving dependent untouched",
				"task_id", dep.ID, "state", string(dep.State), "error", err)
			continue
		}
		dep.Metadata = mergeMetadata(dep.Metadata, map[string]json.RawMessage{
			blockedByMetadataKey:     json.RawMessage(fmt.Sprintf("%q", blockerTaskID)),
			blockedReasonMetadataKey: json.RawMessage(fmt.Sprintf("%q", reason)),
		})
		// UpdateWithoutCounters, not Update: the snapshot's job counters
		// must never overwrite concurrent atomic increments (H12).
		if err := ts.taskStore.UpdateWithoutCounters(dep); err != nil {
			ts.logger.Error("dep-cascade blocked producer: persist failed",
				"task_id", dep.ID, "blocker_task_id", blockerTaskID, "error", err)
			continue
		}
		ts.logger.Info("Dependent task parked at blocked (blocker failed)",
			"task_id", dep.ID,
			"blocker_task_id", blockerTaskID,
			"reason", reason,
		)
		// task.ev.update notification — the SAME task-state-change path
		// internal/task's registry publishes on every state change
		// (TaskUpdateEvent{task_id, state}, frozen wire shape). The kanban
		// leaf's EventKindTask blocked classification and every other
		// state-driven consumer key off state transitions carried here.
		if ts.bus != nil {
			bus.PublishT(ts.bus, task.TopicTaskUpdate, "tactical-scheduler", task.TaskUpdateEvent{
				TaskID: dep.ID,
				State:  task.StateBlocked.String(),
			})
		}
	}
}

// BlockPendingDependentsFunc exposes the dependency-cascade producer to
// cross-component wiring (issue #272 reject path): the daemon arms the
// strategic planner's dep-cascade seam with this func so RejectPlan parks a
// rejected blocker's still-PENDING dependents through the SAME producer the
// tactical failure finalization sites use. Always non-nil (the method itself
// nil-guards the task store).
func (ts *TacticalScheduler) BlockPendingDependentsFunc() func(blockerTaskID, reason string) {
	return ts.blockPendingDependents
}

// failedStepsForTask returns the failed steps for a task, ordered by sequence.
// An empty result means the task carried no failures.
func (ts *TacticalScheduler) failedStepsForTask(taskID string) ([]*task.TaskStep, error) {
	steps, err := ts.stepStore.ListByTaskID(taskID)
	if err != nil {
		return nil, fmt.Errorf("failed to list steps: %w", err)
	}
	var failed []*task.TaskStep
	for _, s := range steps {
		if s.State == task.StepFailed && !isBootAbandonedShutdownRow(s) {
			failed = append(failed, s)
		}
	}
	return failed, nil
}

// isBootAbandonedShutdownRow reports whether a FAILED step row is the
// artifact of the boot-time RecoverStaleTasks sweep (result =
// "daemon_shutdown", issue #258) rather than a real execution failure.
//
// The sweep force-fails the in-flight step at boot, then the queue reclaim
// re-runs that same step. When the resumed execution completes,
// OnJobCompleted flows through review and task finalization, whose
// any-failed-step predicates read this row and fail the task — so the
// resumed turn's WORK lands (journal run_closed, live executor output)
// while the task ROW reads failed. A daemon_shutdown stamp is, by
// construction, a row written while nobody was executing it: the reclaim
// resumed exactly this step, so the honest state is "the execution that
// just completed decides the outcome". Excluded from every failure
// predicate this package owns; the row still reads failed if the resumed
// execution itself fails (OnJobFailed / review rejection overwrite the
// result).
//
// Scope note: this predicate is deliberately NARROW — it matches only the
// daemon_shutdown sentinel the boot sweep writes (internal/task/store.go),
// never ordinary failure results. The sweep's own SQL continues to
// force-fail rows it cannot classify (nil journal/queue, closed run,
// terminal job); those rows never receive a resumed completion, so
// excluding the sentinel cannot mask a real failure.
func isBootAbandonedShutdownRow(s *task.TaskStep) bool {
	return s != nil && s.Result == "daemon_shutdown"
}

// buildStepSummaries creates an array of step summaries for task completion events.
func (ts *TacticalScheduler) buildStepSummaries(taskID string) []map[string]any {
	allSteps, err := ts.stepStore.ListByTaskID(taskID)
	if err != nil {
		ts.logger.Error("Failed to list steps for summary", "error", err)
		return nil
	}

	summaries := make([]map[string]any, len(allSteps))
	for i, s := range allSteps {
		summaries[i] = map[string]any{
			"id":          s.ID,
			"description": s.Description,
			"state":       string(s.State),
			// Full-result cap raised from 400 (2026-10-22): the 400-char
			// truncation cut the deliverable itself — a completed review
			// task's answer lives in this field, and the chat relay
			// (formatTaskCompletedMessage) had nothing fuller to show.
			// The event payload stays bounded; the chat card re-caps at
			// 12000.
			"result":              truncateString(s.Result, 12000),
			KeyAgentID:            s.AgentID,
			"accumulated_context": truncateString(s.AccumulatedContext, 200),
		}
	}
	return summaries
}

// buildResultSummary creates a human-readable summary of what was accomplished.
func (ts *TacticalScheduler) buildResultSummary(steps []map[string]any) string {
	if len(steps) == 0 {
		return "Task completed."
	}

	var sb strings.Builder
	completedCount := 0
	for _, s := range steps {
		if s["state"] == string(task.StepCompleted) || s["state"] == string(task.StepApproved) {
			completedCount++
		}
	}

	fmt.Fprintf(&sb, "Completed %d/%d steps: ", completedCount, len(steps))

	// List the first few completed step descriptions
	shown := 0
	for _, s := range steps {
		if shown >= 3 {
			sb.WriteString("...")
			break
		}
		if s["state"] == string(task.StepCompleted) || s["state"] == string(task.StepApproved) {
			if shown > 0 {
				sb.WriteString(", ")
			}
			desc := s["description"].(string)
			// Strip injected prompt scaffolding (session-context block /
			// "## Your Task") — this summary rides the task.completed
			// payload into the user's chat reply, and step descriptions
			// carry the strategic-planner injection (strategic.go).
			sb.WriteString(truncateString(StripPromptScaffolding(desc), 40))
			shown++
		}
	}

	return sb.String()
}

// propagateContextToNextStepsLegacy is the legacy 500-char truncation path.
// Deprecated: kept as fallback for when generateHandoff fails or handoff
// dependencies (templateReg, registry) are not wired. New code should ensure
// handoff deps are set so this is never reached in production.
func (ts *TacticalScheduler) propagateContextToNextStepsLegacy(_ context.Context, completedStep *task.TaskStep) error {
	// Get next ready steps
	readySteps, err := ts.stepStore.GetReadySteps(completedStep.TaskID)
	if err != nil {
		return fmt.Errorf("failed to get ready steps: %w", err)
	}
	if len(readySteps) == 0 {
		return nil // No steps to propagate to
	}

	// Build context content from completed step
	contextContent := fmt.Sprintf("## Step completed: %s\n\n**Result:** %s",
		completedStep.Description,
		truncateString(completedStep.Result, 500),
	)

	// Append context and copy MemoryRefs to each ready step
	for _, step := range readySteps {
		// Copy MemoryRefs from completed step
		for _, ref := range completedStep.MemoryRefs {
			step.AddMemoryRef(ref)
		}

		// Append to accumulated context
		step.AppendToContext(contextContent)

		// Persist updates
		if err := ts.stepStore.Update(step); err != nil {
			ts.logger.Error("Failed to update step context",
				"step_id", step.ID,
				"error", err,
			)
		}
	}

	ts.logger.Info("Propagated context to next steps",
		"step_id", completedStep.ID,
		"next_steps", len(readySteps),
	)

	return nil
}

// cleanupValidationGateCounter removes the validation gate counter entry for a task.
// Called when a task completes or fails to prevent unbounded map growth.
func (ts *TacticalScheduler) cleanupValidationGateCounter(taskID string) {
	ts.validationGateMu.Lock()
	defer ts.validationGateMu.Unlock()
	delete(ts.validationGateCounter, taskID)
}

// HandoffRequest represents a handoff request payload from the request_handoff tool.
type HandoffRequest struct {
	TaskID        string `json:"task_id"`
	FromStepID    string `json:"from_step_id"`
	FromAgentID   string `json:"from_agent_id"`
	ToAgentID     string `json:"to_agent_id"`
	Description   string `json:"description"`
	ToolHint      string `json:"tool_hint,omitempty"`
	Reason        string `json:"reason,omitempty"`
	PartialResult string `json:"partial_result,omitempty"`
	InjectAfter   bool   `json:"inject_after"`
}

// HandleHandoff processes a handoff request: creates a new task step for the target
// agent, optionally rewires downstream dependencies, and publishes a bus event.
func (ts *TacticalScheduler) HandleHandoff(ctx context.Context, msg *models.BusMessage) error {
	// 1. Parse payload
	var req HandoffRequest
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return fmt.Errorf("failed to parse handoff request: %w", err)
	}

	// 2. Validate task exists
	t, err := ts.taskStore.GetByID(req.TaskID)
	if err != nil || t == nil {
		return fmt.Errorf("task %s not found: %w", req.TaskID, err)
	}

	// 3. Rate limit: check how many handoff steps already exist for this task
	if ts.maxHandoffSteps > 0 {
		steps, err := ts.stepStore.ListByTaskID(req.TaskID)
		if err != nil {
			return fmt.Errorf("failed to list steps for rate limit check: %w", err)
		}
		handoffCount := 0
		for _, s := range steps {
			if isHandoffStep(s) {
				handoffCount++
			}
		}
		if handoffCount >= ts.maxHandoffSteps {
			ts.logger.Warn("Handoff rate limit reached",
				KeyTaskID, req.TaskID,
				"handoff_count", handoffCount,
				"max", ts.maxHandoffSteps,
			)
			// Routing telemetry (agent-routing tree leaf 05): the handoff
			// was rejected by the rate limit.
			if ts.telemetry != nil {
				ts.telemetry.RecordHandoff(req.TaskID, req.FromStepID, req.ToAgentID, false)
			}
			return fmt.Errorf("handoff rate limit reached: task %s already has %d handoff steps (max: %d)", req.TaskID, handoffCount, ts.maxHandoffSteps)
		}
	}

	// 4. Validate originating step exists (warn but continue if not found)
	fromStep, err := ts.stepStore.GetByID(req.FromStepID)
	if err != nil {
		ts.logger.Warn("Originating step not found for handoff, continuing",
			KeyStepID, req.FromStepID,
			KeyTaskID, req.TaskID,
		)
	}

	// 4.5 Validate the handoff target exists in the registry (both agent
	// kinds — local and executor: acp — are first-class roster members;
	// the ACP executor is transparent here and binds at the target loop's
	// runTurnProducer seam). A silent fallthrough to the hint table would
	// run "handoff to bob" as the chat agent; fail explicitly instead and
	// list the available names so the calling agent can self-correct.
	// Nil registry (unwired test schedulers) skips the check.
	if ts.registry != nil {
		if _, ok := ts.registry.GetSpec(req.ToAgentID); !ok {
			if ts.telemetry != nil {
				ts.telemetry.RecordHandoff(req.TaskID, req.FromStepID, req.ToAgentID, false)
			}
			var names []string
			for _, spec := range ts.registry.ListSpecs() {
				if spec != nil && spec.Enabled {
					names = append(names, spec.ID)
				}
			}
			slices.Sort(names)
			return fmt.Errorf("handoff target %q is not a known agent; available agents: %s",
				req.ToAgentID, strings.Join(names, ", "))
		}
	}

	// 5. Derive tool_hint from target agent if not provided
	toolHint := req.ToolHint
	if toolHint == "" {
		toolHint = agentIDToToolHint(req.ToAgentID)
	}

	// 6. Build accumulated context from handoff request
	var contextParts []string
	if req.FromAgentID != "" || req.PartialResult != "" {
		fromLabel := req.FromAgentID
		if fromLabel == "" {
			fromLabel = "unknown agent"
		}
		if req.PartialResult != "" {
			contextParts = append(contextParts, fmt.Sprintf("[Handoff from %s]: %s", fromLabel, req.PartialResult))
		} else {
			contextParts = append(contextParts, fmt.Sprintf("[Handoff from %s]", fromLabel))
		}
	}
	if req.Reason != "" {
		contextParts = append(contextParts, fmt.Sprintf("Reason: %s", req.Reason))
	}
	accumulatedContext := strings.Join(contextParts, "\n")

	var newStepID string

	if ts.handoffUseAmendment && ts.amendmentMgr != nil {
		// 7a. Route through amendment system for audit trail
		metadata := map[string]any{
			"description": req.Description,
			"tool_hint":   toolHint,
		}
		if req.InjectAfter && fromStep != nil {
			metadata["depends_on"] = []string{req.FromStepID}
		}
		metadata["agent_id"] = req.ToAgentID
		metadata["is_handoff"] = true

		metadataJSON, err := json.Marshal(metadata)
		if err != nil {
			return fmt.Errorf("failed to marshal handoff amendment metadata: %w", err)
		}
		amendReq := task.NewAmendmentRequest(req.TaskID, task.AmendmentAddStep, fmt.Sprintf("Handoff from %s to %s", req.FromAgentID, req.ToAgentID))
		amendReq.Metadata = metadataJSON

		if err := ts.amendmentMgr.Submit(ctx, amendReq); err != nil {
			return fmt.Errorf("failed to submit handoff amendment: %w", err)
		}

		reply, err := ts.amendmentMgr.Process(ctx, amendReq.ID)
		if err != nil {
			return fmt.Errorf("failed to process handoff amendment: %w", err)
		}
		if !reply.Success {
			// Routing telemetry (agent-routing tree leaf 05): the handoff
			// amendment was rejected.
			if ts.telemetry != nil {
				ts.telemetry.RecordHandoff(req.TaskID, req.FromStepID, req.ToAgentID, false)
			}
			return fmt.Errorf("handoff amendment rejected: %s", reply.Message)
		}

		// Extract created step ID from reply metadata
		var replyMeta struct {
			StepID string `json:"step_id"`
		}
		if err := json.Unmarshal(reply.Metadata, &replyMeta); err == nil && replyMeta.StepID != "" {
			newStepID = replyMeta.StepID
		}

		// Set accumulated context on the created step (amendment handler doesn't do this)
		if newStepID != "" && accumulatedContext != "" {
			createdStep, err := ts.stepStore.GetByID(newStepID)
			if err == nil && createdStep != nil {
				createdStep.AccumulatedContext = accumulatedContext
				if err := ts.stepStore.Update(createdStep); err != nil {
					ts.logger.Error("Failed to set accumulated context on handoff step",
						KeyStepID, newStepID,
						KeyTaskID, req.TaskID,
						"error", err,
					)
				}
			}
		}

		// The amendment handler already updates TotalJobs, so skip step 8.
		// But if we need rewiring (inject_after), do it with the fromStep.
		// Note: the amendment handler sets DependsOn on the step, so rewiring
		// still needs to shift downstream dependencies from fromStep to newStepID.
	} else {
		// 7b. Direct step creation (no amendment system)
		sequence := int(9000 + tacticalSeq.Add(1)%1000)
		newStep := task.NewTaskStep(req.TaskID, req.Description, sequence)
		newStep.ToolHint = toolHint
		newStep.AccumulatedContext = accumulatedContext
		newStep.IsHandoff = true
		// Handoff target is an EXPLICIT assignment (mirrors the amendment
		// path's metadata["agent_id"] which handleAddStep stamps onto the
		// created step). Without this the direct path leaves AgentID empty
		// and assignStepAgent re-derives the executor from the tool-hint
		// table — agentIDToToolHint("bob")="chat" then routes a handoff
		// addressed to bob through the chat agent. The target only ever
		// survives via the hint round-trip for agents that happen to be IN
		// the capability table (coder/debugger/...); roster agents outside
		// it (every executor: acp employee included) silently lose it.
		newStep.AgentID = req.ToAgentID

		if req.InjectAfter && fromStep != nil {
			newStep.DependsOn = []string{req.FromStepID}
		}

		if err := ts.stepStore.Create(newStep); err != nil {
			return fmt.Errorf("failed to create handoff step: %w", err)
		}

		newStepID = newStep.ID

		// 8. Update task's TotalJobs count. Atomic increment (H12): the
		// full-row Update wrote back the whole snapshot fetched at step 2,
		// erasing any counter increment that landed concurrently between
		// the Get and this write (lost TotalJobs/completed counters).
		if err := ts.taskStore.IncrementTotalJobs(req.TaskID); err != nil {
			ts.logger.Error("Failed to update task TotalJobs after handoff",
				KeyTaskID, req.TaskID,
				"error", err,
			)
		}
	}

	// 9. Rewire downstream dependencies (Task 5)
	if fromStep != nil && req.InjectAfter && newStepID != "" {
		if err := ts.rewireDownstreamDeps(req.TaskID, req.FromStepID, newStepID); err != nil {
			ts.logger.Error("Failed to rewire downstream dependencies",
				KeyTaskID, req.TaskID,
				KeyStepID, newStepID,
				"error", err,
			)
		}
	}

	// 10. Promote ready steps
	promoted, err := ts.stepStore.PromoteReadySteps(req.TaskID)
	if err != nil {
		ts.logger.Error("Failed to promote ready steps after handoff",
			KeyTaskID, req.TaskID,
			"error", err,
		)
	}

	// 11. Schedule if steps were promoted
	if len(promoted) > 0 {
		if err := ts.ScheduleReadySteps(ctx, req.TaskID); err != nil {
			ts.logger.Error("Failed to schedule ready steps after handoff",
				KeyTaskID, req.TaskID,
				"error", err,
			)
		}
	}

	// 12. Publish event
	// Routing telemetry (agent-routing tree leaf 05): the handoff step was
	// created — record the accepted outcome alongside task.handoff_created.
	if ts.telemetry != nil {
		ts.telemetry.RecordHandoff(req.TaskID, req.FromStepID, req.ToAgentID, true)
	}
	ts.publishEvent("task.handoff_created", map[string]any{
		KeyTaskID:    req.TaskID,
		KeyStepID:    newStepID,
		KeyAgentID:   req.ToAgentID,
		"from_agent": req.FromAgentID,
	})

	ts.logger.Info("Handoff step created",
		KeyTaskID, req.TaskID,
		KeyStepID, newStepID,
		KeyAgentID, req.ToAgentID,
		"from_step", req.FromStepID,
		"description", req.Description,
	)

	return nil
}

// rewireDownstreamDeps replaces the fromStepID dependency with newStepID in all
// downstream steps. This ensures that steps that previously depended on the
// from step now depend on the injected step instead.
func (ts *TacticalScheduler) rewireDownstreamDeps(taskID, fromStepID, newStepID string) error {
	allSteps, err := ts.stepStore.ListByTaskID(taskID)
	if err != nil {
		return fmt.Errorf("failed to list steps for rewiring: %w", err)
	}

	rewired := 0
	for _, ds := range allSteps {
		// Skip the new step and the from step
		if ds.ID == newStepID || ds.ID == fromStepID {
			continue
		}

		// Check if this step depends on the from step
		found := false
		for i, dep := range ds.DependsOn {
			if dep == fromStepID {
				ds.DependsOn[i] = newStepID
				found = true
				break
			}
		}

		if found {
			if err := ts.stepStore.Update(ds); err != nil {
				ts.logger.Error("Failed to update downstream step dependency",
					KeyStepID, ds.ID,
					"error", err,
				)
				continue
			}
			rewired++
			ts.logger.Info("Rewired downstream dependency",
				KeyStepID, ds.ID,
				"old_dep", fromStepID,
				"new_dep", newStepID,
				"task_id", taskID,
			)
		}
	}

	if rewired > 0 {
		ts.logger.Info("Rewired downstream dependencies",
			KeyTaskID, taskID,
			"count", rewired,
			"from_step", fromStepID,
			"new_step", newStepID,
		)
	}

	return nil
}

// agentIDToToolHint maps an agent ID to the corresponding tool hint/intent type.
// isHandoffStep reports whether a step was created by the handoff system.
// It checks the dedicated IsHandoff field first, with a fallback to the
// legacy "[Handoff from" sentinel in AccumulatedContext for backwards
// compatibility with steps stored before the field was added.
func isHandoffStep(s *task.TaskStep) bool {
	return s.IsHandoff || (s.AccumulatedContext != "" && strings.Contains(s.AccumulatedContext, "[Handoff from"))
}

func agentIDToToolHint(agentID string) string {
	switch agentID {
	case config.AgentIDCoder:
		return string(IntentCode)
	case config.AgentIDDebugger:
		return string(IntentDebug)
	case config.AgentIDAnalyst:
		return string(IntentAnalyze)
	case config.AgentIDResearcher:
		return string(IntentResearch)
	case config.AgentIDCommitter:
		return string(IntentGit)
	case config.AgentIDScheduler:
		return string(IntentSchedule)
	case config.AgentIDPlanner:
		return string(IntentPlan)
	default:
		return "chat"
	}
}

// fileSideEffectClaimRe matches completed-action narration against file
// artifacts in report claim strings ("Created file hello.txt", "Updated
// the config"). Mirrors the loop-layer unbackedSideEffectClaims
// vocabulary (loop.go) at the step-record level: the gate needs to know
// the CLAIM is about a file side-effect, not merely that text mentions a
// past-tense verb.
var fileSideEffectClaimRe = regexp.MustCompile(
	`(?i)\b(created|wrote|modified|updated|deleted|generated|saved|edited)\b[^.\n]{0,80}?\b(file|\.txt|\.md|\.go|\.json|\.yaml|\.yml|\.py|\.sh|\.js|\.ts|config|script|document)\b`)

// claimsFileSideEffects reports whether any claim string narrates a
// completed file side-effect. Used by handleJobComplete's claim-vs-
// evidence contract: claims of this shape without tool-issued evidence
// mark the step unverified rather than letting fabricated narration read
// as ground truth.
func (ts *TacticalScheduler) claimsFileSideEffects(claims []string) bool {
	return slices.ContainsFunc(claims, func(c string) bool {
		return fileSideEffectClaimRe.MatchString(c)
	})
}

// hintAgentFallback maps a tool hint to its default agent without touching
// a scheduler instance. It defers to the authoritative config table
// (config/tool_hints.go); chat is the terminal default for hints with no
// entry, matching selectAgent (2026-09-10 audit M8).
func hintAgentFallback(toolHint string) string {
	if agentID, ok := config.ToolHintAgent(toolHint); ok {
		return agentID
	}
	return config.AgentIDChat
}

// isRateLimitErrorFromErr uses structured error classification via errcls.
// Prefer this method when the original error value is available.
func (ts *TacticalScheduler) isRateLimitErrorFromErr(err error) bool {
	return errcls.IsRateLimit(err)
}

// isRetryableErrorFromErr uses structured error classification via errcls.
// Prefer this method when the original error value is available. It correctly
// handles context.DeadlineExceeded (which the string method missed) and
// *llm.APIError with StatusCode 529 (overloaded).
func (ts *TacticalScheduler) isRetryableErrorFromErr(err error) bool {
	return errcls.IsRetryable(err)
}
