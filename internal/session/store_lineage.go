package session

// store_lineage.go implements durable session-to-session lineage (session
// fidelity 05/01, contract C-E1): the sessions.parent_session_id /
// parent_kind / parent_message_id columns, parent queries (SetParent,
// GetChildren, GetAncestors), and the one-shot backfill of legacy
// "fork of <name>" sessions onto their unique source session.
//
// The store keeps the queries neutral: it never imports internal/agent.
// Parent columns are additive (NOT NULL DEFAULT '' / 0), so legacy rows are
// roots until a writer or the backfill stamps them.

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// Parent kind enum (sessions.parent_kind). Empty string is the legacy/root
// bucket; only these three values are valid for a stamped link.
const (
	ParentKindFork         = "fork"
	ParentKindDelegate     = "delegate"
	ParentKindContinuation = "continuation"
)

// maxLineageDepth caps the ancestor walk so a malformed parent chain cannot
// spin forever (a cycle is also detected explicitly by id).
const maxLineageDepth = 64

// validParentKind reports whether kind is one of the C-E1 enum values.
func validParentKind(kind string) bool {
	switch kind {
	case ParentKindFork, ParentKindDelegate, ParentKindContinuation:
		return true
	default:
		return false
	}
}

// lineageSessionColumns is the exact sessions column order consumed by
// scanSessionRow (shared so the lineage queries cannot drift from Get).
const lineageSessionColumns = "id, name, conversation_id, created_at, last_activity, attached_clients, worker_ids, description, leaf_message_id, project_id, project_path, no_fence, archived, worktree_id, worktree_path, owner_id, foreground, last_user_message_at, detection_context, goal_id, employee_id, plan_mode, description_user_set, origin, parent_session_id, parent_kind, parent_message_id, end_reason"

