package project

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/config"
)

// newAutoProjectTestManager builds a manager over a temp store with the
// auto root armed at <dir>/auto-projects.
func newAutoProjectTestManager(t *testing.T) (*ProjectManager, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "test.db"), nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	root := filepath.Join(dir, "auto-projects")
	cfg := config.ProjectsConfig{
		BaseDir:       filepath.Join(dir, "projects"),
		DefaultBranch: "main",
	}
	pm := NewProjectManager(store, nil, cfg, slog.Default())
	pm.SetAutoProjectRoot(root)
	if !pm.AutoProjectRootWired() {
		t.Fatal("auto root not wired after SetAutoProjectRoot")
	}
	return pm, root
}

// registerAutoProject mints a project under the auto root via the same
// MintGitProject lane the daemon's AutoProjectMinter adapter uses
// (mkdir + git init + register) and returns it.
func registerAutoProject(t *testing.T, pm *ProjectManager, root, slug string) *Project {
	t.Helper()
	p, err := pm.MintGitProject(context.Background(), filepath.Join(root, slug), slug)
	if err != nil {
		t.Fatalf("MintGitProject(%s): %v", slug, err)
	}
	if !pm.UnderAutoProjectRoot(p.LocalPath) {
		t.Fatalf("minted %s not under auto root", p.LocalPath)
	}
	return p
}

// gitIn runs a git command in dir, failing the test on error.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
}

// commitAll makes an initial commit (the mint leaves the repo with zero
// commits on an unborn HEAD; some lifecycle paths imagine one existing).
func commitAll(t *testing.T, dir string, msg string) {
	t.Helper()
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-m", msg)
}

