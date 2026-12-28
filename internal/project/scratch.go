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
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SetScratchPath stores the per-install scratch override for a project.
// An empty path CLEARS the override. If the project row does not exist
// yet, a minimal backing row is minted (the store seam contract: a first
// set against an unknown-but-minted project must succeed).
//
// bughunt0927 B-L4 decision (LOW, owner-noted): the upsert STAYS. An
// unknown id mints a minimal row, which reads as a phantom project, so the
// question "should this be create-or-fail?" is a product call. Audit of the
// callers: the only production caller is
// internal/rpc/project_scratch.go handleScratchSet, which runs
// pm.Get(project_id) first and errors on an unknown id before reaching this
// method; the CLI (cmd/meept/projects.go) goes through that same RPC, so a
// phantom row is NOT reachable from a user-facing surface. The seam contract
// (per-install first-set against a freshly minted project) is why the upsert
// exists. Pinned by TestScratchPathUnknownIDMintsBackingRow so a future
// create-or-fail change is deliberate.
//
// #319 item 3: this is a SINGLE upsert statement
// (INSERT ... ON CONFLICT(id) DO UPDATE), not the old UPDATE-then-INSERT
// pair. The pair raced two concurrent first-setters into a PRIMARY KEY
// error on the losing INSERT; a single statement is atomic under SQLite's
// write lock, so the loser's conflict arm (DO UPDATE) lands cleanly.
func (s *Store) SetScratchPath(ctx context.Context, projectID, path string) error {
	if projectID == "" {
		return fmt.Errorf("project id is required")
	}
	now := formatTime(time.Now())
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO projects (id, name, mode, local_path, status, scratch_path, created_at, updated_at)
		 VALUES (?, ?, 'local', '', 'active', ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET scratch_path = excluded.scratch_path, updated_at = excluded.updated_at`,
		projectID, projectID, path, now, now); err != nil {
		return fmt.Errorf("set scratch path: %w", err)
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

// normalizeScratchPath normalizes a scratch override path at SET time
// (#319 item 4): tilde expansion, filepath.Clean, and a best-effort
// symlink resolution so a stored value never carries verbatim noise
// (`~/x/`, `./x`, `/var` vs `/private/var` on macOS). Trim first: a
// pasted path with trailing whitespace must not store junk. An empty
// result (caller passed only whitespace) means clear, mirroring the
// empty-clears contract.
func normalizeScratchPath(path string) string {
	p := strings.TrimSpace(path)
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				p = home
			} else {
				p = filepath.Join(home, p[2:])
			}
		}
	}
	p = filepath.Clean(p)
	// Best-effort: an un-created path stays Clean-ed only. EvalSymlinks
	// fails when a component is missing; that must not fail the set.
	if real, err := filepath.EvalSymlinks(p); err == nil {
		p = real
	}
	return p
}

// SetScratchPath stores the per-install scratch override for a project
// (empty path clears). The path is normalized at set time (tilde expansion,
// Clean, best-effort EvalSymlinks — mirroring the project.set expandTilde
// posture) so the stored value is canonical. Delegates to the store.
func (pm *ProjectManager) SetScratchPath(ctx context.Context, projectID, path string) error {
	return pm.store.SetScratchPath(ctx, projectID, normalizeScratchPath(path))
}

// GetScratchPath returns the per-install scratch override for a project
// ("" = none). Delegates to the store.
func (pm *ProjectManager) GetScratchPath(ctx context.Context, projectID string) (string, error) {
	return pm.store.GetScratchPath(ctx, projectID)
}
