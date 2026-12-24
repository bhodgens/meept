package scheduler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/pkg/models"

	_ "modernc.org/sqlite" // sqlite driver registration
)

// Crash-safety design (loop-economics leaf 03):
//
// The scheduler wraps robfig/cron, whose tick loop is internal and not
// extensible with a wake/catch-up hook. Claim-before-deliver semantics are
// therefore implemented at the executeJob dispatch boundary:
//
//  1. Normal cron fires: wrapJob snapshots the wall-clock fire time as the
//     tick, and executeJob claims it atomically before delivery. A claim row
//     that survives a daemon crash marks the tick delivered — after restart,
//     the same tick is never re-dispatched.
//  2. Missed ticks: on wake (daemon startup or explicit ProcessMissedTicks),
//     due ticks since lastWake are enumerated per job. With coalesce_missed
//     enabled (default) only MAX(tick) is enqueued, once, with missed_count
//     metadata; disabled restores the accumulate-each behavior.
//
// SQLite driver: modernc.org/sqlite (pure Go), matching internal/queue,
// internal/session, internal/memory. The DSN uses the _pragma form that the
// driver actually honors (queue's _journal_mode query params are silently
// ignored by modernc; see modernc.org/sqlite applyQueryParams).

// DefaultClaimRetentionDays is the default retention for claimed ticks.
const DefaultClaimRetentionDays = 7

// claimDBFileName is the SQLite database holding claimed ticks, stored in the
// scheduler's data directory.
const claimDBFileName = "scheduler_claims.db"

// claimTickTimeFormat is a fixed-width RFC3339 variant (nanosecond precision)
// so tick_time TEXT values compare lexicographically in chronological order.
// RFC3339Nano drops trailing fractional zeros, which breaks string ordering.
const claimTickTimeFormat = "2006-01-02T15:04:05.000000000Z07:00"

// claimStore persists claimed ticks in SQLite.
type claimStore struct {
	db *sql.DB
}

// newClaimStore opens (creating if needed) the claimed-ticks database and
// applies the schema migration.
func newClaimStore(dbPath string) (*claimStore, error) {
	db, err := sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("failed to open claim database: %w", err)
	}
	db.SetMaxOpenConns(1) // SQLite writes must be serialized

	if err := migrateClaimStore(db); err != nil {
		if closeErr := db.Close(); closeErr != nil {
			return nil, fmt.Errorf("migration failed: %w; close failed: %w", err, closeErr)
		}
		return nil, err
	}
	return &claimStore{db: db}, nil
}

// migrateClaimStore creates the claimed-ticks table. Runs on every open so it
// is the migration path for this store (the claims db intentionally predates
// the central registry; the jobs store migrated onto it in leaf 05/03 —
// persistence_migrations.go).
func migrateClaimStore(db *sql.DB) error {
	const schema = `
CREATE TABLE IF NOT EXISTS scheduler_claimed_ticks (
	job_id     TEXT NOT NULL,
	tick_time  TEXT NOT NULL,
	claimed_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f', 'now')),
	UNIQUE(job_id, tick_time)
);
CREATE INDEX IF NOT EXISTS idx_scheduler_claimed_ticks_tick_time
	ON scheduler_claimed_ticks(tick_time);`
	if _, err := db.Exec(schema); err != nil {
		return fmt.Errorf("failed to create scheduler_claimed_ticks table: %w", err)
	}
	return nil
}

// ClaimTick atomically claims delivery of a tick for a job. It returns false
// (without error) when the tick was already claimed — e.g. by a previous
// daemon instance before it crashed.
func (cs *claimStore) ClaimTick(jobID string, tick time.Time) (bool, error) {
	if jobID == "" {
		return false, errors.New("claim tick: job ID is required")
	}
	if tick.IsZero() {
		return false, errors.New("claim tick: tick time is required")
	}
	tickUTC := tick.UTC().Format(claimTickTimeFormat)

	res, err := cs.db.Exec(
		"INSERT INTO scheduler_claimed_ticks(job_id, tick_time) VALUES(?,?)",
		jobID, tickUTC,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return false, nil
		}
		return false, fmt.Errorf("failed to claim tick for job %s: %w", jobID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to check claim result for job %s: %w", jobID, err)
	}
	return n > 0, nil
}

