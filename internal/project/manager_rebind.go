package project

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// Rebind repoints a registered project at a different local directory.
//
// METADATA-ONLY MOVE: the store's local_path column is mutable
// (Store.UpdateProjectPath — the same writer the directory-rename flow
// uses), so a rebind is a store-row update on the EXISTING project id.
// No directory is moved and no files are touched. What happens to bound
// sessions (the caller, project.rebind in internal/rpc, refuses while any
// session with live work is bound, so only idle sessions can be bound
// here):
//
//   - Sessions whose project_path equals the OLD path follow the project
//     to the new path via the same bulk update the rename flow uses
//     (SessionPathUpdater.UpdateSessionsProjectPath) — best-effort.
//   - A session carrying live work (active worktree, foreground, or a
//     recent user message) must not exist here — the RPC layer refuses
//     the rebind first, so its on-disk workdir is never repointed out
//     from under a running agent.
//
// The new path must exist and be a directory on the daemon's filesystem;
// it may live anywhere (inside or outside projects.base_dir). Rebinding
// is idempotent: a path equal to the current one returns the project
// unchanged. The name always tracks filepath.Base(local_path), same
// invariant Rename enforces.
func (pm *ProjectManager) Rebind(ctx context.Context, projectID, newPath string) (*Project, error) {
	p, err := pm.store.GetProject(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("get project for rebind: %w", err)
	}

	abs, err := filepath.Abs(newPath)
	if err != nil {
		return nil, fmt.Errorf("resolve new path: %w", err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("new path %q is not accessible: %w", abs, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("new path %q is not a directory", abs)
	}

	if abs == p.LocalPath {
		return p, nil // idempotent no-op
	}

	// One project per directory: refuse when a DIFFERENT project row is
	// already bound to the target path (GetProjectByPath returns
	// ErrNotFound otherwise).
	if other, err := pm.store.GetProjectByPath(ctx, abs); err == nil && other != nil && other.ID != projectID {
		return nil, fmt.Errorf("path %q is already bound to project %q", abs, other.ID)
	}

	oldPath := p.LocalPath
	newName := filepath.Base(abs)
	if err := pm.store.UpdateProjectPath(ctx, projectID, abs, newName); err != nil {
		return nil, fmt.Errorf("update project path: %w", err)
	}

	// Idle sessions bound to the old path follow (best-effort, same as
	// the rename flow). Live sessions cannot reach this point — the RPC
	// live-work guard runs first.
	if pm.sessionStore != nil {
		if err := pm.sessionStore.UpdateSessionsProjectPath(ctx, oldPath, abs); err != nil {
			pm.logger.Warn("failed to update sessions after rebind",
				"project_id", projectID,
				"old_path", oldPath,
				"new_path", abs,
				"error", err,
			)
		}
	}

	p.LocalPath = abs
	p.Name = newName

	pm.logger.Info("rebound project",
		"id", projectID,
		"old_path", oldPath,
		"new_path", abs,
	)

	return p, nil
}
