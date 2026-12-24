package main

// #319 item 5 prune test gaps:
//
//   - TestWorktreePruneDetachedHead: a detached-HEAD worktree that is
//     merged+clean+not-live must classify merged-present, be removed by
//     --apply, and the branch-delete step must be SKIPPED cleanly (no
//     branch exists; `git branch -d` on the literal "HEAD" must never
//     fire) — exit 0. This is the exact fixture shape behind the live
//     exit-2 anomaly.
//
//   - TestWorktreePruneExecExitZero: exec-level pin that the BUILT BINARY
//     exits 0 on the --apply path (unit seam proves the return value; the
//     exec pin proves os.Exit actually maps it — closing the gap that let
//     the live exit-2 anomaly through).

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestWorktreePruneDetachedHead pins the detached-HEAD prunable fixture
// (merged + clean + not live, HEAD not on any branch): --apply removes the
// worktree and skips branch -d cleanly with exit 0.
func TestWorktreePruneDetachedHead(t *testing.T) {
	gateIsolateHome(t) // no config: --apply is the acting posture
	repo := gateInitRepo(t)

	// Detached worktree: add --detach creates no feature branch.
	wt := filepath.Join(t.TempDir(), "detached")
	gateGit(t, repo, "worktree", "add", "--detach", wt)
	wt = gateRealPath(t, wt)

	// Give the detached HEAD its own commit, then fast-forward main onto
	// it: merged, exactly like gateMakeMerged but branchless.
	head := strings.TrimSpace(gateGit(t, wt, "rev-parse", "HEAD"))
	gateGit(t, wt, "commit", "--allow-empty", "-m", "detached work")
	gateGit(t, repo, "merge", "--no-edit", "--ff-only", strings.TrimSpace(gateGit(t, wt, "rev-parse", "HEAD")))
	_ = head // (documented shape: HEAD was the old main tip)

	// Sanity: the fixture really is detached and merged.
	if branch := strings.TrimSpace(gateGit(t, wt, "rev-parse", "--abbrev-ref", "HEAD")); branch != "HEAD" {
		t.Fatalf("fixture is on branch %q; want detached HEAD", branch)
	}
	if err := exec.Command("git", "-C", wt, "merge-base", "--is-ancestor", "HEAD", "main").Run(); err != nil {
		t.Fatalf("fixture setup: detached HEAD is not an ancestor of main: %v", err)
	}

	// Report-only run mentions it, removes nothing.
	code, out := gatePruneRun("prune", "--repo", repo)
	if code != 0 {
		t.Fatalf("detached report-only exit = %d, want 0; out=%q", code, out)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("report-only run removed detached worktree dir %s", wt)
	}
	if !gateWtListed(t, repo, wt) {
		t.Fatalf("report-only run deregistered detached worktree %s", wt)
	}

	// --apply removes it, skipping the branch step, exit 0.
	code, out = gatePruneRun("prune", "--repo", repo, "--apply")
	if code != 0 {
		t.Fatalf("detached --apply exit = %d, want 0 (branch step must be skipped cleanly); out=%q", code, out)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("detached worktree %s still exists after --apply", wt)
	}
	if gateWtListed(t, repo, wt) {
		t.Fatalf("detached worktree %s still registered after --apply", wt)
	}
	// Nothing branchy to assert: no feature branch ever existed. main
	// must still be intact.
	if !gateBranchExists(t, repo, "main") {
		t.Fatal("main vanished during detached prune")
	}
}

// TestWorktreePruneExecExitZero builds the meept binary and asserts the
// real process exits 0 on the prune --apply path (unit pins return values;
// this pins the exit mapping that a live anomaly can corrupt).
func TestWorktreePruneExecExitZero(t *testing.T) {
	if testing.Short() {
		t.Skip("exec-level pin skipped in -short")
	}
	bin := filepath.Join(t.TempDir(), "meept-prune-pin")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Dir = "."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	gateIsolateHome(t) // no config: --apply is the acting posture
	repo := gateInitRepo(t)
	wt := filepath.Join(t.TempDir(), "exec-prunable")
	gateGit(t, repo, "worktree", "add", "-b", "feature/exec-prunable", wt)
	gateMakeMerged(t, repo, wt, "exec-prunable")

	cmd := exec.Command(bin, "worktree", "prune", "--repo", repo, "--apply")
	var stdout bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stdout
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			t.Fatalf("binary worktree prune --apply exited %d, want 0\noutput: %s",
				exitErr.ExitCode(), stdout.String())
		}
		t.Fatalf("binary run failed: %v\noutput: %s", err, stdout.String())
	}
	if !strings.Contains(stdout.String(), wt) {
		t.Fatalf("binary output does not mention pruned worktree %s; output: %s", wt, stdout.String())
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("binary run left worktree dir %s in place", wt)
	}
}
