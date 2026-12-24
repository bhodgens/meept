package scheduler

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // sqlite driver registration (pure-Go, same driver as claims.go)
)

// Store provides persistent storage for job configurations.
//
// Storage backend (leaf 05/03, user decision D5): a SQLite database at
// <dataDir>/scheduler_jobs.db on the internal/migrate backbone (schema
// history in persistence_migrations.go). The in-memory `jobs` map is a
// read-side cache — Get/List/Count never touch the db; every mutation goes
// through a Store method then persistUnlocked, which syncs the whole map +
// result lane to rows in one transaction (mirroring the old full-snapshot
// file rewrite). The legacy jobs.json file is only the one-time backlog
// source, migrated and renamed aside on first open.
type Store struct {
	mu       sync.RWMutex
	db       *sql.DB
	filePath string
	// legacyFilePath is the pre-D5 jobs.json path, kept only as the
	// backlog-migration source/target for the rename-aside.
	legacyFilePath string
	jobs           map[string]JobConfig
	// results is the bounded FIFO result lane. Persisted with the jobs in
	// the same store (currentStoreVersion stays 1; the results table's
	// seq column preserves the lane's insertion order — master A1 R12).
	results []JobExecutionResult
}

// StoreData represents the persisted job data structure.
type StoreData struct {
	Version   int                  `json:"version"`
	UpdatedAt time.Time            `json:"updated_at"`
	Jobs      []JobConfig          `json:"jobs"`
	Results   []JobExecutionResult `json:"results,omitempty"`
}

const (
	// currentStoreVersion is the StoreData INTERCHANGE version (Export/Import
	// JSON + the legacy backlog format), not the sqlite schema version — that
	// is registry-owned via PRAGMA user_version (persistence_migrations.go).
	currentStoreVersion = 1
	// defaultFileName is the LEGACY jobs.json name: since leaf 05/03 the
	// live store is jobDBFileName (scheduler_jobs.db); this path is only the
	// one-time backlog migration source.
	defaultFileName = "jobs.json"
)

// NewStore creates a new Store with the given data directory.
// If dataDir is empty, it defaults to ~/.meept/
func NewStore(dataDir string) (*Store, error) {
	if dataDir == "" {
		homeDir, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("failed to get home directory: %w", err)
		}
		dataDir = filepath.Join(homeDir, ".meept")
	}

	// Expand ~ in path
	if dataDir != "" && dataDir[0] == '~' {
		homeDir, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("failed to expand home directory: %w", err)
		}
		dataDir = filepath.Join(homeDir, dataDir[1:])
	}

	// Ensure directory exists
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("failed to create data directory: %w", err)
	}

	dbPath := filepath.Join(dataDir, jobDBFileName)
	legacyPath := filepath.Join(dataDir, defaultFileName)

	// Open the jobs database on the migrate backbone. Driver/DSN pragmas and
	// the serialized-connection posture mirror newClaimStore (claims.go):
	// modernc.org/sqlite, WAL + busy_timeout, and SetMaxOpenConns(1) because
	// SQLite writes must be serialized. A corrupt LIVE db surfaces as an
	// open error — deliberately NO auto-reset/quarantine here (fail-closed;
	// the asymmetry vs. the legacy-file quarantine is by design, leaf 05/03
	// Notes 5).
	db, err := sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("failed to open jobs database: %w", err)
	}
	db.SetMaxOpenConns(1) // SQLite writes must be serialized
	if err := db.Ping(); err != nil {
		db.Close() //nolint:errcheck // the Ping error is what surfaces
		return nil, fmt.Errorf("failed to open jobs database: %w", err)
	}

	store := &Store{
		db:             db,
		filePath:       dbPath,
		legacyFilePath: legacyPath,
		jobs:           make(map[string]JobConfig),
	}

	if err := schedulerMigrations.Apply(db, nil); err != nil {
		db.Close() //nolint:errcheck // the Apply error is what surfaces
		return nil, fmt.Errorf("failed to migrate jobs database: %w", err)
	}

	// One-time jobs.json backlog transfer (T3): load → insert → marker →
	// rename-aside. Fail-closed errors (malformed rows) leave the legacy
	// file untouched and abort construction, mirroring the old posture that
	// a store cannot start while its file is unreadable-but-not-corrupt;
	// a wholly unparseable file quarantines (F3 discipline) and the store
	// starts from the schema-only db.
	if err := migrateLegacyBacklog(db, legacyPath); err != nil {
		db.Close() //nolint:errcheck // the migration error is what surfaces
		return nil, err
	}

	// Seed the in-memory cache from the database. Store writes are
	// full-snapshot syncs: a caller that persists a job BEFORE
	// Scheduler.Start()/Load() (e.g. the daemon's construction-time
	// interval-job registrations like ledger-integrity, which run in
	// NewComponents) would otherwise write only its own in-memory subset
	// and silently delete every already-persisted job — including
	// session-pinned jobs whose in-flight receipts restart recovery
	// depends on. A row-decode error here can only come from rows written
	// by this binary's own store; like the old "parse error is left to
	// Start's loadPersistedJobs" posture, it logs and seeds what it can.
	if _, err := store.loadUnlocked(); err != nil {
		slog.Error("scheduler: jobs database seed failed; store starts empty", "error", err)
	}

	return store, nil
}

