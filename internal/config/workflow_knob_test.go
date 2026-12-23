//go:build !gate_pending

package config_test

// 20261221-worktree-hygiene TEST-GATE 00T (C7 workflow knob disposition).
// These tests COMPILE at HEAD (every symbol referenced exists: the dormant
// [projects] knobs at internal/config/schema_workflow.go:326-330 and
// ProjectManager.CreateWorktree in internal/project/worktree.go) and are RED
// on BEHAVIOR, not symbols, so they run without any build tag
// (theme/user_gate_test.go precedent). The implementing leaf makes them
// pass: config load emits ONE Warn naming `hygiene` as successor when
// worktree_per_plan or worktree_isolation_threshold is set, and
// max_worktrees_per_project becomes wired in CreateWorktree (refuses past
// the limit with a named error; 0 = unlimited).
//
// External test package (config_test, not config): internal/project imports
// internal/config, so an in-package test file here could not import project
// for the T4 wiring test without an import cycle.
//
// The Warn test runs Load in-process and captures the slog default via
// slog.SetDefault (config.Load's bare slog.Warn calls write to the default
// handler). The worktree test uses a throwaway git repo under t.TempDir()
// in the style of internal/project/worktree_test.go. Nothing touches the
// real ~/.meept.

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/project"
)

// gateCaptureWarns runs fn with the slog default redirected into a buffer,
// returning everything the default handler emitted during fn.
func gateCaptureWarns(t *testing.T, fn func()) string {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	fn()
	return buf.String()
}

// gateWriteLoad writes a JSON5 body to a temp file and loads it through the
// real config.Load path.
func gateWriteLoad(t *testing.T, body string) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "meept.json5")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return cfg
}

// TestWorkflowKnobDeprecationWarns pins the C7 disposition: setting
// worktree_per_plan or worktree_isolation_threshold makes config load emit
// ONE Warn naming `hygiene` as the successor knob. Given
// worktree_per_plan:"always"; When load; Then one Warn naming hygiene.
func TestWorkflowKnobDeprecationWarns(t *testing.T) {
	out := gateCaptureWarns(t, func() {
		gateWriteLoad(t, `{ "projects": { "worktree_per_plan": "always" } }`)
	})
	if !strings.Contains(out, "hygiene") {
		t.Fatalf("load with projects.worktree_per_plan=\"always\" emitted no Warn naming hygiene; output:\n%s", out)
	}
	if n := strings.Count(out, "hygiene"); n != 1 {
		t.Errorf("Warn output mentions hygiene %d times, want exactly one Warn naming it once:\n%s", n, out)
	}

	out = gateCaptureWarns(t, func() {
		gateWriteLoad(t, `{ projects: { worktree_isolation_threshold: 3 } }`)
	})
	if !strings.Contains(out, "hygiene") {
		t.Fatalf("load with projects.worktree_isolation_threshold=3 emitted no Warn naming hygiene; output:\n%s", out)
	}
}

// TestMaxWorktreesPerProjectWired pins the C7 wiring: CreateWorktree refuses
// creation past projects.max_worktrees_per_project with a named error, and
// 0 means unlimited. Given max_worktrees_per_project=1 and 1 existing
// worktree; When CreateWorktree; Then named error. Given 0; When
// CreateWorktree; Then success.
func TestMaxWorktreesPerProjectWired(t *testing.T) {
	t.Run("limit 1 refuses the second worktree, named error", func(t *testing.T) {
		pm := gateNewWorktreeManager(t, 1)
		if _, err := pm.CreateWorktree(context.Background(), "wt-proj", "sess-first", ""); err != nil {
			t.Fatalf("first CreateWorktree under limit 1: %v", err)
		}
		_, err := pm.CreateWorktree(context.Background(), "wt-proj", "sess-second", "")
		if err == nil {
			t.Fatalf("CreateWorktree past max_worktrees_per_project=1: want named error, got nil")
		}
		msg := err.Error()
		if !strings.Contains(msg, "max_worktrees_per_project") {
			t.Errorf("error %q does not name max_worktrees_per_project", msg)
		}
	})

	t.Run("zero means unlimited", func(t *testing.T) {
		pm := gateNewWorktreeManager(t, 0)
		for i, sess := range []string{"sess-a", "sess-b", "sess-c"} {
			if _, err := pm.CreateWorktree(context.Background(), "wt-proj", sess, ""); err != nil {
				t.Fatalf("CreateWorktree #%d under unlimited (0): %v", i+1, err)
			}
		}
	})
}

// gateGitRun runs a git command in dir, failing the test on error.
func gateGitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// gateNewWorktreeManager builds a git-mode ProjectManager backed by a
// throwaway repo under t.TempDir() with projects.max_worktrees_per_project
// set to limit. Mirrors the fixture style of
// internal/project/worktree_test.go (RegisterLocal + Mode=ModeGit).
func gateNewWorktreeManager(t *testing.T, limit int) *project.ProjectManager {
	t.Helper()
	dir := t.TempDir()
	repoDir := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}

	store, err := project.NewStore(filepath.Join(dir, "test.db"), nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	cfg := config.ProjectsConfig{
		BaseDir:                filepath.Join(dir, "projects"),
		DefaultBranch:          "main",
		MaxWorktreesPerProject: limit,
	}
	pm := project.NewProjectManager(store, nil, cfg, nil)

	gateGitRun(t, repoDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("gate\n"), 0o600); err != nil {
		t.Fatalf("write README: %v", err)
	}
	gateGitRun(t, repoDir, "add", "README.md")
	gateGitRun(t, repoDir,
		"-c", "user.email=gate@test.invalid",
		"-c", "user.name=Gate Test",
		"commit", "-m", "init")

	if _, err := pm.RegisterLocal(context.Background(), "wt-proj", "test-proj", repoDir); err != nil {
		t.Fatalf("RegisterLocal: %v", err)
	}
	p, err := store.GetProject(context.Background(), "wt-proj")
	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	p.Mode = project.ModeGit
	p.GitURL = repoDir
	if err := store.UpdateProject(context.Background(), p); err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	return pm
}
