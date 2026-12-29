package session

// Cross-DB project-reference maintenance (C-B2, leaf 02/02): helpers that
// touch the sessions table on behalf of project deletion/unregistration and
// the boot-time session git-context backfill. This file deliberately lives
// outside store_sqlite.go/store.go so the session-git-context leaf does not
// collide with sibling session-store work; it adds no schema columns.

import (
	"context"
	"fmt"
)

// ProjectRefClearer is the optional capability a session store exposes to
// clear dangling project references after a project is deleted/unregistered.
// Both *SQLiteStore and *MemoryStore implement it.
type ProjectRefClearer interface {
	// ClearProjectRef clears project_id and project_path on every session
	// bound to projectID in one transaction. It returns the number of
	// session rows updated. Zero matching rows is (0, nil), not an error.
	ClearProjectRef(ctx context.Context, projectID string) (int, error)
}

// SessionGitContextWriter is the optional capability a session store exposes
// to rewrite a session's detection_context without bumping last_activity. The
// boot backfill uses it when available and falls back to SetDetectionContext
// on stores that only implement the plain Store interface.
type SessionGitContextWriter interface {
	UpdateSessionGitContext(ctx context.Context, sessionID string, dc *DetectionContext) error
}

// ClearProjectRef clears project_id and project_path on every session bound
// to projectID in ONE transaction. Detection context (including the git
// fields) is preserved; other sessions are untouched; zero rows is nil error.
func (s *SQLiteStore) ClearProjectRef(ctx context.Context, projectID string) (int, error) {
	if s == nil || s.db == nil {
		return 0, fmt.Errorf("clear project ref: session store unavailable")
	}
	if projectID == "" {
		return 0, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return 0, fmt.Errorf("clear project ref: begin: %w", err)
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE sessions SET project_id = '', project_path = '' WHERE project_id = ?`,
		projectID,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		if rbErr := tx.Rollback(); rbErr != nil { //nolint:mutexio // mutex serializes sqlite connection access
			return 0, fmt.Errorf("clear project ref: exec: %w (rollback: %v)", err, rbErr)
		}
		return 0, fmt.Errorf("clear project ref: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		if rbErr := tx.Rollback(); rbErr != nil { //nolint:mutexio // mutex serializes sqlite connection access
			return 0, fmt.Errorf("clear project ref: rows affected: %w (rollback: %v)", err, rbErr)
		}
		return 0, fmt.Errorf("clear project ref: rows affected: %w", err)
	}
	if err := tx.Commit(); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		return 0, fmt.Errorf("clear project ref: commit: %w", err)
	}
	return int(rows), nil
}

// UpdateSessionGitContext rewrites the detection_context column without
// touching last_activity (a boot backfill is not session activity).
func (s *SQLiteStore) UpdateSessionGitContext(ctx context.Context, sessionID string, dc *DetectionContext) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("update session git context: session store unavailable")
	}
	if sessionID == "" {
		return fmt.Errorf("update session git context: empty session id")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET detection_context = ? WHERE id = ?`,
		marshalDetectionContext(dc), sessionID,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("update session git context: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("update session git context: rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	return nil
}

// ClearProjectRef is the MemoryStore counterpart of SQLiteStore.ClearProjectRef:
// clears project_id/project_path on in-memory sessions bound to projectID.
func (s *MemoryStore) ClearProjectRef(_ context.Context, projectID string) (int, error) {
	if s == nil || projectID == "" {
		return 0, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	n := 0
	for _, sess := range s.sessions {
		if sess == nil || sess.ProjectID != projectID {
			continue
		}
		sess.ProjectID = ""
		sess.ProjectPath = ""
		n++
	}
	return n, nil
}

// ProjectRefRebinder is the optional capability a session store exposes to
// move session rows OFF a merged-and-deleted project id onto the surviving
// project id. Both *SQLiteStore and *MemoryStore implement it; the archive
// facade forwards it to the hot store.
//
// It exists because the project store's boot-time git-identity backfill merges
// projects that normalize to the same git_url and deletes the duplicate rows —
// in a DIFFERENT database (projects.db vs sessions.db), so the merge cannot
// repoint sessions itself. The merge is recorded as a durable alias and the
// daemon boot path replays it through this method.
type ProjectRefRebinder interface {
	// RebindProjectRef moves every session bound to oldProjectID onto
	// newProjectID in one transaction, preserving project_path (the session's
	// own working directory is not implied to move with the project id).
	// It returns the number of session rows updated. Zero matching rows is
	// (0, nil), not an error.
	RebindProjectRef(ctx context.Context, oldProjectID, newProjectID string) (int, error)
}

// RebindProjectRef moves sessions.project_id from oldProjectID to
// newProjectID in ONE transaction. project_path is deliberately preserved: a
// merged duplicate project id may carry a different local_path than the
// keeper, and the session's own working directory stays where the user had it.
func (s *SQLiteStore) RebindProjectRef(ctx context.Context, oldProjectID, newProjectID string) (int, error) {
	if s == nil || s.db == nil {
		return 0, fmt.Errorf("rebind project ref: session store unavailable")
	}
	if oldProjectID == "" || newProjectID == "" {
		return 0, nil
	}
	if oldProjectID == newProjectID {
		return 0, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return 0, fmt.Errorf("rebind project ref: begin: %w", err)
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE sessions SET project_id = ? WHERE project_id = ?`,
		newProjectID, oldProjectID,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		if rbErr := tx.Rollback(); rbErr != nil { //nolint:mutexio // mutex serializes sqlite connection access
			return 0, fmt.Errorf("rebind project ref: exec: %w (rollback: %v)", err, rbErr)
		}
		return 0, fmt.Errorf("rebind project ref: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		if rbErr := tx.Rollback(); rbErr != nil { //nolint:mutexio // mutex serializes sqlite connection access
			return 0, fmt.Errorf("rebind project ref: rows affected: %w (rollback: %v)", err, rbErr)
		}
		return 0, fmt.Errorf("rebind project ref: rows affected: %w", err)
	}
	if err := tx.Commit(); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		return 0, fmt.Errorf("rebind project ref: commit: %w", err)
	}
	return int(rows), nil
}

// RebindProjectRef is the MemoryStore counterpart of
// SQLiteStore.RebindProjectRef: moves in-memory sessions bound to
// oldProjectID onto newProjectID, preserving project_path.
func (s *MemoryStore) RebindProjectRef(_ context.Context, oldProjectID, newProjectID string) (int, error) {
	if s == nil || oldProjectID == "" || newProjectID == "" || oldProjectID == newProjectID {
		return 0, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	n := 0
	for _, sess := range s.sessions {
		if sess == nil || sess.ProjectID != oldProjectID {
			continue
		}
		sess.ProjectID = newProjectID
		n++
	}
	return n, nil
}

// UpdateSessionGitContext is the MemoryStore counterpart of
// SQLiteStore.UpdateSessionGitContext.
func (s *MemoryStore) UpdateSessionGitContext(_ context.Context, sessionID string, dc *DetectionContext) error {
	if s == nil {
		return fmt.Errorf("update session git context: session store unavailable")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	sess, exists := s.sessions[sessionID]
	if !exists || sess == nil {
		return fmt.Errorf("session not found: %s", sessionID)
	}
	if dc == nil {
		sess.DetectionContext = nil
		return nil
	}
	cp := *dc
	sess.DetectionContext = &cp
	return nil
}
