package session

// verify_fix.go implements the C-F2 safe repair engine (master GC8, feature
// F7b, contract C-F2). It sits beside verify.go's read-only checker and is
// the ONLY write path behind `meept session verify --fix`.
//
// The repair set is deliberately small and is exactly the safe list from the
// contract:
//
//	TREE_PARENT_MISSING     re-chain the message by id order within its session
//	LEAF_DANGLING           leaf = max-id main-branch message tip
//	LEAF_CROSS_SESSION      leaf = max-id main-branch message tip
//	FTS_MISSING_ROW         reindex missing porter + trigram rows
//	FTS_ORPHAN_ROW          delete orphan porter + trigram rows
//	ORPHAN_PROJECTION       delete orphan session_projection_cache rows
//	ORPHAN_DESCRIPTOR       delete orphan child_descriptors rows
//	ORPHAN_VECTOR           delete orphan session_message_vectors rows
//	SCHEMA_VERSION_RANGE    MigrateSchema per row when the stored version is behind
//
// Everything else is REPORT-ONLY and is never mutated here:
// TREE_CYCLE, TREE_PARENT_CROSS_SESSION (cycles and cross-session parents are
// never auto-merged), TOOLCALL_*, TS_BAD_*, PROJECTION_WATERMARK, and a
// stored-newer SCHEMA_VERSION_RANGE (MigrateSchema refuses it by design).
//
// VerifyAndFix snapshots findings, applies only repairs for codes in the safe
// set (scoped to the caller's VerifyOptions.SessionID exactly like the
// checker), then re-runs VerifyStore with the caller's options and returns
// the post-repair report plus per-code repair counts.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// verifyMainBranch is the branch name whose tip becomes the repaired leaf.
const verifyMainBranch = "main"

// VerifyAndFix runs the read-only checker with warnings included, applies
// the C-F2 safe repair set to the findings in scope, and re-verifies with
// the caller's options. It returns per-code repair counts (rows changed for
// row-level repairs, sessions migrated for SCHEMA_VERSION_RANGE) and the
// post-repair report.
//
// The initial scan forces IncludeWarnings on so the safe warn classes (FTS
// drift, orphan side-table rows) are visible for repair even when the caller
// asked for an errors-only report; the returned report honors opts as given.
func VerifyAndFix(ctx context.Context, store *SQLiteStore, opts VerifyOptions) (map[string]int, *VerifyReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if store == nil || store.db == nil {
		return nil, nil, fmt.Errorf("session: verify fix requires an open SQLite store")
	}

	scanOpts := opts
	scanOpts.IncludeWarnings = true
	initial, err := VerifyStore(ctx, store.db, scanOpts)
	if err != nil {
		return nil, nil, err
	}

	repaired := make(map[string]int)
	// The repair pass writes sessions.db in place. Take the store's write
	// mutex for the whole snapshot-and-repair section, exactly like every
	// store write does: the repairs re-chain parent_id / leaf pointers from
	// ids read inside this section, so an in-process writer
	// (AppendMessage and friends hold mu) must not interleave with it
	// (L-3). The CLI additionally refuses --fix behind a live daemon
	// (refuseFixUnderLiveDaemon), so this closes the in-process hole for
	// any future caller (e.g. an RPC-backed fix verb).
	if err := func() error {
		store.mu.Lock()
		defer store.mu.Unlock()
		return applyVerifySafeRepairs(ctx, store, opts.SessionID, initial.Findings, repaired)
	}(); err != nil {
		return nil, nil, err
	}

	report, err := VerifyStore(ctx, store.db, opts)
	if err != nil {
		return nil, nil, err
	}
	return repaired, report, nil
}