// quarantineCorruptJobsFile preserves an unparseable jobs.json for
// forensics and removes it from the live path BEFORE any Add/Save can
// full-snapshot over it (bughunt 2026-11-12 F3). Mirrors
// quarantineLastWake (claims.go). Best-effort: a failed quarantine is
// logged but does not fail construction — the corrupt file simply stays
// and gets re-quarantined on the next NewStore.
func quarantineCorruptJobsFile(path string, cause error) {
	data, readErr := os.ReadFile(path)
	if readErr != nil {
		slog.Error("scheduler: jobs file unreadable during store construction; new jobs may overwrite it",
			"path", path, "error", readErr)
		return
	}
	qPath := path + fmt.Sprintf(".corrupt-%d", time.Now().UTC().Unix())
	if err := os.WriteFile(qPath, data, 0o600); err != nil { //nolint:gosec // G703: qPath is <jobs path>.corrupt-<ts>, derived from config (forensics copy)
		slog.Error("scheduler: failed to quarantine corrupt jobs file; new jobs may overwrite it",
			"path", path, "quarantine_target", qPath, "error", err)
		return
	}
	if err := os.Remove(path); err != nil {
		slog.Error("scheduler: quarantined corrupt jobs file but failed to remove it from the live path",
			"path", path, "quarantined_to", qPath, "error", err)
		return
	}
	slog.Error("scheduler: jobs file corrupt; quarantined before any store write",
		"path", path, "quarantined_to", qPath, "error", cause)
}

// Load reads job configurations from the persistent store, refilling the
// in-memory cache (jobs map + result lane) from the database rows. It is
// idempotent: repeated calls (NewStore seed + Start's loadPersistedJobs)
// simply re-read the same rows — the one-time backlog transfer already ran
// behind the meta.migrated_at gate at open, so a second Load can never
// double-migrate. A fresh dir (schema-only db) returns an empty list with no
// error, mirroring the old "no jobs file yet" contract.
func (s *Store) Load() ([]JobConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.loadUnlocked()
}

