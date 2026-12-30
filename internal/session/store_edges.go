package session

import (
	"database/sql"
	"errors"
	"fmt"
)

// Session dependency edges (plan 20261202-context-engineering, contract
// C8, leaf 05-selection/03-dependency-edges.md): the derived edge table
// persists per session so a restart keeps the "block b built on block a"
// graph (unlike the in-memory stale marks, which are recomputed at every
// freeze anyway).
//
// Index-vs-ID key decision (the leaf's T1 note, resolved): edges
// reference SESSION-SEQUENCE INDICES (0-based positions in the
// conversation's message list), NOT the store's row IDs. Reasons: (a)
// DeriveEdges runs over the conversation's in-memory message list whose
// index space is the same one SelectBlocks, the stale marks
// (conversation_marks.go), and the importance map already share — ONE
// key space end to end, no mapping layer; (b) mixing spaces breaks
// round-trips (the leaf's own warning). A message row that has never
// been branched away has a stable position under the append-only model;
// branch navigation rewinds the conversation list, and edges derived
// from a different topology simply no longer fire (edges are advisory,
// consumed only by selection expansion — a stale edge can never delete
// or corrupt history). The freeze path overwrites the table for the
// session (Replace-style upsert keyed on (from_idx, to_idx)); the read
// returns edges ordered by (from_idx, to_idx).
//
// Lazy CREATE TABLE IF NOT EXISTS on first use, following the store's
// additive side-table pattern (projection_cache_sqlite.go,
// designation_history_sqlite.go) — no migration catalog entry.

// MessageEdge is one persisted dependency edge for a session:
// FromIdx (chronologically earlier message index) built on by ToIdx.
// Both are indices into the session's conversation message sequence
// (same space as SelectBlocks membership indices).
type MessageEdge struct {
	FromIdx int64
	ToIdx   int64
}

// messageEdgesSchema is the additive table DDL (lazy-create twin of the
// projection-cache pattern).
const messageEdgesSchema = `
CREATE TABLE IF NOT EXISTS session_message_edges (
	session_id TEXT NOT NULL,
	from_idx   INTEGER NOT NULL,
	to_idx     INTEGER NOT NULL,
	PRIMARY KEY (session_id, from_idx, to_idx)
);
`

// ensureMessageEdgesTable lazily creates the edge table. Caller holds
// s.mu (write path) or accepts the race-safe IF NOT EXISTS (read path
// holds RLock; CREATE is idempotent and sqlite serializes it).
func (s *SQLiteStore) ensureMessageEdgesTable() error {
	if s.messageEdgesReady {
		return nil
	}
	if _, err := s.db.Exec(messageEdgesSchema); err != nil {
		return fmt.Errorf("session: create message edges table: %w", err)
	}
	s.messageEdgesReady = true
	return nil
}

// SetMessageEdges persists the session's dependency-edge table,
// replacing any previous rows (freeze-time derivation output; the
// latest freeze wins). A nil/empty slice clears the table (an empty
// derivation is a valid state, not "leave the old rows").
func (s *SQLiteStore) SetMessageEdges(sessionID string, edges []MessageEdge) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ensureMessageEdgesTable(); err != nil {
		return err
	}
	tx, err := s.db.Begin() //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("session: message edges begin: %w", err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) { //nolint:mutexio // mutex serializes sqlite connection access; rollback bound to protected conn
			s.logger.Warn("session: message edges rollback failed", "error", rErr)
		}
	}()
	if _, err := tx.Exec(`DELETE FROM session_message_edges WHERE session_id = ?`, sessionID); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		return fmt.Errorf("session: message edges clear %s: %w", sessionID, err)
	}
	if len(edges) > 0 {
		stmt, err := tx.Prepare(`INSERT INTO session_message_edges (session_id, from_idx, to_idx) VALUES (?, ?, ?)`) //nolint:mutexio // mutex serializes sqlite connection access
		if err != nil {
			return fmt.Errorf("session: message edges prepare: %w", err)
		}
		defer stmt.Close()
		for _, e := range edges {
			if _, err := stmt.Exec(sessionID, e.FromIdx, e.ToIdx); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
				return fmt.Errorf("session: message edges insert %s (%d->%d): %w", sessionID, e.FromIdx, e.ToIdx, err)
			}
		}
	}
	if err := tx.Commit(); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		return fmt.Errorf("session: message edges commit: %w", err)
	}
	return nil
}

// GetMessageEdges returns the session's persisted dependency edges,
// ordered by (from_idx, to_idx). No rows -> nil slice, nil error.
func (s *SQLiteStore) GetMessageEdges(sessionID string) ([]MessageEdge, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if err := s.ensureMessageEdgesTable(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(
		`SELECT from_idx, to_idx FROM session_message_edges WHERE session_id = ? ORDER BY from_idx, to_idx`,
		sessionID) //nolint:mutexio // mutex serializes sqlite connection access //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("session: message edges query %s: %w", sessionID, err)
	}
	defer rows.Close()

	var out []MessageEdge
	for rows.Next() {
		var e MessageEdge
		if err := rows.Scan(&e.FromIdx, &e.ToIdx); err != nil {
			return nil, fmt.Errorf("session: message edges scan %s: %w", sessionID, err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("session: message edges iterate %s: %w", sessionID, err)
	}
	return out, nil
}

// SetMessageEdges replaces the in-memory session's edge table (the
// MemoryStore twin; same replace-on-write semantics).
func (s *MemoryStore) SetMessageEdges(sessionID string, edges []MessageEdge) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.messageEdges == nil {
		s.messageEdges = make(map[string][]MessageEdge)
	}
	if len(edges) == 0 {
		delete(s.messageEdges, sessionID)
		return nil
	}
	out := make([]MessageEdge, len(edges))
	copy(out, edges)
	s.messageEdges[sessionID] = out
	return nil
}

// GetMessageEdges returns the in-memory session's edge table in
// (from_idx, to_idx) order (edges are stored sorted by the writer;
// the read re-sorts defensively to keep the contract without trusting
// the writer). No rows -> nil slice, nil error.
func (s *MemoryStore) GetMessageEdges(sessionID string) ([]MessageEdge, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	edges := s.messageEdges[sessionID]
	if len(edges) == 0 {
		return nil, nil
	}
	out := make([]MessageEdge, len(edges))
	copy(out, edges)
	sortMessageEdges(out)
	return out, nil
}

// sortMessageEdges orders edges by (FromIdx, ToIdx) — the persisted
// read contract (deterministic order for the selection expansion pass).
func sortMessageEdges(edges []MessageEdge) {
	for i := 1; i < len(edges); i++ {
		for j := i; j > 0; j-- {
			a, b := edges[j-1], edges[j]
			if a.FromIdx < b.FromIdx || (a.FromIdx == b.FromIdx && a.ToIdx <= b.ToIdx) {
				break
			}
			edges[j-1], edges[j] = edges[j], edges[j-1]
		}
	}
}
