package scheduler

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/pkg/models"
	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
)

func generateUUID() string {
	return uuid.New().String()
}

// NotificationEmitter is a minimal interface for publishing notification events.
// Defined here to avoid an import cycle (internal/comm/http depends on packages
// that transitively depend on internal/scheduler).
type NotificationEmitter interface {
	Publish(event *NotificationEvent)
}

// NotificationEvent represents a notification event sent to HTTP clients.
type NotificationEvent struct {
	ID        string
	Timestamp string
	Type      string
	Title     string
	Message   string
}

// Scheduler wraps robfig/cron with job management and persistence.
//
//nolint:revive // stutter with package name is intentional for API clarity
type Scheduler struct {
	cron    *cron.Cron
	store   *Store
	bus     *bus.MessageBus
	logger  *slog.Logger
	cfg     config.SchedulerConfig
	dataDir string
	jobDeps *JobDependencies

	mu          sync.RWMutex
	jobs        map[string]Job
	entryIDs    map[string]cron.EntryID // job ID -> cron entry ID
	runningJobs map[string]bool         // job ID -> is running
	running     atomic.Bool
	location    *time.Location

	// Notification emitter for HTTP clients (e.g., menubar app).
	notifEmitter NotificationEmitter

	// deliveryFloor is the C4 floor injection seam (WithDeliveryFloor):
	// >0 overrides the [scheduler] delivery_floor_seconds knob for tests.
	// Zero = knob/const resolution via effectiveFloor.
	deliveryFloor time.Duration

	// sessionMinter is the C2 SessionMinter (daemon-injected). Nil = no
	// minter: agent jobs with creating targets (kind new / unreserved
	// new_once) fail visibly at fire time instead of silently broadcasting.
	sessionMinter SessionMinter

	// RunNow tracking
	runNowCtx    context.Context
	runNowCancel context.CancelFunc
	runNowWg     sync.WaitGroup

	// Per-execution cancel registry keyed by handle (job id). Never use
	// runNowCancel for per-job cancel — that is scheduler-global.
	execMu     sync.Mutex
	executions map[string]*executionHandle

	// Crash safety (claim-before-deliver + missed-tick coalescing).
	claims             *claimStore
	coalesceMissed     bool // default true: coalesce missed ticks to MAX per job
	claimRetentionDays int  // prune claims older than this many days on startup
}

// Option is a functional option for configuring the Scheduler.
type Option func(*Scheduler) error

// WithDataDir sets the data directory for job persistence.
func WithDataDir(dir string) Option {
	return func(s *Scheduler) error {
		s.dataDir = dir
		return nil
	}
}

// WithLogger sets the logger for the scheduler.
func WithLogger(logger *slog.Logger) Option {
	return func(s *Scheduler) error {
		s.logger = logger
		return nil
	}
}

// WithJobDependencies sets the job dependencies for extended job types
// (optimization, security, learning).
func WithJobDependencies(deps *JobDependencies) Option {
	return func(s *Scheduler) error {
		s.jobDeps = deps
		return nil
	}
}

// WithNotificationEmitter sets the notification emitter for sending
// job completion events to HTTP clients.
func WithNotificationEmitter(emitter NotificationEmitter) Option {
	return func(s *Scheduler) error {
		s.notifEmitter = emitter
		return nil
	}
}

// WithDeliveryFloor overrides the C4 delivery floor for this scheduler
// instance (test-injection seam). d <= 0 leaves the [scheduler]
// delivery_floor_seconds knob / DefaultDeliveryFloorSeconds resolution in
// charge. Shape mirrors WithNotificationEmitter (nil-guard semantics:
// zero-value means default).
func WithDeliveryFloor(d time.Duration) Option {
	return func(s *Scheduler) error {
		s.deliveryFloor = d
		return nil
	}
}

// WithCoalesceMissed controls missed-tick coalescing ([scheduler]
// coalesce_missed). Default true: after downtime, only the latest due tick
// per job is delivered once, with missed_count metadata. Set false to restore
// the accumulate-each behavior (one delivery per missed tick).
func WithCoalesceMissed(enabled bool) Option {
	return func(s *Scheduler) error {
		s.coalesceMissed = enabled
		return nil
	}
}

// WithClaimRetentionDays sets the claimed-tick retention window
// ([scheduler] claim_retention_days). Claims older than this are pruned on
// startup. Non-positive values fall back to DefaultClaimRetentionDays (7).
func WithClaimRetentionDays(days int) Option {
	return func(s *Scheduler) error {
		if days <= 0 {
			s.claimRetentionDays = DefaultClaimRetentionDays
			return nil
		}
		s.claimRetentionDays = days
		return nil
	}
}

// NewScheduler creates a new Scheduler instance.
func NewScheduler(cfg config.SchedulerConfig, msgBus *bus.MessageBus, opts ...Option) (*Scheduler, error) {
	// Parse timezone
	loc := time.UTC
	if cfg.Timezone != "" {
		var err error
		loc, err = time.LoadLocation(cfg.Timezone)
		if err != nil {
			return nil, fmt.Errorf("invalid timezone %q: %w", cfg.Timezone, err)
		}
	}

	s := &Scheduler{
		bus:         msgBus,
		logger:      slog.Default(),
		cfg:         cfg,
		jobs:        make(map[string]Job),
		entryIDs:    make(map[string]cron.EntryID),
		runningJobs: make(map[string]bool),
		location:    loc,
		executions:  make(map[string]*executionHandle),

		// Crash-safety defaults; options applied below may override.
		coalesceMissed:     true,
		claimRetentionDays: DefaultClaimRetentionDays,
	}

	// Apply options
	for _, opt := range opts {
		if err := opt(s); err != nil {
			return nil, err
		}
	}

	// Create store
	store, err := NewStore(s.dataDir)
	if err != nil {
		return nil, fmt.Errorf("failed to create store: %w", err)
	}
	s.store = store

	// Open the claimed-ticks store next to the jobs database (both live in
	// the scheduler data dir; store.FilePath() is scheduler_jobs.db).
	claimDBPath := filepath.Join(filepath.Dir(store.FilePath()), claimDBFileName)
	claims, err := newClaimStore(claimDBPath)
	if err != nil {
		return nil, fmt.Errorf("failed to create claim store: %w", err)
	}
	s.claims = claims

	// Create cron scheduler with options
	cronOpts := []cron.Option{
		cron.WithLocation(loc),
		cron.WithSeconds(), // Enable 6-field cron expressions
		cron.WithParser(cron.NewParser(
			cron.SecondOptional | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor,
		)),
		cron.WithChain(
			cron.Recover(cron.DefaultLogger),
			cron.SkipIfStillRunning(cron.DefaultLogger),
		),
	}
	s.cron = cron.New(cronOpts...)

	return s, nil
}

