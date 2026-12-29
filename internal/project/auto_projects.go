package project

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// auto_projects.go implements the lifecycle side of the AUTO-PROJECT MINT
// (project-model proposal §2.4): projects minted under the auto root are
// swept when no session references them anymore — never when the git tree
// carries user-authored content beyond the initial commit (dirty-tree
// guard).
//
// The auto root is DAEMON-HOME-relative by default (~/.meept/auto-projects),
// never repo-relative: an UNBOUND session by definition has no repo context
// (proposal §2.1).

// SetAutoProjectRoot arms the manager's auto-project cleanup: root is the
// mint root (absolute; the daemon resolves the daemon-home default). Empty
// is a no-op — the feature is opt-in and off by default. Called once at
// boot; the sweep reads it defensively (unwired root = sweep no-op).
func (pm *ProjectManager) SetAutoProjectRoot(root string) {
	if root == "" {
		return
	}
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	pm.autoProjectRoot = root
}

// SetAutoProjectRemovedHook wires the best-effort post-delete cleanup
// callback SweepAutoProjects runs after it deletes a project row (C-B2: the
// daemon uses it to ClearProjectRef on the session store so no session keeps
// a dangling project id). Package project must not import package session,
// so the caller supplies the closure. Nil is a no-op; an error from the hook
// is logged and never fails the sweep.
func (pm *ProjectManager) SetAutoProjectRemovedHook(fn func(ctx context.Context, projectID string) error) {
	if pm == nil {
		return
	}
	pm.autoProjectRemovedHook = fn
}

// AutoProjectRootWired reports whether SetAutoProjectRoot has armed the
// auto-project cleanup. The daemon consults it before wiring the lifecycle
// sweep (unwired = feature off, no sweep cost).
func (pm *ProjectManager) AutoProjectRootWired() bool {
	return pm != nil && pm.autoProjectRoot != ""
}

// UnderAutoProjectRoot reports whether path lives inside the configured
// auto root (lexically, after abs-both). False when the root is unwired or
// path is not under it — external projects are NEVER cleanup candidates.
func (pm *ProjectManager) UnderAutoProjectRoot(path string) bool {
	if pm == nil || pm.autoProjectRoot == "" || path == "" {
		return false
	}
	absRoot, err := filepath.Abs(pm.autoProjectRoot)
	if err != nil {
		return false
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, absPath)
	if err != nil {
		return false
	}
	return rel != "." && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel)
}

// autoGit runs a git command in dir and returns stdout. Exported-file
// separation: this is the auto-project lane's own git probe (stdout only)
// distinct from gitOutput/runGit (which serve registration/rename lanes).
func autoGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), err
}

// hasUserContent reports whether the git repo at dir carries user-authored
// content. The freshly minted shape is: empty repo (unborn HEAD, zero
// commits) plus the .meept/ sidecar the mint itself wrote. Anything beyond
// that — an untracked file other than the sidecar, a modification, a
// commit — means the session wrote something worth keeping. Git failures
// (missing binary, not a repo, unreadable HEAD) are treated as dirty:
// never delete what cannot be proven clean.
func (pm *ProjectManager) hasUserContent(ctx context.Context, dir string) bool {
	// Git failures vote dirty (fail-safe).
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return true
	}
	// Uncommitted changes => user content. The mint's own sidecar
	// (.meept/project_id) is machinery, not user content: a fresh mint
	// shows it as untracked, so exclude it from the porcelain scan.
	out, err := autoGit(ctx, dir, "status", "--porcelain")
	if err != nil {
		return true
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "?? ")
		line = strings.TrimSpace(line)
		if line == "" || line == sidecarDir || strings.HasPrefix(line, sidecarDir+"/") {
			continue
		}
		return true
	}
	// Commit count: unborn HEAD (the fresh-mint shape) or exactly the
	// initial commit is clean; anything more is user history.
	countOut, err := autoGit(ctx, dir, "rev-list", "--count", "HEAD")
	if err != nil {
		// rev-list fails on an unborn HEAD — distinguish that (clean)
		// from any other git failure (dirty) via rev-parse --verify.
		if headOut, headErr := autoGit(ctx, dir, "rev-parse", "--verify", "HEAD"); headErr != nil || strings.TrimSpace(headOut) == "" {
			return false // unborn HEAD: zero commits, nothing user-made
		}
		return true
	}
	switch strings.TrimSpace(countOut) {
	case "", "0", "1":
		return false
	}
	return true
}

