package scheduler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/migrate"

	_ "modernc.org/sqlite" // sqlite driver registration (pure-Go, matches claims.go)
)

// jobDBFileName is the SQLite database holding the persisted job configs and
// the bounded result lane, stored in the scheduler's data directory (user
// decision D5: jobs.json moved onto the repo's internal/migrate backbone).
// The legacy jobs.json file (defaultFileName) is only ever the one-time
// backlog source handled by migrateLegacyBacklog.
const jobDBFileName = "scheduler_jobs.db"

// This file holds the declared schema history for the jobs database plus the
// one-time jobs.json backlog transfer. Registry pattern mirrors
// internal/task/migrations.go (identity, contiguous versions,
// panic-on-invalid at init; central contract: docs/workflows/migrations.md).
//
// Layout follows dsh's "whole-unit" analog: ONE JSON row per job carries the
// entire JobConfig, result lane rows carry the entire JobExecutionResult, and
// `seq` preserves the observable upsertResults insertion order (master A1
// R12). `user_version` is the registry-owned schema version; meta.version is
// the StoreData interchange version (currentStoreVersion) — no code path
// reads user_version outside the registry.

// schedulerJobsBaselineDDL is migration 1: the frozen jobs-store schema.
const schedulerJobsBaselineDDL = `
CREATE TABLE jobs    (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE results (key TEXT PRIMARY KEY, seq INTEGER NOT NULL, value TEXT NOT NULL);
CREATE TABLE meta    (version INTEGER NOT NULL, updated_at TEXT, migrated_at TEXT);`

// schedulerMigrations is the declared schema history for the scheduler jobs
// database. Validated once at package init; Apply is called from NewStore on
// every open (forward-only, one tx per step, down-level db fails loud with
// migrate.ErrDownLevel).
var schedulerMigrations = func() *migrate.Registry {
	r, err := migrate.NewRegistry("scheduler", []migrate.Migration{
		{Version: 1, Name: "scheduler_jobs_baseline", SQL: schedulerJobsBaselineDDL},
	})
	if err != nil {
		panic(fmt.Sprintf("scheduler jobs migration registry invalid: %v", err))
	}
	return r
}()