// Name implements registry.Component.
func (s *Scheduler) Name() string {
	return "scheduler"
}

// Running implements registry.Component.
func (s *Scheduler) Running() bool {
	return s.running.Load()
}

// Start starts the scheduler and loads persisted jobs.
func (s *Scheduler) Start(ctx context.Context) error {
	if s.running.Load() {
		return fmt.Errorf("scheduler already running")
	}

	s.logger.Info("scheduler: starting", "timezone", s.location.String())

	// Create shutdown-aware context for RunNow jobs. Derive from the
	// caller-provided ctx so that RunNow jobs are cancelled when the
	// parent context (e.g. daemon shutdown) is cancelled, rather than
	// running detached (S6-17).
	s.mu.Lock()
	s.runNowCtx, s.runNowCancel = context.WithCancel(ctx)
	s.mu.Unlock()

	// Load persisted jobs
	if err := s.loadPersistedJobs(); err != nil {
		s.logger.Warn("scheduler: failed to load persisted jobs", "error", err)
	}

	// Recover deliveries left pending/in_flight by a previous run. Scans
	// receipt rows (not ticks — a claimed tick never re-fires) and
	// re-delivers the same MessageID, idempotent via turn_id dedupe.
	//
	// The claimed-tick sweep runs FIRST (bughunt 2026-11-10 B2): a crash
	// between ClaimTick and the first receipt write left a claim row with
	// NO receipt — invisible to the receipt scan and skipped by
	// ProcessMissedTicks. This re-delivers it at-least-once; a tick that
	// does have a receipt stays with the scan below (dedupe by MessageID).
	if err := s.recoverClaimedTicksWithoutReceipt(); err != nil {
		s.logger.Warn("scheduler: claimed-tick recovery failed", "error", err)
	}
	if err := s.recoverInFlightDeliveries(); err != nil {
		s.logger.Warn("scheduler: in-flight delivery recovery failed", "error", err)
	}

	// One-shot (TimingAt) boot recovery: overdue-within-window one-shots
	// fire now ("run at T" = run as soon as possible after T); past-window
	// ones are marked failed (never ran) and stay re-runnable via RunNow.
	// Runs BEFORE cron.Start so a due-again-in-the-future entry is not
	// double-registered against the sweep's re-registration.
	s.sweepOneShotsAtBoot()

	// Boot-time job-spill sweep (spill-cap fix): delete crash-orphaned
	// spill files older than the result-lane horizon. Boot-only, never
	// per-run — a sweep error logs and moves on like the recovery passes
	// above.
	s.sweepAgedJobSpillsAtBoot()

	// Start cron scheduler
	s.cron.Start()
	s.running.Store(true)

	// Crash safety: prune expired claims, then catch up missed ticks since
	// the last wake. Coalescing (default) delivers only the latest due tick
	// per job with missed_count metadata; claim-before-deliver guarantees no
	// duplicate delivery against ticks already claimed pre-crash.
	s.pruneExpiredClaims()
	if _, err := s.ProcessMissedTicks(time.Now().UTC()); err != nil {
		s.logger.Warn("scheduler: missed-tick catch-up failed", "error", err)
	}

	// Publish startup event
	if s.bus != nil {
		msg, _ := models.NewBusMessage(models.MessageTypeEvent, "scheduler", map[string]any{
			SchedulerKeyEvent: "started",
			"jobs":            len(s.jobs),
			"timezone":        s.location.String(),
		})
		s.bus.PublishExternalOnly("scheduler.started", msg)
	}

	s.logger.Info("scheduler: started", "jobs", len(s.jobs))
	return nil
}

// Stop gracefully stops the scheduler.
func (s *Scheduler) Stop(ctx context.Context) error {
	if !s.running.Load() {
		return nil
	}

	s.logger.Info("scheduler: stopping")

	// Stop accepting new jobs. Acquire the scheduler lock while flipping
	// the running flag and capturing the WaitGroup/cancel so that a
	// concurrent RunNow cannot observe running=true, then add to the
	// WaitGroup after we've already called Wait() below.
	s.mu.Lock()
	s.running.Store(false)
	runNowCancel := s.runNowCancel
	s.mu.Unlock()

	// Cancel in-flight RunNow jobs and wait for them
	if runNowCancel != nil {
		runNowCancel()
	}
	s.runNowWg.Wait()

	// Stop cron scheduler and wait for running jobs
	cronCtx := s.cron.Stop()

	// Wait for running jobs with timeout (no extra goroutine needed).
	select {
	case <-cronCtx.Done():
		s.logger.Debug("scheduler: all jobs completed")
	case <-ctx.Done():
		s.logger.Warn("scheduler: shutdown timeout, some jobs may not have completed")
	}

	// Close the claim store after all jobs have drained.
	if s.claims != nil {
		if err := s.claims.close(); err != nil {
			s.logger.Warn("scheduler: failed to close claim store", "error", err)
		}
	}

	// Publish shutdown event
	if s.bus != nil {
		msg, _ := models.NewBusMessage(models.MessageTypeEvent, "scheduler", map[string]any{
			SchedulerKeyEvent: "stopped",
		})
		s.bus.PublishExternalOnly("scheduler.stopped", msg)
	}

	s.logger.Info("scheduler: stopped")
	return nil
}

