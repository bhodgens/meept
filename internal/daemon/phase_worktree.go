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
//   - The worktree lives on a REAL BRANCH, not a detached HEAD:
//     `git worktree add -b <branch> <path> <base>`. A detached worktree was
//     honest but useless — the plan could not be named, checked out or merged
//     later, so the binding recorded the marker "detached at <sha>" and the
//     GUI could only say the plan works detached at a commit. The branch
//     scheme is `meept/phase/<task>/<phase>` (plan.PhaseWorktreeBranch): the
//     task id slug whole (an 8-char prefix would be identical for every task
//     in a year — all ids start "task-20"), then the phase-name slug plus the
//     phase id slug so two same-named phases cannot collide. Deterministic, so
//     a crashed retry asks for the same branch instead of inventing a second.
//     The name is validated with `git check-ref-format refs/heads/<branch>`
//     before it is created; an unrepresentable name is an error, never a
//     silent fallback.
//   - <base> is the project's CURRENT HEAD, resolved to its sha first (so a
//     project on a detached HEAD still forks from that commit; the log says
//     so via base_branch="" + project_detached=true). The phase branch starts
//     life with zero commits of its own, which is what makes pruning it safe.
//   - The binding returned alongside the path is read BACK from the created
//     worktree (rev-parse --abbrev-ref HEAD), never assumed: on the reuse path
//     it reports what the surviving worktree actually is, including a genuine
//     detached HEAD left by an older build or a human checkout, which still
//     renders as plan.DetachedWorktreeRef("detached at <sha>"). The detached
//     marker therefore remains supported for LEGACY rows and pre-existing
//     detached worktrees; it is no longer the normal case.
//   - Idempotent per phase: an existing worktree directory is reused and its
//     ACTUAL state re-recorded. A branch that exists without this worktree
//     (crash between branch creation and directory survival) is re-attached
//     rather than duplicated; a branch held by a DIFFERENT worktree is a hard
//     error naming both — never a silently detached second copy.
//   - Provisioning failure degrades to "no worktree" (the orchestrator logs
//     a Warn and the phase runs on the session/project dir) — never fails
//     the phase start.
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
			// ACTUAL state (its branch when one is checked out, else the
			// detached marker with its current sha), not a guessed base.
			// The canonical path is what the removal paths (git worktree
			// list, prune) will report, so resolve it here too.
			if real, rerr := filepath.EvalSymlinks(wtPath); rerr == nil {
				wtPath = real
			}
			binding := worktreeBindingRef(wtPath)
			logger.Info("phase worktree reused",
				"task_id", taskID, "phase", phaseName, "path", wtPath, "binding", binding)
			return wtPath, binding, nil
		}
		if err := os.MkdirAll(wtRoot, 0o755); err != nil {
			return "", "", fmt.Errorf("phase worktree root: %w", err)
		}

		branchName := plan.PhaseWorktreeBranch(taskID, phaseID, phaseName)
		if out, err := gitRun(repoPath, "check-ref-format", "refs/heads/"+branchName); err != nil {
			return "", "", fmt.Errorf("phase branch name %q is not a valid git ref: %w: %s",
				branchName, err, strings.TrimSpace(out))
		}

		// The branch may already exist even though this directory does not:
		// a crash can lose the directory (or the worktree registration) while
		// leaving the ref. Re-attach it — never create a second, detached
		// copy and never mint a differently-named branch.
		reuseBranch := gitRefExists(repoPath, "refs/heads/"+branchName)
		if holder := worktreeHoldingBranch(repoPath, branchName); holder != "" && !samePath(holder, wtPath) {
			return "", "", fmt.Errorf(
				"phase branch %s is already checked out at %s; refusing to create a second copy: "+
					"remove that worktree first (meept worktree prune --repo %s)",
				branchName, holder, repoPath)
		}

		args := []string{"worktree", "add"}
		logArgs := []any{"task_id", taskID, "phase", phaseName, "path", wtPath, "branch", branchName}
		base, baseBranch := "", ""
		switch {
		case reuseBranch:
			// Attach the surviving branch at its own tip: its commits are
			// preserved and the worktree ends up on the named branch.
			args = append(args, wtPath, branchName)
			logArgs = append(logArgs, "reused_branch", true)
		default:
			var berr error
			base, baseBranch, berr = phaseWorktreeBase(repoPath)
			if berr != nil {
				return "", "", berr
			}
			args = append(args, "-b", branchName, wtPath, base)
			logArgs = append(logArgs, "base", base)
			if baseBranch == "" {
				// The project itself is on a detached HEAD: the sha is still
				// a valid fork point, and the branch we create is ordinary.
				logArgs = append(logArgs, "project_detached", true)
			} else {
				logArgs = append(logArgs, "base_branch", baseBranch)
			}
		}
		if out, err := gitRun(repoPath, args...); err != nil {
			return "", "", fmt.Errorf("git worktree add %s: %w: %s", wtPath, err, strings.TrimSpace(out))
		}

		// Read the binding from the worktree that now exists. Resolving it
		// BEFORE creation (the old behavior) named the repo's HEAD branch,
		// which the old detached worktree was not on — the GUI then tagged
		// that branch as the plan's.
		//
		// The path is canonicalized too: git reports symlink-resolved
		// worktree paths (macOS /var vs /private/var), and a removal path
		// (meept worktree prune) matches the plan binding by directory, so
		// the RECORDED path must be the same string git will report.
		if real, rerr := filepath.EvalSymlinks(wtPath); rerr == nil {
			wtPath = real
		}
		binding := worktreeBindingRef(wtPath)
		logArgs = append(logArgs, "binding", binding)
		if plan.IsDetachedWorktreeRef(binding) {
			// Only reachable if the checkout we just made is detached, which
			// a named-branch create cannot produce — logged so a surprise is
			// visible instead of silently losing the branch name.
			logArgs = append(logArgs, "detached_sha", plan.DetachedWorktreeRefSHA(binding))
		}
		logger.Info("phase worktree provisioned", logArgs...)
		return wtPath, binding, nil
	}
}

