package scheduler

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Store provides persistent storage for job configurations.
type Store struct {
	mu       sync.RWMutex
	filePath string
	jobs     map[string]JobConfig
	// results is the bounded FIFO result lane. Persisted with the jobs in
	// the same jobs.json (currentStoreVersion stays 1; omitempty keeps old
	// files decoding with an empty lane — no migration).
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
	currentStoreVersion = 1
	defaultFileName     = "jobs.json"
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

	filePath := filepath.Join(dataDir, defaultFileName)

	store := &Store{
		filePath: filePath,
		jobs:     make(map[string]JobConfig),
	}

	// Seed the in-memory map from any existing jobs.json. Store writes are
	// full-snapshot saves: a caller that persists a job BEFORE
	// Scheduler.Start()/Load() (e.g. the daemon's construction-time
	// interval-job registrations like ledger-integrity, which run in
	// NewComponents) would otherwise write only its own in-memory subset
	// and silently delete every already-persisted job — including
	// session-pinned jobs whose in-flight receipts restart recovery
	// depends on. A parse error is left to Start's loadPersistedJobs,
	// which logs it.
	//
	// Bughunt 2026-11-12 F3 (corrupt-file wipe): the seed swallows Load's
	// error, and the FIRST Add then persists only the new job — silently
	// destroying the unparsed file. On a parse failure the corrupt file is
	// quarantined to jobs.json.corrupt-<ts> (mirroring readLastWake's
	// self-heal pattern) BEFORE the store can ever persist, so no Add/Save
	// can overwrite unparsed jobs; the error is logged at Error level and
	// the store starts empty.
	if _, err := os.Stat(filePath); err == nil {
		if _, loadErr := store.Load(); loadErr != nil {
			quarantineCorruptJobsFile(filePath, loadErr)
		}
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

// Load reads job configurations from the persistent store.
func (s *Store) Load() ([]JobConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Check if file exists
	if _, err := os.Stat(s.filePath); os.IsNotExist(err) {
		// No jobs file yet, return empty list
		return nil, nil
	}

	file, err := os.Open(s.filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open jobs file: %w", err)
	}
	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		return nil, fmt.Errorf("failed to read jobs file: %w", err)
	}

	// Handle empty file
	if len(data) == 0 {
		return nil, nil
	}

	var storeData StoreData
	if err := json.Unmarshal(data, &storeData); err != nil { //nolint:mutexio // one-time Load during init; mutex guards s.jobs mutation
		return nil, fmt.Errorf("failed to parse jobs file: %w", err)
	}

	// Update internal map
	s.jobs = make(map[string]JobConfig, len(storeData.Jobs))
	for _, job := range storeData.Jobs {
		s.jobs[job.ID] = job
	}
	// Old jobs.json files have no results field; omitempty decodes to nil
	// and the lane simply starts empty (no migration, version stays 1).
	s.results = append([]JobExecutionResult(nil), storeData.Results...)

	return storeData.Jobs, nil
}

// Save persists job configurations to the store.
func (s *Store) Save(jobs []JobConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.saveUnlocked(jobs)
}

// saveUnlocked saves jobs without acquiring the lock (caller must hold lock).
func (s *Store) saveUnlocked(jobs []JobConfig) error {
	storeData := StoreData{
		Version:   currentStoreVersion,
		UpdatedAt: time.Now().UTC(),
		Jobs:      jobs,
		Results:   s.results,
	}

	data, err := json.MarshalIndent(storeData, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal jobs: %w", err)
	}

	// Write to temp file first (atomic write)
	tempFile := s.filePath + ".tmp"
	if err := os.WriteFile(tempFile, data, 0o600); err != nil {
		return fmt.Errorf("failed to write temp file: %w", err)
	}

	// Rename temp file to final path (atomic on POSIX)
	if err := os.Rename(tempFile, s.filePath); err != nil {
		os.Remove(tempFile) // Clean up temp file
		return fmt.Errorf("failed to rename temp file: %w", err)
	}

	// Update internal map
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

// FilePath returns the path to the jobs file.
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