// Schedule adds a job to the scheduler.
func (s *Scheduler) Schedule(job Job) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	jobID := job.ID()

	// Check if job already exists
	if _, exists := s.jobs[jobID]; exists {
		return "", fmt.Errorf("job already exists: %s", jobID)
	}

	cfg := job.Config()

	// A timing-carrying job has no raw cron schedule string, so skip the
	// expression parse and register from the semantic Timing spec instead.
	if cfg.Timing == nil {
		schedule := job.Schedule()
		if _, err := s.parseSchedule(schedule); err != nil {
			return "", fmt.Errorf("invalid schedule expression: %w", err)
		}
	}

	// Add to cron (via the Timing spec when present, else the raw schedule).
	entryID, err := s.registerJobEntry(job)
	if err != nil {
		return "", fmt.Errorf("failed to add job to cron: %w", err)
	}

	// Store job
	s.jobs[jobID] = job
	s.entryIDs[jobID] = entryID

	// Persist job config
	if cfg.CreatedAt.IsZero() {
		cfg.CreatedAt = time.Now().UTC()
	}
	if err := s.store.Add(cfg); err != nil {
		s.logger.Warn("scheduler: failed to persist job", "job_id", jobID, "error", err)
	}

	s.logger.Info("scheduler: job scheduled",
		"job_id", jobID,
		"name", job.Name(),
		"schedule", cfg.Schedule,
	)

	return jobID, nil
}

// ScheduleConfig creates and schedules a job from a JobConfig.
func (s *Scheduler) ScheduleConfig(cfg JobConfig) (string, error) {
	// Validate config
	if err := ValidateJobConfig(cfg); err != nil {
		return "", err
	}

	// Create job using deps if available (needed for extended job types)
	job, err := s.createJob(cfg)
	if err != nil {
		return "", err
	}

	jobID, err := s.Schedule(job)
	if err != nil {
		return "", err
	}

	// D9 (leaf 01-delivery-targets/02): a new_once target reserves its
	// session AT CREATE when a minter is bound, so the GUI can link the
	// "Pending creation" conversation before the first fire. Store I/O
	// happens outside s.mu (Schedule already released it; mutexio rule).
	// Best-effort: a mint failure leaves the job scheduled for the lazy
	// fire-time mint (resolveTargetSession's new_once branch) — never fails
	// the create.
	if persisted, ok := s.store.Get(jobID); ok && persisted.Target != nil &&
		persisted.Target.Kind == TargetKindNewOnce && persisted.Target.SessionID == "" &&
		s.sessionMinter != nil {
		sid, mintErr := s.sessionMinter.MintSession(context.Background(), MintOptions{
			Cwd:    persisted.Target.WorkspaceCwd,
			Preset: persisted.Target.AgentPreset,
			Title:  persisted.Name,
			Origin: "daemon",
		})
		if mintErr != nil {
			s.logger.Warn("scheduler: new_once create-time reservation failed; deferring mint to first fire",
				"job_id", jobID, "error", mintErr)
		} else {
			tgtCopy := *persisted.Target
			tgtCopy.SessionID = sid
			persisted.Target = &tgtCopy
			if uerr := s.store.UpdateBookkeeping(persisted); uerr != nil {
				s.logger.Warn("scheduler: failed to persist new_once create-time reservation",
					"job_id", jobID, "session_id", sid, "error", uerr)
			}
			// Reflect the reservation on the live job's in-memory config so
			// the first fire reuses it without another mint (clone, never
			// mutate the pointer shared with the store row).
			s.mu.RLock()
			live, lok := s.jobs[jobID]
			s.mu.RUnlock()
			if aj, aok := live.(*AgentJob); lok && aok {
				cfgCopy := aj.config
				cfgCopy.Target = &tgtCopy
				aj.config = cfgCopy
			}
		}
	}

	return jobID, nil
}

// SetSessionMinter wires the C2 SessionMinter (daemon-side adapter over
// services.SessionService). Nil-guarded per the repo typed-nil rule: a nil
// minter leaves creating targets failing visibly at fire time rather than
// degrading to the legacy broadcast path. Jobs created after this call pick
// the minter up through createJob's back-reference.
func (s *Scheduler) SetSessionMinter(m SessionMinter) {
	if m == nil {
		return
	}
	s.mu.Lock()
	s.sessionMinter = m
	// Refresh already-registered agent jobs (e.g. persisted jobs loaded at
	// Start before the daemon wired the minter).
	for _, job := range s.jobs {
		if aj, ok := job.(*AgentJob); ok {
			aj.minter = m
		}
	}
	s.mu.Unlock()
}

// Unschedule removes a job from the scheduler.
func (s *Scheduler) Unschedule(jobID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	entryID, ok := s.entryIDs[jobID]
	if !ok {
		return fmt.Errorf("job not found: %s", jobID)
	}

	// Remove from cron
	s.cron.Remove(entryID)

	// Remove from maps
	delete(s.jobs, jobID)
	delete(s.entryIDs, jobID)
	delete(s.runningJobs, jobID)

	// Remove from persistence
	if err := s.store.Remove(jobID); err != nil {
		s.logger.Warn("scheduler: failed to remove job from store", "job_id", jobID, "error", err)
	}

	s.logger.Info("scheduler: job unscheduled", "job_id", jobID)
	return nil
}