// migrateLegacyBacklog transfers an existing jobs.json into the jobs and
// results tables exactly once (leaf 05/03 T3). Order is strictly
// load → insert → marker → RENAME; nothing is ever deleted:
//
//   - meta.migrated_at present ⇒ the transfer already happened; any file at
//     the legacy path is ignored (a stale legacy tool may still sit there).
//   - jobs.json absent ⇒ nothing to do (fresh dir: the schema-only db is
//     the empty store, per the old "no file yet ⇒ empty list, no error").
//   - jobs.json present but wholly unparseable ⇒ quarantined to
//     jobs.json.corrupt-<ts> via the F3 discipline
//     (quarantineCorruptJobsFile) and the store starts from the schema-only
//     db; NO migrated_at marker is needed because the file is off the live
//     path by the copy+remove.
//   - jobs.json parses but an individual row fails to decode ⇒ fail-closed:
//     error naming the offending job ids, db unchanged, legacy file
//     untouched so a repair can be retried on the next open.
//   - success ⇒ rows + meta.migrated_at committed in one tx, THEN the
//     legacy file renamed to jobs.json.migrated-<ts>. A failed rename is
//     loud but not fatal: the committed marker makes every later open ignore
//     the (harmless, now-unwritten) leftover.
func migrateLegacyBacklog(db *sql.DB, legacyPath string) error {
	var migrated string
	err := db.QueryRow(`SELECT COALESCE(migrated_at, '') FROM meta LIMIT 1`).Scan(&migrated) //nolint:mutexio // one-time init during NewStore, no other caller holds the store
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("scheduler backlog: read migrate marker: %w", err)
	}
	if migrated != "" {
		return nil
	}

	data, readErr := os.ReadFile(legacyPath)
	if readErr != nil {
		if os.IsNotExist(readErr) {
			return nil
		}
		return fmt.Errorf("scheduler backlog: read legacy jobs file: %w", readErr)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		// The old Load treated an empty file as an empty store; mark it
		// migrated and move it aside — never delete.
		return markBacklogMigrated(db, legacyPath)
	}

	// Decode row-wise so a single malformed entry names its job id and the
	// whole file never gets silently rewritten. The StoreData JSON shape is
	// the interchange contract (scripts + tests depend on it).
	var raw struct {
		Jobs    []json.RawMessage `json:"jobs"`
		Results []json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal(data, &raw); err != nil { //nolint:mutexio // backlog read during NewStore init
		quarantineCorruptJobsFile(legacyPath, err)
		return nil
	}

	jobs := make([]JobConfig, 0, len(raw.Jobs))
	var badIDs []string
	for i, enc := range raw.Jobs {
		var job JobConfig
		if err := json.Unmarshal(enc, &job); err != nil {
			badIDs = append(badIDs, legacyRowLabel(enc, i, "id"))
			continue
		}
		jobs = append(jobs, job)
	}
	results := make([]JobExecutionResult, 0, len(raw.Results))
	for i, enc := range raw.Results {
		var res JobExecutionResult
		if err := json.Unmarshal(enc, &res); err != nil {
			badIDs = append(badIDs, legacyRowLabel(enc, i, "job_id"))
		} else {
			results = append(results, res)
		}
	}
	if len(badIDs) > 0 {
		return fmt.Errorf("scheduler backlog: legacy jobs file %s carries malformed rows for job(s) %s; migration refused, file left untouched", legacyPath, strings.Join(badIDs, ", "))
	}

	tx, err := db.Begin() //nolint:mutexio // backlog insert during NewStore init
	if err != nil {
		return fmt.Errorf("scheduler backlog: begin tx: %w", err)
	}
	for _, job := range jobs {
		enc, err := json.Marshal(job)
		if err != nil {
			tx.Rollback() //nolint:errcheck // best-effort; the marshal error is what surfaces
			return fmt.Errorf("scheduler backlog: re-encode job %s: %w", job.ID, err)
		}
		if _, err := tx.Exec(`INSERT INTO jobs(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, job.ID, string(enc)); err != nil {
			tx.Rollback() //nolint:errcheck // best-effort; the insert error is what surfaces
			return fmt.Errorf("scheduler backlog: insert job %s: %w", job.ID, err)
		}
	}
	for seq, res := range results {
		enc, err := json.Marshal(res)
		if err != nil {
			tx.Rollback() //nolint:errcheck // best-effort; the marshal error is what surfaces
			return fmt.Errorf("scheduler backlog: re-encode result %s: %w", res.JobID, err)
		}
		if _, err := tx.Exec(`INSERT INTO results(key, seq, value) VALUES(?, ?, ?) ON CONFLICT(key) DO UPDATE SET seq = excluded.seq, value = excluded.value`, res.JobID, seq, string(enc)); err != nil {
			tx.Rollback() //nolint:errcheck // best-effort; the insert error is what surfaces
			return fmt.Errorf("scheduler backlog: insert result %s: %w", res.JobID, err)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if err := replaceMetaRow(tx, now, now); err != nil {
		tx.Rollback() //nolint:errcheck // best-effort; the marker error is what surfaces
		return fmt.Errorf("scheduler backlog: write migrate marker: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("scheduler backlog: commit: %w", err)
	}

	renameLegacyAfterMigration(legacyPath)
	return nil
}

// markBacklogMigrated writes the migrated_at marker and moves the (empty or
// otherwise inert) legacy file aside. Nothing is deleted.
func markBacklogMigrated(db *sql.DB, legacyPath string) error {
	tx, err := db.Begin() //nolint:mutexio // backlog marker during NewStore init
	if err != nil {
		return fmt.Errorf("scheduler backlog: begin marker tx: %w", err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if err := replaceMetaRow(tx, now, now); err != nil {
		tx.Rollback() //nolint:errcheck // best-effort; the marker error is what surfaces
		return fmt.Errorf("scheduler backlog: write migrate marker: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("scheduler backlog: commit marker: %w", err)
	}
	renameLegacyAfterMigration(legacyPath)
	return nil
}

// renameLegacyAfterMigration preserves the transferred jobs.json for
// forensics by renaming (never deleting) it off the live path, mirroring the
// quarantine discipline of quarantineCorruptJobsFile. A failed rename is
// loud: the committed migrated_at marker already neutralizes the file, but
// the leftover must be visible in the log.
func renameLegacyAfterMigration(legacyPath string) {
	if _, err := os.Stat(legacyPath); err != nil {
		return // nothing live to move aside
	}
	renamed := legacyPath + fmt.Sprintf(".migrated-%d", time.Now().UTC().Unix())
	if err := os.Rename(legacyPath, renamed); err != nil {
		slog.Error("scheduler: backlog migrated but the legacy jobs file could not be moved aside; later opens ignore it",
			"path", legacyPath, "rename_target", renamed, "error", err)
		return
	}
	slog.Info("scheduler: legacy jobs.json backlog migrated",
		"path", legacyPath, "quarantined_to", renamed)
}

// legacyRowLabel best-effort names a malformed legacy row for the fail-closed
// error: the row's id field when readable, else its positional index.
func legacyRowLabel(enc json.RawMessage, index int, idField string) string {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(enc, &probe); err == nil {
		var id string
		if inner, ok := probe[idField]; ok && json.Unmarshal(inner, &id) == nil && id != "" {
			return id
		}
	}
	return fmt.Sprintf("#%d", index)
}

// replaceMetaRow rewrites the single meta row (meta holds exactly one row).
// migratedAt may be empty for a NULL (not-yet-migrated store).
func replaceMetaRow(tx *sql.Tx, updatedAt, migratedAt string) error {
	if _, err := tx.Exec(`DELETE FROM meta`); err != nil {
		return fmt.Errorf("delete meta row: %w", err)
	}
	var migratedArg any
	if migratedAt != "" {
		migratedArg = migratedAt
	}
	_, err := tx.Exec(`INSERT INTO meta(version, updated_at, migrated_at) VALUES(?, ?, ?)`,
		currentStoreVersion, updatedAt, migratedArg)
	return err
}

// touchMetaRow rewrites the single meta row's updated_at stamp, PRESERVING
// the migrated_at marker and the interchange version. Used by every
// persistUnlocked write; the marker surviving is what makes the backlog
// transfer one-time across reopens. meta holds exactly one row: a store that
// never migrated still needs its row created here (fresh-db first write).
func touchMetaRow(tx *sql.Tx, updatedAt string) error {
	res, err := tx.Exec(`UPDATE meta SET version = ?, updated_at = ?`,
		currentStoreVersion, updatedAt)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		_, err = tx.Exec(`INSERT INTO meta(version, updated_at, migrated_at) VALUES(?, ?, NULL)`,
			currentStoreVersion, updatedAt)
	}
	return err
}