// loadUnlocked reads every jobs row into the cache map and every results row
// (ORDER BY seq, preserving the lane's insertion order) into the lane slice.
// Caller must hold the write lock.
func (s *Store) loadUnlocked() ([]JobConfig, error) {
	var jobs []JobConfig
	err := func() error {
		rows, err := s.db.Query(`SELECT value FROM jobs`) //nolint:mutexio // one-time Load during init; mirrors the old file read under the store lock
		if err != nil {
			return fmt.Errorf("failed to read jobs rows: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var value string
			if err := rows.Scan(&value); err != nil {
				return fmt.Errorf("failed to scan job row: %w", err)
			}
			var job JobConfig
			if err := json.Unmarshal([]byte(value), &job); err != nil {
				return fmt.Errorf("failed to parse job row: %w", err)
			}
			jobs = append(jobs, job)
		}
		return rows.Err()
	}()
	if err != nil {
		return nil, fmt.Errorf("failed to load job rows: %w", err)
	}

	// The jobs rows must be fully closed before this query: the pool is
	// single-connection (SetMaxOpenConns(1)), so an overlapping second Query
	// would block on the held connection.
	var results []JobExecutionResult
	err = func() error {
		resultRows, err := s.db.Query(`SELECT value FROM results ORDER BY seq`) //nolint:mutexio // lane read during init, after the jobs rows are closed
		if err != nil {
			return fmt.Errorf("failed to read result rows: %w", err)
		}
		defer resultRows.Close()
		for resultRows.Next() {
			var value string
			if err := resultRows.Scan(&value); err != nil {
				return fmt.Errorf("failed to scan result row: %w", err)
			}
			var res JobExecutionResult
			if err := json.Unmarshal([]byte(value), &res); err != nil {
				return fmt.Errorf("failed to parse result row: %w", err)
			}
			results = append(results, res)
		}
		return resultRows.Err()
	}()
	if err != nil {
		return nil, fmt.Errorf("failed to load result rows: %w", err)
	}

	cache := make(map[string]JobConfig, len(jobs))
	for _, job := range jobs {
		cache[job.ID] = job
	}
	s.jobs = cache
	s.results = results

	return jobs, nil
}

// Save persists job configurations to the store.
func (s *Store) Save(jobs []JobConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.saveUnlocked(jobs)
}

// saveUnlocked syncs the given job slice + the in-memory result lane to the
// database (caller must hold the lock). Full-replacement semantics are
// preserved from the file era: rows for jobs missing from the slice are
// deleted, present rows are upserted as whole-unit JSON, the lane is
// rewritten with stable seq order, and the meta row carries the fresh
// updated_at stamp — all inside ONE transaction, so a crash mid-write leaves
// the previous row set intact (the old temp-file + rename atomicity analog).
func (s *Store) saveUnlocked(jobs []JobConfig) error {
	now := time.Now().UTC()

	tx, err := s.db.Begin() //nolint:mutexio // snapshot persist under the store lock, mirrors the old full-snapshot file write
	if err != nil {
		return fmt.Errorf("failed to begin jobs transaction: %w", err)
	}

	// Delete-missing first: keys present in the table but absent from the
	// incoming snapshot are removed (Save's full-replacement contract). The
	// leading '' sentinel keeps the NOT IN list non-empty for a zero-job
	// snapshot (Clear) — SQL rejects `NOT IN ()`.
	var placeholders strings.Builder
	placeholders.WriteString("''")
	args := make([]any, 0, len(jobs)+1)
	for _, job := range jobs {
		placeholders.WriteByte(',')
		placeholders.WriteByte('?')
		args = append(args, job.ID)
	}
	if _, err := tx.Exec(
		`DELETE FROM jobs WHERE key NOT IN (`+placeholders.String()+`)`, args...,
	); err != nil {
		tx.Rollback() //nolint:errcheck // best-effort; the exec error is what surfaces
		return fmt.Errorf("failed to delete removed job rows: %w", err)
	}

	for _, job := range jobs {
		enc, err := json.Marshal(job)
		if err != nil {
			tx.Rollback() //nolint:errcheck // best-effort; the marshal error is what surfaces
			return fmt.Errorf("failed to marshal jobs: %w", err)
		}
		if _, err := tx.Exec(
			`INSERT INTO jobs(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
			job.ID, string(enc),
		); err != nil {
			tx.Rollback() //nolint:errcheck // best-effort; the exec error is what surfaces
			return fmt.Errorf("failed to upsert job row %s: %w", job.ID, err)
		}
	}

	// Result lane: delete-all + reinsert in slice order keeps seq exactly
	// parallel to s.results (upsertResults order, cap already applied by the
	// lane mutators in run_result.go — untouched by this store rewrite).
	if _, err := tx.Exec(`DELETE FROM results`); err != nil {
		tx.Rollback() //nolint:errcheck // best-effort; the exec error is what surfaces
		return fmt.Errorf("failed to clear result rows: %w", err)
	}
	for seq, res := range s.results {
		enc, err := json.Marshal(res)
		if err != nil {
			tx.Rollback() //nolint:errcheck // best-effort; the marshal error is what surfaces
			return fmt.Errorf("failed to marshal results: %w", err)
		}
		if _, err := tx.Exec(
			`INSERT INTO results(key, seq, value) VALUES(?, ?, ?)`, res.JobID, seq, string(enc),
		); err != nil {
			tx.Rollback() //nolint:errcheck // best-effort; the exec error is what surfaces
			return fmt.Errorf("failed to insert result row %s: %w", res.JobID, err)
		}
	}

	if err := touchMetaRow(tx, now.Format(time.RFC3339Nano)); err != nil {
		tx.Rollback() //nolint:errcheck // best-effort; the exec error is what surfaces
		return fmt.Errorf("failed to update jobs meta row: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit jobs transaction: %w", err)
	}

	// Update internal map (cache mirrors the committed rows, as before)
	s.jobs = make(map[string]JobConfig, len(jobs))
	for _, job := range jobs {
		s.jobs[job.ID] = job
	}

	return nil
}

// Get retrieves a job configuration by ID.
func (s *Store) Get(id string) (JobConfig, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	job, ok := s.jobs[id]
	return job, ok
}

// Add adds or updates a job configuration and persists it.
func (s *Store) Add(job JobConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Creation leaves the per-job revision nil (C-05b): a caller-supplied
	// UpdatedAt is discarded — the stamp is server-owned, born at first edit.
	job.UpdatedAt = nil
	s.jobs[job.ID] = job
	return s.persistUnlocked()
}

// Remove deletes a job configuration and persists the change.
func (s *Store) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.jobs[id]; !ok {
		return fmt.Errorf("job not found: %s", id)
	}

	delete(s.jobs, id)
	return s.persistUnlocked()
}

// Update updates a job configuration and persists it. It is the ONLY
// UpdatedAt advance site (master A1 R1): every edit write stamps the row with
// a fresh UTC revision, overwriting whatever the caller passed (dsh "an edit
// of a row without a revision creates one" — first bump on a nil row).
func (s *Store) Update(job JobConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	stored, ok := s.jobs[job.ID]
	if !ok {
		return fmt.Errorf("job not found: %s", job.ID)
	}
	now := time.Now().UTC()
	job.UpdatedAt = nextRevision(stored.UpdatedAt, now)

	s.jobs[job.ID] = job
	return s.persistUnlocked()
}

// UpdateBookkeeping persists a fire-path / bookkeeping write WITHOUT
// advancing the per-job edit revision (master A1 R1 amendment 2026-12-24:
// runtime callers — delivery receipts, one-shot fired/failed stamps, the
// new_once reservation, floor stamps, RunNow state clears — must not look
// like user edits to C3's expectedUpdatedAt check). The row's stored
// UpdatedAt is preserved verbatim regardless of what the caller passed.
// Scheduler.UpdateJob (branch 02) is the ONLY bumping edit path; every
// internal bookkeeping caller uses this method.
func (s *Store) UpdateBookkeeping(job JobConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	stored, ok := s.jobs[job.ID]
	if !ok {
		return fmt.Errorf("job not found: %s", job.ID)
	}
	job.UpdatedAt = stored.UpdatedAt

	s.jobs[job.ID] = job
	return s.persistUnlocked()
}

// nextRevision advances a per-job edit revision monotonically: the new stamp
// is now, except when the wall clock rolled back below the stored revision —
// then the stored value is kept, so a revision can never decrease (pin in
// updated_at_test.go).
func nextRevision(stored *time.Time, now time.Time) *time.Time {
	if stored != nil && stored.After(now) {
		return stored
	}
	return &now
}

// List returns all job configurations.
func (s *Store) List() []JobConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()

	jobs := make([]JobConfig, 0, len(s.jobs))
	for _, job := range s.jobs {
		jobs = append(jobs, job)
	}
	return jobs
}

// Count returns the number of stored jobs.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.jobs)
}

// persistUnlocked persists the current jobs to disk (caller must hold lock).
func (s *Store) persistUnlocked() error {
	jobs := make([]JobConfig, 0, len(s.jobs))
	for _, job := range s.jobs {
		jobs = append(jobs, job)
	}
	return s.saveUnlocked(jobs)
}

// UpdateLastRun updates the last run time for a job. Run accounting is NOT
// an edit (master A1 R11): it deliberately never touches UpdatedAt, so the
// row's revision stays stable across fires.
func (s *Store) UpdateLastRun(id string, runTime time.Time, runErr error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	job, ok := s.jobs[id]
	if !ok {
		return fmt.Errorf("job not found: %s", id)
	}

	job.LastRunAt = &runTime
	job.RunCount++
	if runErr != nil {
		job.LastError = runErr.Error()
	} else {
		job.LastError = ""
	}

	s.jobs[id] = job
	return s.persistUnlocked()
}

// SetEnabled enables or disables a job. Pause/resume is NOT an edit
// (master A1 R1 ruling): this does NOT advance the row's UpdatedAt —
// branch 02's UpdateJob routes enabled-patches through Store.Update instead.
func (s *Store) SetEnabled(id string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	job, ok := s.jobs[id]
	if !ok {
		return fmt.Errorf("job not found: %s", id)
	}

	job.Enabled = enabled
	s.jobs[id] = job
	return s.persistUnlocked()
}

// FilePath returns the path to the jobs database
// (<dataDir>/scheduler_jobs.db). Consumers (RPC status storage_path, the
// claims-db co-location derivation in NewScheduler) treat it as the store's
// canonical path; it lives in the same directory the legacy jobs.json did.
func (s *Store) FilePath() string {
	return s.filePath
}

// Clear removes all jobs from the store.
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.jobs = make(map[string]JobConfig)
	return s.persistUnlocked()
}

// Export exports all jobs to JSON.
func (s *Store) Export() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	jobs := make([]JobConfig, 0, len(s.jobs))
	for _, job := range s.jobs {
		jobs = append(jobs, job)
	}

	storeData := StoreData{
		Version:   currentStoreVersion,
		UpdatedAt: time.Now().UTC(),
		Jobs:      jobs,
		Results:   s.results,
	}

	return json.MarshalIndent(storeData, "", "  ") //nolint:mutexio // marshal of snapshotted jobs slice under RLock
}

// Import imports jobs from JSON, optionally replacing existing jobs.
func (s *Store) Import(data []byte, replace bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var storeData StoreData
	if err := json.Unmarshal(data, &storeData); err != nil { //nolint:mutexio // unmarshal into local before mutating s.jobs
		return fmt.Errorf("failed to parse import data: %w", err)
	}

	if replace {
		s.jobs = make(map[string]JobConfig)
		s.results = nil
	}

	for _, job := range storeData.Jobs {
		s.jobs[job.ID] = job
	}
	// Import mirrors job replacement for the result lane so Export→Import
	// round-trips. Imported spill files may not be present locally; the
	// result rows still carry their path and are harmless until read.
	s.results = upsertResults(s.results, storeData.Results)

	return s.persistUnlocked()
}