// effectiveFloor resolves the C4 delivery floor for one job config:
// per-job FloorSeconds (master A1 R3) > the WithDeliveryFloor injection
// seam (tests) > the [scheduler] delivery_floor_seconds knob (R15) >
// DefaultDeliveryFloorSeconds. The result is clamped to at least 1s — a
// sub-second floor would let fast re-runs through the stamp race. Mirrors
// the EffectiveOneShotWindow posture in internal/config.
func (s *Scheduler) effectiveFloor(cfg JobConfig) time.Duration {
	if cfg.FloorSeconds > 0 {
		return time.Duration(cfg.FloorSeconds) * time.Second
	}
	var d time.Duration
	switch {
	case s.deliveryFloor > 0:
		d = s.deliveryFloor
	case s.cfg.DeliveryFloorSeconds > 0:
		d = time.Duration(s.cfg.DeliveryFloorSeconds) * time.Second
	default:
		d = DefaultDeliveryFloorSeconds * time.Second
	}
	if d < time.Second {
		d = time.Second
	}
	return d
}

// floorActive reports whether cfg carries an unexpired C4 floor deadline.
func floorActive(cfg JobConfig, now time.Time) bool {
	return cfg.FloorEndsAt != nil && now.Before(*cfg.FloorEndsAt)
}

// floorBlocked is the single predicate for the C4 floor: TRUE only for
// target-kind agent jobs (kind set) whose FloorEndsAt is still in the
// future. Nil-Target jobs, non-agent types, and shell/reminder jobs are
// never blocked (D2 byte-identity). Returns the deadline when blocked.
func (s *Scheduler) floorBlocked(cfg JobConfig) (time.Time, bool) {
	if cfg.Type != JobTypeAgent || cfg.Target == nil || cfg.Target.Kind == "" {
		return time.Time{}, false
	}
	if floorActive(cfg, time.Now().UTC()) {
		return *cfg.FloorEndsAt, true
	}
	return time.Time{}, false
}

// publishFloorBlocked surfaces a floor refusal/skip on the notification
// seam (Type floor_blocked; the struct shape is frozen — detail rides
// Message). The emitter is optional: nil-guard before every Publish, per
// the leaf contract. Store I/O never happens here (mutexio rule).
func (s *Scheduler) publishFloorBlocked(jobID string, endsAt time.Time, floor time.Duration) {
	if s.notifEmitter == nil {
		return
	}
	s.notifEmitter.Publish(&NotificationEvent{
		ID:        generateUUID(),
		Timestamp: time.Now().Format(time.RFC3339),
		Type:      floorBlockedNotificationType,
		Title:     "Job delivery blocked",
		Message: fmt.Sprintf("Job %s is inside its %ds delivery floor until %s",
			jobID, int(floor.Seconds()), endsAt.Format(time.RFC3339)),
	})
}

// stampDeliveryFloor writes the C4 floor deadline for one freshly-accepted
// delivery: FloorEndsAt = now + effectiveFloor on the FRESH store row (so
// an Execute-time new_once reservation is not clobbered). Only target-kind
// agent jobs are stamped; anything else is a no-op. The store is the
// authoritative floor state (durable, cross-restart, and the same row
// UpdateJob edits), which both refusal readers consult. Best-effort
// persistence: a store error logs a Warn and never fails the
// already-delivered turn. Runs unlocked (executeJob bookkeeping).
func (s *Scheduler) stampDeliveryFloor(jobID string) {
	cfg, ok := s.store.Get(jobID)
	if !ok || cfg.Type != JobTypeAgent || cfg.Target == nil || cfg.Target.Kind == "" {
		return
	}
	floor := s.effectiveFloor(cfg)
	ends := time.Now().UTC().Add(floor)
	cfg.FloorEndsAt = &ends
	if err := s.store.UpdateBookkeeping(cfg); err != nil {
		s.logger.Warn("scheduler: failed to persist delivery floor",
			"job_id", jobID, "floor_ends_at", ends, "error", err)
	}
}

