package archive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// copySpec describes one aggregate table copy. The same WHERE clause applies
// to the hot source and the archive destination (after parent tables were
// copied into the archive).
type copySpec struct {
	table string
	where string
}

// aggregateSpecs returns the whole-session aggregate tables in copy order
// (parent tables first; explicit FTS rows are copied separately).
func aggregateSpecs() []copySpec {
	return []copySpec{
		{table: "sessions", where: `"id" = ?`},
		{table: "session_messages", where: `"session_id" = ?`},
		{table: "session_tool_calls", where: `"message_id" IN (SELECT "id" FROM "session_messages" WHERE "session_id" = ?)`},
		{table: "session_messages_fts", where: `"session_id" = ?`},
		{table: "session_message_vectors", where: `"message_id" IN (SELECT "id" FROM "session_messages" WHERE "session_id" = ?)`},
		{table: "session_threads", where: `"session_id" = ?`},
		{table: "designation_history", where: `"session_id" = ?`},
		{table: "session_projection_cache", where: `"session_id" = ?`},
		{table: "session_message_edges", where: `"session_id" = ?`},
	}
}

// copyCountTables lists the tables verified by per-table count comparison.
// session_messages_fts_trigram is verified with its rowid-keyed predicate.
func copyCountTables() []copySpec {
	specs := make([]copySpec, 0, len(aggregateSpecs()))
	specs = append(specs, aggregateSpecs()...)
	specs = append(specs, copySpec{
		table: "session_messages_fts_trigram",
		where: `"rowid" IN (SELECT "id" FROM "session_messages" WHERE "session_id" = ?)`,
	})
	return specs
}

type candidate struct {
	id           string
	lastActivity time.Time
	archiveFile  string
	archivePath  string
}

// Rollover moves eligible whole-session aggregates from hot into monthly
// archive files. With opts.DryRun it computes the report without writing
// anything to hot or the archive directory.
func (m *Manager) Rollover(ctx context.Context, opts RolloverOptions) (*RolloverReport, error) {
	if m == nil || m.hotDB == nil {
		return nil, fmt.Errorf("archive: nil manager")
	}
	report := &RolloverReport{
		Rolled:   []string{},
		Skipped:  []string{},
		Archives: map[string]int{},
		Pruned:   []string{},
	}
	eligible, err := m.Eligible(ctx, opts)
	if err != nil {
		return nil, err
	}
	if len(opts.SessionIDs) > 0 {
		eligSet := make(map[string]bool, len(eligible))
		for _, id := range eligible {
			eligSet[id] = true
		}
		seen := map[string]bool{}
		for _, id := range opts.SessionIDs {
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			if !eligSet[id] {
				report.Skipped = append(report.Skipped, id)
			}
		}
		report.Skipped = sortedStrings(report.Skipped)
	}
	if len(eligible) == 0 {
		return report, nil
	}
	if m.opts.PruneInsteadOfArchive {
		return m.rolloverPrune(ctx, eligible, opts, report)
	}

	candidates, unitSkipped, err := m.loadCandidates(ctx, eligible)
	if err != nil {
		return nil, err
	}
	if len(unitSkipped) > 0 {
		report.Skipped = append(report.Skipped, unitSkipped...)
		report.Skipped = sortedStrings(report.Skipped)
	}

	if opts.DryRun {
		planned := map[string]int{}
		for _, c := range candidates {
			report.Rolled = append(report.Rolled, c.id)
			planned[c.archiveFile]++
		}
		for name, n := range planned {
			report.Archives[name] = n
		}
		return report, nil
	}

	handles := map[string]*sql.DB{}
	defer func() {
		for _, db := range handles {
			closeArchive(db)
		}
	}()
	touched := map[string]bool{}
	for _, c := range candidates {
		adb, ok := handles[c.archivePath]
		if !ok {
			db, err := m.ensureArchive(ctx, c.archivePath)
			if err != nil {
				return report, err
			}
			handles[c.archivePath] = db
			adb = db
		}
		rolled, bytes, err := m.rolloverSession(ctx, c, adb)
		if err != nil {
			return report, fmt.Errorf("archive: rollover %s: %w", c.id, err)
		}
		if !rolled {
			report.Skipped = append(report.Skipped, c.id)
			continue
		}
		touched[c.archiveFile] = true
		report.Rolled = append(report.Rolled, c.id)
		report.Bytes += bytes
	}
	report.Skipped = sortedStrings(report.Skipped)
	for _, c := range candidates {
		if !touched[c.archiveFile] {
			continue
		}
		if _, done := report.Archives[c.archiveFile]; done {
			continue
		}
		adb := handles[c.archivePath]
		if adb == nil {
			continue
		}
		n, err := countSessionsInArchive(ctx, adb)
		if err != nil {
			return report, err
		}
		report.Archives[c.archiveFile] = n
	}
	return report, nil
}

