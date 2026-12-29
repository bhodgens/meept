package archive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
)

// Recover completes interrupted rollover and thaw transitions described by
// the hot ledger, then reports archive-resident sessions with no ledger row
// (orphans) without touching them:
//
//   - committing: if the archive already holds the session, delete the hot
//     rows and mark the ledger done; if the archive copy never committed,
//     roll the ledger claim back (hot rows untouched).
//   - thawing: if the hot copy landed, delete the archive rows and the
//     ledger row; if it did not land, restore the ledger to done (the
//     archive remains authoritative).
//   - done: no work.
//
// Recover is idempotent; a second run completes nothing.
func (m *Manager) Recover(ctx context.Context) (*RecoverReport, error) {
	if m == nil || m.hotDB == nil {
		return nil, fmt.Errorf("archive: nil manager")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	report := &RecoverReport{
		CompletedRollovers:    []string{},
		CompletedThaws:        []string{},
		OrphanArchiveSessions: []string{},
	}
	entries, err := listLedger(ctx, m.hotDB)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		switch entry.State {
		case LedgerStateCommitting:
			completed, err := m.recoverCommitting(ctx, entry)
			if err != nil {
				return report, err
			}
			if completed {
				report.CompletedRollovers = append(report.CompletedRollovers, entry.SessionID)
			}
		case LedgerStateThawing:
			completed, err := m.recoverThawing(ctx, entry)
			if err != nil {
				return report, err
			}
			if completed {
				report.CompletedThaws = append(report.CompletedThaws, entry.SessionID)
			}
		case LedgerStateDone:
			// Archive-resident session; nothing pending.
		}
	}
	orphans, err := m.scanOrphanArchiveSessions(ctx)
	if err != nil {
		return report, err
	}
	report.OrphanArchiveSessions = orphans
	sort.Strings(report.CompletedRollovers)
	sort.Strings(report.CompletedThaws)
	sort.Strings(report.OrphanArchiveSessions)
	return report, nil
}

// recoverCommitting finishes a rollover whose archive copy committed but
// whose hot delete (and/or done flip) did not.
func (m *Manager) recoverCommitting(ctx context.Context, entry ledgerRow) (bool, error) {
	path := m.archivePath(entry.ArchiveFile)
	if !archiveFileExists(path) {
		return false, m.rollbackLedgerClaim(ctx, entry.SessionID)
	}
	adb, err := openArchiveWrite(path)
	if err != nil {
		return false, err
	}
	defer closeArchive(adb)

	hasSession, err := archiveHasSession(ctx, adb, entry.SessionID)
	if err != nil {
		return false, err
	}
	if !hasSession {
		// Archive copy never committed (crash between ledger claim and copy
		// commit). Hot still owns the session; release the claim so a later
		// rollover can retry.
		return false, m.rollbackLedgerClaim(ctx, entry.SessionID)
	}

	tx, err := m.hotDB.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("archive: recover committing begin: %w", err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) {
			logDebug("archive: rollback recover committing", "error", rErr)
		}
	}()
	if err := deleteAggregateTx(ctx, tx, entry.SessionID); err != nil {
		return false, err
	}
	if err := setLedgerStateDone(ctx, tx, entry.SessionID, m.nowUTC()); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("archive: recover committing commit: %w", err)
	}
	return true, nil
}

// rollbackLedgerClaim removes a committing ledger row when its archive copy
// never committed. When the hot session is also gone the row is left as a
// visible marker instead of silently dropping the only record.
func (m *Manager) rollbackLedgerClaim(ctx context.Context, sessionID string) error {
	hasHot, err := m.hotHasSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if !hasHot {
		return nil
	}
	return deleteLedgerRowDB(ctx, m.hotDB, sessionID)
}