// RunNow triggers immediate execution of a job.
func (s *Scheduler) RunNow(jobID string) error {
	// Quick check without lock to avoid contention in the common case.
	if !s.running.Load() {
		return fmt.Errorf("scheduler not running")
	}

	s.mu.Lock()
	// Re-check running under the lock to defend against a race where
	// Stop() ran between the atomic check above and acquiring the lock.
	// Without this, runNowWg.Add could happen after Stop's runNowWg.Wait
	// returns, leaking a goroutine past shutdown.
	if !s.running.Load() {
		s.mu.Unlock()
		return fmt.Errorf("scheduler not running")
	}
	job, ok := s.jobs[jobID]
	if !ok {
		s.mu.Unlock()
		return fmt.Errorf("job not found: %s", jobID)
	}
	if s.runningJobs[jobID] {
		s.mu.Unlock()
		return fmt.Errorf("job already running: %s", jobID)
	}
	jobCfg := job.Config()
	isOneShotJob := jobCfg.Timing != nil && IsOneShotKind(jobCfg.Timing.Kind)
	s.mu.Unlock()

	// Store I/O happens OUTSIDE s.mu (mutexio rule: never hold the lock
	// across file I/O — mirrors the markOneShotFailed pattern).
	cfg, ok := s.store.Get(jobID)
	// C4 delivery floor: refuse a manual re-run while the job is inside its
	// floor (durable cross-restart backstop to the overlap guard above).
	// The FRESH store row is authoritative — stampDeliveryFloor writes it
	// after every accepted delivery and UpdateJob can rewrite it. Error
	// text is pinned: contains "delivery floor active" (the HTTP run route
	// maps that substring to 409) + the earliest-retry instant. The
	// refusal precedes any dispatch, so a blocked run-now mints nothing.
	fenceCfg := jobCfg
	if ok {
		fenceCfg = cfg
	}
	if endsAt, blocked := s.floorBlocked(fenceCfg); blocked {
		s.publishFloorBlocked(jobID, endsAt, s.effectiveFloor(fenceCfg))
		s.logger.Warn("scheduler: run-now refused, delivery floor active",
			"job_id", jobID, "floor_ends_at", endsAt)
		return fmt.Errorf("delivery floor active for job %s until %s",
			jobID, endsAt.Format(time.RFC3339))
	}
	if ok && cfg.OneShotFailed {
		// A failed (never-ran) one-shot is re-runnable here: clear the failed
		// posture before dispatch so the row no longer reads as "never ran".
		// LastRunAt/LastError are refreshed by executeJob's UpdateLastRun.
		cfg.OneShotFailed = false
		if err := s.store.UpdateBookkeeping(cfg); err != nil {
			s.logger.Warn("scheduler: failed to clear one-shot failed state",
				"job_id", jobID, "error", err)
		}
	}
	if isOneShotJob && ok {
		// S5: a manual RunNow on a TimingAt one-shot delivers the occurrence
		// the row describes, so stamp OneShotFiredAt=now BEFORE dispatch —
		// otherwise the boot sweep would see a fresh unclaimed overdue row
		// after a restart and re-fire it. The stamp uses the same
		// best-effort posture as fireOneShotOnce. Repeated manual RunNow
		// stays possible: RunNow does not consult the stamp.
		cfg.OneShotFailed = false
		now := time.Now().UTC()
		cfg.OneShotFiredAt = &now
		if err := s.store.UpdateBookkeeping(cfg); err != nil {
			s.logger.Warn("scheduler: failed to stamp one-shot fired-at for run-now",
				"job_id", jobID, "error", err)
		}
	}

	// Re-acquire the lock only for the in-memory dispatch bookkeeping.
	s.mu.Lock()
	// Re-check running under the lock: Stop() may have run while we were
	// doing unlocked store I/O above. Without this, runNowWg.Add could
	// happen after Stop's runNowWg.Wait() returns, leaking a goroutine past
	// shutdown. The re-fetch of the job also defends against an Unschedule
	// in the same window.
	job, ok = s.jobs[jobID]
	if !ok || !s.running.Load() {
		s.mu.Unlock()
		return fmt.Errorf("scheduler not running or job gone: %s", jobID)
	}
	if s.runningJobs[jobID] {
		s.mu.Unlock()
		return fmt.Errorf("job already running: %s", jobID)
	}
	s.runningJobs[jobID] = true
	// Add to the WaitGroup under the lock so that a concurrent Stop()
	// cannot return from runNowWg.Wait() before this Add is observed.
	s.runNowWg.Add(1)
	runNowCtx := s.runNowCtx
	s.mu.Unlock()

	// Run job in goroutine with shutdown-aware context. A panic here would
	// kill the whole daemon AFTER the tick was claimed — the recovery sweep
	// would never see a receipt and the occurrence is lost or re-delivered
	// into a fresh daemon boot. cron.Recover only covers cron-fired jobs;
	// RunNow's goroutine is outside that wrapper (bughunt 2026-11-12 F5).
	go func() {
		defer s.runNowWg.Done()
		defer func() {
			if rec := recover(); rec != nil {
				s.logger.Error("scheduler: panic in manually-triggered job recovered",
					"job_id", jobID,
					"panic", rec,
					"stack", string(debug.Stack()),
				)
				if s.bus != nil {
					msg, _ := models.NewBusMessage(models.MessageTypeEvent, "scheduler."+jobID, map[string]any{
						SchedulerKeyEvent: "job_panic_recovered",
						SchedulerKeyJobID: jobID,
						"panic":           fmt.Sprintf("%v", rec),
					})
					s.bus.PublishExternalOnly("scheduler.job.completed", msg)
				}
			}
		}()
		ctx, cancel := context.WithTimeout(runNowCtx, 30*time.Minute)
		defer cancel()

		s.executeJob(ctx, job, ExecutionOptions{})
	}()

	s.logger.Info("scheduler: job triggered manually", "job_id", jobID)
	return nil
}

// ListJobs returns information about all scheduled jobs.
func (s *Scheduler) ListJobs() []JobInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()

	infos := make([]JobInfo, 0, len(s.jobs))
	for jobID, job := range s.jobs {
		info := JobInfo{
			ID:        jobID,
			Name:      job.Name(),
			Type:      job.Type(),
			Schedule:  job.Schedule(),
			Enabled:   true,
			IsRunning: s.runningJobs[jobID],
		}

		// Get next run time from cron
		if entryID, ok := s.entryIDs[jobID]; ok {
			entry := s.cron.Entry(entryID)
			if !entry.Next.IsZero() {
				next := entry.Next
				info.NextRun = &next
			}
		}

		// Get last run info from store
		if cfg, ok := s.store.Get(jobID); ok {
			info.LastRun = cfg.LastRunAt
			info.LastError = cfg.LastError
			info.RunCount = cfg.RunCount
			info.Enabled = cfg.Enabled
		}

		infos = append(infos, info)
	}

	return infos
}

// GetJob returns information about a specific job.
func (s *Scheduler) GetJob(jobID string) (JobInfo, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	job, ok := s.jobs[jobID]
	if !ok {
		return JobInfo{}, false
	}

	info := JobInfo{
		ID:        jobID,
		Name:      job.Name(),
		Type:      job.Type(),
		Schedule:  job.Schedule(),
		Enabled:   true,
		IsRunning: s.runningJobs[jobID],
	}

	if entryID, ok := s.entryIDs[jobID]; ok {
		entry := s.cron.Entry(entryID)
		if !entry.Next.IsZero() {
			next := entry.Next
			info.NextRun = &next
		}
	}

	if cfg, ok := s.store.Get(jobID); ok {
		info.LastRun = cfg.LastRunAt
		info.LastError = cfg.LastError
		info.RunCount = cfg.RunCount
		info.Enabled = cfg.Enabled
	}

	return info, true
}

