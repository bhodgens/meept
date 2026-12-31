package archive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
)

// Thaw moves an archive-resident session back into the hot store.
//
// Steps (crash-safe, idempotent):
//  1. Read the whole archive aggregate (explicit columns).
//  2. In ONE hot transaction: insert the session row, insert messages
//     assigning fresh hot message ids, build the old->new id map, insert
//     tool calls/vectors/threads/designation history/projection cache/edges
//     with the mapped ids, rewrite parent_id/leaf_message_id, update the
//     ledger row to state=thawing with the id map JSON, verify counts, commit.
//  3. Delete the session's rows from the archive file (one archive tx).
//  4. Delete the ledger row and drop the locator/handle entries.
//
// A crash after step 2 leaves ledger state=thawing with the id map and the
// hot copy committed; Recover (or a retried Thaw) finishes steps 3-4. A crash
// before step 2's commit rolls everything back and the ledger stays done.
func (s *ArchivedStore) Thaw(ctx context.Context, sessionID string) error {
	if sessionID == "" {
		return fmt.Errorf("archive: Thaw requires a session id")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// Already hot: idempotent. If an interrupted thaw still has a thawing
	// ledger row, finish its archive-side cleanup first.
	if s.hot.Get(sessionID) != nil {
		state, archiveFile, found, err := s.ledgerState(ctx, sessionID)
		if err != nil {
			return err
		}
		if found && state == LedgerStateThawing {
			if err := completeThawRecovery(ctx, s.mgr, sessionID, archiveFile); err != nil {
				return err
			}
			s.cache.remove(s.mgr.archivePath(archiveFile))
		}
		s.loc.remove(sessionID)
		return nil
	}

	path, ok := s.archivePath(sessionID)
	if !ok {
		// Not hot and not known to any archive: nothing to thaw.
		return nil
	}
	archiveFile := filepath.Base(path)

	agg, err := readArchivedAggregate(ctx, path, sessionID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// The archive lost the session (already thawed or removed).
			s.loc.remove(sessionID)
			return nil
		}
		return err
	}

	if err := s.copyAggregateIntoHot(ctx, sessionID, archiveFile, agg); err != nil {
		return err
	}
	if err := completeThawRecovery(ctx, s.mgr, sessionID, archiveFile); err != nil {
		return err
	}
	s.cache.remove(path)
	s.loc.remove(sessionID)
	return nil
}

// ledgerState reads the session's ledger row from the hot db.
func (s *ArchivedStore) ledgerState(ctx context.Context, sessionID string) (state, archiveFile string, found bool, err error) {
	err = s.hot.DB().QueryRowContext(ctx,
		`SELECT state, archive_file FROM session_rollover_ledger WHERE session_id = ?`,
		sessionID).Scan(&state, &archiveFile)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return "", "", false, nil
		}
		return "", "", false, fmt.Errorf("archive: read ledger for %s: %w", sessionID, err)
	}
	return state, archiveFile, true, nil
}

// completeThawRecovery finishes the archive-side half of an interrupted thaw:
// delete the session's archive rows and remove the ledger row. Idempotent:
// missing archive rows or a missing archive file are not errors, so a second
// Recover is a no-op.
func completeThawRecovery(ctx context.Context, m *Manager, sessionID, archiveFile string) error {
	if m == nil {
		return fmt.Errorf("archive: complete thaw: nil manager")
	}
	path := m.archivePath(archiveFile)
	if err := deleteArchivedRows(ctx, path, sessionID); err != nil {
		return err
	}
	if err := deleteLedgerRowDB(ctx, m.hotDB, sessionID); err != nil {
		return err
	}
	return nil
}

