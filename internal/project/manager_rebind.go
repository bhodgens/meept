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
//     (SessionPathUpdater.UpdateSessionsProjectPath). The follow-up is NOT
//     best-effort: when it fails the project row is rolled back to the old
//     path and Rebind returns the error, so a caller never sees a successful
//     rebind whose sessions still resolve to the old directory.
//   - A session carrying live work (active worktree, foreground, or a
//     recent user message) must not exist here — the RPC layer refuses
//     the rebind first, so its on-disk workdir is never repointed out
//     from under a running agent.
//
// The new path must exist and be a directory on the daemon's filesystem;
// it may live anywhere (inside or outside projects.base_dir). Rebinding
// is idempotent: a path equal to the current one with unchanged git identity
// returns the project unchanged. The name always tracks
// filepath.Base(local_path), same invariant Rename enforces.
//
// Git verification: the new path is probed with the shared walk-up resolver.
// A git project (ModeGit) rebinding to a non-repository path is refused; a
// git target refreshes branch, normalized git_url and git_root (and upgrades
// a local project to ModeGit). A local project rebinding to a non-repo stays
// local with git_root and git_url cleared.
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

	repo, isGit := resolveGitRepoInfo(ctx, abs)
	if p.Mode == ModeGit && !isGit {
		return nil, fmt.Errorf("new path %q is not a git repository", abs)
	}

	// One project per directory: refuse when a DIFFERENT project row is
	// already bound to the target path (GetProjectByPath returns
	// ErrNotFound otherwise).
	if abs != p.LocalPath {
		if other, err := pm.store.GetProjectByPath(ctx, abs); err == nil && other != nil && other.ID != projectID {
			return nil, fmt.Errorf("path %q is already bound to project %q", abs, other.ID)
		}
	}

	newGitURL := p.GitURL
	newBranch := p.Branch
	// Both branches below assign newMode and newGitRoot unconditionally, so
	// they need no prior value: git target -> ModeGit + repo root; non-git
	// target -> ModeLocal + cleared git identity.
	var newMode Mode
	var newGitRoot string
	if isGit {
		newMode = ModeGit
		newGitRoot = repo.Root
		if repo.URL != "" {
			newGitURL = repo.URL
		}
		newBranch = pm.branchOrDefault(repo.Branch)
		if newGitURL != "" {
			if other, ok, lerr := pm.store.GetProjectByGitURL(ctx, newGitURL); lerr != nil {
				return nil, fmt.Errorf("lookup git url: %w", lerr)
			} else if ok && other != nil && other.ID != projectID {
				return nil, fmt.Errorf("git url %q is already bound to project %q", newGitURL, other.ID)
			}
		}
	} else {
		newMode = ModeLocal
		newGitRoot = ""
		newGitURL = ""
	}

	if abs == p.LocalPath && newMode == p.Mode && newGitURL == p.GitURL && newBranch == p.Branch && newGitRoot == p.GitRoot {
		return p, nil // idempotent no-op
	}

	oldPath := p.LocalPath
	oldName := p.Name
	oldMode := p.Mode
	oldGitURL := p.GitURL
	oldBranch := p.Branch
	oldGitRoot := p.GitRoot
	newName := filepath.Base(abs)
	p.LocalPath = abs
	p.Name = newName
	p.Mode = newMode
	p.GitURL = newGitURL
	p.Branch = newBranch
	p.GitRoot = newGitRoot
	if err := pm.store.UpdateProject(ctx, p); err != nil {
		return nil, fmt.Errorf("update project path: %w", err)
	}

	// Idle sessions bound to the old path follow. Live sessions cannot reach
	// this point — the RPC live-work guard runs first. A failed follow-up is
	// NOT reported as a successful rebind: the project row is rolled back to
	// the old path (so the caller's failure leaves a consistent project, and a
	// retry re-runs the session update instead of hitting the idempotent
	// no-op branch at the new path) and the error is returned.
	if pm.sessionStore != nil && oldPath != abs {
		if err := pm.sessionStore.UpdateSessionsProjectPath(ctx, oldPath, abs); err != nil {
			pm.logger.Warn("failed to update sessions after rebind; rolling project row back",
				"project_id", projectID,
				"old_path", oldPath,
				"new_path", abs,
				"error", err,
			)
			p.LocalPath = oldPath
			p.Name = oldName
			p.Mode = oldMode
			p.GitURL = oldGitURL
			p.Branch = oldBranch
			p.GitRoot = oldGitRoot
			if rbErr := pm.store.UpdateProject(ctx, p); rbErr != nil {
				return nil, fmt.Errorf("update sessions after rebind: %w (project row rollback FAILED: %v; project stands at %q with sessions at %q)",
					err, rbErr, abs, oldPath)
			}
			return nil, fmt.Errorf("update sessions after rebind: %w (project row rolled back to %q; nothing was rebound)", err, oldPath)
		}
	}

	pm.logger.Info("rebound project",
		"id", projectID,
		"old_path", oldPath,
		"new_path", abs,
	)

	return p, nil
}
