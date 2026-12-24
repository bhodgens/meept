package agent

// #319 item 4 lookup-side pins: projectScratchOverrideFor must normalize
// BOTH sides of the path comparison (Clean + best-effort EvalSymlinks) so
// a symlinked project root (macOS /var vs /private/var, /tmp vs
// /private/tmp) still matches the project row stored under the other
// spelling.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/project"
)

// newOverrideTestManager registers one project whose LocalPath is the
// REAL (symlink-resolved) path of dir, with a scratch override stored
// through the manager seam (set-time normalized).
func newOverrideTestManager(t *testing.T, realDir, override string) *project.ProjectManager {
	t.Helper()
	store, err := project.NewStore(filepath.Join(t.TempDir(), "test.db"), nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.CreateProject(context.Background(), &project.Project{
		ID:        "proj-319",
		Name:      filepath.Base(realDir),
		Mode:      project.ModeLocal,
		LocalPath: realDir,
		Status:    "active",
	}); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	pm := project.NewProjectManager(store, nil, config.ProjectsConfig{
		BaseDir:       filepath.Join(t.TempDir(), "projects"),
		DefaultBranch: "main",
	}, nil)
	if override != "" {
		if err := pm.SetScratchPath(context.Background(), "proj-319", override); err != nil {
			t.Fatalf("SetScratchPath: %v", err)
		}
	}
	return pm
}

// TestProjectScratchOverrideSymlinkedRoot pins the symlinked-root match:
// the project row is stored under the symlink-resolved path (what
// CreateOrResolve records), and the lookup arrives under the SYMLINKED
// spelling. The normalized comparison must still find the override.
func TestProjectScratchOverrideSymlinkedRoot(t *testing.T) {
	base := filepath.Join(os.TempDir(), "meept-319-override")
	_ = os.RemoveAll(base)
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })

	// realPath is what git/stdlib resolve (e.g. /var/folders/... vs the
	// /private/var spelling callers may hold).
	realPath, err := filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}

	pm := newOverrideTestManager(t, realPath, "/tmp/meept-scratch-319")

	if got := projectScratchOverrideFor(pm, realPath); got != "/tmp/meept-scratch-319" {
		t.Fatalf("identity lookup = %q, want the stored override", got)
	}

	// The symlinked spelling: a symlink to the project root (exactly the
	// macOS /var vs /private/var shape) must still match —
	// normalizeLookupPath resolves both sides before comparison.
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(realPath, link); err != nil {
		t.Fatal(err)
	}
	if got := projectScratchOverrideFor(pm, link); got != "/tmp/meept-scratch-319" {
		t.Fatalf("lookup via symlinked spelling %s = %q, want the stored override", link, got)
	}
	// And the noisy-but-equivalent spelling (trailing slash + dot) too.
	if got := projectScratchOverrideFor(pm, realPath+"/."); got != "/tmp/meept-scratch-319" {
		t.Fatalf("lookup via noisy spelling = %q, want the stored override", got)
	}
}

// TestProjectScratchOverrideUncreatedPath pins the best-effort posture:
// a lookup path whose directory was deleted still Clean-matches cleanly
// (no panic, soft "" when nothing matches).
func TestProjectScratchOverrideUncreatedPath(t *testing.T) {
	pm := newOverrideTestManager(t, mustRealTemp(t), "/tmp/x")
	if got := projectScratchOverrideFor(pm, filepath.Join(os.TempDir(), "meept-319-never-created", "..", "meept-319-never-created")); got != "" {
		t.Fatalf("lookup on uncreated path = %q, want \"\"", got)
	}
}

func mustRealTemp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return real
}