// PauseJob pauses a job (removes from cron but keeps in store).
func (s *Scheduler) PauseJob(jobID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	entryID, ok := s.entryIDs[jobID]
	if !ok {
		return fmt.Errorf("job not found: %s", jobID)
	}

	// Remove from cron
	s.cron.Remove(entryID)
	delete(s.entryIDs, jobID)

	// Update store
	if err := s.store.SetEnabled(jobID, false); err != nil {
		return fmt.Errorf("failed to update job status: %w", err)
	}

	s.logger.Info("scheduler: job paused", "job_id", jobID)
	return nil
}

// ResumeJob resumes a paused job.
func (s *Scheduler) ResumeJob(jobID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	job, ok := s.jobs[jobID]
	if !ok {
		return fmt.Errorf("job not found: %s", jobID)
	}

	// Check if already scheduled
	if _, scheduled := s.entryIDs[jobID]; scheduled {
		return fmt.Errorf("job already running: %s", jobID)
	}

	// Add back to cron (via Timing spec when present, else the raw schedule)
	entryID, err := s.registerJobEntry(job)
	if err != nil {
		return fmt.Errorf("failed to add job to cron: %w", err)
	}

	s.entryIDs[jobID] = entryID

	// Update store
	if err := s.store.SetEnabled(jobID, true); err != nil {
		return fmt.Errorf("failed to update job status: %w", err)
	}

	s.logger.Info("scheduler: job resumed", "job_id", jobID)
	return nil
}

// JobCount returns the number of scheduled jobs.
func (s *Scheduler) JobCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.jobs)
}

// registerJobEntry adds a job to the cron engine. When the job config carries
// a semantic Timing spec, registration goes through RegisterTimingVia so the
// DST-aware engine location and one-shot handling apply (and a persisted
// Timing re-registers on restart); otherwise it falls back to the raw cron
// schedule string.
func (s *Scheduler) registerJobEntry(job Job) (cron.EntryID, error) {
	cfg := job.Config()
	if cfg.Timing != nil {
		return s.RegisterTimingVia(cfg, job)
	}
	return s.cron.AddFunc(cfg.Schedule, s.wrapJob(job))
}

// wrapJob creates a function wrapper for the job that handles execution tracking.
func (s *Scheduler) wrapJob(job Job) func() {
	return func() {
		// Snapshot the fire time as the tick for claim-before-deliver.
		// robfig/cron does not pass the scheduled tick to jobs, and
		// reading entry.Prev from here would race the cron loop; the
		// wall-clock fire time serves as the tick identity.
		fireTick := time.Now().UTC()

		// Snapshot runNowCtx under lock to avoid racing with Start/Stop.
		s.mu.RLock()
		baseCtx := s.runNowCtx
		s.mu.RUnlock()
		if baseCtx == nil {
			baseCtx = context.Background()
		}
		ctx, cancel := context.WithTimeout(baseCtx, 30*time.Minute)
		defer cancel()

		s.executeJob(ctx, job, ExecutionOptions{Tick: fireTick})
	}
}

