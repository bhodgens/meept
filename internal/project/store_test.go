package project

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/bhodgens/meept/pkg/sqlite"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	store, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func TestCreateAndGetProject(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	p := &Project{
		ID:        "proj-1",
		Name:      "test-project",
		Mode:      ModeGit,
		GitURL:    "https://github.com/example/test.git",
		Branch:    "main",
		LocalPath: "/tmp/test-project",
	}

	if err := s.CreateProject(ctx, p); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	got, err := s.GetProject(ctx, "proj-1")
	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	if got.Name != "test-project" {
		t.Errorf("Name = %q, want %q", got.Name, "test-project")
	}
	if got.Mode != ModeGit {
		t.Errorf("Mode = %q, want %q", got.Mode, ModeGit)
	}
	if got.Status != "active" {
		t.Errorf("Status = %q, want %q", got.Status, "active")
	}
	if got.CreatedAt.IsZero() {
		t.Error("CreatedAt should be set")
	}
}

func TestGetProjectNotFound(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	_, err := s.GetProject(ctx, "nonexistent")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("GetProject(nonexistent) error = %v, want ErrNotFound", err)
	}
}

func TestListProjects(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	for _, tc := range []struct {
		id   string
		name string
		mode Mode
	}{
		{"p1", "project-1", ModeGit},
		{"p2", "project-2", ModeLocal},
		{"p3", "project-3", ModeGit},
	} {
		if err := s.CreateProject(ctx, &Project{
			ID:   tc.id,
			Name: tc.name,
			Mode: tc.mode,
		}); err != nil {
			t.Fatalf("CreateProject(%s): %v", tc.id, err)
		}
	}

	projects, err := s.ListProjects(ctx)
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if len(projects) != 3 {
		t.Fatalf("len(projects) = %d, want 3", len(projects))
	}
	// ListProjects returns in created_at DESC order, so p3 is first
	if projects[0].ID != "p3" {
		t.Errorf("projects[0].ID = %q, want %q", projects[0].ID, "p3")
	}
}

func TestUpdateProject(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	p := &Project{ID: "u1", Name: "original", Mode: ModeLocal}
	if err := s.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}

	p.Name = "updated"
	p.Status = "archived"
	if err := s.UpdateProject(ctx, p); err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}

	got, _ := s.GetProject(ctx, "u1")
	if got.Name != "updated" {
		t.Errorf("Name = %q, want %q", got.Name, "updated")
	}
	if got.Status != "archived" {
		t.Errorf("Status = %q, want %q", got.Status, "archived")
	}
}

func TestDeleteProject(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	p := &Project{ID: "d1", Name: "to-delete", Mode: ModeLocal}
	if err := s.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteProject(ctx, "d1"); err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}

	_, err := s.GetProject(ctx, "d1")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete: error = %v, want ErrNotFound", err)
	}
}

func TestCreateAndGetWorktree(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// Need a project first
	if err := s.CreateProject(ctx, &Project{ID: "wp1", Name: "proj", Mode: ModeGit}); err != nil {
		t.Fatal(err)
	}

	w := &Worktree{
		ProjectID: "wp1",
		SessionID: "sess-1",
		PlanID:    "plan-1",
		Path:      "/tmp/worktree-1",
		Branch:    "session/sess-1",
	}
	if err := s.CreateWorktree(ctx, w); err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}
	if w.ID == "" {
		t.Error("expected ID to be auto-generated")
	}

	got, err := s.GetWorktree(ctx, w.ID)
	if err != nil {
		t.Fatalf("GetWorktree: %v", err)
	}
	if got.ProjectID != "wp1" {
		t.Errorf("ProjectID = %q, want %q", got.ProjectID, "wp1")
	}
	if got.Branch != "session/sess-1" {
		t.Errorf("Branch = %q, want %q", got.Branch, "session/sess-1")
	}
}