// deleteArchivedRows removes the session aggregate from an archive file in
// one transaction. The archive is opened read-write only for this thaw/recover
// move-back (the same exception rollover has).
func deleteArchivedRows(ctx context.Context, path, sessionID string) error {
	if path == "" {
		return fmt.Errorf("archive: delete archived rows %s: empty archive path", sessionID)
	}
	if st, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("archive: stat %s: %w", filepath.Base(path), err)
	} else if st.IsDir() {
		return fmt.Errorf("archive: %s is a directory", path)
	}
	db, err := openArchiveWrite(path)
	if err != nil {
		return err
	}
	defer closeArchive(db)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("archive: begin thaw delete tx: %w", err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) {
			logDebug("archive: rollback thaw delete tx", "error", rErr)
		}
	}()
	if err := deleteAggregateTx(ctx, tx, sessionID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("archive: commit thaw delete tx: %w", err)
	}
	return nil
}

// --- archive aggregate read -------------------------------------------------

// archivedMessage is one archive session_messages row with its original id and
// parent pointer, plus the destination column values (excluding id/parent_id).
type archivedMessage struct {
	oldID     int64
	oldParent sql.NullInt64
	values    []any // session_id, role, content, timestamp, entry_type, branch_id, model, name, tool_call_id, agent_id, metadata, parts, reasoning
}

type archivedToolCall struct {
	oldMessageID int64
	values       []any // tool_name, tool_call_id, arguments, result, seq, trace_id, span_id
}

type archivedVector struct {
	oldMessageID int64
	embedding    any
}

type archivedAggregate struct {
	sessionCols  []string
	sessionVals  []any
	leafOld      sql.NullInt64
	messages     []archivedMessage
	toolCalls    []archivedToolCall
	vectors      []archivedVector
	threads      [][]any
	designations [][]any
	projections  [][]any
	edges        [][]any
}

// messageInsertCols is the explicit destination column list for thaw message
// inserts (hot schema; id is AUTOINCREMENT, parent_id is rewritten later).
var messageInsertCols = []string{
	"session_id", "role", "content", "timestamp", "entry_type", "branch_id",
	"model", "name", "tool_call_id", "agent_id", "metadata", "parts", "reasoning",
}

var toolCallInsertCols = []string{
	"message_id", "tool_name", "tool_call_id", "arguments", "result", "seq", "trace_id", "span_id",
}

var threadInsertCols = []string{
	"id", "session_id", "topic_label", "conversation_id", "created_at", "last_activity", "summary", "is_active",
}

var designationInsertCols = []string{
	"session_id", "from_status", "to_status", "reason", "timestamp",
}

var projectionInsertCols = []string{
	"session_id", "key", "ver", "seq", "val",
}

var edgeInsertCols = []string{
	"session_id", "from_idx", "to_idx",
}