// executeJob runs the job and tracks execution state.
//
// Claim-before-deliver: the tick is claimed atomically in the claim store
// BEFORE dispatch. If the tick is already claimed (e.g. a previous daemon
// instance claimed it and crashed before/after completion), delivery is
// skipped so work is never duplicated. On claim-store errors the job is
// skipped (fail closed: no duplicate delivery).
func (s *Scheduler) executeJob(ctx context.Context, job Job, opts ExecutionOptions) {
	jobID := job.ID()

	// C4 timed-path fence: a due fire of a target-kind agent job inside its
	// delivery floor is skipped — no Execute, so no mint, no receipt, no
	// chat.request. The skip sits BEFORE the claim so the tick stays
	// unclaimed and catch-up can re-offer it once the floor lapses (the
	// existing missed-tick posture). Only target-kind agent configs are
	// ever considered and nothing else about this lane changes, keeping
	// the legacy path byte-identical (D2). RunNow refuses at its own
	// entry; re-checking here also fences the timing/missed dispatch
	// lanes. The in-memory config is read under s.mu (mutexio-clean), and
	// for target-kind jobs the FRESH store row takes precedence — it is
	// authoritative (stampDeliveryFloor / UpdateJob write it).
	s.mu.RLock()
	fenceCfg := job.Config()
	s.mu.RUnlock()
	if fenceCfg.Type == JobTypeAgent && fenceCfg.Target != nil && fenceCfg.Target.Kind != "" {
		if stored, ok := s.store.Get(jobID); ok {
			fenceCfg = stored
		}
	}
	if endsAt, blocked := s.floorBlocked(fenceCfg); blocked {
		floor := s.effectiveFloor(fenceCfg)
		s.publishFloorBlocked(jobID, endsAt, floor)
		s.logger.Warn("scheduler: due fire skipped, delivery floor active",
			"job_id", jobID,
			"tick", opts.Tick,
			"floor_ends_at", endsAt,
		)
		return
	}

	// Determine the tick to claim. Callers on the scheduled path supply the
	// fire tick; manual RunNow leaves it zero and falls back to the start
	// time (nanosecond-unique, so claims never collide).
	tick := opts.Tick
	explicitTick := !tick.IsZero()
	if tick.IsZero() {
		tick = time.Now().UTC()
	}

	claimed := opts.PreClaimed
	if !claimed {
		var claimErr error
		claimed, claimErr = s.ClaimTick(jobID, tick)
		if claimErr != nil {
			s.logger.Warn("scheduler: failed to claim tick, skipping delivery",
				"job_id", jobID,
				"tick", tick,
				"error", claimErr,
			)
			return
		}
	}
	if !claimed {
		s.logger.Info("scheduler: tick already claimed, skipping duplicate delivery",
			"job_id", jobID,
			"tick", tick,
		)
		return
	}

	// Pass the claimed tick to the job so receipt-writing executions
	// (AgentJob.Execute) stamp OccurrenceAt with THIS tick instead of a
	// fresh time.Now(). The claim INSERT and the stamp are milliseconds
	// apart; hasReceiptForTick matches claims to receipts at ms precision,
	// so a drifting stamp reads as "no receipt for this claim" and the
	// claimed-tick recovery sweep re-delivers an occurrence that already
	// has receipts, with a fresh (dedupe-proof) turn id.
	ctx = context.WithValue(ctx, claimedTickKey{}, tick)

	// Per-execution cancel handle: derived from THIS run's context, never
	// from the scheduler-global runNowCancel. CancelJob looks up the handle
	// by job id, calls cancel(), and escalates to a group kill. Registered
	// only while this execution is in flight and removed on terminal.
	execCtx, execCancel := context.WithCancel(ctx)
	handle := &executionHandle{cancel: execCancel, started: time.Now().UTC(), done: make(chan struct{})}
	s.execMu.Lock()
	s.executions[jobID] = handle
	s.execMu.Unlock()
	ctx = context.WithValue(execCtx, executionHandleKey{}, handle)

	defer func() {
		execCancel()
		s.execMu.Lock()
		// Only delete our own handle: a newer run of the same job id must
		// not be removed by an older run's terminal defer.
		if s.executions[jobID] == handle {
			delete(s.executions, jobID)
		}
		s.execMu.Unlock()
		close(handle.done)
	}()

	// Mark as running
	s.mu.Lock()
	s.runningJobs[jobID] = true
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.runningJobs, jobID)
		s.mu.Unlock()
	}()

	startTime := time.Now()

	// Publish job start event
	if s.bus != nil {
		startPayload := map[string]any{
			SchedulerKeyEvent: "job_started",
			SchedulerKeyJobID: jobID,
			"name":            job.Name(),
			"type":            job.Type(),
		}
		if opts.MissedCount > 0 {
			startPayload[SchedulerKeyMissedCount] = opts.MissedCount
		}
		msg, _ := models.NewBusMessage(models.MessageTypeEvent, "scheduler."+jobID, startPayload)
		s.bus.PublishExternalOnly("scheduler.job.started", msg)
	}

	// Execute job
	err := job.Execute(ctx)
	duration := time.Since(startTime)

	// Update store with run result
	if storeErr := s.store.UpdateLastRun(jobID, startTime, err); storeErr != nil {
		s.logger.Warn("scheduler: failed to update job run status",
			"job_id", jobID,
			"error", storeErr,
		)
	}

	// C4 stamp-on-accept: every ACCEPTED-SUCCESSFUL delivery of a
	// target-kind agent job starts the next floor window. Read the FRESH
	// store row (Execute's new_once reservation may have written
	// Target.SessionID mid-run), stamp FloorEndsAt = now + effective floor,
	// and mirror it onto the live in-memory job config so same-process
	// RunNow refusals read it without a store round-trip. A FAILED Execute
	// never stamps (master A1): retries stay unblocked. Best-effort: a
	// store hiccup must not fail a delivered turn; the overlap guard still
	// covers same-process fast re-runs. Legacy nil-Target jobs are never
	// stamped (D2).
	if err == nil {
		s.stampDeliveryFloor(jobID)
	}

	// Publish completion event
	if s.bus != nil {
		result := map[string]any{
			SchedulerKeyEvent:   "job_completed",
			SchedulerKeyJobID:   jobID,
			"name":              job.Name(),
			"type":              job.Type(),
			"duration":          duration.String(),
			SchedulerKeySuccess: err == nil,
		}
		if opts.MissedCount > 0 {
			result[SchedulerKeyMissedCount] = opts.MissedCount
		}
		if err != nil {
			result["error"] = err.Error()
		}

		msg, _ := models.NewBusMessage(models.MessageTypeEvent, "scheduler."+jobID, result)
		s.bus.PublishExternalOnly("scheduler.job.completed", msg)
	}

	// Rewake: on successful completion, publish hook.async_rewake so armed
	// agent loops drain at their next iteration boundary. Failures do not
	// rewake — let the error path schedule a retry.
	if err == nil {
		// M-5 (audit scheduler F5): advance the last-wake watermark ONLY
		// after a successful delivery (Q4 default). Advancing before
		// Execute silently removed failed/crash-interrupted ticks from
		// the post-crash catch-up window (ProcessMissedTicks scans from
		// lastWake). AgentJob.Execute records the pending/in_flight
		// receipt before publishing, so an err==nil return here always
		// has a receipt persisted at least in_flight. Manual RunNow
		// (zero tick) never moves the watermark.
		if explicitTick {
			if wakeErr := s.advanceLastWake(tick); wakeErr != nil {
				s.logger.Warn("scheduler: failed to advance last wake",
					"job_id", jobID, "error", wakeErr)
			}
		}
		s.publishRewake(jobID, job.Name())
	}

	// Notify HTTP clients on successful job completion
	if s.notifEmitter != nil && err == nil {
		s.notifEmitter.Publish(&NotificationEvent{
			ID:        generateUUID(),
			Timestamp: time.Now().Format(time.RFC3339),
			Type:      "job_completed",
			Title:     "Job completed",
			Message:   fmt.Sprintf("Job %s completed", jobID),
		})
	}

	if err != nil {
		s.logger.Error("scheduler: job failed",
			"job_id", jobID,
			"name", job.Name(),
			"duration", duration,
			"error", err,
		)
	} else {
		s.logger.Debug("scheduler: job completed",
			"job_id", jobID,
			"name", job.Name(),
			"duration", duration,
		)
	}
}

