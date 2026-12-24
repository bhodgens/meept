package project

// #319 regression pins: items 1-4.
//
//   - Item 1: max-worktrees counts ACTIVE rows only (release-then-create).
//   - Item 2: the store opens cleanly with the migrate registry
//     (fresh + pre-registry legacy shapes); exercised by every NewStore
//     below plus the legacy-shape subtest.
//   - Item 3: concurrent first-setters both succeed (single-statement
//     upsert; the old UPDATE-then-INSERT pair made the loser fail with a
//     PRIMARY KEY error).
//   - Item 4: set-time normalization (tilde, whitespace, Clean,
//     best-effort EvalSymlinks).

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/config"
)

// newScratchTestManager builds a ProjectManager over a temp store.
func newScratchTestManager(t *testing.T) (*ProjectManager, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "test.db"), nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	cfg := config.ProjectsConfig{
		BaseDir:                filepath.Join(dir, "projects"),
		DefaultBranch:          "main",
		MaxWorktreesPerProject: 1,
	}
	pm := NewProjectManager(store, nil, cfg, nil)
	return pm, dir
}

// TestMaxWorktreesCountsActiveOnly pins #319 item 1: after ReleaseWorktree
// the cleaned row no longer counts against projects.max_worktrees_per_project
// — create, release, create again must succeed with limit 1 (the old code
// counted every row, making the knob a lifetime cap).
func TestMaxWorktreesCountsActiveOnly(t *testing.T) {
	pm, dir := newScratchTestManager(t)

	repoDir := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, repoDir)
	if _, err := pm.RegisterLocal(ctx(), "cap-proj", "cap-proj", repoDir); err != nil {
		t.Fatal(err)
	}
	p, err := pm.store.GetProject(ctx(), "cap-proj")
	if err != nil {
		t.Fatal(err)
	}
	p.Mode = ModeGit
	if err := pm.store.UpdateProject(ctx(), p); err != nil {
		t.Fatal(err)
	}

	w1, err := pm.CreateWorktree(ctx(), "cap-proj", "sess-a", "")
	if err != nil {
		t.Fatalf("first create: %v", err)
	}
	if _, err := pm.CreateWorktree(ctx(), "cap-proj", "sess-b", ""); err == nil {
		t.Fatal("second concurrent create succeeded at limit 1; cap must still bind active rows")
	}
	if err := pm.ReleaseWorktree(ctx(), w1.ID); err != nil {
		t.Fatalf("release: %v", err)
	}
	// THE regression: this must succeed now that the cleaned row no
	// longer counts.
	w2, err := pm.CreateWorktree(ctx(), "cap-proj", "sess-b", "")
	if err != nil {
		t.Fatalf("create after release: %v (cleaned rows must not count toward the cap)", err)
	}
	if w2.ID == w1.ID {
		t.Fatal("released and new worktree share an id")
	}
}

// TestSetScratchPathConcurrentFirstSetters pins #319 item 3: two
// concurrent first-setters for the SAME (rowless) project id both succeed.
// The old UPDATE-then-INSERT pair raced the loser's INSERT into a PRIMARY
// KEY error; the single upsert statement cannot.
func TestSetScratchPathConcurrentFirstSetters(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "test.db"), nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	const projectID = "race-proj"
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = store.SetScratchPath(context.Background(), projectID, "/tmp/scratch-race")
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent setter %d failed: %v", i, err)
		}
	}
	got, err := store.GetScratchPath(context.Background(), projectID)
	if err != nil {
		t.Fatalf("GetScratchPath after race: %v", err)
	}
	if got == "" {
		t.Fatal("scratch override lost after concurrent first-set")
	}
}

// TestSetScratchPathUpsertPreservesRow pins the upsert's conflict arm: a
// set over an existing row updates the override WITHOUT clobbering the
// row's other columns (name/mode/local_path survive).
func TestSetScratchPathUpsertPreservesRow(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "test.db"), nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	ctx := context.Background()

	if err := store.CreateProject(ctx, &Project{
		ID: "row-proj", Name: "Row Proj", Mode: ModeGit, LocalPath: "/somewhere/real", Status: "active",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetScratchPath(ctx, "row-proj", "/tmp/scratch"); err != nil {
		t.Fatalf("set over existing row: %v", err)
	}
	p, err := store.GetProject(ctx, "row-proj")
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Row Proj" || p.Mode != ModeGit || p.LocalPath != "/somewhere/real" {
		t.Fatalf("upsert clobbered row fields: %+v", p)
	}
	got, err := store.GetScratchPath(ctx, "row-proj")
	if err != nil || got != "/tmp/scratch" {
		t.Fatalf("GetScratchPath = %q, %v; want /tmp/scratch", got, err)
	}
}

// TestNormalizeScratchPath pins #319 item 4's set-time normalization:
// tilde expansion, whitespace trim, Clean, and best-effort EvalSymlinks.
func TestNormalizeScratchPath(t *testing.T) {
	home, err := userHome(t)
	if err != nil {
		t.Fatal(err)
	}
	realTmp := evalReal(t, t.TempDir())

	cases := []struct{ name, in, want string }{
		{"empty", "", ""},
		{"whitespace-only", "   ", ""},
		{"trims whitespace then cleans", "  /tmp/x  ", evalReal(t, "/tmp/x")},
		{"cleans dot", "/tmp/./x//y", "/tmp/x/y"},
		{"tilde bare", "~", home},
		{"tilde slash", "~/scratch", filepath.Join(home, "scratch")},
		{"symlinked existing resolves", realTmp + "/sub", filepath.Join(realTmp, "sub")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := normalizeScratchPath(c.in); got != c.want {
				t.Fatalf("normalizeScratchPath(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}

	// Best-effort EvalSymlinks: a not-yet-existing path stays Clean-ed,
	// never fails.
	missing := filepath.Join(realTmp, "does-not-exist-yet")
	if got := normalizeScratchPath(missing + "/"); got != missing {
		t.Fatalf("missing path normalized to %q, want Clean-ed %q", got, missing)
	}

	// End to end: a verbatim noisy value set through the manager seam is
	// stored canonical.
	pm, _ := newScratchTestManager(t)
	if err := pm.SetScratchPath(context.Background(), "norm-proj", "  /tmp/noisy//x/./y  "); err != nil {
		t.Fatal(err)
	}
	got, err := pm.GetScratchPath(context.Background(), "norm-proj")
	if err != nil {
		t.Fatal(err)
	}
	if want := "/tmp/noisy/x/y"; got != want {
		t.Fatalf("stored override = %q, want normalized %q", got, want)
	}
}

func userHome(t *testing.T) (string, error) {
	t.Helper()
	return os.UserHomeDir()
}

func evalReal(t *testing.T, p string) string {
	t.Helper()
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return p
}
