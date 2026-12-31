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

// repoGit runs git in dir with a deterministic identity and returns stdout
// (t.Fatalf on failure: fixtures must not proceed on a broken repo).
func repoGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

// initTempRepo creates a tiny git repo (initial commit on main) for
// worktree provisioning tests.
func initTempRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	repoGit(t, dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	repoGit(t, dir, "add", ".")
	repoGit(t, dir, "commit", "-m", "init")
	return dir
}

// abbrevHead is the worktree's own HEAD branch ("HEAD" when detached).
func abbrevHead(t *testing.T, dir string) string {
	t.Helper()
	return strings.TrimSpace(repoGit(t, dir, "rev-parse", "--abbrev-ref", "HEAD"))
}

func TestPhaseWorktreeProvisioner_CreatesNamedBranch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	repo := initTempRepo(t)
	root := filepath.Join(t.TempDir(), "phase-worktrees")
	p := phaseWorktreeProvisioner(root, func(context.Context) string { return repo }, slog.Default())

	wantBranch := plan.PhaseWorktreeBranch("task-1", "phase-9f2c", "Implementation")
	wt, binding, err := p(context.Background(), "task-1", "phase-9f2c", "Implementation")
	if err != nil {
		t.Fatalf("provision: %v", err)
	}
	if wt == "" {
		t.Fatal("provision returned empty path for a git repo")
	}

	// The binding IS the named branch — not the project's HEAD branch, not
	// the legacy detached marker, not the literal "HEAD".
	if binding != wantBranch {
		t.Fatalf("binding = %q; want the provisioned branch %q", binding, wantBranch)
	}
	if plan.IsDetachedWorktreeRef(binding) {
		t.Fatalf("binding = %q; a named-branch worktree must not record the detached marker", binding)
	}
	if binding == "main" {
		t.Fatal("binding = \"main\"; the phase worktree is not on the project's branch")
	}
	if !strings.HasPrefix(binding, plan.PhaseWorktreeBranchPrefix) {
		t.Fatalf("binding = %q; want the %s namespace", binding, plan.PhaseWorktreeBranchPrefix)
	}

	// The worktree really is ON that branch (the whole point: a user can name,
	// check out and merge it), and the branch is a real ref in the project.
	if head := abbrevHead(t, wt); head != wantBranch {
		t.Fatalf("worktree rev-parse --abbrev-ref HEAD = %q; want %q", head, wantBranch)
	}
	if out := strings.TrimSpace(repoGit(t, repo, "rev-parse", "--verify", "refs/heads/"+wantBranch)); out == "" {
		t.Fatalf("branch %q is not a ref in the project repo", wantBranch)
	}

	// It forked from the project's HEAD commit, not from some guessed base.
	wtHead := strings.TrimSpace(repoGit(t, wt, "rev-parse", "HEAD"))
	repoHead := strings.TrimSpace(repoGit(t, repo, "rev-parse", "HEAD"))
	if wtHead != repoHead {
		t.Errorf("worktree HEAD %s != project HEAD %s", wtHead, repoHead)
	}
	if !strings.Contains(filepath.Base(wt), "task-1-implementation") {
		t.Errorf("worktree basename = %q, want task-1-implementation slug", filepath.Base(wt))
	}
	if _, err := os.Stat(filepath.Join(wt, "README.md")); err != nil {
		t.Errorf("worktree missing README: %v", err)
	}

	// Idempotent: the reuse path re-reads the surviving worktree and reports
	// the same named branch.
	wt2, binding2, err := p(context.Background(), "task-1", "phase-9f2c", "Implementation")
	if err != nil {
		t.Fatalf("re-provision: %v", err)
	}
	if wt2 != wt {
		t.Errorf("re-provision path = %q, want %q", wt2, wt)
	}
	if binding2 != wantBranch {
		t.Errorf("re-provision binding = %q; want %q", binding2, wantBranch)
	}
}

// TestPhaseWorktreeProvisioner_AttachedWorktreeRecordsRealBranch pins the
// read-back half: when a human checks some OTHER branch out inside the
// worktree, the re-recorded binding is that branch (the binding always
// describes the worktree, never a guess).
func TestPhaseWorktreeProvisioner_AttachedWorktreeRecordsRealBranch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	repo := initTempRepo(t)
	root := filepath.Join(t.TempDir(), "phase-worktrees")
	p := phaseWorktreeProvisioner(root, func(context.Context) string { return repo }, slog.Default())

	wt, first, err := p(context.Background(), "task-3", "phase-1", "Build")
	if err != nil || wt == "" {
		t.Fatalf("provision = (%q, %q, %v)", wt, first, err)
	}
	if !plan.IsPhaseWorktreeBranch(first) {
		t.Fatalf("first binding = %q; want a phase branch", first)
	}
	repoGit(t, wt, "checkout", "-b", "feat/live")

	_, binding, err := p(context.Background(), "task-3", "phase-1", "Build")
	if err != nil {
		t.Fatalf("re-provision: %v", err)
	}
	if binding != "feat/live" {
		t.Fatalf("binding = %q; want the worktree's checked-out branch feat/live", binding)
	}
}