// recoverThawing completes an interrupted thaw: the hot copy exists under
// remapped message ids, so delete the archive rows and the ledger row.
func (m *Manager) recoverThawing(ctx context.Context, entry ledgerRow) (bool, error) {
	hasHot, err := m.hotHasSession(ctx, entry.SessionID)
	if err != nil {
		return false, err
	}
	path := m.archivePath(entry.ArchiveFile)
	if !hasHot {
		// Thaw never landed in hot: archive stays authoritative. Revert the
		// ledger to done when the archive still holds the session.
		if archiveFileExists(path) {
			adb, err := openArchiveWrite(path)
			if err != nil {
				return false, err
			}
			hasArchive, probeErr := archiveHasSession(ctx, adb, entry.SessionID)
			closeArchive(adb)
			if probeErr != nil {
				return false, probeErr
			}
			if hasArchive {
				if err := setLedgerState(ctx, m.hotDB, entry.SessionID, LedgerStateDone, m.nowUTC()); err != nil {
					return false, err
				}
			}
		}
		return false, nil
	}

	if archiveFileExists(path) {
		adb, err := openArchiveWrite(path)
		if err != nil {
			return false, err
		}
		hasArchive, probeErr := archiveHasSession(ctx, adb, entry.SessionID)
		if probeErr != nil {
			closeArchive(adb)
			return false, probeErr
		}
		if hasArchive {
			tx, err := adb.BeginTx(ctx, nil)
			if err != nil {
				closeArchive(adb)
				return false, fmt.Errorf("archive: recover thawing begin: %w", err)
			}
			deleteErr := deleteAggregateTx(ctx, tx, entry.SessionID)
			if deleteErr == nil {
				deleteErr = tx.Commit()
			}
			if deleteErr != nil {
				if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) {
					logDebug("archive: rollback recover thawing", "error", rErr)
				}
				closeArchive(adb)
				return false, fmt.Errorf("archive: recover thawing delete archive rows: %w", deleteErr)
			}
		}
		closeArchive(adb)
	}
	if err := deleteLedgerRowDB(ctx, m.hotDB, entry.SessionID); err != nil {
		return false, err
	}
	return true, nil
}

// scanOrphanArchiveSessions reports archive-resident session ids that have no
// ledger row (Q2: reported, left untouched).
func (m *Manager) scanOrphanArchiveSessions(ctx context.Context) ([]string, error) {
	ledgerSet, err := ledgerSessionSet(ctx, m.hotDB)
	if err != nil {
		return nil, err
	}
	paths, err := filepath.Glob(filepath.Join(m.archiveDir, "sessions-*.db"))
	if err != nil {
		return nil, fmt.Errorf("archive: glob archive dir: %w", err)
	}
	sort.Strings(paths)
	orphans := map[string]bool{}
	for _, path := range paths {
		adb, err := openArchiveReadOnly(path)
		if err != nil {
			return nil, err
		}
		hasSessions, probeErr := tableExists(ctx, adb, "sessions")
		if probeErr != nil || !hasSessions {
			closeArchive(adb)
			if probeErr != nil {
				return nil, probeErr
			}
			continue
		}
		rows, qErr := adb.QueryContext(ctx, `SELECT id FROM sessions`)
		if qErr != nil {
			closeArchive(adb)
			return nil, fmt.Errorf("archive: list archive sessions in %s: %w", filepath.Base(path), qErr)
		}
		for rows.Next() {
			var id string
			if sErr := rows.Scan(&id); sErr != nil {
				if cErr := rows.Close(); cErr != nil {
					logDebug("archive: close orphan rows", "error", cErr)
				}
				closeArchive(adb)
				return nil, fmt.Errorf("archive: scan archive session id: %w", sErr)
			}
			if !ledgerSet[id] {
				orphans[id] = true
			}
		}
		if rErr := rows.Err(); rErr != nil {
			if cErr := rows.Close(); cErr != nil {
				logDebug("archive: close orphan rows", "error", cErr)
			}
			closeArchive(adb)
			return nil, fmt.Errorf("archive: iterate archive sessions in %s: %w", filepath.Base(path), rErr)
		}
		if cErr := rows.Close(); cErr != nil {
			closeArchive(adb)
			return nil, fmt.Errorf("archive: close archive session rows: %w", cErr)
		}
		closeArchive(adb)
	}
	out := make([]string, 0, len(orphans))
	for id := range orphans {
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}