// rolloverPrune implements R7 (prune_instead_of_archive): every eligible
// session is deleted from hot in one transaction (aggregate + collection
// membership rows), no ledger row and no archive file is written, and the id
// lands in report.Pruned. DryRun reports the planned ids without writing.
func (m *Manager) rolloverPrune(ctx context.Context, eligible []string, opts RolloverOptions, report *RolloverReport) (*RolloverReport, error) {
	if opts.DryRun {
		report.Pruned = append(report.Pruned, eligible...)
		report.Pruned = sortedStrings(report.Pruned)
		return report, nil
	}
	for _, id := range eligible {
		if err := m.pruneSession(ctx, id); err != nil {
			return report, fmt.Errorf("archive: prune %s: %w", id, err)
		}
		report.Pruned = append(report.Pruned, id)
	}
	report.Pruned = sortedStrings(report.Pruned)
	return report, nil
}

// pruneSession deletes one session's hot aggregate and its collection
// membership rows in a single hot transaction.
func (m *Manager) pruneSession(ctx context.Context, sessionID string) error {
	tx, err := m.hotDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("archive: begin prune tx: %w", err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) {
			logDebug("archive: rollback prune tx", "error", rErr)
		}
	}()
	if err := deleteAggregateTx(ctx, tx, sessionID); err != nil {
		return err
	}
	if err := deleteCollectionMembershipTx(ctx, tx, sessionID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("archive: commit prune tx: %w", err)
	}
	return nil
}