// TestPhaseWorktreeProvisioner_DetachedProjectForksFromSHA: a project repo on
// a detached HEAD still yields a NAMED phase branch, forked from that commit.
// The sha is the base; the project's detachment never leaks into the binding.
func TestPhaseWorktreeProvisioner_DetachedProjectForksFromSHA(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	repo := initTempRepo(t)
	repoGit(t, repo, "checkout", "--detach", "HEAD")
	detachedSHA := strings.TrimSpace(repoGit(t, repo, "rev-parse", "HEAD"))

	root := filepath.Join(t.TempDir(), "phase-worktrees")
	p := phaseWorktreeProvisioner(root, func(context.Context) string { return repo }, slog.Default())

	wt, binding, err := p(context.Background(), "task-2", "phase-7", "Build")
	if err != nil {
		t.Fatalf("provision: %v", err)
	}
	if wt == "" {
		t.Fatal("provision returned empty path for a detached git repo")
	}
	if binding != plan.PhaseWorktreeBranch("task-2", "phase-7", "Build") {
		t.Fatalf("binding = %q; want the named phase branch even from a detached project", binding)
	}
	if got := strings.TrimSpace(repoGit(t, repo, "rev-parse", "refs/heads/"+binding)); got != detachedSHA {
		t.Fatalf("phase branch tip = %q; want the project's detached HEAD %q as its base", got, detachedSHA)
	}
	if head := abbrevHead(t, wt); head != binding {
		t.Fatalf("worktree HEAD = %q; want the named branch %q", head, binding)
	}
}

// TestPhaseWorktreeProvisioner_LegacyDetachedWorktreeStillReads: a worktree
// already sitting detached at the provisioner's own path (an older build's
// worktree, or a human checkout) is reused and keeps reporting the legacy
// marker — the detached rendering path must not break.
func TestPhaseWorktreeProvisioner_LegacyDetachedWorktreeStillReads(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	repo := initTempRepo(t)
	root := filepath.Join(t.TempDir(), "phase-worktrees")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	// Same path the provisioner computes for (task-2, "Build").
	wtPath := filepath.Join(root, "task-2-build")
	repoGit(t, repo, "worktree", "add", "--detach", wtPath)

	p := phaseWorktreeProvisioner(root, func(context.Context) string { return repo }, slog.Default())
	wt, binding, err := p(context.Background(), "task-2", "phase-1", "Build")
	if err != nil {
		t.Fatalf("provision over a detached worktree: %v", err)
	}
	if wt == "" {
		t.Fatal("provision returned empty path for an existing detached worktree")
	}
	if !plan.IsDetachedWorktreeRef(binding) {
		t.Fatalf("binding = %q; want the legacy detached marker for a pre-existing detached worktree", binding)
	}
	wantSHA := strings.TrimSpace(repoGit(t, wt, "rev-parse", "--short", "HEAD"))
	if got := plan.DetachedWorktreeRefSHA(binding); got != wantSHA || wantSHA == "" {
		t.Fatalf("detached marker sha = %q; want the worktree HEAD short sha %q", got, wantSHA)
	}
}

