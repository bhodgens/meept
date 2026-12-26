package daemon

// Tests for the auto-project mint wiring (project-model proposal §2,
// .scratch/project-model-proposal.md): the sessionProjectResolver adapter
// surfaces the mint + candidate-list capabilities, and the teardown hook
// sweeps auto-minted projects on archive/delete with the dirty-tree guard.

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/project"
	"github.com/bhodgens/meept/internal/session"
)

// newAutoWiringManager builds a project manager with the auto root armed,
// over a temp store — the boot wiring's shape (S14/S12 stage tail).
func newAutoWiringManager(t *testing.T) (*project.ProjectManager, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := project.NewStore(filepath.Join(dir, "projects.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("project store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	root := filepath.Join(dir, "auto-projects")
	pm := project.NewProjectManager(store, nil, config.ProjectsConfig{
		BaseDir:       filepath.Join(dir, "projects"),
		DefaultBranch: "main",
	}, slog.New(slog.DiscardHandler))
	pm.SetAutoProjectRoot(root)
	return pm, root
}

// TestSessionProjectResolver_MintsProject: the adapter's MintProject
// provisions a real directory (mkdir + git init + sidecar) and returns a
// binding whose path exists — the session package's mint seam through the
// REAL adapter, not a hand-built struct (typed-nil wiring rule).
func TestSessionProjectResolver_MintsProject(t *testing.T) {
	pm, root := newAutoWiringManager(t)
	resolver := sessionProjectResolver{pm: pm}

	// Interface proof: the adapter carries the optional mint capability.
	var minter session.AutoProjectMinter = resolver
	dir := filepath.Join(root, "wired-slug-ab12cd34")
	b, err := minter.MintProject(context.Background(), dir)
	if err != nil {
		t.Fatalf("MintProject: %v", err)
	}
	if b == nil || b.ID == "" {
		t.Fatalf("MintProject returned empty binding: %+v", b)
	}
	if b.Path != dir {
		t.Errorf("binding path %q, want %q", b.Path, dir)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		t.Errorf("minted dir has no .git: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".meept", "project_id")); err != nil {
		t.Errorf("minted dir has no sidecar: %v", err)
	}
	// Registered: appears via List (project.list for free).
	projects, err := pm.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	found := false
	for _, p := range projects {
		if p != nil && p.ID == b.ID {
			found = true
		}
	}
	if !found {
		t.Errorf("minted project %s not in project list", b.ID)
	}
}

// TestSessionProjectResolver_ListCandidates: the adapter projects the store
// rows onto the session package's candidate slice.
func TestSessionProjectResolver_ListCandidates(t *testing.T) {
	pm, root := newAutoWiringManager(t)
	resolver := sessionProjectResolver{pm: pm}
	if _, err := resolver.MintProject(context.Background(), filepath.Join(root, "cand-one-ab12cd34")); err != nil {
		t.Fatalf("MintProject: %v", err)
	}
	candidates, err := resolver.listAutoProjectCandidates(context.Background())
	if err != nil {
		t.Fatalf("listAutoProjectCandidates: %v", err)
	}
	if len(candidates) != 1 {
		t.Fatalf("candidates = %d, want 1", len(candidates))
	}
	if candidates[0].Name != "cand-one-ab12cd34" {
		t.Errorf("candidate name %q, want the mint slug", candidates[0].Name)
	}
	if candidates[0].LocalPath == "" || candidates[0].ID == "" {
		t.Errorf("candidate missing id/path: %+v", candidates[0])
	}
}

// TestTeardownHook_SweepsAutoProjectOnDelete: deleting the last session
// bound to an auto-minted project removes the project + directory — the
// lifecycle cleanup tie-in (proposal §2.4) through the REAL hook path.
func TestTeardownHook_SweepsAutoProjectOnDelete(t *testing.T) {
	pm, root := newAutoWiringManager(t)
	p, err := pm.MintGitProject(context.Background(), filepath.Join(root, "sweep-me-ab12cd34"), "sweep-me-ab12cd34")
	if err != nil {
		t.Fatalf("mint: %v", err)
	}

	// A session bound to the minted project (referencer predicate scans
	// the session store).
	store := session.NewMemoryStore(slog.New(slog.DiscardHandler))
	sess, err := store.Create("sweep target")
	if err != nil {
		t.Fatalf("session create: %v", err)
	}
	if err := store.SetProject(sess.ID, p.ID, p.LocalPath); err != nil {
		t.Fatalf("SetProject: %v", err)
	}
	// ListFiltered (the referencer's feed) surfaces only sessions with
	// history on the memory store — give the session one assistant message
	// so the live-binding assertion is meaningful (the referencer must
	// find bindings on real, conversed sessions).
	if err := store.SaveMessages(sess.ID, []session.Message{{Role: "assistant", Content: "hi"}}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}

	components := &Components{SessionStore: store}
	// The referencer sees the live session: the sweep must keep the project.
	if !components.autoProjectReferencer(p.ID) {
		t.Fatal("referencer lost a live binding")
	}
	if removed, err := pm.SweepAutoProjects(context.Background(), components.autoProjectReferencer); err != nil || len(removed) != 0 {
		t.Fatalf("sweep with live binding removed %v (err %v), want none", removed, err)
	}
	if _, err := os.Stat(p.LocalPath); err != nil {
		t.Fatalf("referenced project directory vanished: %v", err)
	}

	// Delete the session (the store fires the lifecycle hook path; here we
	// exercise the hook's sweep lane directly, mirroring dispatch): after
	// the row is gone the sweep removes the clean orphan.
	store.Delete(sess.ID)
	if components.autoProjectReferencer(p.ID) {
		t.Fatal("referencer still reports a deleted session's binding")
	}
	removed, err := pm.SweepAutoProjects(context.Background(), components.autoProjectReferencer)
	if err != nil {
		t.Fatalf("post-delete sweep: %v", err)
	}
	if len(removed) != 1 || removed[0] != p.ID {
		t.Fatalf("post-delete sweep removed %v, want [%s]", removed, p.ID)
	}
	if _, err := os.Stat(p.LocalPath); !os.IsNotExist(err) {
		t.Errorf("swept project directory still exists: %v", err)
	}
}

// TestTeardownHook_SweepSkipsDirtyAutoProject pins the dirty-tree guard at
// the wiring level: an auto project whose tree holds user content survives
// even with zero referencing sessions.
func TestTeardownHook_SweepSkipsDirtyAutoProject(t *testing.T) {
	pm, root := newAutoWiringManager(t)
	p, err := pm.MintGitProject(context.Background(), filepath.Join(root, "dirty-ab12cd34"), "dirty-ab12cd34")
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if err := os.WriteFile(filepath.Join(p.LocalPath, "notes.md"), []byte("user wrote this"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := session.NewMemoryStore(slog.New(slog.DiscardHandler))
	components := &Components{SessionStore: store}
	removed, err := pm.SweepAutoProjects(context.Background(), components.autoProjectReferencer)
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if len(removed) != 0 {
		t.Fatalf("dirty auto project removed: %v", removed)
	}
	if _, err := os.Stat(p.LocalPath); err != nil {
		t.Errorf("dirty project directory vanished: %v", err)
	}
}

// TestAutoProjectReferencer_NilStoreSafe: a components without a session
// store references nothing (and never panics).
func TestAutoProjectReferencer_NilStoreSafe(t *testing.T) {
	components := &Components{}
	if components.autoProjectReferencer("whatever") {
		t.Error("nil store referencer reported a reference")
	}
}
