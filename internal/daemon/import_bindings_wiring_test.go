package daemon

// Pins for the session.import binding-validation wiring (finding A-1): the
// sessionImportBindings adapter is what lets a legitimate import resolve a
// document's project_id/project_path/worktree_path against the REAL project
// store, and wireSessionImportBindings is what arms it on the session store.

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/project"
	"github.com/bhodgens/meept/internal/session"
)

// newImportBindingsManager builds a project manager over a temp store with one
// locally registered project rooted at a temp dir.
func newImportBindingsManager(t *testing.T) (*project.ProjectManager, *project.Project, string) {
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
	return pm, p, root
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

	wireSessionImportBindings(store, pm)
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
