package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/bhodgens/meept/internal/plan"
)

// phaseWorktreeProvisioner returns a production SetPhaseWorktreeProvisioner
// callback: it materializes an isolated `git worktree` of the active
// project's local repo per phase, under the phase-worktrees root
// (<state_dir|data_dir>/phase-worktrees/<taskID>-<phaseName>), so
// concurrently active phases never share one working tree.
//
// Design notes:
//   - `git worktree add` (not clone) keeps the per-phase cost proportional
//     to the repo's checkout, not its history, and shares the object store.
//   - The worktree is DETACHED at the project's current HEAD; phase-level
//     artifact isolation is the point, not divergence from main. The binding
//     returned alongside the path therefore describes the CREATED worktree's
//     own state, read back from it: never the project repo's HEAD branch
//     (the worktree is not on that branch), never the literal "HEAD". A
//     detached worktree yields the explicit marker
//     "detached at <sha>" (plan.DetachedWorktreeRef); if someone checked a
//     real branch out inside the worktree, that branch name is returned.
//     The read-back also covers the reuse path, so a restart re-records what
//     the surviving worktree actually is.
//   - Provisioning failure degrades to "no worktree" (the orchestrator logs
//     a Warn and the phase runs on the session/project dir) — never fails
//     the phase start.
//   - Existing path (daemon restart mid-task) is reused when it still
//     contains a .git file, making provisioning idempotent per phase.
func phaseWorktreeProvisioner(wtRoot string, activeProjectPath func(ctx context.Context) string, logger *slog.Logger) func(ctx context.Context, taskID, phaseID, phaseName string) (path, branch string, err error) {
	return func(ctx context.Context, taskID, phaseID, phaseName string) (string, string, error) {
		if logger == nil {
			logger = slog.Default()
		}
		repoPath := activeProjectPath(ctx)
		if repoPath == "" {
			return "", "", nil // no active project: nothing to isolate
		}
		if !isGitRepo(repoPath) {
			return "", "", nil // non-git project: isolation impossible, run shared
		}
		slug := strings.ReplaceAll(strings.ToLower(phaseName), " ", "-")
		wtPath := filepath.Join(wtRoot, fmt.Sprintf("%s-%s", taskID, slug))
		if wtPath == wtRoot || !strings.HasPrefix(wtPath, wtRoot+string(os.PathSeparator)) {
			return "", "", fmt.Errorf("phase worktree path %q escapes root %q", wtPath, wtRoot)
		}
		if fi, err := os.Stat(filepath.Join(wtPath, ".git")); err == nil && !fi.IsDir() {
			// Already provisioned (restart mid-task). Report the worktree's
			// ACTUAL state (branch when one is checked out, else the
			// detached marker with its current sha), not a guessed base.
			// The canonical path is what the removal paths (git worktree
			// list, prune) will report, so resolve it here too.
			if real, rerr := filepath.EvalSymlinks(wtPath); rerr == nil {
				wtPath = real
			}
			return wtPath, worktreeBindingRef(wtPath), nil
		}
		if err := os.MkdirAll(wtRoot, 0o755); err != nil {
			return "", "", fmt.Errorf("phase worktree root: %w", err)
		}
		cmd := exec.CommandContext(ctx, "git", "-C", repoPath, "worktree", "add", "--detach", wtPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", "", fmt.Errorf("git worktree add %s: %w: %s", wtPath, err, strings.TrimSpace(string(out)))
		}
		// Read the binding from the worktree that now exists. Resolving it
		// BEFORE creation (the old behavior) named the repo's HEAD branch,
		// which the detached worktree is not on — the GUI then tagged that
		// branch as the plan's.
		//
		// The path is canonicalized too: git reports symlink-resolved
		// worktree paths (macOS /var vs /private/var), and a removal path
		// (meept worktree prune) matches the plan binding by directory, so
		// the RECORDED path must be the same string git will report.
		if real, rerr := filepath.EvalSymlinks(wtPath); rerr == nil {
			wtPath = real
		}
		binding := worktreeBindingRef(wtPath)
		logArgs := []any{"task_id", taskID, "phase", phaseName, "path", wtPath, "binding", binding}
		if plan.IsDetachedWorktreeRef(binding) {
			// The usual case: the phase worktree is detached, so ops get the
			// commit it is pinned at next to the marker.
			logArgs = append(logArgs, "detached_sha", plan.DetachedWorktreeRefSHA(binding))
		}
		logger.Info("phase worktree provisioned", logArgs...)
		return wtPath, binding, nil
	}
}

// worktreeBindingRef renders the plan binding for the worktree at wtPath from
// the worktree's OWN state: the checked-out branch when HEAD is on one, else
// the explicit detached marker plan.DetachedWorktreeRef("<sha>"). "" when the
// probe cannot read either (nothing honest to record).
func worktreeBindingRef(wtPath string) string {
	name := strings.TrimSpace(gitProbe(wtPath, "rev-parse", "--abbrev-ref", "HEAD"))
	if name != "" && name != "HEAD" {
		return name
	}
	sha := strings.TrimSpace(gitProbe(wtPath, "rev-parse", "--short", "HEAD"))
	return plan.DetachedWorktreeRef(sha)
}

// gitProbe runs git in dir and returns stdout ("" on any failure: callers
// treat an unreadable value as absent, never fatal).
func gitProbe(dir string, args ...string) string {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// isGitRepo reports whether dir is inside a git work tree.
func isGitRepo(dir string) bool {
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--is-inside-work-tree")
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}
