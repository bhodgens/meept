//go:build gate_pending

package main

// 20261221-worktree-hygiene TEST-GATE 00T (C5 prune predicate). RED by
// design: runWorktreePrune does not exist at HEAD (the `meept worktree`
// command tree is undefined in cmd/meept), so compiling under
// `-tags gate_pending` fails on undefined symbols, never on syntax.
// Excluded behind gate_pending (theme-variants precedent, e4173b3dd); the
// implementing leaf lifts the tag.
//
// Pinned contract [C5]: `meept worktree prune [--dry-run] [--apply]`.
//
//   - Prunable only when ALL hold:
//       merged (HEAD ancestor of main) AND
//       `git status --porcelain` empty AND
//       no live process cwd inside (via the worktreeLiveFunc seam) AND
//       (config hygiene.prune_merged_worktrees == true OR --apply given)
//   - Without --apply: report only, exit 0, nothing removed.
//   - dirty-merged and live-merged are REPORT-ONLY: NEVER pruned under any
//     flag combination.
//   - Cleanup order per prunable worktree: `git worktree remove` first, then
//     `git worktree prune`, then `git branch -d` (NEVER -D; a non-merged
//     branch must keep the gate honest, and branch deletion must fail rather
//     than force).
//
// Fixtures: throwaway git repos under t.TempDir() only. The config-true
// posture reads the hygiene.prune_merged_worktrees field from the resolved config in
// the test's isolated MEEPT_HOME (gateIsolateHome style: t.Setenv before any
// config load), so nothing touches the real ~/.meept.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// gateIsolateHome points MEEPT_HOME at a temp dir so any config resolution
// inside the prune command lands in the sandbox, never the real ~/.meept.
// Returns the sandbox path for writing a config file into.
func gateIsolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	t.Setenv("HOME", home)
	return home
}

// gatePruneRun invokes runWorktreePrune with argv-style args and returns
// (exit code, stdout).
func gatePruneRun(args ...string) (int, string) {
	var stdout bytes.Buffer
	code := runWorktreePrune(args, &stdout, gateNoLive)
	return code, stdout.String()
}

// gateGitOK reports whether a git probe command exits zero (e.g.
// rev-parse --verify on a branch) without failing the test.
func gateGitOK(t *testing.T, dir string, args ...string) bool {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	return cmd.Run() == nil
}

