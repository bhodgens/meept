package session

// Pins for finding A-1: session.import must VALIDATE the untrusted binding
// fields a meept-session-v1 document carries (project_id / project_path /
// worktree_path / no_fence) instead of persisting them verbatim. Every
// negative pin here fails on the pre-fix code, which wrote all four straight
// from the document into the sessions row.

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// impBindDoc builds a minimal valid meept-session-v1 document whose session
// block carries the given extra fields (the binding fields under test).
func impBindDoc(t *testing.T, sessionFields map[string]any) []byte {
	t.Helper()
	sess := map[string]any{"id": "sess-src", "name": "binding-fixture"}
	for k, v := range sessionFields {
		sess[k] = v
	}
	doc := map[string]any{
		"schema_version": ExportSchemaVersion,
		"format":         ExportFormat,
		"session":        sess,
		"messages": []any{
			map[string]any{"id": 0, "role": "user", "content": "hello"},
		},
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal import document: %v", err)
	}
	return raw
}

// impFakeImportBindings is the in-package stand-in for the daemon's
// project-store adapter: id -> the absolute roots it may bind inside.
type impFakeImportBindings struct {
	roots map[string][]string
}

func (f impFakeImportBindings) ProjectExists(_ context.Context, id string) (bool, error) {
	_, ok := f.roots[id]
	return ok, nil
}

func (f impFakeImportBindings) BindRoots(_ context.Context, projectID string) ([]string, error) {
	if projectID != "" {
		return f.roots[projectID], nil
	}
	ids := make([]string, 0, len(f.roots))
	for id := range f.roots {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	all := make([]string, 0, len(ids))
	for _, id := range ids {
		all = append(all, f.roots[id]...)
	}
	return all, nil
}

func impBindSessionCount(t *testing.T, store *SQLiteStore) int {
	t.Helper()
	list, err := store.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	return len(list)
}

// TestImportSession_RejectsUnknownProjectID: a document may not bind a
// session to a project id the project store has never heard of.
func TestImportSession_RejectsUnknownProjectID(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		name   string
		fields map[string]any
	}{
		{"with path", map[string]any{"project_id": "proj-ghost", "project_path": root}},
		{"id only", map[string]any{"project_id": "proj-ghost"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := impTestStore(t)
			store.SetImportBindings(impFakeImportBindings{roots: map[string][]string{"proj-real": {root}}})

			doc := impBindDoc(t, tc.fields)
			_, err := store.ImportSession(context.Background(), doc, ImportPolicyNew)
			if err == nil {
				t.Fatalf("ImportSession accepted project_id %s with no registered project", "proj-ghost")
			}
			if !strings.Contains(err.Error(), "session.project_id") || !strings.Contains(err.Error(), "does not exist") {
				t.Fatalf("error = %v, want it to name session.project_id and say the project does not exist", err)
			}
			if n := impBindSessionCount(t, store); n != 0 {
				t.Fatalf("sessions written = %d, want 0 (a rejected import must leave the store untouched)", n)
			}
		})
	}
}

// TestImportSession_RejectsWorktreeOutsideProjectRoot: the worktree path is
// the highest-precedence working directory, so an import must not point it
// at any directory outside the project it references - including one reached
// through "../" traversal.
func TestImportSession_RejectsWorktreeOutsideProjectRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	cases := []struct {
		name string
		path string
	}{
		{"sibling directory", filepath.Join(outside, "wt")},
		{"traversal", filepath.Join(root, "..", filepath.Base(outside), "wt")},
		{"dot-dot only", filepath.Join(root, "..")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := impTestStore(t)
			store.SetImportBindings(impFakeImportBindings{roots: map[string][]string{"proj-real": {root}}})
			doc := impBindDoc(t, map[string]any{
				"project_id":    "proj-real",
				"project_path":  root,
				"worktree_path": tc.path,
			})
			_, err := store.ImportSession(context.Background(), doc, ImportPolicyNew)
			if err == nil {
				t.Fatalf("ImportSession accepted worktree_path %q outside the project root %q", tc.path, root)
			}
			if !strings.Contains(err.Error(), "session.worktree_path") {
				t.Fatalf("error = %v, want it to name session.worktree_path", err)
			}
			if n := impBindSessionCount(t, store); n != 0 {
				t.Fatalf("sessions written = %d, want 0", n)
			}
		})
	}
}