// PruneClaimsOlderThan deletes claims with tick_time strictly older than
// cutoff and returns the number of rows removed.
func (cs *claimStore) PruneClaimsOlderThan(cutoff time.Time) (int64, error) {
	res, err := cs.db.Exec(
		"DELETE FROM scheduler_claimed_ticks WHERE tick_time < ?",
		cutoff.UTC().Format(claimTickTimeFormat),
	)
	if err != nil {
		return 0, fmt.Errorf("failed to prune claimed ticks: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("failed to count pruned ticks: %w", err)
	}
	return n, nil
}

// ClaimCount returns the total number of claimed ticks (test/inspection aid).
func (cs *claimStore) ClaimCount() (int64, error) {
	var n int64
	if err := cs.db.QueryRow("SELECT COUNT(*) FROM scheduler_claimed_ticks").Scan(&n); err != nil {
		return 0, fmt.Errorf("failed to count claimed ticks: %w", err)
	}
	return n, nil
}

// ClaimedTick is one claimed tick row surfaced for crash recovery.
type ClaimedTick struct {
	JobID string
	Tick  time.Time
}

// ListClaimsSince returns every claimed tick at or after cutoff, oldest
// first. This is the crash-recovery read (bughunt 2026-11-10 B2): a claim
// row whose delivery crashed before the FIRST receipt write is otherwise
// invisible — recoverInFlightDeliveries scans receipts only, and
// ProcessMissedTicks skips already-claimed ticks, so without this sweep the
// tick is permanently lost.
func (cs *claimStore) ListClaimsSince(cutoff time.Time) ([]ClaimedTick, error) {
	rows, err := cs.db.Query(
		"SELECT job_id, tick_time FROM scheduler_claimed_ticks WHERE tick_time >= ? ORDER BY tick_time ASC",
		cutoff.UTC().Format(claimTickTimeFormat),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to list claimed ticks: %w", err)
	}
	defer rows.Close()

	var claims []ClaimedTick
	for rows.Next() {
		var jobID, tickRaw string
		if err := rows.Scan(&jobID, &tickRaw); err != nil {
			return nil, fmt.Errorf("failed to scan claimed tick: %w", err)
		}
		tick, perr := time.Parse(claimTickTimeFormat, tickRaw)
		if perr != nil {
			return nil, fmt.Errorf("failed to parse claimed tick_time %q: %w", tickRaw, perr)
		}
		claims = append(claims, ClaimedTick{JobID: jobID, Tick: tick})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate claimed ticks: %w", err)
	}
	return claims, nil
}

func (cs *claimStore) close() error {
	if err := cs.db.Close(); err != nil {
		return fmt.Errorf("failed to close claim database: %w", err)
	}
	return nil
}

// isUniqueViolation reports whether err is a SQLite UNIQUE-constraint
// violation.
func isUniqueViolation(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") ||
		strings.Contains(msg, "SQLITE_CONSTRAINT_UNIQUE")
}

// lastWakeFileName stores the last wake timestamp in the scheduler's data
// directory. File-based (predates the jobs store's move to
// scheduler_jobs.db, leaf 05/03; the mechanism stays deliberately);
// it is rewritten atomically via temp-file rename.
const lastWakeFileName = "last_wake.json"

// lastWakeData is the persisted last-wake envelope.
type lastWakeData struct {
	LastWake string `json:"last_wake"`
}

// readLastWake reads the persisted last wake time. Returns the zero time when
// no file exists yet (fresh install).
//
// A CORRUPT file self-heals instead of poisoning every future tick: the
// caller chain (advanceLastWake) aborts on a hard parse error BEFORE it can
// rewrite the file, so returning the error made the damage permanent — the
// hourly "failed to advance last wake" WARN observed live from 2026-09-05
// until 2026-10-22 came from one torn write (pre-lastWakeWriteMu) that could
// never be repaired. Unparseable content now quarantines to
// last_wake.json.corrupt and reads as the zero time, so the next scheduled
// tick rewrites a valid file. The zero time only widens the post-crash
// catch-up window; it never loses a job.
func readLastWake(dataDir string) (time.Time, error) {
	if dataDir == "" {
		return time.Time{}, nil
	}
	path := filepath.Join(dataDir, lastWakeFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return time.Time{}, nil
		}
		return time.Time{}, fmt.Errorf("failed to read last wake file: %w", err)
	}
	var envelope lastWakeData
	if err := json.Unmarshal(data, &envelope); err != nil {
		quarantineLastWake(path, data, err)
		return time.Time{}, nil
	}
	if envelope.LastWake == "" {
		return time.Time{}, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, envelope.LastWake)
	if err != nil {
		quarantineLastWake(path, data, err)
		return time.Time{}, nil
	}
	return parsed.UTC(), nil
}