// SweepAutoProjects removes auto-minted projects that no session references
// anymore AND whose git tree holds nothing beyond the initial commit.
// This is the lifecycle cleanup tie-in (proposal §2.4), joining the
// project_recents prune pattern: the daemon's session lifecycle hook runs
// it (async, best-effort) on every archive/delete event.
//
// For each registered project under the auto root:
//
//   - REFERENCED-BY-SESSION GUARD: referenced(projectID) returning true
//     (any session — live or archived — carries that project id) keeps the
//     project. A nil referencer keeps everything.
//   - DIRTY-TREE GUARD: any commit beyond the initial one, or any
//     uncommitted/untracked change (the mint's own .meept/ sidecar
//     excluded), skips deletion — user-authored content is never
//     auto-deleted even with zero referencing sessions.
//   - Otherwise: unregistered from the store, directory removed.
//
// Returns the ids whose project row AND directory were actually removed (a
// project whose RemoveAll failed is unregistered but not reported — the
// caller must never be told a tree is gone when only the row was deleted).
func (pm *ProjectManager) SweepAutoProjects(ctx context.Context, referenced func(projectID string) bool) ([]string, error) {
	if pm == nil || pm.autoProjectRoot == "" {
		return nil, nil
	}
	projects, err := pm.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list projects for auto sweep: %w", err)
	}
	var removed []string
	for _, p := range projects {
		if p == nil || !pm.UnderAutoProjectRoot(p.LocalPath) {
			continue
		}
		if referenced != nil && referenced(p.ID) {
			continue
		}
		// Dirty-tree guard: a repo the session wrote to is preserved
		// even with zero referencing sessions (the data outlives the
		// binding, per the proposal's never-lose-content rule).
		if pm.hasUserContent(ctx, p.LocalPath) {
			pm.logger.Info("auto-project kept: tree has content beyond the initial commit",
				"project_id", p.ID,
				"path", p.LocalPath,
			)
			continue
		}
		if err := pm.store.DeleteProject(ctx, p.ID); err != nil {
			pm.logger.Warn("auto-project sweep: store delete failed",
				"project_id", p.ID,
				"error", err,
			)
			continue
		}
		// Post-delete cleanup hook (C-B2): clear dangling session
		// project references to the removed project. Best-effort: a
		// hook failure is logged and never undoes the sweep.
		if pm.autoProjectRemovedHook != nil {
			if herr := pm.autoProjectRemovedHook(ctx, p.ID); herr != nil {
				pm.logger.Warn("auto-project sweep: post-delete session cleanup failed",
					"project_id", p.ID,
					"error", herr,
				)
			}
		}
		if err := os.RemoveAll(p.LocalPath); err != nil {
			pm.logger.Warn("auto-project sweep: directory removal failed (project unregistered)",
				"project_id", p.ID,
				"path", p.LocalPath,
				"error", err,
			)
			// The row is gone but the tree survived: never report the id as
			// removed — callers would be told the tree is gone when only the
			// registration was deleted, leaving an orphan directory under
			// the auto root (L-4). The Warn above is the operator's signal.
			continue
		}
		pm.logger.Info("auto-project swept",
			"project_id", p.ID,
			"path", p.LocalPath,
		)
		removed = append(removed, p.ID)
	}
	return removed, nil
}
