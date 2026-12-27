package rpc

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/project"
	"github.com/bhodgens/meept/internal/session"
)

// mustJSON marshals v or fails the test (marshal of fixed fixtures cannot
// fail at runtime; a panic in a test helper would skip cleanup).
func jsonParams(t testing.TB, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("jsonParams: %v", err)
	}
	return b
}

// registerLocalProject registers a local-directory project through the
// handler's own register path and returns its id. handleRegister returns
// *project.Project.
func registerLocalProject(t *testing.T, h *ProjectHandler, dir, name string) string {
	t.Helper()
	params, _ := json.Marshal(map[string]string{"name": name, "local_path": dir})
	reg, err := h.handleRegister(context.Background(), params)
	if err != nil {
		t.Fatalf("handleRegister %s: %v", name, err)
	}
	return reg.(*project.Project).ID
}

// mkDirUnderBaseDir creates dir under the handler's project manager base
// dir and returns its absolute path.
func mkDirUnderBaseDir(t *testing.T, h *ProjectHandler, name string) string {
	t.Helper()
	dir := filepath.Join(h.ProjectManagerForTest().Config().BaseDir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll %q: %v", dir, err)
	}
	return dir
}

// rebindTarget creates an empty target directory OUTSIDE base_dir (temp
// dir) for a rebind and returns its absolute path.
func rebindTarget(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll target: %v", err)
	}
	return dir
}

func TestHandleProjectRebind_RepointsStoreRow(t *testing.T) {
	h, pm := newTestProjectHandler(t)
	ctx := context.Background()

	// Wire the manager's session updater so the idle bound session
	// follows the rebind (production wires it at boot via
	// pm.SetSessionStore).
	pm.SetSessionStore(h.sessionStore)

	src := mkDirUnderBaseDir(t, h, "alpha")
	id := registerLocalProject(t, h, src, "alpha")

	// Idle bound session follows the rebind.
	sess, _ := h.sessionStore.Create("idle")
	if err := h.sessionStore.SetProject(sess.ID, id, src); err != nil {
		t.Fatalf("SetProject: %v", err)
	}

	target := rebindTarget(t, "elsewhere")
	reb, err := h.ProjectHandlerRebindForTest(ctx, jsonParams(t, map[string]string{"id": id, "path": target}))
	if err != nil {
		t.Fatalf("rebind: %v", err)
	}
	m := reb.(map[string]any)
	if m["local_path"] != target {
		t.Errorf("local_path = %v, want %q", m["local_path"], target)
	}

	// Store row moved; name = base(target).
	p, err := pm.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if p.LocalPath != target {
		t.Errorf("store LocalPath = %q, want %q", p.LocalPath, target)
	}
	if p.Name != filepath.Base(target) {
		t.Errorf("store Name = %q, want %q", p.Name, filepath.Base(target))
	}

	// The idle session followed to the new path.
	got := h.sessionStore.Get(sess.ID)
	if got == nil || got.ProjectPath != target {
		t.Errorf("session ProjectPath = %+v, want %q", got, target)
	}
}

func TestHandleProjectRebind_RefusesLiveWorkSessions(t *testing.T) {
	h, pm := newTestProjectHandler(t)
	ctx := context.Background()

	cases := []struct {
		name  string
		setup func(store session.Store, sessionID string)
	}{
		{
			name: "active worktree",
			setup: func(store session.Store, sessionID string) {
				_ = store.SetWorktree(sessionID, "wt-1", "/wt/path")
			},
		},
		{
			name: "foreground flag",
			setup: func(store session.Store, sessionID string) {
				if s := store.Get(sessionID); s != nil {
					s.Foreground = true
				}
			},
		},
		{
			name: "recent user message",
			setup: func(store session.Store, sessionID string) {
				_ = store.SetLastUserMessage(sessionID, time.Now())
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := mkDirUnderBaseDir(t, h, "live-"+tc.name)
			id := registerLocalProject(t, h, src, "live-"+tc.name)

			sess, _ := h.sessionStore.Create("live-session")
			if err := h.sessionStore.SetProject(sess.ID, id, src); err != nil {
				t.Fatalf("SetProject: %v", err)
			}
			// MemoryStore.ListFiltered hides message-less sessions (its
			// listing contract): give the session an assistant message so
			// the live-work predicate's List() sees it (SQLiteStore lists
			// every row, so production needs no such seeding).
			if err := h.sessionStore.SaveMessages(sess.ID, []session.Message{
				{Role: "assistant", Content: "seeded for listing", Timestamp: time.Now()},
			}); err != nil {
				t.Fatalf("SaveMessages: %v", err)
			}
			tc.setup(h.sessionStore, sess.ID)

			target := rebindTarget(t, "target-"+tc.name)
			_, err := h.ProjectHandlerRebindForTest(ctx, jsonParams(t, map[string]string{"id": id, "path": target}))
			if err == nil {
				t.Fatal("rebind with live work: want error, got nil")
			}

			// Store row untouched.
			p, gerr := pm.Get(ctx, id)
			if gerr != nil {
				t.Fatalf("Get: %v", gerr)
			}
			if p.LocalPath != src {
				t.Errorf("refused rebind moved the row: LocalPath = %q, want %q", p.LocalPath, src)
			}
		})
	}
}