// quarantineLastWake preserves a corrupt last-wake file for forensics and
// removes it from the live path so the next write starts clean. Best-effort:
// a failed quarantine still lets readLastWake return the zero time (the
// corrupt content is simply re-read and re-quarantined next tick).
func quarantineLastWake(path string, data []byte, cause error) {
	qPath := path + ".corrupt"
	_ = os.WriteFile(qPath, data, 0o600) //nolint:gosec // G703: qPath is <last-wake path>.corrupt, derived from config (best-effort forensics copy)
	_ = os.Remove(path)
	slog.Warn("scheduler: last wake file corrupt; quarantined and reset",
		"path", path, "quarantined_to", qPath, "error", cause)
}

// lastWakeWriteMu serializes last-wake writers process-wide. All writers
// share ONE temp filename (last_wake.json.tmp); concurrent writeLastWake
// calls interleave their WriteFile offsets on the shared path and rename
// torn/misplaced files away from each other (observed under -race stress:
// "rename: no such file or directory" + a torn final file that later
// failed json parse with "invalid character '9' after top-level value").
// bughunt 2026-09-05.
var lastWakeWriteMu sync.Mutex

// writeLastWake persists the last wake time atomically.
func writeLastWake(dataDir string, wake time.Time) error {
	if dataDir == "" {
		return errors.New("write last wake: data directory not configured")
	}
	envelope := lastWakeData{LastWake: wake.UTC().Format(time.RFC3339Nano)}
	data, err := json.Marshal(envelope)
	if err != nil {
		return fmt.Errorf("failed to marshal last wake: %w", err)
	}
	path := filepath.Join(dataDir, lastWakeFileName)
	tempFile := path + ".tmp"
	// The mutex covers write+rename as ONE unit: the rename must observe
	// this writer's tmp content before another writer truncates it.
	// The WriteFile inside the critical section is deliberate — splitting
	// the lock would reintroduce the torn-rename race this mutex exists
	// to prevent (bughunt 2026-09-05). Single file write, no lock-held
	// latency concern; suppress the mutexio scope rule with this note.
	lastWakeWriteMu.Lock()
	defer lastWakeWriteMu.Unlock()                              //nolint:mutexio // write+rename must be one atomic unit on the shared tmp path
	if err := os.WriteFile(tempFile, data, 0o600); err != nil { //nolint:mutexio // exclusive tmp-write under lock IS the fix: parallel writers here tore the shared tmp file (bughunt 2026-09-05)
		return fmt.Errorf("failed to write last wake temp file: %w", err)
	}
	if err := os.Rename(tempFile, path); err != nil {
		if removeErr := os.Remove(tempFile); removeErr != nil {
			return fmt.Errorf("failed to rename last wake file: %w; cleanup failed: %w", err, removeErr)
		}
		return fmt.Errorf("failed to rename last wake file: %w", err)
	}
	return nil
}

// claimedTickKey carries the atomically-claimed tick from the dispatch
// boundary (executeJob) into the job's Execute context. Receipt-writing
// executions stamp the delivery OccurrenceAt with this tick instead of a
// fresh time.Now(), keeping the claim row and the receipt's tick-match key
// (hasReceiptForTick, ms precision) identical.
type claimedTickKey struct{}

// ExecutionOptions carries per-delivery context from the dispatch boundary
// into executeJob.
type ExecutionOptions struct {
	// Tick is the scheduled tick being delivered. Zero means unknown
	// (e.g. manual RunNow), in which case executeJob falls back to the
	// execution start time for claiming.
	Tick time.Time
	// MissedCount is the number of ticks coalesced into this delivery
	// (0 for normal fires and accumulate mode).
	MissedCount int
	// PreClaimed marks that the caller already claimed Tick atomically
	// (the missed-tick sweep does claim-then-dispatch); executeJob must
	// not re-claim it, which would read as a duplicate and skip delivery.
	PreClaimed bool
}