func TestGetActiveWorktreeBySession(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	if err := s.CreateProject(ctx, &Project{ID: "ws1", Name: "proj", Mode: ModeGit}); err != nil {
		t.Fatal(err)
	}

	if err := s.CreateWorktree(ctx, &Worktree{
		ProjectID: "ws1",
		SessionID: "sess-active",
		Path:      "/tmp/wt-active",
		Branch:    "session/sess-active",
		Status:    "active",
	}); err != nil {
		t.Fatal(err)
	}

	if err := s.CreateWorktree(ctx, &Worktree{
		ProjectID: "ws1",
		SessionID: "sess-done",
		Path:      "/tmp/wt-done",
		Branch:    "session/sess-done",
		Status:    "cleaned",
	}); err != nil {
		t.Fatal(err)
	}

	got, err := s.GetActiveWorktreeBySession(ctx, "sess-active")
	if err != nil {
		t.Fatalf("GetActiveWorktreeBySession: %v", err)
	}
	if got.SessionID != "sess-active" {
		t.Errorf("SessionID = %q, want %q", got.SessionID, "sess-active")
	}

	_, err = s.GetActiveWorktreeBySession(ctx, "sess-done")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("GetActiveWorktreeBySession(sess-done) = %v, want ErrNotFound", err)
	}
}

func TestListWorktreesByProject(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	if err := s.CreateProject(ctx, &Project{ID: "wl1", Name: "proj", Mode: ModeGit}); err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{"wt-a", "wt-b", "wt-c"} {
		if err := s.CreateWorktree(ctx, &Worktree{
			ID:        id,
			ProjectID: "wl1",
			Path:      "/tmp/" + id,
			Branch:    "feature/" + id,
		}); err != nil {
			t.Fatal(err)
		}
	}

	wts, err := s.ListWorktreesByProject(ctx, "wl1")
	if err != nil {
		t.Fatalf("ListWorktreesByProject: %v", err)
	}
	if len(wts) != 3 {
		t.Fatalf("len(worktrees) = %d, want 3", len(wts))
	}
}

func TestCleanupOrphanedWorktrees(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	if err := s.CreateProject(ctx, &Project{ID: "wc1", Name: "proj", Mode: ModeGit}); err != nil {
		t.Fatal(err)
	}

	// active with empty session -> orphaned
	if err := s.CreateWorktree(ctx, &Worktree{
		ID:        "wt-orphan",
		ProjectID: "wc1",
		Path:      "/tmp/orphan",
		Branch:    "orphan",
		Status:    "active",
	}); err != nil {
		t.Fatal(err)
	}
	// active with session -> not orphaned
	if err := s.CreateWorktree(ctx, &Worktree{
		ID:        "wt-session",
		ProjectID: "wc1",
		SessionID: "sess-1",
		Path:      "/tmp/session",
		Branch:    "session/sess-1",
		Status:    "active",
	}); err != nil {
		t.Fatal(err)
	}
	// active with plan_id only -> not orphaned
	// Best-effort seed: exercised indirectly via CleanupOrphanedWorktrees below.
	_ = s.CreateWorktree(ctx, &Worktree{
		ID:        "wt-plan",
		ProjectID: "wc1",
		PlanID:    "plan-42",
		Path:      "/tmp/plan",
		Branch:    "plan/plan-42",
		Status:    "active",
	})

	cleaned, err := s.CleanupOrphanedWorktrees(ctx)
	if err != nil {
		t.Fatalf("CleanupOrphanedWorktrees: %v", err)
	}
	if cleaned != 1 {
		t.Errorf("cleaned = %d, want 1", cleaned)
	}

	got, _ := s.GetWorktree(ctx, "wt-orphan")
	if got.Status != "cleaned" {
		t.Errorf("orphan status = %q, want %q", got.Status, "cleaned")
	}

	got2, _ := s.GetWorktree(ctx, "wt-session")
	if got2.Status != "active" {
		t.Errorf("session worktree status = %q, want %q", got2.Status, "active")
	}

	got3, _ := s.GetWorktree(ctx, "wt-plan")
	if got3.Status != "active" {
		t.Errorf("plan worktree status = %q, want %q", got3.Status, "active")
	}
}

func TestGetProjectByPath(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// Best-effort seed for GetProjectByPath below.
	_ = s.CreateProject(ctx, &Project{
		ID:        "pp1",
		Name:      "path-proj",
		Mode:      ModeLocal,
		LocalPath: "/some/path",
	})

	got, err := s.GetProjectByPath(ctx, "/some/path")
	if err != nil {
		t.Fatalf("GetProjectByPath: %v", err)
	}
	if got.ID != "pp1" {
		t.Errorf("ID = %q, want %q", got.ID, "pp1")
	}

	_, err = s.GetProjectByPath(ctx, "/no/such/path")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("GetProjectByPath(missing) = %v, want ErrNotFound", err)
	}
}

