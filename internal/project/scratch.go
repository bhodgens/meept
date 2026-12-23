package project

// C6 project scratch override (plan 20261221-worktree-hygiene
// 02-scratch-policy/03-project-scratch-override).
//
// The scratch override is PER-INSTALL state (ruling 3a): it lives
// column-side on the project row (projects.scratch_path) and must NEVER
// join any cluster sync payload. The Project model therefore carries no
// serialized scratch field — the wire surface (project.get /
// project.list) attaches it out-of-band from the dedicated store read.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// SetScratchPath stores the per-install scratch override for a project.
// An empty path CLEARS the override. If the project row does not exist
// yet, a minimal backing row is minted (the store seam contract: a first
// set against an unknown-but-minted project must succeed).
func (s *Store) SetScratchPath(ctx context.Context, projectID, path string) error {
	if projectID == "" {
		return fmt.Errorf("project id is required")
	}
	res, err := s.pool.Exec(ctx,
		`UPDATE projects SET scratch_path = ?, updated_at = ? WHERE id = ?`,
		path, formatTime(time.Now()), projectID)
	if err != nil {
		return fmt.Errorf("set scratch path: %w", err)
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		now := formatTime(time.Now())
		if _, err := s.pool.Exec(ctx,
			`INSERT INTO projects (id, name, mode, local_path, status, scratch_path, created_at, updated_at)
			 VALUES (?, ?, 'local', '', 'active', ?, ?, ?)`,
			projectID, projectID, path, now, now); err != nil {
			return fmt.Errorf("mint project row for scratch override: %w", err)
		}
	}
	return nil
}

// GetScratchPath returns the per-install scratch override for a project.
// Empty string means no override (cleared, or a legacy row created before
// any override write — the additive migration reads legacy rows as "").
// An unknown project id returns ErrNotFound: a typo'd id must not look
// like a cleared override.
func (s *Store) GetScratchPath(ctx context.Context, projectID string) (string, error) {
	row, err := s.pool.QueryRow(ctx,
		`SELECT COALESCE(scratch_path, '') FROM projects WHERE id = ?`, projectID)
	if err != nil {
		return "", err
	}
	var path string
	if err := row.Scan(&path); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", err
	}
	return path, nil
}

// ---------- manager seam (RPC / CLI surface) ----------

// SetScratchPath stores the per-install scratch override for a project
// (empty path clears). Delegates to the store.
func (pm *ProjectManager) SetScratchPath(ctx context.Context, projectID, path string) error {
	return pm.store.SetScratchPath(ctx, projectID, path)
}

// GetScratchPath returns the per-install scratch override for a project
// ("" = none). Delegates to the store.
func (pm *ProjectManager) GetScratchPath(ctx context.Context, projectID string) (string, error) {
	return pm.store.GetScratchPath(ctx, projectID)
}
