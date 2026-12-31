package daemon

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/plan"
)

// initTempRepo creates a tiny git repo (initial commit on main) for
// worktree provisioning tests.
func initTempRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "init")
	return dir
}

// TestPhaseWorktreeProvisioner_BranchesFromRepo pins M2: the provisioner
// records what is TRUE about the worktree it created. `git worktree add
// --detach` leaves the worktree detached, so the binding is the explicit
// detached marker with the worktree's sha — never the project repo's HEAD
// branch name (the old defect tagged `main` as the plan's branch) and never
// the literal "HEAD".
func TestPhaseWorktreeProvisioner_BranchesFromRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	repo := initTempRepo(t)
	root := filepath.Join(t.TempDir(), "phase-worktrees")
	p := phaseWorktreeProvisioner(root, func(context.Context) string { return repo }, slog.Default())

	wt, binding, err := p(context.Background(), "task-1", "ph-1", "Implementation")
	if err != nil {
		t.Fatalf("provision: %v", err)
	}
	if wt == "" {
		t.Fatal("provision returned empty path for a git repo")
	}
	if binding == "main" {
		t.Fatalf("binding = %q; the detached worktree is NOT on main — the old base-branch mis-record", binding)
	}
	if binding == "HEAD" || binding == "" {
		t.Fatalf("binding = %q; want the explicit detached marker", binding)
	}
	if !plan.IsDetachedWorktreeRef(binding) {
		t.Fatalf("binding = %q; want plan.DetachedWorktreeRef(<sha>)", binding)
	}
	// The marker carries the worktree's real HEAD sha.
	wantSHA := strings.TrimSpace(gitProbe(wt, "rev-parse", "--short", "HEAD"))
	if got := plan.DetachedWorktreeRefSHA(binding); got != wantSHA || wantSHA == "" {
		t.Fatalf("detached marker sha = %q; want the worktree HEAD short sha %q", got, wantSHA)
	}
	if !strings.Contains(filepath.Base(wt), "task-1-implementation") {
		t.Errorf("worktree basename = %q, want task-1-implementation slug", filepath.Base(wt))
	}
	// Isolated checkout exists and shares the repo history.
	if _, err := os.Stat(filepath.Join(wt, "README.md")); err != nil {
		t.Errorf("worktree missing README: %v", err)
	}
	out, err := exec.Command("git", "-C", wt, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("rev-parse in worktree: %v", err)
	}
	headInRepo, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("rev-parse in repo: %v", err)
	}
	if strings.TrimSpace(string(out)) != strings.TrimSpace(string(headInRepo)) {
		t.Errorf("worktree HEAD %s != repo HEAD %s", out, headInRepo)
	}
	// The worktree itself is detached at that commit.
	wb, err := exec.Command("git", "-C", wt, "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		t.Fatalf("rev-parse --abbrev-ref in worktree: %v", err)
	}
	if got := strings.TrimSpace(string(wb)); got != "HEAD" {
		t.Errorf("worktree branch = %q, want detached HEAD", got)
	}

	// Idempotent: the reuse path re-reads the surviving worktree's state and
	// reports the same honest marker (it is still detached there).
	wt2, binding2, err := p(context.Background(), "task-1", "ph-1", "Implementation")
	if err != nil {
		t.Fatalf("re-provision: %v", err)
	}
	if wt2 != wt {
		t.Errorf("re-provision path = %q, want %q", wt2, wt)
	}
	if binding2 != binding {
		t.Errorf("re-provision binding = %q; want the worktree's actual state %q", binding2, binding)
	}
}

// TestPhaseWorktreeProvisioner_AttachedWorktreeRecordsRealBranch pins the
// other half of M2: when the worktree genuinely IS on a branch (a human or a
// later phase checked one out), the binding is that real branch name.
func TestPhaseWorktreeProvisioner_AttachedWorktreeRecordsRealBranch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	repo := initTempRepo(t)
	root := filepath.Join(t.TempDir(), "phase-worktrees")
	p := phaseWorktreeProvisioner(root, func(context.Context) string { return repo }, slog.Default())

	wt, first, err := p(context.Background(), "task-3", "ph-1", "Build")
	if err != nil || wt == "" {
		t.Fatalf("provision = (%q, %q, %v)", wt, first, err)
	}
	// Check a real branch out inside the worktree.
	cmd := exec.Command("git", "-C", wt, "checkout", "-b", "feat/live")
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("checkout -b: %v: %s", err, out)
	}

	// The reuse path reads the worktree, so it now reports the real branch.
	_, binding, err := p(context.Background(), "task-3", "ph-1", "Build")
	if err != nil {
		t.Fatalf("re-provision: %v", err)
	}
	if binding != "feat/live" {
		t.Fatalf("binding = %q; want the worktree's checked-out branch feat/live", binding)
	}
	if plan.IsDetachedWorktreeRef(binding) {
		t.Errorf("binding = %q; a worktree on a real branch must not record a detached marker", binding)
	}
}

// TestPhaseWorktreeProvisioner_DetachedRepoBindsMarker: a project repo on a
// detached HEAD still yields a worktree (detached at that commit), and the
// binding is the same explicit marker — never the literal "HEAD", never "".
func TestPhaseWorktreeProvisioner_DetachedRepoBindsMarker(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	repo := initTempRepo(t)
	detach := exec.Command("git", "-C", repo, "checkout", "--detach", "HEAD")
	detach.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := detach.CombinedOutput(); err != nil {
		t.Fatalf("detach: %v: %s", err, out)
	}
	root := filepath.Join(t.TempDir(), "phase-worktrees")
	p := phaseWorktreeProvisioner(root, func(context.Context) string { return repo }, slog.Default())

	wt, binding, err := p(context.Background(), "task-2", "ph-1", "Build")
	if err != nil {
		t.Fatalf("provision: %v", err)
	}
	if wt == "" {
		t.Fatal("provision returned empty path for a detached git repo")
	}
	if binding == "HEAD" {
		t.Fatalf("binding = %q; never the literal HEAD", binding)
	}
	if !plan.IsDetachedWorktreeRef(binding) {
		t.Fatalf("binding = %q; want the explicit detached marker", binding)
	}
}

func TestPhaseWorktreeProvisioner_Degradations(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	// Non-git project: empty path, nil error (run shared).
	nonGit := t.TempDir()
	p := phaseWorktreeProvisioner(filepath.Join(t.TempDir(), "wt"), func(context.Context) string { return nonGit }, slog.Default())
	wt, branch, err := p(context.Background(), "task-1", "ph-1", "Build")
	if err != nil {
		t.Fatalf("non-git repo should degrade to no worktree, got error: %v", err)
	}
	if wt != "" || branch != "" {
		t.Errorf("non-git repo = (%q, %q), want empty path and branch", wt, branch)
	}

	// No project: same.
	p2 := phaseWorktreeProvisioner(filepath.Join(t.TempDir(), "wt"), func(context.Context) string { return "" }, slog.Default())
	wt2, branch2, err := p2(context.Background(), "task-1", "ph-1", "Build")
	if err != nil || wt2 != "" || branch2 != "" {
		t.Errorf("no-project = (%q, %q, %v), want (\"\", \"\", nil)", wt2, branch2, err)
	}
}