// TestUnderAutoProjectRoot_Table: containment is lexical and strict —
// the root itself is not "under", siblings and parents are not, unwired
// root answers false.
func TestUnderAutoProjectRoot_Table(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "test.db"), nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	pm := NewProjectManager(store, nil, config.ProjectsConfig{}, slog.Default())

	if pm.UnderAutoProjectRoot(filepath.Join(dir, "x")) {
		t.Error("unwired root must answer false")
	}

	root := filepath.Join(dir, "auto-projects")
	pm.SetAutoProjectRoot(root)
	tests := []struct {
		name string
		path string
		want bool
	}{
		{"child", filepath.Join(root, "slug-abc"), true},
		{"nested child", filepath.Join(root, "a", "b"), true},
		{"root itself", root, false},
		{"sibling", filepath.Join(dir, "other"), false},
		{"prefix-sibling", root + "-backup", false},
		{"parent", dir, false},
		{"empty path", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pm.UnderAutoProjectRoot(tt.path); got != tt.want {
				t.Errorf("UnderAutoProjectRoot(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

// TestSweepAutoProjects_Table covers the lifecycle sweep:
//
//	clean orphan (no session, no content) is removed
//	dirty tree (uncommitted change) is skipped
//	commit beyond the initial one is skipped
//	referenced project (session still bound) is kept
//	project outside the auto root is never touched
func TestSweepAutoProjects_Table(t *testing.T) {
	setup := func(t *testing.T) (*ProjectManager, string, func(string) bool) {
		pm, root := newAutoProjectTestManager(t)
		referenced := map[string]bool{}
		return pm, root, func(id string) bool { return referenced[id] }
	}

	t.Run("clean orphan removed", func(t *testing.T) {
		pm, root, ref := setup(t)
		p := registerAutoProject(t, pm, root, "orphan-ab12cd34")
		removed, err := pm.SweepAutoProjects(context.Background(), ref)
		if err != nil {
			t.Fatalf("SweepAutoProjects: %v", err)
		}
		if len(removed) != 1 || removed[0] != p.ID {
			t.Fatalf("removed = %v, want [%s]", removed, p.ID)
		}
		if _, err := os.Stat(p.LocalPath); !os.IsNotExist(err) {
			t.Errorf("directory still exists after sweep: %v", err)
		}
		if _, err := pm.Get(context.Background(), p.ID); err == nil {
			t.Error("project still registered after sweep")
		}
	})

	t.Run("dirty tree skipped", func(t *testing.T) {
		pm, root, ref := setup(t)
		p := registerAutoProject(t, pm, root, "dirty-ab12cd34")
		// User-authored content: an untracked file.
		if err := os.WriteFile(filepath.Join(p.LocalPath, "notes.md"), []byte("keep me"), 0o644); err != nil {
			t.Fatal(err)
		}
		removed, err := pm.SweepAutoProjects(context.Background(), ref)
		if err != nil {
			t.Fatalf("SweepAutoProjects: %v", err)
		}
		if len(removed) != 0 {
			t.Fatalf("dirty project removed: %v", removed)
		}
		if _, err := os.Stat(p.LocalPath); err != nil {
			t.Errorf("dirty project directory vanished: %v", err)
		}
	})

	t.Run("commit beyond initial skipped", func(t *testing.T) {
		pm, root, ref := setup(t)
		p := registerAutoProject(t, pm, root, "committed-ab12cd34")
		commitAll(t, p.LocalPath, "initial")
		if err := os.WriteFile(filepath.Join(p.LocalPath, "work.md"), []byte("real work"), 0o644); err != nil {
			t.Fatal(err)
		}
		commitAll(t, p.LocalPath, "session work")
		removed, err := pm.SweepAutoProjects(context.Background(), ref)
		if err != nil {
			t.Fatalf("SweepAutoProjects: %v", err)
		}
		if len(removed) != 0 {
			t.Fatalf("project with user commits removed: %v", removed)
		}
	})

	t.Run("initial-commit-only tree is removable", func(t *testing.T) {
		pm, root, ref := setup(t)
		p := registerAutoProject(t, pm, root, "initial-ab12cd34")
		commitAll(t, p.LocalPath, "initial")
		removed, err := pm.SweepAutoProjects(context.Background(), ref)
		if err != nil {
			t.Fatalf("SweepAutoProjects: %v", err)
		}
		if len(removed) != 1 {
			t.Fatalf("initial-only project not removed: %v", removed)
		}
	})

	t.Run("referenced project kept", func(t *testing.T) {
		pm, root, ref := setup(t)
		p := registerAutoProject(t, pm, root, "bound-ab12cd34")
		// Simulate the referencer seeing a live session on this project.
		inner := func(id string) bool { return ref(id) || id == p.ID }
		removed, err := pm.SweepAutoProjects(context.Background(), inner)
		if err != nil {
			t.Fatalf("SweepAutoProjects: %v", err)
		}
		if len(removed) != 0 {
			t.Fatalf("referenced project removed: %v", removed)
		}
	})

	t.Run("outside auto root never touched", func(t *testing.T) {
		pm, root, ref := setup(t)
		outside := filepath.Join(filepath.Dir(root), "projects", "external")
		if err := os.MkdirAll(outside, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := pm.CreateOrResolve(context.Background(), outside); err != nil {
			t.Fatalf("CreateOrResolve external: %v", err)
		}
		removed, err := pm.SweepAutoProjects(context.Background(), ref)
		if err != nil {
			t.Fatalf("SweepAutoProjects: %v", err)
		}
		if len(removed) != 0 {
			t.Fatalf("external project removed: %v", removed)
		}
		if _, err := os.Stat(outside); err != nil {
			t.Errorf("external directory vanished: %v", err)
		}
	})
}

// TestSweepAutoProjects_UnwiredRootIsNoOp: an manager without the auto
// root armed never sweeps anything (feature-off inertness).
func TestSweepAutoProjects_UnwiredRootIsNoOp(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "test.db"), nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	pm := NewProjectManager(store, nil, config.ProjectsConfig{}, slog.Default())

	removed, err := pm.SweepAutoProjects(context.Background(), nil)
	if err != nil {
		t.Fatalf("SweepAutoProjects: %v", err)
	}
	if removed != nil {
		t.Errorf("unwired sweep removed %v, want nothing", removed)
	}
}
