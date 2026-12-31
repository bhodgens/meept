package main

// Phase-branch lifecycle pins for `meept worktree prune`.
//
// Phase worktrees are created on real branches (`meept/phase/<task>/<phase>`,
// internal/plan.PhaseWorktreeBranch), so prune now owns a decision the old
// detached worktrees never forced: the directory is merged+clean+not-live, but
// the BRANCH may still hold work. The rule pinned here:
//
//   - no commits beyond its base (or already merged into the project HEAD) =>
//     the branch is deleted with the worktree;
//   - unmerged commits => the branch is KEPT and reported as
//     `kept branch <name>: N unmerged commit(s)`, and the commit survives.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWorktreePruneDeletesEmptyPhaseBranch: a phase worktree that contributed
// nothing (the branch still points at the commit it was forked from) is pruned
// along with its branch, end to end through `prune --apply`.
func TestWorktreePruneDeletesEmptyPhaseBranch(t *testing.T) {
	gateIsolateHome(t) // no config: --apply is the acting posture
	repo := gateInitRepo(t)
	// A second commit so the worktree HEAD is not the repo ROOT commit:
	// classification calls a root-commit worktree "no own work" (never
	// merged), which is a different rule than the one under test.
	gateGit(t, repo, "commit", "--allow-empty", "-m", "second")

	branch := "meept/phase/task-20260101000000-0001/build-phase-1"
	wt := filepath.Join(t.TempDir(), "phase-empty")
	gateGit(t, repo, "worktree", "add", "-b", branch, wt)
	wt = gateRealPath(t, wt)
	// The project moves on past the fork point; the phase branch stays empty.
	gateGit(t, repo, "commit", "--allow-empty", "-m", "third")

	code, out := gatePruneRun("prune", "--repo", repo, "--apply")
	if code != 0 {
		t.Fatalf("prune --apply exit = %d, want 0; out=%q", code, out)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("empty phase worktree %s survived --apply", wt)
	}
	if !strings.Contains(out, "branch "+branch+" deleted") {
		t.Errorf("prune output does not report the empty phase branch deletion; out=%q", out)
	}
	if gateBranchExists(t, repo, branch) {
		t.Fatalf("empty phase branch %s survived --apply; a branch with no commits beyond its base must be deleted", branch)
	}
	if !gateBranchExists(t, repo, "main") {
		t.Fatal("main vanished during the phase-branch prune")
	}
}

// TestWorktreePruneKeepsUnmergedPhaseBranch: the worktree directory qualifies
// (merged HEAD, clean, not live) but the branch has a commit the project lacks.
// Prune removes the directory, KEEPS the branch, and says how many commits it
// kept — never `-D`, never "STOP" after destroying a commit.
//
// The fixture drives pruneOneWorktree (the real removal sequence) rather than
// the full --apply path on purpose: classification calls a worktree prunable
// only when its HEAD is an ancestor of main, and a linked worktree's HEAD
// tracks its branch tip — so this state arises when the branch advanced AFTER
// the worktree was classified (a second clone pushing to it), which is exactly
// the race this rule guard against and cannot be staged through the classifier.
func TestWorktreePruneKeepsUnmergedPhaseBranch(t *testing.T) {
	gateIsolateHome(t)
	repo := gateInitRepo(t)
	gateGit(t, repo, "commit", "--allow-empty", "-m", "second")

	branch := "meept/phase/task-20260101000000-0002/build-phase-2"
	wt := filepath.Join(t.TempDir(), "phase-keep")
	gateGit(t, repo, "worktree", "add", "-b", branch, wt)
	wt = gateRealPath(t, wt)
	forkedAt := strings.TrimSpace(gateGit(t, repo, "rev-parse", branch))

	// One commit that exists ONLY on the phase branch (built in the shared
	// object store, then pointed at from the ref).
	tree := strings.TrimSpace(gateGit(t, wt, "rev-parse", "HEAD^{tree}"))
	mergedWork := strings.TrimSpace(gateGit(t, repo, "commit-tree", tree, "-p", forkedAt, "-m", "unmerged phase work"))
	gateGit(t, repo, "update-ref", "refs/heads/"+branch, mergedWork)

	var out bytes.Buffer
	if code := pruneOneWorktree(repo, wt, &out); code != 0 {
		t.Fatalf("pruneOneWorktree exit = %d, want 0 (a kept branch is a reported outcome); out=%q", code, out.String())
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree dir %s survived the prune", wt)
	}
	// The branch and its commit survive.
	if !gateBranchExists(t, repo, branch) {
		t.Fatalf("phase branch %s was deleted although it holds an unmerged commit", branch)
	}
	if got := strings.TrimSpace(gateGit(t, repo, "rev-parse", "refs/heads/"+branch)); got != mergedWork {
		t.Fatalf("branch tip = %q; want the unmerged commit %q to survive", got, mergedWork)
	}
	logOut := gateGit(t, repo, "log", "--format=%s", branch)
	if !strings.Contains(logOut, "unmerged phase work") {
		t.Fatalf("the unmerged commit is not on the branch any more: %q", logOut)
	}
	if !strings.Contains(out.String(), "kept branch "+branch+": 1 unmerged commit(s)") {
		t.Fatalf("prune output does not report the kept branch/commit count; out=%q", out.String())
	}
	if !gateBranchExists(t, repo, "main") {
		t.Fatal("main vanished during the phase-branch prune")
	}
}

// TestWorktreePruneDeletesMergedPhaseBranch: a phase branch whose commits are
// all reachable from the project HEAD is deleted (the "already merged" half of
// the delete rule), and its worktree goes with it.
func TestWorktreePruneDeletesMergedPhaseBranch(t *testing.T) {
	gateIsolateHome(t)
	repo := gateInitRepo(t)

	branch := "meept/phase/task-20260101000000-0003/build-phase-3"
	wt := filepath.Join(t.TempDir(), "phase-merged")
	gateGit(t, repo, "worktree", "add", "-b", branch, wt)
	wt = gateRealPath(t, wt)
	gateGit(t, wt, "commit", "--allow-empty", "-m", "phase work")
	gateGit(t, repo, "merge", "--no-edit", branch) // main now contains the work
	// main advances further so the worktree HEAD is a STRICT ancestor (the
	// classifier's "merged" condition).
	gateGit(t, repo, "commit", "--allow-empty", "-m", "after merge")

	var out bytes.Buffer
	if code := pruneOneWorktree(repo, wt, &out); code != 0 {
		t.Fatalf("pruneOneWorktree exit = %d, want 0; out=%q", code, out.String())
	}
	if gateBranchExists(t, repo, branch) {
		t.Fatalf("merged phase branch %s survived; it holds no unmerged commit", branch)
	}
	if !strings.Contains(out.String(), "branch "+branch+" deleted") {
		t.Fatalf("prune output does not report the deletion; out=%q", out.String())
	}
}