// TestPhaseWorktreeProvisioner_ReattachesSurvivingBranch: the directory and
// the worktree registration are gone but the branch survived (a crash between
// the two steps). Provisioning attaches that branch at its tip — it neither
// mints a second branch nor loses the commits already on it.
func TestPhaseWorktreeProvisioner_ReattachesSurvivingBranch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	repo := initTempRepo(t)
	root := filepath.Join(t.TempDir(), "phase-worktrees")
	p := phaseWorktreeProvisioner(root, func(context.Context) string { return repo }, slog.Default())

	wt, branch, err := p(context.Background(), "task-5", "phase-3", "Build")
	if err != nil || wt == "" {
		t.Fatalf("provision = (%q, %q, %v)", wt, branch, err)
	}
	// Work the phase did, then a crash that loses the worktree and its
	// registration but leaves the ref behind.
	repoGit(t, wt, "commit", "--allow-empty", "-m", "phase work")
	tip := strings.TrimSpace(repoGit(t, repo, "rev-parse", "refs/heads/"+branch))
	repoGit(t, repo, "worktree", "remove", "--force", wt)
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	if out := strings.TrimSpace(repoGit(t, repo, "rev-parse", "--verify", "refs/heads/"+branch)); out == "" {
		t.Fatalf("fixture lost branch %q", branch)
	}

	wt2, binding, err := p(context.Background(), "task-5", "phase-3", "Build")
	if err != nil {
		t.Fatalf("re-attach provision: %v", err)
	}
	if binding != branch {
		t.Fatalf("binding = %q; want the surviving branch %q", binding, branch)
	}
	if head := abbrevHead(t, wt2); head != branch {
		t.Fatalf("worktree HEAD = %q; want the re-attached branch %q", head, branch)
	}
	if got := strings.TrimSpace(repoGit(t, wt2, "rev-parse", "HEAD")); got != tip {
		t.Fatalf("re-attached HEAD = %q; want the branch tip %q (commits must survive)", got, tip)
	}
	// Exactly one branch carries this phase's name: no second, suffixed ref.
	out := repoGit(t, repo, "for-each-ref", "--format=%(refname:short)", "refs/heads/meept/phase/")
	if n := len(strings.Fields(out)); n != 1 {
		t.Fatalf("phase namespace holds %d branches (%q); want exactly 1", n, out)
	}
}

// TestPhaseWorktreeProvisioner_BranchHeldElsewhereIsAnError: the branch exists
// AND is checked out in a different worktree. Provisioning must fail with a
// clear error naming both paths — never detach a second copy, never invent a
// differently named branch.
func TestPhaseWorktreeProvisioner_BranchHeldElsewhereIsAnError(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	repo := initTempRepo(t)
	rootA := filepath.Join(t.TempDir(), "phase-worktrees-a")
	rootB := filepath.Join(t.TempDir(), "phase-worktrees-b")
	prov := func(root string) func(context.Context, string, string, string) (string, string, error) {
		return phaseWorktreeProvisioner(root, func(context.Context) string { return repo }, slog.Default())
	}

	first, branch, err := prov(rootA)(context.Background(), "task-9", "phase-1", "Build")
	if err != nil || first == "" {
		t.Fatalf("first provision = (%q, %q, %v)", first, branch, err)
	}

	// Same task/phase, different root => same branch name, different path.
	second, binding, err := prov(rootB)(context.Background(), "task-9", "phase-1", "Build")
	if err == nil {
		t.Fatalf("provision at a second path succeeded (%q, %q); want a clear collision error", second, binding)
	}
	msg := err.Error()
	if !strings.Contains(msg, branch) {
		t.Errorf("collision error does not name the branch %q: %v", branch, err)
	}
	if !strings.Contains(msg, first) {
		t.Errorf("collision error does not name the holding worktree %q: %v", first, err)
	}
	// Nothing was created at the second path.
	if _, statErr := os.Stat(filepath.Join(rootB, "task-9-build")); !os.IsNotExist(statErr) {
		t.Errorf("a second worktree was materialized at %s despite the collision", filepath.Join(rootB, "task-9-build"))
	}
	// The original worktree is untouched and still on its branch.
	if head := abbrevHead(t, first); head != branch {
		t.Errorf("original worktree HEAD = %q; want %q (untouched)", head, branch)
	}
}

func TestPhaseWorktreeProvisioner_Degradations(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	// Non-git project: empty path, nil error (run shared).
	nonGit := t.TempDir()
	p := phaseWorktreeProvisioner(filepath.Join(t.TempDir(), "wt"), func(context.Context) string { return nonGit }, slog.Default())
	wt, branch, err := p(context.Background(), "task-1", "phase-1", "Build")
	if err != nil {
		t.Fatalf("non-git repo should degrade to no worktree, got error: %v", err)
	}
	if wt != "" || branch != "" {
		t.Errorf("non-git repo = (%q, %q), want empty path and branch", wt, branch)
	}

	// No project: same.
	p2 := phaseWorktreeProvisioner(filepath.Join(t.TempDir(), "wt"), func(context.Context) string { return "" }, slog.Default())
	wt2, branch2, err := p2(context.Background(), "task-1", "phase-1", "Build")
	if err != nil || wt2 != "" || branch2 != "" {
		t.Errorf("no-project = (%q, %q, %v), want (\"\", \"\", nil)", wt2, branch2, err)
	}
}
