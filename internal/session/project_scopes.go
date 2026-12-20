package session

// project_scopes.go — the session->project attribution bridge (issue #287:
// attention.list's `changes` source, so staged file changes join the same
// operator queue as task/gate approvals).
//
// Attention is GOAL/PROJECT scoped; pending file changes are SESSION scoped.
// The bridge is the binding every session already carries: `project_id` (the
// per-session create/SetProject binding, see resolveCreateProjectBinding) and
// `goal_id` (SetGoalID). This file exposes it as ONE bulk read so the feed
// never issues a query per session, and as a CONCRETE method on both stores
// rather than a session.Store interface method: session.Store is deliberately
// wide, and test fakes embed the interface, so an added interface method would
// be a silent nil-call trap for every fake. Consumers assert the narrow
// shape they need (internal/daemon attention wiring does exactly that).

import "sort"

// ProjectScope is one session's project attribution: the project it is bound
// to and, when the session is bound to a goal, that goal. Consumers use it to
// pull session-scoped state into a project-scoped view.
type ProjectScope struct {
	SessionID string
	ProjectID string
	GoalID    string
}

// ListProjectScopes returns the attribution for every session bound to
// projectID, ascending by session id. projectID "" means every session bound
// to SOME project — an unbound session (empty project_id) is never returned,
// because it cannot be attributed to a project in any scope.
//
// One query, no per-session lookup. Archived sessions are included on purpose:
// archiving does not unbind a session, and a staged change that still exists
// must stay visible in its project's queue rather than vanish silently.
func (s *SQLiteStore) ListProjectScopes(projectID string) ([]ProjectScope, error) {
	query := `SELECT id, project_id, COALESCE(goal_id, '') FROM sessions WHERE project_id IS NOT NULL AND project_id <> ''`
	args := []any{}
	if projectID != "" {
		query += ` AND project_id = ?`
		args = append(args, projectID)
	}
	query += ` ORDER BY id ASC`

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close() // matches the neighbouring store files; Close on a drained cursor is inert

	scopes := []ProjectScope{}
	for rows.Next() {
		var sc ProjectScope
		if err := rows.Scan(&sc.SessionID, &sc.ProjectID, &sc.GoalID); err != nil {
			return nil, err
		}
		scopes = append(scopes, sc)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return scopes, nil
}

// ListProjectScopes is the MemoryStore twin of SQLiteStore.ListProjectScopes:
// one pass over the session map, filtered the same way, ascending by id.
func (s *MemoryStore) ListProjectScopes(projectID string) ([]ProjectScope, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	scopes := make([]ProjectScope, 0, len(s.sessions))
	for id, session := range s.sessions {
		if session == nil || session.ProjectID == "" {
			continue
		}
		if projectID != "" && session.ProjectID != projectID {
			continue
		}
		scopes = append(scopes, ProjectScope{
			SessionID: id,
			ProjectID: session.ProjectID,
			GoalID:    session.GoalID,
		})
	}
	sort.Slice(scopes, func(i, j int) bool { return scopes[i].SessionID < scopes[j].SessionID })
	return scopes, nil
}
