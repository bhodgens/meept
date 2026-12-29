package task

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// MigrateSessionLinks rewrites legacy session_tasks rows keyed by a
// non-canonical id (a conversation id) to the canonical session id reported
// by resolve. Rows whose key cannot be resolved are kept verbatim (never
// dropped). When the canonical (session_id, task_id) pair already exists
// beside the legacy row, the pair is merged: the canonical row survives and
// the legacy duplicate is removed, so the composite primary key is never
// violated. The returned count is the number of legacy rows rewritten or
// merged; an idempotent re-run returns 0.
func (s *Store) MigrateSessionLinks(ctx context.Context, resolve func(legacyKey string) (canonicalSessionID string, ok bool)) (int, error) {
	if s == nil || s.db == nil {
		return 0, errors.New("migrate session links: nil store")
	}
	if resolve == nil {
		return 0, nil
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	keys, err := s.sessionLinkKeys(ctx)
	if err != nil {
		return 0, err
	}

	type linkRewrite struct{ legacy, canonical string }
	var rewrites []linkRewrite
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if key == "" {
			continue
		}
		canonical, ok := resolve(key)
		if !ok || canonical == "" || canonical == key {
			continue
		}
		rewrites = append(rewrites, linkRewrite{legacy: key, canonical: canonical})
	}
	if len(rewrites) == 0 {
		return 0, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("migrate session links: begin: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
				s.logger.Warn("migrate session links: rollback failed", "error", rbErr)
			}
		}
	}()

	total := 0
	for _, rw := range rewrites {
		var legacyRows int
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM session_tasks WHERE session_id = ?`, rw.legacy,
		).Scan(&legacyRows); err != nil {
			return 0, fmt.Errorf("migrate session links: count legacy rows: %w", err)
		}
		if legacyRows == 0 {
			continue
		}
		// Rewrite non-colliding rows to the canonical id. Rows whose
		// (canonical, task_id) pair already exists are ignored by OR
		// IGNORE and then removed below (merge into the existing row).
		if _, err := tx.ExecContext(ctx,
			`UPDATE OR IGNORE session_tasks SET session_id = ? WHERE session_id = ?`,
			rw.canonical, rw.legacy,
		); err != nil {
			return 0, fmt.Errorf("migrate session links: rewrite %q -> %q: %w", rw.legacy, rw.canonical, err)
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM session_tasks WHERE session_id = ?`, rw.legacy,
		); err != nil {
			return 0, fmt.Errorf("migrate session links: drop legacy %q: %w", rw.legacy, err)
		}
		total += legacyRows
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("migrate session links: commit: %w", err)
	}
	committed = true

	if total > 0 {
		s.logger.Info("Session task links migrated to canonical session ids", "rows", total)
	}
	return total, nil
}

// sessionLinkKeys returns the distinct session_id values currently present in
// session_tasks.
func (s *Store) sessionLinkKeys(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT session_id FROM session_tasks`)
	if err != nil {
		return nil, fmt.Errorf("migrate session links: list keys: %w", err)
	}
	defer rows.Close()

	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, fmt.Errorf("migrate session links: scan key: %w", err)
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("migrate session links: iterate keys: %w", err)
	}
	return keys, nil
}
