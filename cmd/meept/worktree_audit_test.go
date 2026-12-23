//go:build gate_pending

package main

// 20261221-worktree-hygiene TEST-GATE 00T (C4 closeout audit CLI). RED by
// design: runWorktreeAudit and worktreeLiveFunc do not exist at HEAD (the
// `meept worktree` command tree is undefined in cmd/meept), so compiling
// under `-tags gate_pending` fails on undefined symbols, never on syntax.
// The file is excluded behind the gate_pending build tag (theme-variants
// precedent, commit e4173b3dd) so HEAD stays vet-clean; the implementing
// leaf lifts the tag in its sanctioned diff.
//
// Pinned contract [C4]: `meept worktree audit [--json] [--repo PATH]
// [--mode off|warn|push]`.
//
//   - Classes (mutually exclusive; each linked worktree reports exactly one):
//       merged-present: worktree HEAD is an ancestor of main (dir present,
//                       status clean, no live process cwd inside)
//       stale:          registered in git but the worktree dir is missing
//       dirty-merged:   merged but `git status --porcelain` non-empty
//                       (REPORT ONLY — never pruned)
//       live-merged:    merged, clean, but a live process cwd is inside
//                       (REPORT ONLY — never pruned)
//   - Exit codes: off -> always 0; warn -> 0 with violations printed;
//     push -> 1 when a merged-present or stale worktree exists, else 0.
//   - --json: exactly one JSON object per violation on stdout; each object
//     carries at least "class" and "path" string fields.
//   - Repo resolution: --repo flag, else os.Getwd (CLI code in cmd/meept,
//     where the Getwd ban does not apply).
//
// Liveness seam: the audit entry point takes a worktreeLiveFunc predicate so
// tests never need a real process holding a cwd:
//
//	func runWorktreeAudit(args []string, stdout io.Writer, live worktreeLiveFunc) int
//
// Fixtures: throwaway git repos under t.TempDir() (git init -b main, empty
// commits, git worktree add). Nothing outside t.TempDir() is written.
// Paths are EvalSymlinks-resolved because on macOS t.TempDir() lives under
// /var/... while git reports /private/var/....

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// Shared fixture helpers (used by worktree_prune_test.go too; same tag).
// ---------------------------------------------------------------------------

// gateNoLive is the liveness predicate "no process is live anywhere".
var gateNoLive worktreeLiveFunc = func(string) bool { return false }

// gateRealPath EvalSymlinks-resolves p so it compares equal to the path git
// prints for it (macOS /var vs /private/var).
func gateRealPath(t *testing.T, p string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatalf("EvalSymlinks(%s): %v", p, err)
	}
	return real
}

// gateGit runs a git command in dir, failing the test on nonzero exit.
func gateGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out.String())
	}
	return out.String()
}

// gateGitOK reports whether a git probe command exits zero (e.g.
// rev-parse --verify on a branch) without failing the test.
func gateGitOK(t *testing.T, dir string, args ...string) bool {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	return cmd.Run() == nil
}

// gateInitRepo creates a throwaway git repo with one empty commit on main,
// entirely under t.TempDir().
func gateInitRepo(t *testing.T) string {
	t.Helper()
	repo := gateRealPath(t, t.TempDir())
	gateGit(t, repo, "init", "-b", "main")
	gateGit(t, repo, "config", "user.email", "gate@test.invalid")
	gateGit(t, repo, "config", "user.name", "closeout gate")
	gateGit(t, repo, "commit", "--allow-empty", "-m", "init")
	return repo
}

// gateAddWorktree registers a linked worktree on a fresh feature branch.
func gateAddWorktree(t *testing.T, repo, name string) string {
	t.Helper()
	wt := gateRealPath(t, filepath.Join(t.TempDir(), name))
	gateGit(t, repo, "worktree", "add", "-b", "feature/"+name, wt)
	return wt
}

// gateMakeMerged commits in the worktree and fast-forwards main onto it so
// the worktree HEAD is an ancestor of main.
func gateMakeMerged(t *testing.T, repo, wt, name string) {
	t.Helper()
	gateGit(t, wt, "commit", "--allow-empty", "-m", name+" work")
	gateGit(t, repo, "merge", "--no-edit", "feature/"+name)
}

