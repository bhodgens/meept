package daemon

// Pins for the session.import binding-validation wiring (finding A-1): the
// sessionImportBindings adapter is what lets a legitimate import resolve a
// document's project_id/project_path/worktree_path against the REAL project
// store, and wireSessionImportBindings is what arms it on the session store.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	authpkg "github.com/bhodgens/meept/internal/auth"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/project"
	"github.com/bhodgens/meept/internal/session"
)

// newImportBindingsManager builds a project manager over a temp store with one
// locally registered project rooted at a temp dir.
func newImportBindingsManager(t *testing.T) (*project.ProjectManager, *project.Project, string) {
	t.Helper()
	pm, _, p, root := newImportBindingsWorld(t)
	return pm, p, root
}

// newImportBindingsWorld is newImportBindingsManager plus the underlying
// project store, so a test can plant worktree rows the manager reads back.
func newImportBindingsWorld(t *testing.T) (*project.ProjectManager, *project.Store, *project.Project, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := project.NewStore(filepath.Join(dir, "projects.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("project store: %v", err)
	}
	t.Cleanup(func() {
		if cerr := store.Close(); cerr != nil {
			t.Errorf("close project store: %v", cerr)
		}
	})
	pm := project.NewProjectManager(store, nil, config.ProjectsConfig{
		BaseDir:       filepath.Join(dir, "projects"),
		DefaultBranch: "main",
	}, slog.New(slog.DiscardHandler))
	root := t.TempDir()
	p, err := pm.RegisterLocal(context.Background(), "proj-real", "real", root)
	if err != nil {
		t.Fatalf("RegisterLocal: %v", err)
	}
	return pm, store, p, root
}

// TestSessionImportBindings_ExistenceAndRoots: the adapter resolves a real
// project id and reports the roots its sessions may bind inside.
func TestSessionImportBindings_ExistenceAndRoots(t *testing.T) {
	pm, p, root := newImportBindingsManager(t)
	ctx := context.Background()
	bindings := sessionImportBindings{pm: pm}

	if ok, err := bindings.ProjectExists(ctx, p.ID); err != nil || !ok {
		t.Fatalf("ProjectExists(%q) = (%v, %v), want (true, nil)", p.ID, ok, err)
	}
	if ok, err := bindings.ProjectExists(ctx, "proj-ghost"); err != nil || ok {
		t.Fatalf("ProjectExists(proj-ghost) = (%v, %v), want (false, nil)", ok, err)
	}

	roots, err := bindings.BindRoots(ctx, p.ID)
	if err != nil {
		t.Fatalf("BindRoots: %v", err)
	}
	if !containsPath(roots, root) {
		t.Errorf("BindRoots(%q) = %v, want it to include the project root %q", p.ID, roots, root)
	}
	if !containsPath(roots, filepath.Join(root, ".git-worktrees")) {
		t.Errorf("BindRoots(%q) = %v, want it to include the in-project worktrees dir", p.ID, roots)
	}

	// No project id: every registered project's roots are offered.
	all, err := bindings.BindRoots(ctx, "")
	if err != nil {
		t.Fatalf("BindRoots(all): %v", err)
	}
	if !containsPath(all, root) {
		t.Errorf("BindRoots(\"\") = %v, want it to include %q", all, root)
	}

	// hygiene.worktree_root shape: <root>/<projectID> must be bindable.
	wtRoot := filepath.Join(t.TempDir(), "worktrees")
	pm.SetWorktreeRoot(wtRoot)
	withWT, err := bindings.BindRoots(ctx, p.ID)
	if err != nil {
		t.Fatalf("BindRoots after SetWorktreeRoot: %v", err)
	}
	if !containsPath(withWT, filepath.Join(wtRoot, p.ID)) {
		t.Errorf("BindRoots = %v, want it to include the configured worktree dir %q", withWT, filepath.Join(wtRoot, p.ID))
	}
}

// TestWireSessionImportBindings_ArmsImportValidation: through the REAL wiring
// function, an imported document may bind inside the registered project and
// nothing else.
func TestWireSessionImportBindings_ArmsImportValidation(t *testing.T) {
	ctx := context.Background()
	pm, p, root := newImportBindingsManager(t)

	store, err := session.NewSQLiteStore(filepath.Join(t.TempDir(), "sessions.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewSQLiteStore: %v", err)
	}
	t.Cleanup(func() {
		if cerr := store.Close(); cerr != nil {
			t.Errorf("close session store: %v", cerr)
		}
	})

	doc := func(fields map[string]any) []byte {
		sess := map[string]any{"id": "sess-src", "name": "wired-import"}
		for k, v := range fields {
			sess[k] = v
		}
		raw, mErr := json.Marshal(map[string]any{
			"schema_version": session.ExportSchemaVersion,
			"format":         session.ExportFormat,
			"session":        sess,
			"messages":       []any{map[string]any{"id": 0, "role": "user", "content": "hi"}},
		})
		if mErr != nil {
			t.Fatalf("marshal document: %v", mErr)
		}
		return raw
	}

	legit := doc(map[string]any{
		"project_id":    p.ID,
		"project_path":  root,
		"worktree_path": filepath.Join(root, ".git-worktrees", "wt-1"),
	})

	// Unwired first: evidence that wiring is what makes the import possible.
	if _, uerr := store.ImportSession(ctx, legit, session.ImportPolicyNew); uerr == nil {
		t.Fatal("unwired store accepted a bound import document")
	}

	wireSessionImportBindings(store, pm, nil, nil, nil)
	res, err := store.ImportSession(ctx, legit, session.ImportPolicyNew)
	if err != nil {
		t.Fatalf("wired ImportSession with an in-root binding: %v", err)
	}
	if !res.Imported {
		t.Fatalf("ImportResult = %+v, want imported", res)
	}

	outside := doc(map[string]any{
		"project_id":    p.ID,
		"project_path":  root,
		"worktree_path": filepath.Join(t.TempDir(), "wt-1"),
	})
	if _, err := store.ImportSession(ctx, outside, session.ImportPolicyNew); err == nil {
		t.Fatal("wired store accepted a worktree_path outside the project root")
	}
}

// containsPath reports whether paths holds want after cleaning.
func containsPath(paths []string, want string) bool {
	for _, p := range paths {
		if filepath.Clean(p) == filepath.Clean(want) {
			return true
		}
	}
	return false
}

// seedGoal creates an employee stub row (the employee_goals FK points at
// bot_definitions) and then a goal row, so the goal store can resolve it.
func seedGoal(t *testing.T, gs *employee.GoalStore, goalID, employeeID string) {
	t.Helper()
	const stamp = "2026-01-01T00:00:00Z"
	if _, err := gs.DB().Exec(
		`INSERT INTO bot_definitions (id, data, created_at, updated_at) VALUES (?, '{}', ?, ?)`,
		employeeID, stamp, stamp,
	); err != nil {
		t.Fatalf("seed bot_definitions %q: %v", employeeID, err)
	}
	if err := gs.Create(context.Background(), &employee.Goal{ID: goalID, EmployeeID: employeeID, Title: "t", Mandate: "m"}); err != nil {
		t.Fatalf("goal Create: %v", err)
	}
}

// TestSessionImportBindings_IdentityResolution: the adapter resolves
// worktree_id against the REAL project store (project-scoped), owner_id
// against the REAL auth users store, and goal_id/employee_id against the
// REAL employee framework stores. A missing backing store reports
// ErrImportBindingsUnavailable (default deny), never a silent false.
func TestSessionImportBindings_IdentityResolution(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.DiscardHandler)
	pm, pstore, p, _ := newImportBindingsWorld(t)

	other, err := pm.RegisterLocal(ctx, "proj-other", "other", t.TempDir())
	if err != nil {
		t.Fatalf("RegisterLocal(other): %v", err)
	}
	if err := pstore.CreateWorktree(ctx, &project.Worktree{
		ID: "wt-real", ProjectID: p.ID, Path: filepath.Join(t.TempDir(), "wt-real"), Branch: "session/x",
	}); err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}

	pmBindings := sessionImportBindings{pm: pm}
	if ok, err := pmBindings.WorktreeExists(ctx, p.ID, "wt-real"); err != nil || !ok {
		t.Fatalf("WorktreeExists(own project) = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := pmBindings.WorktreeExists(ctx, other.ID, "wt-real"); err != nil || ok {
		t.Fatalf("WorktreeExists(other project) = (%v, %v), want (false, nil)", ok, err)
	}
	if ok, err := pmBindings.WorktreeExists(ctx, p.ID, "wt-ghost"); err != nil || ok {
		t.Fatalf("WorktreeExists(ghost) = (%v, %v), want (false, nil)", ok, err)
	}
	if _, err := (sessionImportBindings{}).WorktreeExists(ctx, p.ID, "wt-real"); !errors.Is(err, session.ErrImportBindingsUnavailable) {
		t.Fatalf("WorktreeExists with no project store err = %v, want ErrImportBindingsUnavailable", err)
	}

	users, err := authpkg.NewStore(filepath.Join(t.TempDir(), "users.json5"))
	if err != nil {
		t.Fatalf("auth.NewStore: %v", err)
	}
	u, err := users.AddUser("alice")
	if err != nil {
		t.Fatalf("AddUser: %v", err)
	}
	userBindings := sessionImportBindings{users: users}
	if ok, err := userBindings.OwnerExists(ctx, u.ID); err != nil || !ok {
		t.Fatalf("OwnerExists(known) = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := userBindings.OwnerExists(ctx, "owner-ghost"); err != nil || ok {
		t.Fatalf("OwnerExists(ghost) = (%v, %v), want (false, nil)", ok, err)
	}
	if _, err := (sessionImportBindings{}).OwnerExists(ctx, u.ID); !errors.Is(err, session.ErrImportBindingsUnavailable) {
		t.Fatalf("OwnerExists with no user store err = %v, want ErrImportBindingsUnavailable", err)
	}

	goals, err := employee.NewGoalStore(filepath.Join(t.TempDir(), "goals.db"), logger)
	if err != nil {
		t.Fatalf("NewGoalStore: %v", err)
	}
	t.Cleanup(func() {
		if cerr := goals.Close(); cerr != nil {
			t.Errorf("close goal store: %v", cerr)
		}
	})
	seedGoal(t, goals, "goal-real", "emp-real")
	goalBindings := sessionImportBindings{goals: goals}
	if ok, err := goalBindings.GoalExists(ctx, "goal-real"); err != nil || !ok {
		t.Fatalf("GoalExists(known) = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := goalBindings.GoalExists(ctx, "goal-ghost"); err != nil || ok {
		t.Fatalf("GoalExists(ghost) = (%v, %v), want (false, nil)", ok, err)
	}
	if _, err := (sessionImportBindings{}).GoalExists(ctx, "goal-real"); !errors.Is(err, session.ErrImportBindingsUnavailable) {
		t.Fatalf("GoalExists with no goal store err = %v, want ErrImportBindingsUnavailable", err)
	}

	// employee.NewManager(nil) has no bot backend, so every id is unknown
	// (documented contract: (nil, nil) = not found).
	mgrs := sessionImportBindings{employees: employee.NewManager(nil)}
	if ok, err := mgrs.EmployeeExists(ctx, "emp-ghost"); err != nil || ok {
		t.Fatalf("EmployeeExists(ghost) = (%v, %v), want (false, nil)", ok, err)
	}
	if _, err := (sessionImportBindings{}).EmployeeExists(ctx, "emp-real"); !errors.Is(err, session.ErrImportBindingsUnavailable) {
		t.Fatalf("EmployeeExists with no manager err = %v, want ErrImportBindingsUnavailable", err)
	}
}

// TestWireSessionImportBindings_ValidatesIdentityFields: through the REAL
// wiring function, the identity fields of an imported document are validated
// against the real stores, and the same document with a valid identity
// imports and persists those values.
func TestWireSessionImportBindings_ValidatesIdentityFields(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.DiscardHandler)
	pm, pstore, p, root := newImportBindingsWorld(t)
	if err := pstore.CreateWorktree(ctx, &project.Worktree{
		ID: "wt-real", ProjectID: p.ID, Path: filepath.Join(root, ".git-worktrees", "wt-real"),
	}); err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}
	users, err := authpkg.NewStore(filepath.Join(t.TempDir(), "users.json5"))
	if err != nil {
		t.Fatalf("auth.NewStore: %v", err)
	}
	u, err := users.AddUser("alice")
	if err != nil {
		t.Fatalf("AddUser: %v", err)
	}
	goals, err := employee.NewGoalStore(filepath.Join(t.TempDir(), "goals.db"), logger)
	if err != nil {
		t.Fatalf("NewGoalStore: %v", err)
	}
	t.Cleanup(func() {
		if cerr := goals.Close(); cerr != nil {
			t.Errorf("close goal store: %v", cerr)
		}
	})
	seedGoal(t, goals, "goal-real", "emp-real")

	store, err := session.NewSQLiteStore(filepath.Join(t.TempDir(), "sessions.db"), logger)
	if err != nil {
		t.Fatalf("NewSQLiteStore: %v", err)
	}
	t.Cleanup(func() {
		if cerr := store.Close(); cerr != nil {
			t.Errorf("close session store: %v", cerr)
		}
	})
	wireSessionImportBindings(store, pm, users, nil, goals)

	doc := func(fields map[string]any) []byte {
		sess := map[string]any{"id": "sess-src", "name": "wired-identity"}
		for k, v := range fields {
			sess[k] = v
		}
		raw, mErr := json.Marshal(map[string]any{
			"schema_version": session.ExportSchemaVersion,
			"format":         session.ExportFormat,
			"session":        sess,
			"messages":       []any{map[string]any{"id": 0, "role": "user", "content": "hi"}},
		})
		if mErr != nil {
			t.Fatalf("marshal document: %v", mErr)
		}
		return raw
	}
	base := map[string]any{
		"project_id":  p.ID,
		"worktree_id": "wt-real",
		"owner_id":    u.ID,
		"goal_id":     "goal-real",
	}

	legit := doc(base)
	res, err := store.ImportSession(ctx, legit, session.ImportPolicyNew)
	if err != nil {
		t.Fatalf("wired ImportSession with valid identity bindings: %v", err)
	}
	imported := store.Get(res.SessionID)
	if imported == nil {
		t.Fatalf("Get(%q) = nil", res.SessionID)
	}
	if imported.WorktreeID != "wt-real" || imported.OwnerID != u.ID || imported.GoalID != "goal-real" {
		t.Fatalf("persisted identity binding = (%q, %q, %q), want (wt-real, %s, goal-real)",
			imported.WorktreeID, imported.OwnerID, imported.GoalID, u.ID)
	}

	for _, tc := range []struct {
		name  string
		field string
		value string
		why   string
	}{
		{"unknown worktree", "worktree_id", "wt-ghost", "no worktree"},
		{"unknown owner", "owner_id", "owner-ghost", "not a known user"},
		{"unknown goal", "goal_id", "goal-ghost", "not a known goal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fields := map[string]any{}
			for k, v := range base {
				fields[k] = v
			}
			fields[tc.field] = tc.value
			_, ierr := store.ImportSession(ctx, doc(fields), session.ImportPolicyNew)
			if ierr == nil {
				t.Fatalf("wired ImportSession accepted unknown %s %q", tc.field, tc.value)
			}
			if !strings.Contains(ierr.Error(), "session."+tc.field) || !strings.Contains(ierr.Error(), tc.why) {
				t.Fatalf("error = %v, want it to name session.%s and contain %q", ierr, tc.field, tc.why)
			}
		})
	}
}
