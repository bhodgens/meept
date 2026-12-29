package archive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
)

// Ledger states (GC10). committing: archive copy committed, hot rows pending
// delete. done: hot rows deleted, session archive-resident. thawing: hot copy
// committed, archive rows pending delete; the ledger row is deleted when the
// thaw completes.
const (
	LedgerStateCommitting = "committing"
	LedgerStateDone       = "done"
	LedgerStateThawing    = "thawing"
)

const ledgerSchema = `
CREATE TABLE IF NOT EXISTS session_rollover_ledger (
	session_id TEXT PRIMARY KEY,
	archive_file TEXT NOT NULL,
	state TEXT NOT NULL,
	message_id_map_json TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);`

type ledgerRow struct {
	SessionID    string
	ArchiveFile  string
	State        string
	MessageIDMap string
	CreatedAt    string
	UpdatedAt    string
}

// ensureLedgerSchema creates the hot rollover ledger table if needed.
func ensureLedgerSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return fmt.Errorf("archive: ledger requires non-nil db")
	}
	if _, err := db.ExecContext(ctx, ledgerSchema); err != nil {
		return fmt.Errorf("archive: create session_rollover_ledger: %w", err)
	}
	return nil
}

// claimLedgerCommitting inserts the committing ledger row for a rollover.
// It returns false when a ledger row already exists for the session (a
// concurrent or interrupted rollover owns it).
func claimLedgerCommitting(ctx context.Context, db *sql.DB, sessionID, archiveFile string, now time.Time) (bool, error) {
	iso := migrate.IsoTime(now)
	res, err := db.ExecContext(ctx, `
		INSERT INTO session_rollover_ledger
			(session_id, archive_file, state, message_id_map_json, created_at, updated_at)
		VALUES (?, ?, ?, '', ?, ?)
		ON CONFLICT(session_id) DO NOTHING`,
		sessionID, archiveFile, LedgerStateCommitting, iso, iso)
	if err != nil {
		return false, fmt.Errorf("archive: claim ledger %s: %w", sessionID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("archive: claim ledger %s rows: %w", sessionID, err)
	}
	return n == 1, nil
}

// setLedgerStateDone flips a ledger row to done inside the hot delete tx.
func setLedgerStateDone(ctx context.Context, tx *sql.Tx, sessionID string, now time.Time) error {
	res, err := tx.ExecContext(ctx,
		`UPDATE session_rollover_ledger SET state = ?, updated_at = ? WHERE session_id = ?`,
		LedgerStateDone, migrate.IsoTime(now), sessionID)
	if err != nil {
		return fmt.Errorf("archive: mark ledger %s done: %w", sessionID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("archive: ledger %s rows affected: %w", sessionID, err)
	}
	if n != 1 {
		return fmt.Errorf("archive: ledger %s done updated %d rows, want 1", sessionID, n)
	}
	return nil
}

// setLedgerState resets a ledger row to an earlier/target state (used by
// recovery when a thaw never landed in hot).
func setLedgerState(ctx context.Context, db *sql.DB, sessionID, state string, now time.Time) error {
	res, err := db.ExecContext(ctx,
		`UPDATE session_rollover_ledger SET state = ?, updated_at = ? WHERE session_id = ?`,
		state, migrate.IsoTime(now), sessionID)
	if err != nil {
		return fmt.Errorf("archive: set ledger %s state %s: %w", sessionID, state, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("archive: set ledger %s rows: %w", sessionID, err)
	}
	if n != 1 {
		return fmt.Errorf("archive: set ledger %s state %s affected %d rows, want 1", sessionID, state, n)
	}
	return nil
}

// deleteLedgerRowDB removes a ledger row (executor is the hot db).
func deleteLedgerRowDB(ctx context.Context, db *sql.DB, sessionID string) error {
	if _, err := db.ExecContext(ctx,
		`DELETE FROM session_rollover_ledger WHERE session_id = ?`, sessionID); err != nil {
		return fmt.Errorf("archive: delete ledger %s: %w", sessionID, err)
	}
	return nil
}

// listLedger returns all ledger rows ordered by session id.
func listLedger(ctx context.Context, db *sql.DB) ([]ledgerRow, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT session_id, archive_file, state, message_id_map_json, created_at, updated_at
		FROM session_rollover_ledger ORDER BY session_id`)
	if err != nil {
		return nil, fmt.Errorf("archive: list ledger: %w", err)
	}
	defer rows.Close()
	var out []ledgerRow
	for rows.Next() {
		var r ledgerRow
		if err := rows.Scan(&r.SessionID, &r.ArchiveFile, &r.State, &r.MessageIDMap, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, fmt.Errorf("archive: scan ledger: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("archive: iterate ledger: %w", err)
	}
	return out, nil
}

// ledgerSessionSet returns the set of session ids with any ledger row.
func ledgerSessionSet(ctx context.Context, db *sql.DB) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT session_id FROM session_rollover_ledger`)
	if err != nil {
		return nil, fmt.Errorf("archive: claim ledger sessions: %w", err)
	}
	defer rows.Close()
	set := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("archive: scan ledger session: %w", err)
		}
		set[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("archive: iterate ledger sessions: %w", err)
	}
	return set, nil
}

// sqlRunner is satisfied by *sql.DB and *sql.Tx.
type sqlRunner interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

var (
	_ sqlRunner = (*sql.DB)(nil)
	_ sqlRunner = (*sql.Tx)(nil)
)

// tableExists reports whether table exists in the connection's database.
func tableExists(ctx context.Context, q sqlRunner, table string) (bool, error) {
	var name string
	err := q.QueryRowContext(ctx,
		`SELECT name FROM sqlite_master WHERE type IN ('table', 'view') AND name = ?`, table).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("archive: probe table %s: %w", table, err)
	}
	return true, nil
}

// tableColumns returns the column names of table via pragma_table_info.
func tableColumns(ctx context.Context, q sqlRunner, table string) ([]string, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT name FROM pragma_table_info(?) ORDER BY cid`, table)
	if err != nil {
		return nil, fmt.Errorf("archive: table_info(%s): %w", table, err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("archive: scan table_info(%s): %w", table, err)
		}
		cols = append(cols, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("archive: iterate table_info(%s): %w", table, err)
	}
	return cols, nil
}

// archiveHasSession reports whether the archive file holds a sessions row for
// sessionID.
func archiveHasSession(ctx context.Context, db *sql.DB, sessionID string) (bool, error) {
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions WHERE id = ?`, sessionID).Scan(&n); err != nil {
		return false, fmt.Errorf("archive: probe session %s: %w", sessionID, err)
	}
	return n > 0, nil
}

// hotHasSession reports whether the hot store still holds sessionID.
func (m *Manager) hotHasSession(ctx context.Context, sessionID string) (bool, error) {
	var n int
	if err := m.hotDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions WHERE id = ?`, sessionID).Scan(&n); err != nil {
		return false, fmt.Errorf("archive: probe hot session %s: %w", sessionID, err)
	}
	return n > 0, nil
}

// countSessionsInArchive returns the number of sessions rows in an archive.
func countSessionsInArchive(ctx context.Context, db *sql.DB) (int, error) {
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions`).Scan(&n); err != nil {
		return 0, fmt.Errorf("archive: count archive sessions: %w", err)
	}
	return n, nil
}

// logDebug is a tiny indirection so callers can log structured details
// without repeating the slog import pattern.
func logDebug(msg string, args ...any) {
	slog.Debug(msg, args...)
}