// readArchivedAggregate reads the full session aggregate out of an archive
// file using explicit column lists (never SELECT * across schema drift).
func readArchivedAggregate(ctx context.Context, path, sessionID string) (*archivedAggregate, error) {
	db, err := openArchiveWrite(path)
	if err != nil {
		return nil, err
	}
	defer closeArchive(db)

	agg := &archivedAggregate{}

	// Sessions row: schema-intersected explicit column list.
	hotCols, err := tableColumns(ctx, db, "sessions")
	if err != nil {
		return nil, err
	}
	if len(hotCols) == 0 {
		return nil, fmt.Errorf("archive: %s has no sessions table", filepath.Base(path))
	}
	agg.sessionCols = hotCols
	query := `SELECT ` + joinQuotedIdent(hotCols) + ` FROM sessions WHERE id = ?` // #nosec G202 -- hotCols are PRAGMA schema columns quoteIdent-escaped by joinQuotedIdent; session id is bound via ?
	row := db.QueryRowContext(ctx, query, sessionID)
	vals, err := scanRowValues(row.Scan, len(hotCols))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, fmt.Errorf("archive: read archived session %s: %w", sessionID, err)
	}
	agg.sessionVals = vals
	if leaf, leafErr := db.QueryContext(ctx, `SELECT leaf_message_id FROM sessions WHERE id = ?`, sessionID); leafErr == nil {
		// read leaf through the same row scan for consistency
		leafRows := leaf
		if leafRows.Next() {
			if scanErr := leafRows.Scan(&agg.leafOld); scanErr != nil {
				if closeErr := leafRows.Close(); closeErr != nil {
					logDebug("archive: close leaf rows", "error", closeErr)
				}
				return nil, fmt.Errorf("archive: scan archived leaf_message_id: %w", scanErr)
			}
		}
		if iterErr := leafRows.Err(); iterErr != nil {
			if closeErr := leafRows.Close(); closeErr != nil {
				logDebug("archive: close leaf rows", "error", closeErr)
			}
			return nil, fmt.Errorf("archive: iterate archived leaf_message_id: %w", iterErr)
		}
		if closeErr := leafRows.Close(); closeErr != nil {
			logDebug("archive: close leaf rows", "error", closeErr)
		}
	} else {
		return nil, fmt.Errorf("archive: read archived leaf_message_id: %w", leafErr)
	}

	// Messages.
	mrows, err := db.QueryContext(ctx,
		`SELECT id, parent_id, `+joinQuotedIdent(messageInsertCols)+ // #nosec G202 -- messageInsertCols is a static slice quoteIdent-escaped by joinQuotedIdent; session id is bound via ?
			` FROM session_messages WHERE session_id = ? ORDER BY id`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("archive: read archived messages: %w", err)
	}
	for mrows.Next() {
		var m archivedMessage
		vals := make([]any, len(messageInsertCols))
		ptrs := scanPtrs(vals)
		dest := make([]any, 0, len(messageInsertCols)+2)
		dest = append(dest, &m.oldID, &m.oldParent)
		dest = append(dest, ptrs...)
		if err := mrows.Scan(dest...); err != nil {
			if closeErr := mrows.Close(); closeErr != nil {
				logDebug("archive: close archived message rows", "error", closeErr)
			}
			return nil, fmt.Errorf("archive: scan archived message: %w", err)
		}
		m.values = vals
		agg.messages = append(agg.messages, m)
	}
	if err := mrows.Err(); err != nil {
		if closeErr := mrows.Close(); closeErr != nil {
			logDebug("archive: close archived message rows", "error", closeErr)
		}
		return nil, fmt.Errorf("archive: iterate archived messages: %w", err)
	}
	if err := mrows.Close(); err != nil {
		logDebug("archive: close archived message rows", "error", err)
	}

	// Tool calls.
	ok, err := tableExists(ctx, db, "session_tool_calls")
	if err != nil {
		return nil, err
	}
	if ok {
		trows, err := db.QueryContext(ctx,
			`SELECT `+joinQuotedIdent(append([]string{"message_id"}, toolCallInsertCols[1:]...))+ // #nosec G202 -- toolCallInsertCols is a static slice quoteIdent-escaped by joinQuotedIdent; session id is bound via ?
				` FROM session_tool_calls WHERE message_id IN (SELECT id FROM session_messages WHERE session_id = ?) ORDER BY id`, sessionID)
		if err != nil {
			return nil, fmt.Errorf("archive: read archived tool calls: %w", err)
		}
		for trows.Next() {
			var tc archivedToolCall
			vals := make([]any, len(toolCallInsertCols)-1)
			ptrs := scanPtrs(vals)
			dest := make([]any, 0, len(vals)+1)
			dest = append(dest, &tc.oldMessageID)
			dest = append(dest, ptrs...)
			if err := trows.Scan(dest...); err != nil {
				if closeErr := trows.Close(); closeErr != nil {
					logDebug("archive: close archived tool call rows", "error", closeErr)
				}
				return nil, fmt.Errorf("archive: scan archived tool call: %w", err)
			}
			tc.values = append([]any{nil}, vals...) // slot 0 is the remapped message_id
			agg.toolCalls = append(agg.toolCalls, tc)
		}
		if err := trows.Err(); err != nil {
			if closeErr := trows.Close(); closeErr != nil {
				logDebug("archive: close archived tool call rows", "error", closeErr)
			}
			return nil, fmt.Errorf("archive: iterate archived tool calls: %w", err)
		}
		if err := trows.Close(); err != nil {
			logDebug("archive: close archived tool call rows", "error", err)
		}
	}

	// Vectors.
	ok, err = tableExists(ctx, db, "session_message_vectors")
	if err != nil {
		return nil, err
	}
	if ok {
		vrows, err := db.QueryContext(ctx,
			`SELECT message_id, embedding FROM session_message_vectors WHERE message_id IN (SELECT id FROM session_messages WHERE session_id = ?) ORDER BY message_id`, sessionID)
		if err != nil {
			return nil, fmt.Errorf("archive: read archived vectors: %w", err)
		}
		for vrows.Next() {
			var v archivedVector
			if err := vrows.Scan(&v.oldMessageID, &v.embedding); err != nil {
				if closeErr := vrows.Close(); closeErr != nil {
					logDebug("archive: close archived vector rows", "error", closeErr)
				}
				return nil, fmt.Errorf("archive: scan archived vector: %w", err)
			}
			agg.vectors = append(agg.vectors, v)
		}
		if err := vrows.Err(); err != nil {
			if closeErr := vrows.Close(); closeErr != nil {
				logDebug("archive: close archived vector rows", "error", closeErr)
			}
			return nil, fmt.Errorf("archive: iterate archived vectors: %w", err)
		}
		if err := vrows.Close(); err != nil {
			logDebug("archive: close archived vector rows", "error", err)
		}
	}

	// Side tables (threads, designation_history, projection cache, edges).
	agg.threads, err = readSideTableRows(ctx, db, "session_threads", threadInsertCols, `"session_id" = ?`, sessionID)
	if err != nil {
		return nil, err
	}
	agg.designations, err = readSideTableRows(ctx, db, "designation_history", designationInsertCols, `"session_id" = ?`, sessionID)
	if err != nil {
		return nil, err
	}
	agg.projections, err = readSideTableRows(ctx, db, "session_projection_cache", projectionInsertCols, `"session_id" = ?`, sessionID)
	if err != nil {
		return nil, err
	}
	agg.edges, err = readSideTableRows(ctx, db, "session_message_edges", edgeInsertCols, `"session_id" = ?`, sessionID)
	if err != nil {
		return nil, err
	}

	return agg, nil
}