// SetParent stamps the lineage parent on a session row. parentMessageID is
// the source session's leaf message at fork time (0 for delegate/other).
// The row must exist; the parent row itself is not required to exist (a
// delegate can be spawned for a parent session that has no row yet).
func (s *SQLiteStore) SetParent(ctx context.Context, sessionID, parentID, kind string, parentMessageID int64) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("set session parent: %w", err)
	}
	if sessionID == "" {
		return fmt.Errorf("set session parent: session id required")
	}
	if !validParentKind(kind) {
		return fmt.Errorf("set session parent: invalid parent kind %q", kind)
	}
	if parentID == sessionID {
		return fmt.Errorf("set session parent: session %s cannot be its own parent", sessionID)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET parent_session_id = ?, parent_kind = ?, parent_message_id = ? WHERE id = ?`,
		parentID, kind, parentMessageID, sessionID,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("set session parent %s: %w", sessionID, err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("set session parent %s: rows affected: %w", sessionID, err)
	}
	if rows == 0 {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	return nil
}

// GetChildren returns every session whose parent_session_id is sessionID
// (both fork and delegate children), ordered oldest first. Children joinable
// through child_descriptors.session_id (a durable delegate descriptor whose
// parent_session_id names sessionID, even when the sessions row itself was
// never lineage-stamped) are included and deduplicated against the direct
// parent_session_id matches.
func (s *SQLiteStore) GetChildren(ctx context.Context, sessionID string) ([]Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("get session children: %w", err)
	}
	if sessionID == "" {
		return nil, fmt.Errorf("get session children: session id required")
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	rows, err := s.db.QueryContext(ctx,
		`SELECT `+lineageSessionColumns+` FROM sessions
		 WHERE parent_session_id = ?
		    OR id IN (SELECT session_id FROM child_descriptors WHERE parent_session_id = ? AND session_id != '')
		 ORDER BY created_at ASC, id ASC`,
		sessionID, sessionID,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("get session children %s: %w", sessionID, err)
	}
	defer rows.Close()

	var out []Session
	for rows.Next() {
		sess := s.scanSessionRow(rows.Scan)
		if sess == nil {
			return nil, fmt.Errorf("get session children %s: failed to scan row", sessionID)
		}
		out = append(out, *sess)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("get session children %s: %w", sessionID, err)
	}
	return out, nil
}

// GetAncestors walks parent_session_id from sessionID upward, nearest parent
// first. It is cycle-safe: a malformed cycle returns an error instead of
// looping, and the walk is capped at maxLineageDepth.
func (s *SQLiteStore) GetAncestors(ctx context.Context, sessionID string) ([]Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("get session ancestors: %w", err)
	}
	if sessionID == "" {
		return nil, fmt.Errorf("get session ancestors: session id required")
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	visited := map[string]bool{sessionID: true}
	var out []Session
	current := sessionID
	for {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("get session ancestors: %w", err)
		}
		row := s.getByColumnUnsafe("id", current)
		if row == nil {
			break
		}
		parent := row.ParentSessionID
		if parent == "" {
			break
		}
		if visited[parent] {
			return nil, fmt.Errorf("session lineage cycle detected: %s -> %s", current, parent)
		}
		if len(out) >= maxLineageDepth {
			return nil, fmt.Errorf("session lineage depth exceeds %d at %s", maxLineageDepth, current)
		}
		visited[parent] = true
		parentRow := s.getByColumnUnsafe("id", parent)
		if parentRow == nil {
			break
		}
		out = append(out, *parentRow)
		current = parent
	}
	return out, nil
}

// BackfillForkLinks resolves legacy fork sessions whose name is
// "fork of <name>" to the unique session named <name>. Ambiguous target
// names are skipped and counted (never guessed). Idempotent: only rows with
// an empty parent_session_id are considered, so a second run is a no-op.
func (s *SQLiteStore) BackfillForkLinks(ctx context.Context) (applied, ambiguous int, err error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, fmt.Errorf("backfill fork links: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	return s.backfillForkLinksLocked(ctx)
}

// backfillForkLinksLocked is the caller-locked backfill body (migrate runs
// before the store is shared, BackfillForkLinks wraps it under s.mu).
func (s *SQLiteStore) backfillForkLinksLocked(ctx context.Context) (applied, ambiguous int, err error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name FROM sessions WHERE parent_session_id = '' AND name LIKE 'fork of %' ORDER BY id`,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return 0, 0, fmt.Errorf("backfill fork links: query candidates: %w", err)
	}
	type forkCandidate struct {
		id   string
		name string
	}
	var candidates []forkCandidate
	for rows.Next() {
		var c forkCandidate
		if scanErr := rows.Scan(&c.id, &c.name); scanErr != nil {
			rows.Close()
			return 0, 0, fmt.Errorf("backfill fork links: scan candidate: %w", scanErr)
		}
		candidates = append(candidates, c)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		rows.Close()
		return 0, 0, fmt.Errorf("backfill fork links: iterate candidates: %w", rowsErr)
	}
	rows.Close() //nolint:sqlclosecheck // explicit close before issuing target queries on the same db

	for _, c := range candidates {
		if err := ctx.Err(); err != nil {
			return applied, ambiguous, fmt.Errorf("backfill fork links: %w", err)
		}
		targetName := strings.TrimPrefix(c.name, "fork of ")
		if targetName == "" || targetName == c.name {
			continue
		}
		targetRows, err := s.db.QueryContext(ctx,
			`SELECT id FROM sessions WHERE name = ? AND id <> ?`, targetName, c.id,
		) //nolint:mutexio // mutex serializes sqlite connection access
		if err != nil {
			return applied, ambiguous, fmt.Errorf("backfill fork links: lookup %q: %w", targetName, err)
		}
		var targets []string
		for targetRows.Next() {
			var id string
			if scanErr := targetRows.Scan(&id); scanErr != nil {
				targetRows.Close()
				return applied, ambiguous, fmt.Errorf("backfill fork links: scan target: %w", scanErr)
			}
			targets = append(targets, id)
		}
		if rowsErr := targetRows.Err(); rowsErr != nil {
			targetRows.Close()
			return applied, ambiguous, fmt.Errorf("backfill fork links: iterate targets: %w", rowsErr)
		}
		targetRows.Close() //nolint:sqlclosecheck // explicit close before the update statement

		switch len(targets) {
		case 0:
			// No matching source session: leave the row untouched.
		case 1:
			result, err := s.db.ExecContext(ctx,
				`UPDATE sessions SET parent_session_id = ?, parent_kind = ? WHERE id = ? AND parent_session_id = ''`,
				targets[0], ParentKindFork, c.id,
			) //nolint:mutexio // mutex serializes sqlite connection access
			if err != nil {
				return applied, ambiguous, fmt.Errorf("backfill fork links: update %s: %w", c.id, err)
			}
			affected, err := result.RowsAffected()
			if err != nil {
				return applied, ambiguous, fmt.Errorf("backfill fork links: rows affected %s: %w", c.id, err)
			}
			applied += int(affected)
		default:
			// Ambiguous target name: never guess a parent.
			ambiguous++
		}
	}
	return applied, ambiguous, nil
}

