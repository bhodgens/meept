package project

// Issue #318 pins: hygiene.worktree_root (threaded through
// ProjectsConfig.WorktreeRoot / SetWorktreeRoot) changes the created
// worktree path to <root>/<projectID>/<id>; the empty value keeps the
// per-project <project>/.git-worktrees default byte-identical.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreateWorktreeRespectsConfiguredRoot(t *testing.T) {
	pm, _ := newWorktreeTestManager(t)

	root := filepath.Join(t.TempDir(), "custom-root")
	pm.SetWorktreeRoot(root)

	w, err := pm.CreateWorktree(ctx(), "wt-proj", "sess-root", "")
	if err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}

	wantDir := filepath.Join(root, "wt-proj")
	if !strings.HasPrefix(w.Path, wantDir+string(filepath.Separator)) {
		t.Fatalf("worktree path = %q, want it under %q", w.Path, wantDir)
	}
	if _, err := os.Stat(w.Path); err != nil {
		t.Fatalf("worktree dir %s does not exist: %v", w.Path, err)
	}
}

func TestCreateWorktreeEmptyRootKeepsPerProjectDefault(t *testing.T) {
	pm, repoDir := newWorktreeTestManager(t)
	// The fixture manager never sets a root; SetWorktreeRoot("") must be a
	// no-op so behavior stays byte-identical to the legacy default.
	pm.SetWorktreeRoot("")

	w, err := pm.CreateWorktree(ctx(), "wt-proj", "sess-default", "")
	if err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}

	wantDir := filepath.Join(repoDir, ".git-worktrees")
	if !strings.HasPrefix(w.Path, wantDir+string(filepath.Separator)) {
		t.Fatalf("worktree path = %q, want it under %q", w.Path, wantDir)
	}
}