// readSideTableRows reads all rows of table matching where, in table order.
func readSideTableRows(ctx context.Context, db *sql.DB, table string, cols []string, where string, args ...any) ([][]any, error) {
	ok, err := tableExists(ctx, db, table)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	query := fmt.Sprintf(`SELECT %s FROM %s WHERE %s`, // #nosec G201 -- cols and table are call-site literals/schema metadata quoteIdent-escaped; where is a call-site literal with ? placeholder and args are bound
		joinQuotedIdent(cols), quoteIdent(table), where)
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("archive: read %s: %w", table, err)
	}
	defer rows.Close()
	var out [][]any
	for rows.Next() {
		vals, err := scanRowValues(rows.Scan, len(cols))
		if err != nil {
			return nil, fmt.Errorf("archive: scan %s: %w", table, err)
		}
		out = append(out, vals)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("archive: iterate %s: %w", table, err)
	}
	return out, nil
}

// scanRowValues scans one row into a fresh []any using *any scan targets.
func scanRowValues(scan func(dest ...any) error, n int) ([]any, error) {
	vals := make([]any, n)
	ptrs := scanPtrs(vals)
	if err := scan(ptrs...); err != nil {
		return nil, err
	}
	return vals, nil
}

// scanPtrs returns pointers to each element of vals for database/sql Scan.
func scanPtrs(vals []any) []any {
	ptrs := make([]any, len(vals))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	return ptrs
}

func joinQuotedIdent(cols []string) string {
	out := make([]string, len(cols))
	for i, c := range cols {
		out[i] = quoteIdent(c)
	}
	return joinStrings(out, ", ")
}

