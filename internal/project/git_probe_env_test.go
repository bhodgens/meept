package project

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestProbeGitInfoIgnoresCallerGitEnv pins the git-probe env scrub: with a
// caller-exported GIT_DIR/GIT_WORK_TREE (a git hook or outer-repo tool), the
// probe of an unrelated repo directory must still resolve that directory's
// own .git instead of degrading to non-git (the delegate-seam session-fork
// gate saw project mode "local" under the linked-worktree pre-push hook).
func TestProbeGitInfoIgnoresCallerGitEnv(t *testing.T) {
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init")
	runGit("-c", "user.email=e2e@example.com", "-c", "user.name=e2e",
		"commit", "--allow-empty", "-m", "init")

	other := t.TempDir()
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)

	root, _, ok := ProbeGitInfo(context.Background(), repo)
	if !ok {
		t.Fatal("probe degraded to non-git under caller GIT_DIR/GIT_WORK_TREE")
	}
	wantRepo, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatalf("eval repo: %v", err)
	}
	gotRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatalf("eval root %q: %v", root, err)
	}
	if gotRoot != wantRepo {
		t.Fatalf("probe root = %q, want %q", gotRoot, wantRepo)
	}
}