// MissedTickRun describes a catch-up delivery produced by ProcessMissedTicks.
type MissedTickRun struct {
	JobID       string
	Tick        time.Time // MAX(tick) among due ticks when coalescing
	MissedCount int       // ticks skipped by coalescing (due-1); 0 in accumulate mode
}

// ProcessMissedTicks computes due ticks per job since lastWake and delivers
// them. With coalesce_missed enabled (default) only the latest tick per job
// is delivered, once, with missed_count metadata logged at info level;
// disabled, every due tick is delivered individually. lastWake is advanced to
// now after the sweep.
//
// The scheduler must be running. Call this once at startup (Start does this
// automatically) or after known downtime; cron fires continue to use the
// claim-before-deliver path, so double delivery cannot occur either way.
func (s *Scheduler) ProcessMissedTicks(now time.Time) ([]MissedTickRun, error) {
	if !s.running.Load() {
		return nil, errors.New("scheduler not running")
	}
	s.mu.RLock()
	coalesce := s.coalesceMissed
	s.mu.RUnlock()

	lastWake, err := s.GetLastWake()
	if err != nil {
		return nil, err
	}
	if lastWake.IsZero() {
		// Fresh install: nothing to catch up on; anchor lastWake.
		if setErr := s.SetLastWake(now.UTC()); setErr != nil {
			s.logger.Warn("scheduler: failed to anchor last wake", "error", setErr)
		}
		return nil, nil
	}
	now = now.UTC()
	if !now.After(lastWake) {
		return nil, nil // nothing due; also avoids a busy loop on rapid re-calls
	}

	// Snapshot jobs under the lock; all heavy work happens outside it.
	s.mu.RLock()
	type dueJob struct {
		job   Job
		spec  string
		ticks []time.Time
	}
	jobs := make([]dueJob, 0, len(s.jobs))
	for _, job := range s.jobs {
		spec := job.Schedule()
		sched, parseErr := s.parseSchedule(spec)
		if parseErr != nil {
			s.logger.Warn("scheduler: skipping catch-up for job with invalid schedule",
				"job_id", job.ID(), "schedule", spec, "error", parseErr)
			continue
		}
		var ticks []time.Time
		for tick := sched.Next(lastWake); !tick.After(now); tick = sched.Next(tick) {
			ticks = append(ticks, tick)
		}
		if len(ticks) > 0 {
			jobs = append(jobs, dueJob{job: job, spec: spec, ticks: ticks})
		}
	}
	s.mu.RUnlock()

	var runs []MissedTickRun
	for _, dj := range jobs {
		if coalesce {
			latest := dj.ticks[len(dj.ticks)-1] // sched.Next is monotonic
			missed := len(dj.ticks) - 1
			claimed, claimErr := s.ClaimTick(dj.job.ID(), latest)
			if claimErr != nil {
				s.logger.Warn("scheduler: failed to claim coalesced tick",
					"job_id", dj.job.ID(), "tick", latest, "error", claimErr)
				continue
			}
			if !claimed {
				s.logger.Info("scheduler: coalesced tick already claimed, skipping",
					"job_id", dj.job.ID(), "tick", latest, SchedulerKeyMissedCount, missed)
				continue
			}
			s.logger.Info("scheduler: coalescing missed ticks",
				"job_id", dj.job.ID(),
				"schedule", dj.spec,
				"tick", latest,
				SchedulerKeyMissedCount, missed,
				"due_ticks", len(dj.ticks),
			)
			runs = append(runs, MissedTickRun{JobID: dj.job.ID(), Tick: latest, MissedCount: missed})
			s.dispatchMissed(dj.job, latest, missed)
		} else {
			for _, tick := range dj.ticks {
				claimed, claimErr := s.ClaimTick(dj.job.ID(), tick)
				if claimErr != nil {
					s.logger.Warn("scheduler: failed to claim missed tick",
						"job_id", dj.job.ID(), "tick", tick, "error", claimErr)
					continue
				}
				if !claimed {
					continue // already delivered (e.g. pre-crash)
				}
				s.logger.Info("scheduler: delivering missed tick",
					"job_id", dj.job.ID(), "tick", tick)
				runs = append(runs, MissedTickRun{JobID: dj.job.ID(), Tick: tick})
				s.dispatchMissed(dj.job, tick, 0)
			}
		}
	}

	if err := s.SetLastWake(now); err != nil {
		s.logger.Warn("scheduler: failed to persist last wake", "error", err)
	}
	return runs, nil
}