// deleteCollectionMembershipTx removes a deleted session's membership rows so
// a pruned session leaves no dangling member id. Collections themselves are
// never deleted here.
func deleteCollectionMembershipTx(ctx context.Context, tx *sql.Tx, sessionID string) error {
	ok, err := tableExists(ctx, tx, "session_collection_members")
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM session_collection_members WHERE session_id = ?`, sessionID); err != nil {
		return fmt.Errorf("archive: delete collection memberships for %s: %w", sessionID, err)
	}
	return nil
}

// loadCandidates resolves each eligible id to its bucket file. Eligible has
// already validated parseability; a parse error here is a real error.
//
// With RollTogether enabled (R6), eligible collection members are grouped by
// roll unit (the union of their collections). A unit rolls only when EVERY
// member of the unit is eligible this run, and all its members share the
// archive file of the newest member's UTC month; otherwise the whole unit is
// skipped (all its member ids are returned as skipped). Members of no
// collection keep their own last_activity bucket.
func (m *Manager) loadCandidates(ctx context.Context, ids []string) ([]candidate, []string, error) {
	byID := make(map[string]candidate, len(ids))
	order := make([]string, 0, len(ids))
	for _, id := range ids {
		var lastActivity string
		err := m.hotDB.QueryRowContext(ctx, `SELECT COALESCE(last_activity, '') FROM sessions WHERE id = ?`, id).Scan(&lastActivity)
		if err != nil {
			return nil, nil, fmt.Errorf("archive: load session %s: %w", id, err)
		}
		at, err := parseActivityTime(lastActivity)
		if err != nil {
			return nil, nil, fmt.Errorf("archive: session %s last_activity: %w", id, err)
		}
		base := archiveFileName(at)
		byID[id] = candidate{
			id:           id,
			lastActivity: at,
			archiveFile:  base,
			archivePath:  filepath.Join(m.archiveDir, base),
		}
		order = append(order, id)
	}

	out := make([]candidate, 0, len(order))
	if !m.opts.RollTogether {
		for _, id := range order {
			out = append(out, byID[id])
		}
		return out, nil, nil
	}

	byCollection, err := m.collectionMembers(ctx)
	if err != nil {
		return nil, nil, err
	}
	if len(byCollection) == 0 {
		for _, id := range order {
			out = append(out, byID[id])
		}
		return out, nil, nil
	}
	eligible := make(map[string]bool, len(ids))
	for _, id := range ids {
		eligible[id] = true
	}
	handled := map[string]bool{}
	unitSkipped := map[string]bool{}
	var skipped []string
	unitBase := map[string]string{}
	for _, unit := range rollUnits(byCollection) {
		anyEligible := false
		for _, sid := range unit {
			if eligible[sid] {
				anyEligible = true
				break
			}
		}
		if !anyEligible {
			continue
		}
		allEligible := true
		var newest time.Time
		haveNewest := false
		for _, sid := range unit {
			if !eligible[sid] {
				allEligible = false
				break
			}
			c, ok := byID[sid]
			if !ok {
				allEligible = false
				break
			}
			if !haveNewest || c.lastActivity.After(newest) {
				newest = c.lastActivity
				haveNewest = true
			}
		}
		if !allEligible {
			for _, sid := range unit {
				skipped = append(skipped, sid)
				unitSkipped[sid] = true
			}
			continue
		}
		base := archiveFileName(newest)
		for _, sid := range unit {
			unitBase[sid] = base
			handled[sid] = true
		}
	}

	for _, id := range order {
		if unitSkipped[id] {
			continue
		}
		if !handled[id] {
			out = append(out, byID[id])
			continue
		}
		c, ok := byID[id]
		if !ok {
			continue
		}
		if base, inUnit := unitBase[id]; inUnit {
			c.archiveFile = base
			c.archivePath = filepath.Join(m.archiveDir, base)
		}
		out = append(out, c)
	}
	return out, sortedStrings(skipped), nil
}

// rolloverSession performs one session's crash-safe move:
//
//	ledger committing -> archive tx (copy, verify, integrity) -> hot tx
//	(delete aggregate + ledger done).
//
// A crash before the hot tx leaves the archive copy intact and the ledger
// committing for Recover. Returns (false, 0, nil) when the ledger row was
// already claimed by another/interrupted rollover.
func (m *Manager) rolloverSession(ctx context.Context, c candidate, adb *sql.DB) (bool, int64, error) {
	now := m.nowUTC()
	claimed, err := claimLedgerCommitting(ctx, m.hotDB, c.id, c.archiveFile, now)
	if err != nil {
		return false, 0, err
	}
	if !claimed {
		return false, 0, nil
	}

	present, err := archiveHasSession(ctx, adb, c.id)
	if err != nil {
		return false, 0, err
	}
	if present {
		return false, 0, fmt.Errorf("archive %s already contains session", c.archiveFile)
	}

	beforeSize := fileSize(c.archivePath)
	if err := m.copySessionToArchive(ctx, c.id, adb); err != nil {
		return false, 0, err
	}
	afterSize := fileSize(c.archivePath)
	written := afterSize - beforeSize
	if written < 0 {
		written = 0
	}

	if err := m.deleteHotAndMarkDone(ctx, c.id, now); err != nil {
		return false, 0, err
	}
	return true, written, nil
}

// copySessionToArchive copies the aggregate in one archive transaction and
// verifies per-table counts plus PRAGMA integrity_check before commit.
func (m *Manager) copySessionToArchive(ctx context.Context, sessionID string, adb *sql.DB) error {
	tx, err := adb.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("archive: begin copy tx: %w", err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) {
			logDebug("archive: rollback copy tx", "error", rErr)
		}
	}()

	// Defer foreign-key checks to commit so self-referential message
	// parent_id rows may be inserted in id order regardless of shape.
	if _, err := tx.ExecContext(ctx, `PRAGMA defer_foreign_keys = ON`); err != nil {
		return fmt.Errorf("archive: defer foreign keys: %w", err)
	}

	// Message INSERT triggers would otherwise populate FTS/trigram rows and
	// duplicate the explicit FTS copy below. Drop the AFTER INSERT triggers
	// for the copy and recreate them before commit (DDL is transactional).
	if err := setMessageInsertTriggers(ctx, tx, false); err != nil {
		return err
	}

	for _, spec := range aggregateSpecs() {
		if err := copyTableRows(ctx, m.hotDB, tx, spec.table, spec.where, sessionID); err != nil {
			return err
		}
	}
	// Explicit trigram copy preserves rowid = session_messages.id.
	if err := copyTrigramRows(ctx, m.hotDB, tx, sessionID); err != nil {
		return err
	}
	if err := setMessageInsertTriggers(ctx, tx, true); err != nil {
		return err
	}
	if err := verifyCopiedCounts(ctx, m.hotDB, tx, sessionID); err != nil {
		return err
	}
	var integrity string
	if err := tx.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&integrity); err != nil {
		return fmt.Errorf("archive: integrity_check: %w", err)
	}
	if integrity != "ok" {
		return fmt.Errorf("archive: integrity_check = %q, want ok", integrity)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("archive: commit copy tx: %w", err)
	}
	return nil
}

// setMessageInsertTriggers drops (create=false) or recreates (create=true)
// the two AFTER INSERT message triggers that mirror rows into FTS tables.
func setMessageInsertTriggers(ctx context.Context, tx *sql.Tx, create bool) error {
	if !create {
		for _, name := range []string{"session_messages_ai_fts", "session_messages_ai_fts_trigram"} {
			if _, err := tx.ExecContext(ctx, `DROP TRIGGER IF EXISTS `+name); err != nil {
				return fmt.Errorf("archive: drop trigger %s: %w", name, err)
			}
		}
		return nil
	}
	triggers := []string{
		`CREATE TRIGGER IF NOT EXISTS session_messages_ai_fts AFTER INSERT ON session_messages BEGIN
			INSERT INTO session_messages_fts(message_id, session_id, role, content)
			VALUES (new.id, new.session_id, new.role, new.content);
		END`,
		`CREATE TRIGGER IF NOT EXISTS session_messages_ai_fts_trigram AFTER INSERT ON session_messages BEGIN
			INSERT INTO session_messages_fts_trigram(rowid, content)
			VALUES (new.id, new.content);
		END`,
	}
	for _, stmt := range triggers {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("archive: recreate message triggers: %w", err)
		}
	}
	return nil
}

// copyTableRows copies rows matching where from src to dst using the
// schema-intersected explicit column list (never SELECT * across drift).
func copyTableRows(ctx context.Context, src *sql.DB, dst *sql.Tx, table, where string, args ...any) error {
	ok, err := tableExists(ctx, src, table)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	srcCols, err := tableColumns(ctx, src, table)
	if err != nil {
		return err
	}
	dstCols, err := tableColumns(ctx, dst, table)
	if err != nil {
		return err
	}
	cols := intersectColumns(srcCols, dstCols)
	if len(cols) == 0 {
		return fmt.Errorf("archive: table %s has no shared columns between hot and archive", table)
	}
	quoted := make([]string, len(cols))
	for i, c := range cols {
		quoted[i] = quoteIdent(c)
	}
	colList := strings.Join(quoted, ", ")
	selectSQL := fmt.Sprintf(`SELECT %s FROM %s WHERE %s`, // #nosec G201 -- identifiers from schema metadata
		colList, quoteIdent(table), where)
	rows, err := src.QueryContext(ctx, selectSQL, args...)
	if err != nil {
		return fmt.Errorf("archive: select %s: %w", table, err)
	}
	defer rows.Close()

	placeholders := make([]string, len(cols))
	for i := range placeholders {
		placeholders[i] = "?"
	}
	insertSQL := fmt.Sprintf(`INSERT INTO %s (%s) VALUES (%s)`, // #nosec G201 -- identifiers from schema metadata
		quoteIdent(table), colList, strings.Join(placeholders, ", "))
	stmt, err := dst.PrepareContext(ctx, insertSQL)
	if err != nil {
		return fmt.Errorf("archive: prepare insert %s: %w", table, err)
	}
	defer stmt.Close()

	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		for i := range vals {
			vals[i] = nil
		}
		if err := rows.Scan(ptrs...); err != nil {
			return fmt.Errorf("archive: scan %s: %w", table, err)
		}
		if _, err := stmt.ExecContext(ctx, vals...); err != nil {
			return fmt.Errorf("archive: insert %s: %w", table, err)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("archive: iterate %s: %w", table, err)
	}
	return nil
}

// copyTrigramRows copies the FTS5 trigram rows, preserving rowid =
// session_messages.id (the trigram table carries content only).
func copyTrigramRows(ctx context.Context, src *sql.DB, dst *sql.Tx, sessionID string) error {
	ok, err := tableExists(ctx, src, "session_messages_fts_trigram")
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	rows, err := src.QueryContext(ctx, `
		SELECT rowid, content FROM session_messages_fts_trigram
		WHERE rowid IN (SELECT id FROM session_messages WHERE session_id = ?)`, sessionID)
	if err != nil {
		return fmt.Errorf("archive: select fts_trigram: %w", err)
	}
	defer rows.Close()
	stmt, err := dst.PrepareContext(ctx,
		`INSERT INTO session_messages_fts_trigram(rowid, content) VALUES (?, ?)`)
	if err != nil {
		return fmt.Errorf("archive: prepare fts_trigram insert: %w", err)
	}
	defer stmt.Close()
	for rows.Next() {
		var rowid int64
		var content string
		if err := rows.Scan(&rowid, &content); err != nil {
			return fmt.Errorf("archive: scan fts_trigram: %w", err)
		}
		if _, err := stmt.ExecContext(ctx, rowid, content); err != nil {
			return fmt.Errorf("archive: insert fts_trigram rowid %d: %w", rowid, err)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("archive: iterate fts_trigram: %w", err)
	}
	return nil
}

// verifyCopiedCounts compares hot vs archive row counts per aggregate table
// inside the archive copy transaction (sees uncommitted archive rows).
func verifyCopiedCounts(ctx context.Context, hot *sql.DB, adb *sql.Tx, sessionID string) error {
	for _, spec := range copyCountTables() {
		hotN, err := countRows(ctx, hot, spec.table, spec.where, sessionID)
		if err != nil {
			return err
		}
		archN, err := countRows(ctx, adb, spec.table, spec.where, sessionID)
		if err != nil {
			return err
		}
		if hotN != archN {
			return fmt.Errorf("archive: count mismatch for %s session %s: hot=%d archive=%d",
				spec.table, sessionID, hotN, archN)
		}
	}
	return nil
}

func countRows(ctx context.Context, q sqlRunner, table, where string, args ...any) (int64, error) {
	ok, err := tableExists(ctx, q, table)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, nil
	}
	query := fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE %s`, quoteIdent(table), where) // #nosec G201 -- static schema identifiers
	var n int64
	if err := q.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("archive: count %s: %w", table, err)
	}
	return n, nil
}