// gateBranchExists probes refs/heads/<branch>.
func gateBranchExists(t *testing.T, repo, branch string) bool {
	t.Helper()
	return gateGitOK(t, repo, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
}

// gateWtListed reports whether git still registers path as a worktree.
func gateWtListed(t *testing.T, repo, path string) bool {
	t.Helper()
	return strings.Contains(gateGit(t, repo, "worktree", "list", "--porcelain"), path)
}

// TestWorktreePrunePredicate pins the positive arm of the [C5] predicate and
// its enforcement gates:
//
//   - merged+clean+not-live is prunable exactly when (--apply OR the config
//     hygiene.prune_merged_worktrees flag is true);
//   - without --apply (and without the config flag) the same worktree is
//     report-only: exit 0, directory untouched;
//   - with --apply the full cleanup sequence runs in the pinned order:
//     worktree remove -> worktree prune -> branch -d.
func TestWorktreePrunePredicate(t *testing.T) {
	// One temp home per subtest: config writes stay isolated and the
	// gates below can flip hygiene.prune_merged_worktrees independently.
	type applyFunc func(t *testing.T, repo, wt string)

	// assertPruned checks the full [C5] cleanup sequence ran.
	assertPruned := func(t *testing.T, repo, wt string) {
		t.Helper()
		if _, err := os.Stat(wt); !os.IsNotExist(err) {
			t.Fatalf("worktree dir %s still exists after --apply; want removed", wt)
		}
		if gateWtListed(t, repo, wt) {
			t.Fatalf("worktree %s still registered after --apply; want `git worktree prune` to have swept it", wt)
		}
		if gateBranchExists(t, repo, "feature/apply-prunable") {
			t.Fatalf("branch feature/apply-prunable still exists after --apply; want `git branch -d` (never -D) to have removed it")
		}
	}

	// assertUntouched is the report-only posture: dir present, still
	// registered, branch intact.
	assertUntouched := func(t *testing.T, repo, wt string) {
		t.Helper()
		if _, err := os.Stat(wt); err != nil {
			t.Fatalf("report-only run removed worktree dir %s; prune without --apply must not delete", wt)
		}
		if !gateWtListed(t, repo, wt) {
			t.Fatalf("report-only run deregistered worktree %s", wt)
		}
		if !gateBranchExists(t, repo, "feature/apply-prunable") {
			t.Fatalf("report-only run deleted branch feature/apply-prunable")
		}
	}

	// makePrunable builds a fresh repo holding exactly one merged, clean,
	// not-live worktree and returns its paths.
	makePrunable := func(t *testing.T) (repo, wt string) {
		t.Helper()
		repo = gateInitRepo(t)
		wt = gateAddWorktree(t, repo, "apply-prunable")
		gateMakeMerged(t, repo, wt, "apply-prunable")
		return repo, wt
	}

	t.Run("report_only_without_apply", func(t *testing.T) {
		gateIsolateHome(t) // no config: prune_merged defaults off
		repo, wt := makePrunable(t)
		code, out := gatePruneRun("prune", "--repo", repo)
		if code != 0 {
			t.Fatalf("prune without --apply exit = %d, want 0; out=%q", code, out)
		}
		if !strings.Contains(out, wt) {
			t.Fatalf("prune report does not mention prunable worktree %s; out=%q", wt, out)
		}
		assertUntouched(t, repo, wt)
	})

	t.Run("apply_prunes_clean_merged", func(t *testing.T) {
		gateIsolateHome(t)
		repo, wt := makePrunable(t)
		code, out := gatePruneRun("prune", "--repo", repo, "--apply")
		if code != 0 {
			t.Fatalf("prune --apply exit = %d, want 0; out=%q", code, out)
		}
		assertPruned(t, repo, wt)
	})

	t.Run("config_flag_prunes_without_apply", func(t *testing.T) {
		home := gateIsolateHome(t)
		repo, wt := makePrunable(t)
		cfg := "hygiene: {\n  prune_merged_worktrees: true\n}\n"
		if err := os.WriteFile(filepath.Join(home, "meept.json5"), []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}
		code, out := gatePruneRun("prune", "--repo", repo)
		if code != 0 {
			t.Fatalf("prune with config prune_merged_worktrees=true exit = %d, want 0; out=%q", code, out)
		}
		assertPruned(t, repo, wt)
	})

	t.Run("apply_ignored_when_nothing_prunable", func(t *testing.T) {
		gateIsolateHome(t)
		repo := gateInitRepo(t)
		wt := gateAddWorktree(t, repo, "apply-prunable")
		// Worktree exists but is NOT merged (no commits beyond main):
		// --apply must leave it alone.
		code, out := gatePruneRun("prune", "--repo", repo, "--apply")
		if code != 0 {
			t.Fatalf("prune --apply on unmerged worktree exit = %d, want 0; out=%q", code, out)
		}
		if _, err := os.Stat(wt); err != nil {
			t.Fatalf("unmerged worktree %s removed by --apply; only merged+clean+not-live worktrees are prunable", wt)
		}
	})
}

// TestWorktreePruneRefusesDirtyAndLive pins the report-only hard line: the
// dirty-merged and live-merged classes are NEVER pruned, under any flag
// combination (--apply included, config prune_merged=true included). The
// worktree must survive with dir, registration, and branch all intact, and
// the run must still exit 0 (they are reported, not failed).
func TestWorktreePruneRefusesDirtyAndLive(t *testing.T) {
	home := gateIsolateHome(t)
	if err := os.WriteFile(filepath.Join(home, "meept.json5"),
		[]byte("hygiene: {\n  prune_merged_worktrees: true\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	repo := gateInitRepo(t)

	wtDirty := gateAddWorktree(t, repo, "refuse-dirty")
	gateMakeMerged(t, repo, wtDirty, "refuse-dirty")
	gateDirty(t, wtDirty)

	wtLive := gateAddWorktree(t, repo, "refuse-live")
	gateMakeMerged(t, repo, wtLive, "refuse-live")

	live := worktreeLiveFunc(func(p string) bool { return p == wtLive })

	for _, extra := range [][]string{
		{"prune", "--repo", repo, "--apply"},
		{"prune", "--repo", repo}, // config prune_merged=true alone
	} {
		var stdout bytes.Buffer
		code := runWorktreePrune(extra, &stdout, live)
		if code != 0 {
			t.Fatalf("prune %s exit = %d, want 0 (refusals are report-only); out=%q",
				strings.Join(extra, " "), code, stdout.String())
		}
	}

	for _, c := range []struct{ path, label string }{
		{wtDirty, "dirty-merged"},
		{wtLive, "live-merged"},
	} {
		if _, err := os.Stat(c.path); err != nil {
			t.Fatalf("%s worktree dir %s deleted under --apply; report-only classes are NEVER pruned", c.label, c.path)
		}
		if !gateWtListed(t, repo, c.path) {
			t.Fatalf("%s worktree %s deregistered under --apply", c.label, c.path)
		}
	}
	if !gateBranchExists(t, repo, "feature/refuse-dirty") {
		t.Fatal("dirty-merged branch feature/refuse-dirty deleted under --apply")
	}
	if !gateBranchExists(t, repo, "feature/refuse-live") {
		t.Fatal("live-merged branch feature/refuse-live deleted under --apply")
	}
}
