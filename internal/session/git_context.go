package session

// Session git-context resolution (C-B2, leaf 02/02): record the git repo
// root + current branch in the detection context at session create. The
// RPC session.create path resolves it here; the walk-up probe itself is
// the shared project.ProbeGitInfo resolver (no import cycle: internal/project
// does not depend on internal/session).

import (
	"context"

	"github.com/bhodgens/meept/internal/project"
)

// resolveSessionGitContext determines the git repo root + current branch for
// a newly created session on the RPC path. Bound sessions take the project's
// recorded identity from the binding when the resolver supplied one (a live
// probe of the project root refines the branch so a detached HEAD records an
// empty branch); unbound sessions are probed live from the client CWD. A
// non-git directory or any git failure degrades to empty fields — creation
// never fails on git.
func resolveSessionGitContext(ctx context.Context, binding *ProjectBinding, cwd string) (repoRoot, branch string) {
	if ctx == nil {
		ctx = context.Background()
	}
	var probeDir string
	if binding != nil {
		repoRoot = binding.GitRoot
		if repoRoot != "" {
			branch = binding.Branch
		}
		probeDir = binding.GitRoot
		if probeDir == "" {
			probeDir = binding.Path
		}
	}
	if probeDir == "" {
		probeDir = cwd
	}
	if root, br, ok := probeGitIdentity(ctx, probeDir); ok {
		if repoRoot == "" {
			repoRoot = root
		}
		branch = br
	}
	return repoRoot, branch
}

// probeGitIdentity is a thin wrapper over the shared project.ProbeGitInfo
// walk-up resolver (detached HEAD -> branch ""; non-git/error -> ok=false).
func probeGitIdentity(ctx context.Context, dir string) (root, branch string, ok bool) {
	return project.ProbeGitInfo(ctx, dir)
}
