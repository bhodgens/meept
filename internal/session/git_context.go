package session

// Session git-context resolution (C-B2, leaf 02/02): record the git repo
// root + current branch in the detection context at session create. The
// RPC session.create path resolves it here; package session must not import
// package project or package services (dependency direction: daemon ->
// {session, project}), so this is a self-contained walk-up probe mirroring
// the services-layer resolver (services.probeGitContext).

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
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

// probeGitIdentity walks up from dir looking for a .git entry (directory or
// worktree file), then asks git for the repo root (`rev-parse --show-toplevel`)
// and the current branch (`symbolic-ref --short HEAD`; detached HEAD -> "").
// Any failure degrades to ok=false.
func probeGitIdentity(ctx context.Context, dir string) (root, branch string, ok bool) {
	if dir == "" {
		return "", "", false
	}
	clean := filepath.Clean(dir)
	fi, err := os.Stat(clean)
	if err != nil || !fi.IsDir() {
		return "", "", false
	}
	found := ""
	for cur := clean; ; {
		if _, statErr := os.Stat(filepath.Join(cur, ".git")); statErr == nil {
			found = cur
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	if found == "" {
		return "", "", false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	out, err := runGitProbe(cctx, found, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", false
	}
	root = filepath.Clean(strings.TrimSpace(string(out)))
	if root == "" || root == "." {
		return "", "", false
	}
	// Git resolves symlinked paths (macOS /var -> /private/var); keep the
	// caller's lexical root when the walked-up dir IS the repo root.
	if resolved, rerr := filepath.EvalSymlinks(found); rerr == nil && resolved == root {
		root = found
	}
	branchOut, branchErr := runGitProbe(cctx, root, "symbolic-ref", "--short", "HEAD")
	if branchErr != nil {
		// Detached HEAD (or a git failure): branch stays empty.
		return root, "", true
	}
	return root, strings.TrimSpace(string(branchOut)), true
}

// runGitProbe runs one git command in dir with the probe context, returning
// stdout. Errors are returned to the caller (which degrades to empty git
// context).
func runGitProbe(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	return cmd.Output()
}