// gateDirty drops an untracked file into the worktree (status --porcelain
// becomes non-empty).
func gateDirty(t *testing.T, wt string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(wt, "dirty.txt"), []byte("uncommitted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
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

// gateDecodeJSONLines parses --json output: exactly one JSON object per
// violation, one per non-blank line.
func gateDecodeJSONLines(t *testing.T, out string) []map[string]any {
	t.Helper()
	var objs []map[string]any
	for i, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("--json line %d is not a JSON object (%v): %q", i, err, line)
		}
		objs = append(objs, m)
	}
	return objs
}

// ---------------------------------------------------------------------------
// T1: classification
// ---------------------------------------------------------------------------

// TestWorktreeAuditClassifiesViolations stages one worktree per class in a
// single temp repo and pins that a --json audit classifies each exactly once,
// exclusively (a dirty-merged worktree is never also merged-present, etc.).
func TestWorktreeAuditClassifiesViolations(t *testing.T) {
	repo := gateInitRepo(t)

	wtMerged := gateAddWorktree(t, repo, "merged-present")
	gateMakeMerged(t, repo, wtMerged, "merged-present")

	wtDirty := gateAddWorktree(t, repo, "dirty-merged")
	gateMakeMerged(t, repo, wtDirty, "dirty-merged")
	gateDirty(t, wtDirty)

	wtLive := gateAddWorktree(t, repo, "live-merged")
	gateMakeMerged(t, repo, wtLive, "live-merged")

	wtStale := gateAddWorktree(t, repo, "stale")
	if err := os.RemoveAll(wtStale); err != nil {
		t.Fatal(err)
	}

	live := worktreeLiveFunc(func(p string) bool { return p == wtLive })

	var stdout bytes.Buffer
	code := runWorktreeAudit([]string{"audit", "--repo", repo, "--mode", "warn", "--json"}, &stdout, live)
	if code != 0 {
		t.Fatalf("audit(mode=warn) exit = %d, want 0; stdout=%q", code, stdout.String())
	}

	got := map[string]string{}
	for _, m := range gateDecodeJSONLines(t, stdout.String()) {
		path, _ := m["path"].(string)
		class, _ := m["class"].(string)
		if path == "" || class == "" {
			t.Fatalf("violation object missing class/path fields: %v", m)
		}
		if prev, dup := got[path]; dup {
			t.Fatalf("worktree %s reported twice (%s and %s); classes must be mutually exclusive", path, prev, class)
		}
		got[path] = class
	}

	want := map[string]string{
		wtMerged: "merged-present",
		wtStale:  "stale",
		wtDirty:  "dirty-merged",
		wtLive:   "live-merged",
	}
	if len(got) != len(want) {
		t.Fatalf("audit reported %d violations (%v), want exactly %d", len(got), got, len(want))
	}
	for path, wantClass := range want {
		if gotClass := got[path]; gotClass != wantClass {
			t.Fatalf("class(%s) = %q, want %q", path, gotClass, wantClass)
		}
	}
}

// ---------------------------------------------------------------------------
// T2: exit-code postures
// ---------------------------------------------------------------------------