func joinStrings(parts []string, sep string) string {
	if len(parts) == 0 {
		return ""
	}
	n := len(sep) * (len(parts) - 1)
	for _, p := range parts {
		n += len(p)
	}
	b := make([]byte, 0, n)
	for i, p := range parts {
		if i > 0 {
			b = append(b, sep...)
		}
		b = append(b, p...)
	}
	return string(b)
}

// --- hot-side thaw transaction ----------------------------------------------

// copyAggregateIntoHot writes the archive aggregate into hot in ONE
// transaction, assigning fresh hot message ids and recording the id map in the
// ledger row (state=thawing) atomically with the inserted rows.
func (s *ArchivedStore) copyAggregateIntoHot(ctx context.Context, sessionID, archiveFile string, agg *archivedAggregate) error {
	hotDB := s.hot.DB()
	tx, err := hotDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("archive: begin thaw hot tx: %w", err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) {
			logDebug("archive: rollback thaw hot tx", "error", rErr)
		}
	}()

	nowISO := migrate.IsoTime(time.Now().UTC())
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO session_rollover_ledger
			(session_id, archive_file, state, message_id_map_json, created_at, updated_at)
		VALUES (?, ?, ?, '{}', ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET
			archive_file = excluded.archive_file,
			state = excluded.state,
			message_id_map_json = excluded.message_id_map_json,
			updated_at = excluded.updated_at`,
		sessionID, archiveFile, LedgerStateThawing, nowISO, nowISO); err != nil {
		return fmt.Errorf("archive: mark ledger thawing %s: %w", sessionID, err)
	}

	// Sessions row: copy every shared column, forcing leaf_message_id NULL
	// until the id map exists.
	sessVals := append([]any(nil), agg.sessionVals...)
	for i, c := range agg.sessionCols {
		if c == "leaf_message_id" {
			sessVals[i] = nil
		}
	}
	if _, err := insertRowAny(ctx, tx, "sessions", agg.sessionCols, sessVals); err != nil {
		return fmt.Errorf("archive: thaw insert session %s: %w", sessionID, err)
	}

	// Messages: fresh AUTOINCREMENT ids, parent_id rewritten after the map is
	// complete so arbitrary parent ordering is safe.
	idMap := make(map[int64]int64, len(agg.messages))
	for _, m := range agg.messages {
		res, err := insertRowAny(ctx, tx, "session_messages", messageInsertCols, m.values)
		if err != nil {
			return fmt.Errorf("archive: thaw insert message (old id %d): %w", m.oldID, err)
		}
		newID, err := res.LastInsertId()
		if err != nil {
			return fmt.Errorf("archive: thaw message new id (old id %d): %w", m.oldID, err)
		}
		idMap[m.oldID] = newID
	}
	for _, m := range agg.messages {
		if !m.oldParent.Valid {
			continue
		}
		newParent, ok := idMap[m.oldParent.Int64]
		if !ok {
			continue
		}
		newID := idMap[m.oldID]
		if _, err := tx.ExecContext(ctx, `UPDATE session_messages SET parent_id = ? WHERE id = ?`, newParent, newID); err != nil {
			return fmt.Errorf("archive: thaw rewrite parent_id for msg %d: %w", newID, err)
		}
	}
	if agg.leafOld.Valid {
		if newLeaf, ok := idMap[agg.leafOld.Int64]; ok {
			if _, err := tx.ExecContext(ctx, `UPDATE sessions SET leaf_message_id = ? WHERE id = ?`, newLeaf, sessionID); err != nil {
				return fmt.Errorf("archive: thaw rewrite leaf_message_id for %s: %w", sessionID, err)
			}
		}
	}

	// Tool calls (mapped onto new message ids).
	for _, tc := range agg.toolCalls {
		newMsgID, ok := idMap[tc.oldMessageID]
		if !ok {
			return fmt.Errorf("archive: thaw tool call references unknown archived message %d", tc.oldMessageID)
		}
		vals := append([]any(nil), tc.values...)
		vals[0] = newMsgID
		if _, err := insertRowAny(ctx, tx, "session_tool_calls", toolCallInsertCols, vals); err != nil {
			return fmt.Errorf("archive: thaw insert tool call for msg %d: %w", newMsgID, err)
		}
	}

	// Vectors (mapped onto new message ids).
	for _, v := range agg.vectors {
		newMsgID, ok := idMap[v.oldMessageID]
		if !ok {
			return fmt.Errorf("archive: thaw vector references unknown archived message %d", v.oldMessageID)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR REPLACE INTO session_message_vectors(message_id, embedding) VALUES (?, ?)`,
			newMsgID, v.embedding); err != nil {
			return fmt.Errorf("archive: thaw insert vector for msg %d: %w", newMsgID, err)
		}
	}

	// Side tables.
	for _, row := range agg.threads {
		if _, err := insertRowAny(ctx, tx, "session_threads", threadInsertCols, row); err != nil {
			return fmt.Errorf("archive: thaw insert thread: %w", err)
		}
	}
	for _, row := range agg.designations {
		if _, err := insertRowAny(ctx, tx, "designation_history", designationInsertCols, row); err != nil {
			return fmt.Errorf("archive: thaw insert designation history: %w", err)
		}
	}
	for _, row := range agg.projections {
		if _, err := insertRowAny(ctx, tx, "session_projection_cache", projectionInsertCols, row); err != nil {
			return fmt.Errorf("archive: thaw insert projection cache: %w", err)
		}
	}
	for _, row := range agg.edges {
		if _, err := insertRowAny(ctx, tx, "session_message_edges", edgeInsertCols, row); err != nil {
			return fmt.Errorf("archive: thaw insert message edge: %w", err)
		}
	}

	// Verify counts inside the tx before committing.
	checks := []struct {
		table string
		where string
		want  int
	}{
		{"session_messages", `"session_id" = ?`, len(agg.messages)},
		{"session_tool_calls", `"message_id" IN (SELECT "id" FROM "session_messages" WHERE "session_id" = ?)`, len(agg.toolCalls)},
		{"session_message_vectors", `"message_id" IN (SELECT "id" FROM "session_messages" WHERE "session_id" = ?)`, len(agg.vectors)},
		{"session_threads", `"session_id" = ?`, len(agg.threads)},
		{"designation_history", `"session_id" = ?`, len(agg.designations)},
		{"session_projection_cache", `"session_id" = ?`, len(agg.projections)},
		{"session_message_edges", `"session_id" = ?`, len(agg.edges)},
	}
	for _, c := range checks {
		got, err := countRows(ctx, tx, c.table, c.where, sessionID)
		if err != nil {
			return err
		}
		if int(got) != c.want {
			return fmt.Errorf("archive: thaw verification failed for %s: hot=%d want=%d", c.table, got, c.want)
		}
	}

	mapJSON, err := json.Marshal(idMap)
	if err != nil {
		return fmt.Errorf("archive: marshal thaw id map: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE session_rollover_ledger SET message_id_map_json = ?, updated_at = ? WHERE session_id = ?`,
		string(mapJSON), nowISO, sessionID); err != nil {
		return fmt.Errorf("archive: store thaw id map: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("archive: commit thaw hot tx: %w", err)
	}
	return nil
}

// insertRowAny inserts vals into table with an explicit quoted column list.
func insertRowAny(ctx context.Context, q sqlRunner, table string, cols []string, vals []any) (sql.Result, error) {
	ph := make([]string, len(cols))
	for i := range cols {
		ph[i] = "?"
	}
	stmt := fmt.Sprintf(`INSERT INTO %s (%s) VALUES (%s)`, // #nosec G201 -- identifiers are internal constants / schema metadata
		quoteIdent(table), joinQuotedIdent(cols), joinStrings(ph, ", "))
	res, err := q.ExecContext(ctx, stmt, vals...)
	if err != nil {
		return nil, err
	}
	return res, nil
}