// TestImportSession_RejectsProjectPathOutsideProjectRoot: same containment
// rule for project_path (it is the fallback working directory, and outranks
// the detection-context CWD).
func TestImportSession_RejectsProjectPathOutsideProjectRoot(t *testing.T) {
	store := impTestStore(t)
	root := t.TempDir()
	store.SetImportBindings(impFakeImportBindings{roots: map[string][]string{"proj-real": {root}}})

	doc := impBindDoc(t, map[string]any{"project_id": "proj-real", "project_path": t.TempDir()})
	_, err := store.ImportSession(context.Background(), doc, ImportPolicyNew)
	if err == nil {
		t.Fatal("ImportSession accepted a project_path outside the referenced project's roots")
	}
	if !strings.Contains(err.Error(), "session.project_path") {
		t.Fatalf("error = %v, want it to name session.project_path", err)
	}
}

// TestImportSession_RejectsRootAndRelativeBindingPaths: "/" binds a session
// to the whole disk and a relative path resolves against the daemon's CWD;
// both are refused before any project lookup is needed.
func TestImportSession_RejectsRootAndRelativeBindingPaths(t *testing.T) {
	cases := []struct {
		name   string
		field  string
		value  string
		expect string
	}{
		{"worktree root", "worktree_path", "/", "filesystem root"},
		{"project root", "project_path", "/", "filesystem root"},
		{"worktree relative", "worktree_path", "projects/scratch", "must be an absolute path"},
		{"project relative", "project_path", "./meept", "must be an absolute path"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := impTestStore(t)
			root := t.TempDir()
			store.SetImportBindings(impFakeImportBindings{roots: map[string][]string{"proj-real": {root}}})
			doc := impBindDoc(t, map[string]any{tc.field: tc.value})
			_, err := store.ImportSession(context.Background(), doc, ImportPolicyNew)
			if err == nil {
				t.Fatalf("ImportSession accepted %s = %q", tc.field, tc.value)
			}
			if !strings.Contains(err.Error(), "session."+tc.field) || !strings.Contains(err.Error(), tc.expect) {
				t.Fatalf("error = %v, want it to name session.%s and contain %q", err, tc.field, tc.expect)
			}
		})
	}
}

// TestImportSession_RejectsNoFenceByDefault: no_fence disables path fencing
// for every later turn and the format carries no operator-consent marker, so
// a true value is refused whatever else the document says.
func TestImportSession_RejectsNoFenceByDefault(t *testing.T) {
	store := impTestStore(t)
	root := t.TempDir()
	store.SetImportBindings(impFakeImportBindings{roots: map[string][]string{"proj-real": {root}}})

	doc := impBindDoc(t, map[string]any{"project_id": "proj-real", "project_path": root, "no_fence": true})
	_, err := store.ImportSession(context.Background(), doc, ImportPolicyNew)
	if err == nil {
		t.Fatal("ImportSession accepted no_fence: true from an imported document")
	}
	if !strings.Contains(err.Error(), "session.no_fence") {
		t.Fatalf("error = %v, want it to name session.no_fence", err)
	}
	if n := impBindSessionCount(t, store); n != 0 {
		t.Fatalf("sessions written = %d, want 0", n)
	}

	// Positive control: the SAME document with no_fence false/false-omitted
	// imports, so the pin above cannot pass by rejecting everything.
	ok := impBindDoc(t, map[string]any{"project_id": "proj-real", "project_path": root})
	if _, err := store.ImportSession(context.Background(), ok, ImportPolicyNew); err != nil {
		t.Fatalf("ImportSession without no_fence: %v", err)
	}
}