// deleteHotAndMarkDone removes the rolled session's hot aggregate and flips
// the ledger row to done in one hot transaction.
func (m *Manager) deleteHotAndMarkDone(ctx context.Context, sessionID string, now time.Time) error {
	tx, err := m.hotDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("archive: begin hot delete tx: %w", err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) {
			logDebug("archive: rollback hot delete tx", "error", rErr)
		}
	}()
	if err := deleteAggregateTx(ctx, tx, sessionID); err != nil {
		return err
	}
	if err := setLedgerStateDone(ctx, tx, sessionID, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("archive: commit hot delete tx: %w", err)
	}
	return nil
}

// deleteAggregateTx deletes every aggregate row owned by sessionID using
// explicit deletes for the non-cascading side tables (vectors, FTS edges,
// projection cache, designation history, leases) plus messages/threads/
// sessions, so the delete is correct even with foreign_keys off.
func deleteAggregateTx(ctx context.Context, tx *sql.Tx, sessionID string) error {
	stmts := []struct {
		table string
		query string
	}{
		{"session_messages_fts", `DELETE FROM session_messages_fts WHERE message_id IN (SELECT id FROM session_messages WHERE session_id = ?)`},
		{"session_messages_fts_trigram", `DELETE FROM session_messages_fts_trigram WHERE rowid IN (SELECT id FROM session_messages WHERE session_id = ?)`},
		{"session_message_vectors", `DELETE FROM session_message_vectors WHERE message_id IN (SELECT id FROM session_messages WHERE session_id = ?)`},
		{"session_tool_calls", `DELETE FROM session_tool_calls WHERE message_id IN (SELECT id FROM session_messages WHERE session_id = ?)`},
		{"session_messages", `DELETE FROM session_messages WHERE session_id = ?`},
		{"session_threads", `DELETE FROM session_threads WHERE session_id = ?`},
		{"designation_history", `DELETE FROM designation_history WHERE session_id = ?`},
		{"session_projection_cache", `DELETE FROM session_projection_cache WHERE session_id = ?`},
		{"session_message_edges", `DELETE FROM session_message_edges WHERE session_id = ?`},
		{"session_turn_leases", `DELETE FROM session_turn_leases WHERE session_id = ?`},
		{"sessions", `DELETE FROM sessions WHERE id = ?`},
	}
	for _, s := range stmts {
		ok, err := tableExists(ctx, tx, s.table)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if _, err := tx.ExecContext(ctx, s.query, sessionID); err != nil {
			return fmt.Errorf("archive: delete %s for %s: %w", s.table, sessionID, err)
		}
	}
	return nil
}

// intersectColumns returns the columns present in both lists (source order).
func intersectColumns(src, dst []string) []string {
	dstSet := make(map[string]bool, len(dst))
	for _, c := range dst {
		dstSet[c] = true
	}
	out := make([]string, 0, len(src))
	for _, c := range src {
		if dstSet[c] {
			out = append(out, c)
		}
	}
	return out
}

// quoteIdent quotes a SQLite identifier.
func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