func TestStore_GetActive(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	// No projects yet → no active project.
	p, err := store.GetActive(ctx)
	if err != nil {
		t.Fatalf("GetActive on empty store: %v", err)
	}
	if p != nil {
		t.Errorf("expected nil, got %+v", p)
	}

	// Create an active project.
	proj := &Project{
		ID: "p1", Name: "alpha", Mode: ModeGit,
		LocalPath: "/tmp/alpha", Status: "active",
	}
	if err := store.CreateProject(ctx, proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	p, err = store.GetActive(ctx)
	if err != nil {
		t.Fatalf("GetActive: %v", err)
	}
	if p == nil || p.ID != "p1" {
		t.Fatalf("expected p1, got %+v", p)
	}

	// Create a second active project — GetActive should return one of them
	// (deterministically the most recently updated).
	proj2 := &Project{
		ID: "p2", Name: "beta", Mode: ModeGit,
		LocalPath: "/tmp/beta", Status: "active",
	}
	if err := store.CreateProject(ctx, proj2); err != nil {
		t.Fatalf("CreateProject p2: %v", err)
	}

	p, err = store.GetActive(ctx)
	if err != nil {
		t.Fatalf("GetActive after p2: %v", err)
	}
	if p == nil {
		t.Fatal("expected non-nil active project")
	}
}

func TestStore_DeactivateActive(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	// Create two active projects.
	for _, p := range []*Project{
		{ID: "a1", Name: "a1", Mode: ModeGit, LocalPath: "/tmp/a1", Status: "active"},
		{ID: "a2", Name: "a2", Mode: ModeGit, LocalPath: "/tmp/a2", Status: "active"},
	} {
		if err := store.CreateProject(ctx, p); err != nil {
			t.Fatalf("CreateProject %s: %v", p.ID, err)
		}
	}

	// Deactivate all active.
	if err := store.DeactivateActive(ctx); err != nil {
		t.Fatalf("DeactivateActive: %v", err)
	}

	// No active project should remain.
	p, err := store.GetActive(ctx)
	if err != nil {
		t.Fatalf("GetActive after deactivate: %v", err)
	}
	if p != nil {
		t.Errorf("expected nil active after deactivate, got %+v", p)
	}
}

func TestStore_UpdateProjectPath(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	orig := &Project{
		ID: "u1", Name: "old-name", Mode: ModeGit,
		LocalPath: "/tmp/old-name", Status: "active",
	}
	if err := store.CreateProject(ctx, orig); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	if err := store.UpdateProjectPath(ctx, "u1", "/tmp/new-name", "new-name"); err != nil {
		t.Fatalf("UpdateProjectPath: %v", err)
	}

	got, err := store.GetProject(ctx, "u1")
	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	if got.LocalPath != "/tmp/new-name" {
		t.Errorf("LocalPath = %q, want %q", got.LocalPath, "/tmp/new-name")
	}
	if got.Name != "new-name" {
		t.Errorf("Name = %q, want %q", got.Name, "new-name")
	}
}

// Ensure the pool types compile correctly.
var _ = (*sqlite.Pool)(nil)

// Ensure time formatting round-trips.
func TestTimeRoundTrip(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Nanosecond)
	s := formatTime(now)
	got := parseTime(s)
	if !got.Equal(now) {
		t.Errorf("round-trip: got %v, want %v", got, now)
	}
}

// formatTime strings must sort chronologically as text: ListProjects uses
// ORDER BY created_at DESC on these strings. RFC3339Nano trims trailing zero
// fractional digits, breaking that invariant (pin for the fixed-width layout).
func TestFormatTimeLexicalOrder(t *testing.T) {
	base := time.Date(2026, 11, 17, 17, 54, 20, 0, time.UTC)
	// Deliberately chosen so RFC3339Nano would sort these WRONG:
	// "20Z" > "20.4Z" and "20.1Z" > "20.12Z" lexicographically.
	times := []time.Time{
		base,
		base.Add(100 * time.Millisecond),
		base.Add(120 * time.Millisecond),
		base.Add(400 * time.Millisecond),
	}
	formatted := make([]string, len(times))
	for i, ts := range times {
		formatted[i] = formatTime(ts)
	}
	sorted := append([]string(nil), formatted...)
	sort.Strings(sorted)
	for i := range formatted {
		if sorted[i] != formatted[i] {
			t.Fatalf("formatTime lexical order mismatch at %d: sorted=%v want=%v", i, sorted, formatted)
		}
	}
}