// dispatchMissed runs a claimed catch-up tick with missed_count metadata
// attached to the job's execution events.
//
// The goroutine carries its own panic recovery (bughunt 2026-11-12 F5):
// the tick was already claimed, so a panic killing the daemon here would
// leave a claim row with no receipt — invisible to the receipt-recovery
// sweep and skipped by ProcessMissedTicks, permanently losing the
// occurrence. cron.Recover (scheduler.go) covers only cron-fired jobs.
func (s *Scheduler) dispatchMissed(job Job, tick time.Time, missedCount int) {
	s.mu.RLock()
	baseCtx := s.runNowCtx
	s.mu.RUnlock()
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(baseCtx, 30*time.Minute)
	go func() {
		defer cancel()
		defer func() {
			if rec := recover(); rec != nil {
				s.logger.Error("scheduler: panic in missed-tick job recovered",
					"job_id", job.ID(),
					"tick", tick,
					"panic", rec,
					"stack", string(debug.Stack()),
				)
				if s.bus != nil {
					msg, _ := models.NewBusMessage(models.MessageTypeEvent, "scheduler."+job.ID(), map[string]any{
						SchedulerKeyEvent: "job_panic_recovered",
						SchedulerKeyJobID: job.ID(),
						"tick":            tick.Format(time.RFC3339Nano),
						"panic":           fmt.Sprintf("%v", rec),
					})
					s.bus.PublishExternalOnly("scheduler.job.completed", msg)
				}
			}
		}()
		s.executeJob(ctx, job, ExecutionOptions{Tick: tick, MissedCount: missedCount, PreClaimed: true})
	}()
}

// ClaimTick atomically claims a tick for a job before delivery. It returns
// false without error when the tick was already claimed (constraint
// violation), which marks it delivered — callers must skip dispatch.
func (s *Scheduler) ClaimTick(jobID string, tick time.Time) (claimed bool, err error) {
	if s.claims == nil {
		return false, errors.New("claim store not initialized")
	}
	return s.claims.ClaimTick(jobID, tick)
}

// ClaimCount returns the number of claimed tick rows (inspection/test aid).
func (s *Scheduler) ClaimCount() (int64, error) {
	if s.claims == nil {
		return 0, errors.New("claim store not initialized")
	}
	return s.claims.ClaimCount()
}

// GetLastWake returns the persisted last wake time (zero if never set).
func (s *Scheduler) GetLastWake() (time.Time, error) {
	wake, err := readLastWake(s.dataDir)
	if err != nil {
		return time.Time{}, err
	}
	return wake, nil
}

// SetLastWake persists the last wake time.
func (s *Scheduler) SetLastWake(wake time.Time) error {
	return writeLastWake(s.dataDir, wake.UTC())
}

// advanceLastWake moves the persisted last-wake timestamp forward to at
// least wake. It is monotonically forward-only: earlier values never move
// the watermark backwards.
func (s *Scheduler) advanceLastWake(wake time.Time) error {
	current, err := s.GetLastWake()
	if err != nil {
		return err
	}
	wake = wake.UTC()
	if !current.IsZero() && !wake.After(current) {
		return nil
	}
	return s.SetLastWake(wake)
}

// pruneExpiredClaims removes claims older than the configured retention and
// logs the result. Called at startup.
func (s *Scheduler) pruneExpiredClaims() {
	cutoff := time.Now().UTC().AddDate(0, 0, -s.claimRetentionDays)
	pruned, err := s.claims.PruneClaimsOlderThan(cutoff)
	if err != nil {
		s.logger.Warn("scheduler: failed to prune expired claims", "error", err)
		return
	}
	if pruned > 0 {
		s.logger.Info("scheduler: pruned expired tick claims",
			"pruned", pruned, "retention_days", s.claimRetentionDays)
	}
}
