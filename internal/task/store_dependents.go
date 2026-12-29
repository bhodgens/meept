package task

import (
	"fmt"
)

// ListPendingDependents returns the PENDING child tasks whose dependency
// edge points at parentID (Task.InheritedFrom — the task→task dependency
// lane protocol.go documents as "parent task ID for subtasks"). This is
// the read half of the dependency-cascade blocked producer (issue #272):
// when a blocker task fails or is rejected, its still-pending dependents
// cannot ever start, and the producer parks them at StateBlocked with
// blocked_by metadata instead.
//
// Only StatePending rows come back: those are exactly the dependents the
// legal pending -> blocked edge can move (G-RTS F10). Dependents already
// executing/testing/terminal are NOT the producer's business and are
// excluded at the query, not filtered by callers.
//
// An empty result is a normal outcome (no dependents, or none pending) —
// it is not an error.
func (s *Store) ListPendingDependents(parentID string) ([]*Task, error) {
	rows, err := s.db.Query(`
		SELECT id, name, description, project_dir, workspace_dir, state,
		       git_repo, memvid_zone, metadata, total_jobs, completed_jobs,
		       failed_jobs, created_at, started_at, updated_at, memory_refs, context_query,
		       inherited_from, created_memories, assigned_agent, token_usage, goal_id, turn_id, token_usage_json
		FROM tasks
		WHERE inherited_from = ? AND state = ?
		ORDER BY updated_at DESC`, parentID, string(StatePending))
	if err != nil {
		return nil, fmt.Errorf("failed to list pending dependents: %w", err)
	}
	defer rows.Close()

	var tasks []*Task
	for rows.Next() {
		t, err := s.scanTaskRows(rows)
		if err != nil {
			s.logger.Error("Failed to scan pending dependent", "error", err)
			continue
		}
		tasks = append(tasks, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate pending dependents: %w", err)
	}
	return tasks, nil
}