// TestWorktreeAuditExitCodes pins [C4] exit postures: off is always 0 (even
// with violations present), warn is 0 but prints the violations, push is 1
// when a merged-present or stale worktree exists and 0 on a clean repo.
func TestWorktreeAuditExitCodes(t *testing.T) {
	t.Run("off_always_zero_despite_violations", func(t *testing.T) {
		repo := gateInitRepo(t)
		wt := gateAddWorktree(t, repo, "off-merged")
		gateMakeMerged(t, repo, wt, "off-merged")
		stale := gateAddWorktree(t, repo, "off-stale")
		if err := os.RemoveAll(stale); err != nil {
			t.Fatal(err)
		}
		var stdout bytes.Buffer
		if code := runWorktreeAudit([]string{"audit", "--repo", repo, "--mode", "off"}, &stdout, gateNoLive); code != 0 {
			t.Fatalf("audit(mode=off) with merged-present+stale violations exit = %d, want 0 (off always exits 0)", code)
		}
	})

	t.Run("warn_zero_and_prints_violations", func(t *testing.T) {
		repo := gateInitRepo(t)
		wt := gateAddWorktree(t, repo, "warn-merged")
		gateMakeMerged(t, repo, wt, "warn-merged")
		var stdout bytes.Buffer
		if code := runWorktreeAudit([]string{"audit", "--repo", repo, "--mode", "warn"}, &stdout, gateNoLive); code != 0 {
			t.Fatalf("audit(mode=warn) exit = %d, want 0", code)
		}
		if !strings.Contains(stdout.String(), wt) {
			t.Fatalf("audit(mode=warn) stdout does not mention violation path %s; stdout=%q", wt, stdout.String())
		}
	})

	t.Run("push_merged_present_is_one", func(t *testing.T) {
		repo := gateInitRepo(t)
		wt := gateAddWorktree(t, repo, "push-merged")
		gateMakeMerged(t, repo, wt, "push-merged")
		var stdout bytes.Buffer
		if code := runWorktreeAudit([]string{"audit", "--repo", repo, "--mode", "push"}, &stdout, gateNoLive); code != 1 {
			t.Fatalf("audit(mode=push) with merged-present exit = %d, want 1", code)
		}
	})

	t.Run("push_stale_is_one", func(t *testing.T) {
		repo := gateInitRepo(t)
		stale := gateAddWorktree(t, repo, "push-stale")
		if err := os.RemoveAll(stale); err != nil {
			t.Fatal(err)
		}
		var stdout bytes.Buffer
		if code := runWorktreeAudit([]string{"audit", "--repo", repo, "--mode", "push"}, &stdout, gateNoLive); code != 1 {
			t.Fatalf("audit(mode=push) with stale worktree exit = %d, want 1", code)
		}
	})

	t.Run("push_clean_repo_is_zero", func(t *testing.T) {
		repo := gateInitRepo(t)
		var stdout bytes.Buffer
		if code := runWorktreeAudit([]string{"audit", "--repo", repo, "--mode", "push"}, &stdout, gateNoLive); code != 0 {
			t.Fatalf("audit(mode=push) on repo with no linked worktrees exit = %d, want 0", code)
		}
	})
}

// ---------------------------------------------------------------------------
// T3: --json stream shape
// ---------------------------------------------------------------------------

// TestWorktreeAuditJSON pins the --json wire format: exactly one parseable
// JSON object per violation, one per stdout line, each carrying non-empty
// "class" and "path" fields. Report-only classes (dirty-merged, live-merged)
// appear in the stream even though they never change posture.
func TestWorktreeAuditJSON(t *testing.T) {
	repo := gateInitRepo(t)

	wtDirty := gateAddWorktree(t, repo, "json-dirty")
	gateMakeMerged(t, repo, wtDirty, "json-dirty")
	gateDirty(t, wtDirty)

	wtLive := gateAddWorktree(t, repo, "json-live")
	gateMakeMerged(t, repo, wtLive, "json-live")

	live := worktreeLiveFunc(func(p string) bool { return p == wtLive })

	var stdout bytes.Buffer
	code := runWorktreeAudit([]string{"audit", "--repo", repo, "--mode", "warn", "--json"}, &stdout, live)
	if code != 0 {
		t.Fatalf("audit --json exit = %d, want 0 (warn posture)", code)
	}

	objs := gateDecodeJSONLines(t, stdout.String())
	if len(objs) != 2 {
		t.Fatalf("--json emitted %d objects (%q), want exactly 2 (dirty-merged + live-merged)", len(objs), stdout.String())
	}
	seen := map[string]string{}
	for _, m := range objs {
		path, _ := m["path"].(string)
		class, _ := m["class"].(string)
		if path == "" || class == "" {
			t.Fatalf("violation object missing class/path fields: %v", m)
		}
		seen[path] = class
	}
	if seen[wtDirty] != "dirty-merged" {
		t.Fatalf("class(%s) = %q, want %q", wtDirty, seen[wtDirty], "dirty-merged")
	}
	if seen[wtLive] != "live-merged" {
		t.Fatalf("class(%s) = %q, want %q", wtLive, seen[wtLive], "live-merged")
	}
}