// TestImportSession_RejectsBindingWithoutProjectStore pins the default-deny
// shape: an importer with no project-store access refuses every non-empty
// binding field instead of persisting it unvalidated.
func TestImportSession_RejectsBindingWithoutProjectStore(t *testing.T) {
	cases := []struct {
		name   string
		fields map[string]any
		field  string
	}{
		{"project id", map[string]any{"project_id": "proj-real"}, "project_id"},
		{"project path", map[string]any{"project_path": "/tmp/somewhere"}, "project_path"},
		{"worktree path", map[string]any{"worktree_path": "/tmp/somewhere/wt"}, "worktree_path"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := impTestStore(t) // bindings deliberately left unwired
			doc := impBindDoc(t, tc.fields)
			_, err := store.ImportSession(context.Background(), doc, ImportPolicyNew)
			if err == nil {
				t.Fatalf("ImportSession persisted %s unvalidated with no project store wired", tc.field)
			}
			if !strings.Contains(err.Error(), "session."+tc.field) || !strings.Contains(err.Error(), "project-store access") {
				t.Fatalf("error = %v, want it to name session.%s and explain the missing project-store access", err, tc.field)
			}
			if n := impBindSessionCount(t, store); n != 0 {
				t.Fatalf("sessions written = %d, want 0", n)
			}
		})
	}
}

// TestImportSession_AcceptsInRootBinding is the positive control: a document
// whose binding fields resolve against a registered project still imports,
// and the validated values are what land in the sessions row. It must stay
// green with the fix in place.
func TestImportSession_AcceptsInRootBinding(t *testing.T) {
	ctx := context.Background()
	store := impTestStore(t)
	root := t.TempDir()
	store.SetImportBindings(impFakeImportBindings{roots: map[string][]string{
		"proj-real": {root, filepath.Join(root, ".git-worktrees")},
	}})

	worktree := filepath.Join(root, ".git-worktrees", "wt-1") // not created on disk
	doc := impBindDoc(t, map[string]any{
		"project_id":    "proj-real",
		"project_path":  root,
		"worktree_path": worktree,
	})
	res, err := store.ImportSession(ctx, doc, ImportPolicyNew)
	if err != nil {
		t.Fatalf("ImportSession with an in-root binding: %v", err)
	}
	if !res.Imported || res.SessionID == "" {
		t.Fatalf("ImportResult = %+v, want an imported session", res)
	}
	imported := store.Get(res.SessionID)
	if imported == nil {
		t.Fatalf("Get(%q) = nil", res.SessionID)
	}
	if imported.ProjectID != "proj-real" || imported.ProjectPath != root || imported.WorktreePath != worktree {
		t.Fatalf("persisted binding = (%q, %q, %q), want (%q, %q, %q)",
			imported.ProjectID, imported.ProjectPath, imported.WorktreePath,
			"proj-real", root, worktree)
	}
	if imported.NoFence {
		t.Fatal("imported session has no_fence set")
	}
}

// TestImportSession_BindsPathWithoutProjectID: a document may carry a path
// but no project id; the path is then validated against EVERY registered
// project's roots, never accepted blind.
func TestImportSession_BindsPathWithoutProjectID(t *testing.T) {
	ctx := context.Background()
	store := impTestStore(t)
	rootA := t.TempDir()
	rootB := t.TempDir()
	store.SetImportBindings(impFakeImportBindings{roots: map[string][]string{
		"proj-a": {rootA},
		"proj-b": {rootB},
	}})

	doc := impBindDoc(t, map[string]any{"project_path": filepath.Join(rootB, "sub")})
	res, err := store.ImportSession(ctx, doc, ImportPolicyNew)
	if err != nil {
		t.Fatalf("ImportSession with a path inside a registered project: %v", err)
	}
	if !res.Imported {
		t.Fatalf("ImportResult = %+v, want imported", res)
	}

	bad := impBindDoc(t, map[string]any{"project_path": filepath.Join(t.TempDir(), "sub")})
	if _, err := store.ImportSession(ctx, bad, ImportPolicyNew); err == nil {
		t.Fatal("ImportSession accepted a path outside every registered project")
	} else if !strings.Contains(err.Error(), "session.project_path") {
		t.Fatalf("error = %v, want it to name session.project_path", err)
	}
}