// phaseWorktreeBase resolves the commit a NEW phase branch forks from: the
// project's current HEAD sha. The second return is the branch that project
// HEAD is on, or "" when the project itself is detached (the sha is still an
// ordinary, mergeable fork point; "" is only the log's way of saying so).
func phaseWorktreeBase(repoPath string) (sha, baseBranch string, err error) {
	sha = strings.TrimSpace(gitProbe(repoPath, "rev-parse", "HEAD"))
	if sha == "" {
		return "", "", fmt.Errorf("resolve project HEAD in %s: no commit to fork the phase branch from", repoPath)
	}
	baseBranch = strings.TrimSpace(gitProbe(repoPath, "symbolic-ref", "-q", "--short", "HEAD"))
	return sha, baseBranch, nil
}

// worktreeHoldingBranch returns the path of the worktree that has
// refs/heads/<branch> checked out, or "" when no worktree holds it (the branch
// either does not exist or is only a ref).
func worktreeHoldingBranch(repoPath, branch string) string {
	out, err := exec.Command("git", "-C", repoPath, "worktree", "list", "--porcelain").Output()
	if err != nil {
		return ""
	}
	want := "branch refs/heads/" + branch
	path := ""
	for _, line := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			path = strings.TrimPrefix(line, "worktree ")
		case line == want:
			return path
		case line == "":
			path = ""
		}
	}
	return ""
}

// gitRefExists reports whether the fully-qualified ref exists.
func gitRefExists(repoPath, ref string) bool {
	return strings.TrimSpace(gitProbe(repoPath, "rev-parse", "--verify", "--quiet", ref)) != ""
}

// samePath compares two directory paths after resolving symlinks where they
// exist (git reports real paths; callers may hold configured ones).
func samePath(a, b string) bool {
	resolve := func(p string) string {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			return real
		}
		return filepath.Clean(p)
	}
	return resolve(a) == resolve(b)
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

// gitRun runs git in dir and returns its combined output with the error (the
// callers that need the failure text: ref validation, worktree add).
func gitRun(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	return string(out), err
}

// isGitRepo reports whether dir is inside a git work tree.
func isGitRepo(dir string) bool {
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--is-inside-work-tree")
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}
