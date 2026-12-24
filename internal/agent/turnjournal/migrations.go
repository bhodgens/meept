package turnjournal

// Issue #312: one-time migration for PRE-#257 journals.
//
// Before #257 (merge 0db8583b2, commit 340dc4d8b) the writer closed the
// run after EVERY step-job round, so a multi-round turn in an old
// turnjournal.db carries a run_closed row after its first job even if it
// never terminalized. OpenRuns excludes any turn with a close row, so
// such a turn is invisible to boot rehydrate: a crash mid-later-round
// lost the journal checkpoint (queue reclaim remained the only resume
// path). New writes are already turn-terminal-correct and never produce
// this shape again — only legacy rows need fixing.
//
// The migration runs ONCE at journal open (store construction, which
// happens before boot rehydrate and before PruneClosedRuns, so the
// boot-time retention sweep re-runs over the migrated rows exactly as
// the issue's fix shape prescribes). It is versioned via PRAGMA
// user_version — the repo's migration convention (internal/task uses
// the same gate) — and idempotent: the DELETE's WHERE clause matches
// nothing on a migrated or new-shape database, and the version gate
// skips the statement entirely on every subsequent open.
//
// Stale-row rule (issue #312 revisit semantics): a run_closed row is
// stale when, within the SAME turn,
//
//  1. a step_started/step_completed row exists with a LATER created_at
//     than the close (activity continued after the close — a terminal
//     close is normally the turn's final row, so the turn-terminal close
//     of a terminalized turn is NEVER matched). Known accepted race: a
//     detached zombie-attempt OnStepComplete (writer.go record() runs on
//     context.Background(), best-effort — the completionFreshChecker
//     guard applies to events, not journal appends) can land a step row
//     AFTER a legitimate close; the migration then deletes that close.
//     The consequence is bounded and self-healing: the turn re-enters
//     OpenRuns, boot rehydrate hits the queue-completed branch and
//     re-writes the close with a Warn (daemon.go re-close path), and a
//     terminal task row is outside RecoverStaleTasks' sweep filter.
//     Documented per the 2026-12-24 regression review (finding #312-5),
//     AND
//  2. the turn carries >= 2 distinct step_ids among its step rows —
//     the issue's "only rows for turns with >= 2 distinct job rounds"
//     guard, proxied on the only round signal the journal stores: a
//     per-round close can only be followed by a later round's step, and
//     distinct step_ids are what the multi-round shape looks like in
//     rows (one step per round, resumed at the next step), AND
//  3. the turn has a run_started row — without one, deleting the close
//     cannot make the turn visible to OpenRuns anyway (OpenRuns keys on
//     run_started), so the migration never deletes rows that only
//     change READ semantics without a resume benefit.
//
// A turn with BOTH a stale per-round close and a real terminal close
// (the legacy completed multi-round shape: close1, round-2 steps,
// close2) loses only close1 — close2 has no later activity and stays,
// so the terminalized turn remains excluded from OpenRuns.

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
)

// journalSchemaVersion is the user_version every freshly opened/created
// turnjournal.db carries. 1 = the #312 stale-close migration applied.
const journalSchemaVersion = 1

// staleRoundCloseDelete deletes the pre-#257 per-round close rows. It
// matches NO row on a database whose writes were produced by the
// turn-terminal contract (#257+): a terminal close is the last row of
// its turn, and a single-round turn has < 2 distinct step_ids.
const staleRoundCloseDelete = `
DELETE FROM turn_journal
WHERE kind = 'run_closed'
  AND EXISTS (
      SELECT 1 FROM turn_journal s
      WHERE s.turn_id = turn_journal.turn_id
        AND s.kind IN ('step_started', 'step_completed')
        AND s.created_at > turn_journal.created_at
  )
  AND (
      SELECT COUNT(DISTINCT d.step_id) FROM turn_journal d
      WHERE d.turn_id = turn_journal.turn_id
        AND d.kind IN ('step_started', 'step_completed')
  ) >= 2
  AND EXISTS (
      SELECT 1 FROM turn_journal r
      WHERE r.turn_id = turn_journal.turn_id
        AND r.kind = 'run_started'
  )`

// applyJournalMigrations gates the versioned one-time migrations on
// PRAGMA user_version. Called from NewSQLiteJournal right after the
// C1 schema runs. An already-migrated database performs NO writes at
// all (pin: new-shape databases stay byte-unchanged across reopens).
//
// The DELETE and the version bump share one transaction: either both
// land or neither does, and a crash between opens re-runs the whole
// gated block. The DELETE is idempotent by construction, so even the
// pre-bump crash state converges on the next open.
func applyJournalMigrations(db *sql.DB, logger *slog.Logger) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("turnjournal: read schema version: %w", err)
	}
	if version >= journalSchemaVersion {
		return nil
	}

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("turnjournal: begin migration tx: %w", err)
	}
	defer func() {
		// After Commit this is sql.ErrTxDone (the tx is settled, the
		// rollback a no-op); any OTHER rollback failure is worth a
		// Warn — the open fails either way and the rows stay for the
		// next boot.
		if rerr := tx.Rollback(); rerr != nil && !errors.Is(rerr, sql.ErrTxDone) {
			logger.Warn("turn journal: migration tx rollback failed", "error", rerr)
		}
	}()

	res, err := tx.Exec(staleRoundCloseDelete)
	if err != nil {
		return fmt.Errorf("turnjournal: migrate #312 stale round closes: %w", err)
	}
	var deleted int64
	if n, err := res.RowsAffected(); err == nil {
		deleted = n
	}
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, journalSchemaVersion)); err != nil {
		return fmt.Errorf("turnjournal: set schema version: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("turnjournal: commit migration tx: %w", err)
	}

	if deleted > 0 {
		logger.Info("turn journal: migrated pre-#257 per-round run_closed rows (issue #312)",
			"deleted", deleted,
			"from_version", version,
			"to_version", journalSchemaVersion,
		)
	} else {
		logger.Info("turn journal: schema version applied",
			"from_version", version,
			"to_version", journalSchemaVersion,
		)
	}
	return nil
}