// applyVerifySafeRepairs applies the safe repair set for the given findings.
// Repairs run in dependency order: schema migration first (future hops may
// transform rows), then tree parent re-chaining, then leaf pointers (which
// depend on the repaired tree), then FTS reindex (message UPDATE triggers may
// have touched the mirrors), then orphan side-table deletes.
func applyVerifySafeRepairs(ctx context.Context, store *SQLiteStore, scope string, findings []Finding, repaired map[string]int) error {
	db := store.db

	parentMissing := make(map[string]map[int64]struct{})
	leafRepair := make(map[string]string)
	ftsMissing := make(map[int64]struct{})
	ftsOrphan := false
	orphanProjection := make(map[string]struct{})
	orphanDescriptor := false
	orphanVectors := make(map[int64]struct{})
	schemaSessions := make(map[string]struct{})

	for _, f := range findings {
		switch f.Code {
		case codeTreeParentMissing:
			if parentMissing[f.SessionID] == nil {
				parentMissing[f.SessionID] = make(map[int64]struct{})
			}
			parentMissing[f.SessionID][f.MessageID] = struct{}{}
		case codeLeafDangling, codeLeafCrossSession:
			leafRepair[f.SessionID] = f.Code
		case codeFTSMissingRow:
			ftsMissing[f.MessageID] = struct{}{}
		case codeFTSOrphanRow:
			ftsOrphan = true
		case codeOrphanProjection:
			if f.SessionID != "" {
				orphanProjection[f.SessionID] = struct{}{}
			}
		case codeOrphanDescriptor:
			orphanDescriptor = true
		case codeOrphanVector:
			orphanVectors[f.MessageID] = struct{}{}
		case codeSchemaVersionRange:
			schemaSessions[f.SessionID] = struct{}{}
		default:
			// Report-only codes are intentionally never mutated.
		}
	}

	// 1. SCHEMA_VERSION_RANGE: MigrateSchema per row when behind the build
	// version. Stored-newer / negative versions are report-only (MigrateSchema
	// refuses them; never rewrite a future format's rows).
	for _, sid := range slices.Sorted(maps.Keys(schemaSessions)) {
		ver, err := store.GetSchemaVersion(sid)
		if err != nil {
			if errors.Is(err, ErrSessionNotFound) {
				continue
			}
			return fmt.Errorf("session: verify fix read schema_version for %s: %w", sid, err)
		}
		if ver < 0 || ver >= SessionFormatVersion {
			continue
		}
		if err := store.MigrateSchema(sid); err != nil {
			return fmt.Errorf("session: verify fix migrate schema for %s: %w", sid, err)
		}
		repaired[codeSchemaVersionRange]++
	}

	// 2. TREE_PARENT_MISSING: re-chain by id order within the session.
	for _, sid := range slices.Sorted(maps.Keys(parentMissing)) {
		ids, err := verifySessionMessageIDs(ctx, db, sid)
		if err != nil {
			return err
		}
		prev := make(map[int64]int64, len(ids))
		var lastID int64
		for _, id := range ids {
			if lastID != 0 {
				prev[id] = lastID
			}
			lastID = id
		}
		for _, mid := range slices.Sorted(maps.Keys(parentMissing[sid])) {
			var newParent any
			if p, ok := prev[mid]; ok {
				newParent = p
			}
			res, err := db.ExecContext(ctx,
				`UPDATE session_messages SET parent_id = ? WHERE id = ?`, newParent, mid)
			if err != nil {
				return fmt.Errorf("session: verify fix re-chain message %d: %w", mid, err)
			}
			n, err := res.RowsAffected()
			if err != nil {
				return fmt.Errorf("session: verify fix re-chain rows affected %d: %w", mid, err)
			}
			repaired[codeTreeParentMissing] += int(n)
		}
	}

	// 3. LEAF_DANGLING / LEAF_CROSS_SESSION: leaf = max-id main-branch tip.
	for _, sid := range slices.Sorted(maps.Keys(leafRepair)) {
		code := leafRepair[sid]
		var tip int64
		err := db.QueryRowContext(ctx, `
			SELECT id FROM session_messages
			WHERE session_id = ?
			  AND (branch_id IS NULL OR branch_id = '' OR branch_id = ?)
			ORDER BY id DESC LIMIT 1`, sid, verifyMainBranch).Scan(&tip)
		if errors.Is(err, sql.ErrNoRows) {
			res, execErr := db.ExecContext(ctx,
				`UPDATE sessions SET leaf_message_id = NULL WHERE id = ?`, sid)
			if execErr != nil {
				return fmt.Errorf("session: verify fix clear dangling leaf %s: %w", sid, execErr)
			}
			n, rowsErr := res.RowsAffected()
			if rowsErr != nil {
				return fmt.Errorf("session: verify fix clear dangling leaf rows %s: %w", sid, rowsErr)
			}
			repaired[code] += int(n)
			continue
		}
		if err != nil {
			return fmt.Errorf("session: verify fix resolve leaf tip %s: %w", sid, err)
		}
		res, err := db.ExecContext(ctx,
			`UPDATE sessions SET leaf_message_id = ? WHERE id = ?`, tip, sid)
		if err != nil {
			return fmt.Errorf("session: verify fix set leaf %s: %w", sid, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("session: verify fix set leaf rows %s: %w", sid, err)
		}
		repaired[code] += int(n)
	}

	// 4. FTS_MISSING_ROW / FTS_ORPHAN_ROW: reindex porter + trigram mirrors.
	if ftsOrphan || len(ftsMissing) > 0 {
		if err := repairVerifyFTS(ctx, db, scope, ftsMissing, ftsOrphan, repaired); err != nil {
			return err
		}
	}

	// 5. ORPHAN_PROJECTION: delete projection-cache rows for missing sessions.
	for _, sid := range slices.Sorted(maps.Keys(orphanProjection)) {
		res, err := db.ExecContext(ctx, `
			DELETE FROM session_projection_cache
			WHERE session_id = ?
			  AND NOT EXISTS (SELECT 1 FROM sessions WHERE id = ?)`, sid, sid)
		if err != nil {
			return fmt.Errorf("session: verify fix delete orphan projection %s: %w", sid, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("session: verify fix delete orphan projection rows %s: %w", sid, err)
		}
		repaired[codeOrphanProjection] += int(n)
	}

	// 6. ORPHAN_DESCRIPTOR: delete descriptor rows referencing missing sessions.
	if orphanDescriptor {
		res, err := db.ExecContext(ctx, `
			DELETE FROM child_descriptors
			WHERE NOT EXISTS (
			    SELECT 1 FROM sessions s WHERE s.id = child_descriptors.parent_session_id)
			   OR (COALESCE(child_descriptors.session_id, '') != ''
			       AND NOT EXISTS (
			           SELECT 1 FROM sessions s WHERE s.id = child_descriptors.session_id))`)
		if err != nil {
			return fmt.Errorf("session: verify fix delete orphan descriptors: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("session: verify fix delete orphan descriptor rows: %w", err)
		}
		repaired[codeOrphanDescriptor] += int(n)
	}

	// 7. ORPHAN_VECTOR: delete vector rows for missing messages.
	for _, mid := range slices.Sorted(maps.Keys(orphanVectors)) {
		res, err := db.ExecContext(ctx,
			`DELETE FROM session_message_vectors WHERE message_id = ?`, mid)
		if err != nil {
			return fmt.Errorf("session: verify fix delete orphan vector %d: %w", mid, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("session: verify fix delete orphan vector rows %d: %w", mid, err)
		}
		repaired[codeOrphanVector] += int(n)
	}

	return nil
}

// verifySessionMessageIDs returns a session's message ids in ascending order.
func verifySessionMessageIDs(ctx context.Context, db *sql.DB, sessionID string) ([]int64, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT id FROM session_messages WHERE session_id = ? ORDER BY id ASC`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("session: verify fix load message ids for %s: %w", sessionID, err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("session: verify fix scan message id for %s: %w", sessionID, err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("session: verify fix iterate message ids for %s: %w", sessionID, err)
	}
	return ids, nil
}

// repairVerifyFTS reindexes the porter and trigram FTS mirrors: it deletes
// orphan rows and inserts rows missing for the flagged messages. Each table
// is probed first so a store without the mirror is a silent no-op.
func repairVerifyFTS(ctx context.Context, db *sql.DB, scope string, missing map[int64]struct{}, orphans bool, repaired map[string]int) error {
	porterOK, err := verifyTableExists(ctx, db, verifyFTSMessagesTable)
	if err != nil {
		return err
	}
	trigramOK, err := verifyTableExists(ctx, db, verifyFTSTrigramTable)
	if err != nil {
		return err
	}

	if orphans {
		if porterOK {
			q := `DELETE FROM session_messages_fts
			      WHERE CAST(message_id AS INTEGER) NOT IN (SELECT id FROM session_messages)`
			args := []any{}
			if scope != "" {
				q += ` AND session_id = ?`
				args = append(args, scope)
			}
			res, err := db.ExecContext(ctx, q, args...)
			if err != nil {
				return fmt.Errorf("session: verify fix delete orphan porter fts rows: %w", err)
			}
			n, err := res.RowsAffected()
			if err != nil {
				return fmt.Errorf("session: verify fix delete orphan porter fts rows affected: %w", err)
			}
			repaired[codeFTSOrphanRow] += int(n)
		}
		if trigramOK && scope == "" {
			res, err := db.ExecContext(ctx,
				`DELETE FROM session_messages_fts_trigram
				 WHERE rowid NOT IN (SELECT id FROM session_messages)`)
			if err != nil {
				return fmt.Errorf("session: verify fix delete orphan trigram fts rows: %w", err)
			}
			n, err := res.RowsAffected()
			if err != nil {
				return fmt.Errorf("session: verify fix delete orphan trigram fts rows affected: %w", err)
			}
			repaired[codeFTSOrphanRow] += int(n)
		}
	}

	for _, mid := range slices.Sorted(maps.Keys(missing)) {
		var sid, role, content string
		err := db.QueryRowContext(ctx,
			`SELECT session_id, role, content FROM session_messages WHERE id = ?`, mid).
			Scan(&sid, &role, &content)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("session: verify fix load message %d for fts reindex: %w", mid, err)
		}
		if porterOK {
			var count int
			if err := db.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM session_messages_fts WHERE CAST(message_id AS INTEGER) = ?`, mid).
				Scan(&count); err != nil {
				return fmt.Errorf("session: verify fix probe porter fts row %d: %w", mid, err)
			}
			if count == 0 {
				if _, err := db.ExecContext(ctx,
					`INSERT INTO session_messages_fts(message_id, session_id, role, content) VALUES (?, ?, ?, ?)`,
					mid, sid, role, content); err != nil {
					return fmt.Errorf("session: verify fix index porter fts row %d: %w", mid, err)
				}
				repaired[codeFTSMissingRow]++
			}
		}
		if trigramOK {
			var count int
			if err := db.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM session_messages_fts_trigram WHERE rowid = ?`, mid).
				Scan(&count); err != nil {
				return fmt.Errorf("session: verify fix probe trigram fts row %d: %w", mid, err)
			}
			if count == 0 {
				if _, err := db.ExecContext(ctx,
					`INSERT INTO session_messages_fts_trigram(rowid, content) VALUES (?, ?)`,
					mid, content); err != nil {
					return fmt.Errorf("session: verify fix index trigram fts row %d: %w", mid, err)
				}
				repaired[codeFTSMissingRow]++
			}
		}
	}
	return nil
}