// loadPersistedJobs loads jobs from the persistent store.
func (s *Scheduler) loadPersistedJobs() error {
	jobs, err := s.store.Load()
	if err != nil {
		return err
	}

	if len(jobs) == 0 {
		return nil
	}

	s.logger.Debug("scheduler: loading persisted jobs", "count", len(jobs))

	for _, cfg := range jobs {
		if !cfg.Enabled {
			s.logger.Debug("scheduler: skipping disabled job", "job_id", cfg.ID)
			continue
		}

		// Skip interval jobs — they are ephemeral, re-registered by their
		// adapters (e.g. employeeSchedulerAdapter) at startup.
		if cfg.Type == JobTypeInterval {
			// Remove stale persisted config so it doesn't clutter the store
			if remErr := s.store.Remove(cfg.ID); remErr != nil {
				s.logger.Debug("scheduler: removed stale interval job config",
					"job_id", cfg.ID)
			}
			s.logger.Debug("scheduler: skipping transient interval job", "job_id", cfg.ID)
			continue
		}

		// A failed (never-ran) one-shot stays in the store for manual
		// re-run via RunNow but is NOT registered on cron: the row must
		// stop looking schedulable. It is still added to the jobs map so
		// RunNow can execute it and clear the failed state.
		if cfg.Timing != nil && IsOneShotKind(cfg.Timing.Kind) && cfg.OneShotFailed {
			job, err := s.createJob(cfg)
			if err != nil {
				s.logger.Warn("scheduler: failed to build failed one-shot job",
					"job_id", cfg.ID, "error", err)
				continue
			}
			s.jobs[cfg.ID] = job
			s.logger.Debug("scheduler: loaded failed one-shot (re-runnable via run-now, not cron-registered)",
				"job_id", cfg.ID)
			continue
		}

		job, err := s.createJob(cfg)
		if err != nil {
			// Auto-cleanup jobs that can't be built (stale types, missing
			// configs, etc.) so they don't keep causing warnings on restart.
			s.logger.Warn("scheduler: failed to create job from config, removing stale entry",
				"job_id", cfg.ID,
				"error", err,
			)
			if err2 := s.store.Remove(cfg.ID); err2 != nil {
				s.logger.Debug("scheduler: failed to remove stale job config",
					"job_id", cfg.ID,
					"error", err2,
				)
			}
			continue
		}

		// Add to cron (via Timing spec when present, else the raw schedule)
		entryID, err := s.registerJobEntry(job)
		if err != nil {
			s.logger.Warn("scheduler: failed to schedule job",
				"job_id", cfg.ID,
				"schedule", cfg.Schedule,
				"error", err,
			)
			continue
		}

		s.jobs[cfg.ID] = job
		s.entryIDs[cfg.ID] = entryID

		s.logger.Debug("scheduler: loaded job",
			"job_id", cfg.ID,
			"name", cfg.Name,
			"schedule", cfg.Schedule,
		)
	}

	return nil
}

// createJob creates a job from config, using JobDependencies if available.
// Agent jobs created here get a deliveryScheduler back-reference so Execute
// can persist delivery receipts around the chat.request publish. The
// back-reference is set on BOTH construction paths — the daemon always
// passes jobDeps, so wiring only the legacy path left live agent jobs
// receipt-less (05-schedule/02-delivery-inbox e2e gate caught this).
func (s *Scheduler) createJob(cfg JobConfig) (Job, error) {
	var job Job
	if s.jobDeps != nil {
		created, err := CreateJobWithDeps(cfg, s.jobDeps)
		if err != nil {
			return nil, err
		}
		job = created
	} else {
		created, err := CreateJob(cfg, s.bus)
		if err != nil {
			return nil, err
		}
		job = created
	}
	// Back-references are set on BOTH construction paths, mirroring the
	// deliveryScheduler wiring: the daemon normally passes jobDeps, but a
	// standalone scheduler must still record results for shell jobs.
	if aj, ok := job.(*AgentJob); ok {
		aj.deliveryScheduler = s
		aj.minter = s.sessionMinter
	}
	if sj, ok := job.(*ShellJob); ok {
		if sj.resultSink == nil {
			sj.resultSink = &resultStore{s: s.store}
		}
	}
	return job, nil
}

// parseSchedule validates and parses a schedule expression.
func (s *Scheduler) parseSchedule(spec string) (cron.Schedule, error) {
	parser := cron.NewParser(
		cron.SecondOptional | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor,
	)
	return parser.Parse(spec)
}

// ValidateSchedule checks if a schedule expression is valid.
func (s *Scheduler) ValidateSchedule(spec string) error {
	_, err := s.parseSchedule(spec)
	return err
}

// NextRun returns the next scheduled run time for a job.
func (s *Scheduler) NextRun(jobID string) (time.Time, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entryID, ok := s.entryIDs[jobID]
	if !ok {
		return time.Time{}, fmt.Errorf("job not found: %s", jobID)
	}

	entry := s.cron.Entry(entryID)
	return entry.Next, nil
}

// Location returns the scheduler's timezone location.
func (s *Scheduler) Location() *time.Location {
	return s.location
}

// Store returns the underlying persistence store.
func (s *Scheduler) Store() *Store {
	return s.store
}

// Bus returns the message bus.
func (s *Scheduler) Bus() *bus.MessageBus {
	return s.bus
}
