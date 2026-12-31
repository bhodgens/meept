package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
//     artifact isolation is the point, not divergence from main. The branch
//     returned alongside the path is the project branch that HEAD pointed at
//     when the worktree was created — the base the plan's work sits on. It is
//     "" when the repo is on a detached HEAD (nothing to name) or when the
//     path was REUSED (a restart cannot know the original base branch, so the
//     provisioner refuses to guess one).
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
			// Already provisioned (restart mid-task). The original base
			// branch is not recoverable from a detached worktree, so we
			// bind only what we know: the path, with no invented branch.
			return wtPath, "", nil
		}
		if err := os.MkdirAll(wtRoot, 0o755); err != nil {
			return "", "", fmt.Errorf("phase worktree root: %w", err)
		}
		// Resolve the base branch BEFORE creating the worktree: the
		// worktree is created detached at HEAD of whichever branch the
		// project repo is on right now, and that branch is the plan's
		// recorded binding. Detached HEAD yields "" (never "HEAD").
		baseBranch := currentGitBranch(repoPath)
		cmd := exec.CommandContext(ctx, "git", "-C", repoPath, "worktree", "add", "--detach", wtPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", "", fmt.Errorf("git worktree add %s: %w: %s", wtPath, err, strings.TrimSpace(string(out)))
		}
		logger.Info("phase worktree provisioned", "task_id", taskID, "phase", phaseName, "path", wtPath, "branch", baseBranch)
		return wtPath, baseBranch, nil
	}
}

// currentGitBranch returns the branch the repo's HEAD points at, or "" when
// dir is on a detached HEAD (rev-parse prints the literal "HEAD") or the
// probe fails. Never returns "HEAD" as a branch name.
func currentGitBranch(dir string) string {
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--abbrev-ref", "HEAD")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	b := strings.TrimSpace(string(out))
	if b == "" || b == "HEAD" {
		return ""
	}
	return b
}

// isGitRepo reports whether dir is inside a git work tree.
func isGitRepo(dir string) bool {
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--is-inside-work-tree")
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}