// SetParent stamps the lineage parent on a session in memory, mirroring the
// SQLite contract (kind validated, missing row errors).
func (s *MemoryStore) SetParent(ctx context.Context, sessionID, parentID, kind string, parentMessageID int64) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("set session parent: %w", err)
	}
	if sessionID == "" {
		return fmt.Errorf("set session parent: session id required")
	}
	if !validParentKind(kind) {
		return fmt.Errorf("set session parent: invalid parent kind %q", kind)
	}
	if parentID == sessionID {
		return fmt.Errorf("set session parent: session %s cannot be its own parent", sessionID)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	sess, exists := s.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	sess.ParentSessionID = parentID
	sess.ParentKind = kind
	sess.ParentMessageID = parentMessageID
	return nil
}

// GetChildren returns every in-memory session whose parent_session_id is
// sessionID, ordered oldest first (value copies, matching SQLite). Children
// joinable through child_descriptors.session_id are unioned in and
// deduplicated, mirroring SQLiteStore.
func (s *MemoryStore) GetChildren(ctx context.Context, sessionID string) ([]Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("get session children: %w", err)
	}
	if sessionID == "" {
		return nil, fmt.Errorf("get session children: session id required")
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	byID := make(map[string]*Session)
	for _, sess := range s.sessions {
		if sess.ParentSessionID == sessionID {
			byID[sess.ID] = sess
		}
	}
	for _, rec := range s.childDescs {
		if rec.ParentSessionID != sessionID || rec.SessionID == "" {
			continue
		}
		if sess, ok := s.sessions[rec.SessionID]; ok {
			byID[sess.ID] = sess
		}
	}
	out := make([]Session, 0, len(byID))
	for _, sess := range byID {
		out = append(out, *sess)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// GetAncestors walks parent_session_id from sessionID upward in memory,
// cycle-safe and depth-capped like SQLiteStore.
func (s *MemoryStore) GetAncestors(ctx context.Context, sessionID string) ([]Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("get session ancestors: %w", err)
	}
	if sessionID == "" {
		return nil, fmt.Errorf("get session ancestors: session id required")
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	visited := map[string]bool{sessionID: true}
	var out []Session
	current := sessionID
	for {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("get session ancestors: %w", err)
		}
		row := s.sessions[current]
		if row == nil {
			break
		}
		parent := row.ParentSessionID
		if parent == "" {
			break
		}
		if visited[parent] {
			return nil, fmt.Errorf("session lineage cycle detected: %s -> %s", current, parent)
		}
		if len(out) >= maxLineageDepth {
			return nil, fmt.Errorf("session lineage depth exceeds %d at %s", maxLineageDepth, current)
		}
		visited[parent] = true
		parentRow := s.sessions[parent]
		if parentRow == nil {
			break
		}
		out = append(out, *parentRow)
		current = parent
	}
	return out, nil
}

// BackfillForkLinks is the in-memory twin of the SQLite fork-name backfill.
func (s *MemoryStore) BackfillForkLinks(ctx context.Context) (applied, ambiguous int, err error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, fmt.Errorf("backfill fork links: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	nameCount := make(map[string]int, len(s.sessions))
	for _, sess := range s.sessions {
		nameCount[sess.Name]++
	}
	for _, sess := range s.sessions {
		if sess.ParentSessionID != "" {
			continue
		}
		targetName := strings.TrimPrefix(sess.Name, "fork of ")
		if targetName == "" || targetName == sess.Name {
			continue
		}
		count := nameCount[targetName]
		switch count {
		case 1:
			var targetID string
			for _, cand := range s.sessions {
				if cand.ID != sess.ID && cand.Name == targetName {
					targetID = cand.ID
					break
				}
			}
			if targetID == "" {
				continue
			}
			sess.ParentSessionID = targetID
			sess.ParentKind = ParentKindFork
			applied++
		case 0:
			// No matching source session: leave untouched.
		default:
			ambiguous++
		}
	}
	return applied, ambiguous, nil
}