func TestHandleProjectRebind_Validation(t *testing.T) {
	h, _ := newTestProjectHandler(t)
	ctx := context.Background()

	for _, tc := range []struct {
		name   string
		params map[string]string
	}{
		{"missing path", map[string]string{"id": "p1"}},
		{"missing id", map[string]string{"path": "/tmp"}},
		{"nonexistent path", map[string]string{"id": "p1", "path": "/definitely/not/here-12345"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := h.ProjectHandlerRebindForTest(ctx, jsonParams(t, tc.params)); err == nil {
				t.Errorf("%s: want error, got nil", tc.name)
			}
		})
	}

	// A FILE (not a directory) at the new path is refused.
	file := filepath.Join(t.TempDir(), "afile")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := h.ProjectHandlerRebindForTest(ctx, jsonParams(t, map[string]string{"id": "p1", "path": file})); err == nil {
		t.Error("file path: want error, got nil")
	}
}

func TestHandleProjectRebind_IdempotentSamePath(t *testing.T) {
	h, _ := newTestProjectHandler(t)
	ctx := context.Background()

	src := mkDirUnderBaseDir(t, h, "same")
	id := registerLocalProject(t, h, src, "same")

	if _, err := h.ProjectHandlerRebindForTest(ctx, jsonParams(t, map[string]string{"id": id, "path": src})); err != nil {
		t.Fatalf("idempotent rebind: %v", err)
	}
}

func TestHandleProjectRebind_RefusesPathBoundToOtherProject(t *testing.T) {
	h, _ := newTestProjectHandler(t)
	ctx := context.Background()

	pathA := mkDirUnderBaseDir(t, h, "pa")
	idA := registerLocalProject(t, h, pathA, "pa")
	pathB := mkDirUnderBaseDir(t, h, "pb")
	_ = registerLocalProject(t, h, pathB, "pb")
	_ = pathA

	if _, err := h.ProjectHandlerRebindForTest(ctx, jsonParams(t, map[string]string{"id": idA, "path": pathB})); err == nil {
		t.Error("rebind onto another project's path: want error, got nil")
	}
}

func TestHandleProjectMkdir_UnderBaseDir(t *testing.T) {
	h, pm := newTestProjectHandler(t)
	ctx := context.Background()

	// Relative name joins under base_dir.
	res, err := h.ProjectHandlerMkdirForTest(ctx, jsonParams(t, map[string]string{"path": "fresh/nested"}))
	if err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	want := filepath.Join(pm.Config().BaseDir, "fresh", "nested")
	if res.(map[string]any)["path"] != want {
		t.Errorf("path = %v, want %q", res.(map[string]any)["path"], want)
	}
	if info, serr := os.Stat(want); serr != nil || !info.IsDir() {
		t.Errorf("Stat %q: %v", want, serr)
	}

	// Absolute path inside base_dir works.
	abs := filepath.Join(pm.Config().BaseDir, "absdir")
	if _, err := h.ProjectHandlerMkdirForTest(ctx, jsonParams(t, map[string]string{"path": abs})); err != nil {
		t.Fatalf("mkdir abs: %v", err)
	}
	if info, serr := os.Stat(abs); serr != nil || !info.IsDir() {
		t.Errorf("Stat %q: %v", abs, serr)
	}

	// Idempotent: re-creating an existing directory is success.
	if _, err := h.ProjectHandlerMkdirForTest(ctx, jsonParams(t, map[string]string{"path": "fresh/nested"})); err != nil {
		t.Fatalf("idempotent mkdir: %v", err)
	}
}

// TestHandleProjectMkdir_TraversalRejectionTable pins the containment
// guard: every input here must be REFUSED, never created.
func TestHandleProjectMkdir_TraversalRejectionTable(t *testing.T) {
	h, pm := newTestProjectHandler(t)
	ctx := context.Background()

	outside := t.TempDir()
	cases := []struct {
		name string
		path string
	}{
		{"dotdot climb", "../escape"},
		{"dotdot deep", "a/../../escape"},
		{"absolute outside", outside},
		{"root", "/"},
		{"empty", ""},
		{"blank", "   "},
		{"trailing dotdot", "ok/.."},
		{"home escape", "~/outside-mkdir"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := h.ProjectHandlerMkdirForTest(ctx, jsonParams(t, map[string]string{"path": tc.path}))
			if err == nil {
				t.Errorf("path %q: want rejection, got created %v", tc.path, res)
			}
		})
	}

	// Nothing escaped into base_dir's parent.
	entries, _ := os.ReadDir(pm.Config().BaseDir)
	for _, e := range entries {
		if e.Name() == "escape" {
			t.Errorf("escape directory %q was created under base_dir", e.Name())
		}
	}
}
