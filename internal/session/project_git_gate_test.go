package session

// Branch 02 test gate (00T-project-git-tests.md): C-B2 session git context
// and cross-DB project-ref cleanup.
//
// RED intent: DetectionContext.GitRepoRoot / GitBranch and
// (*SQLiteStore).ClearProjectRef are planned symbols that do not exist yet
// (ClearProjectRef lands in the NEW file store_project_git.go). These tests
// fail RED on compile until leaf 02 lands; the assertions encode the exact
// C-B2 shape.
//
// Features covered: F3c (detection_context git fields), F3d (project-ref
// cleanup).
//
// Create-path population of the git fields from a resolved project is a
// services-level concern (SessionService.CreateSession); those tests live in
// internal/services/project_git_gate_test.go.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// TestGateGitCtxDetectionContextJSON pins the C-B2 JSON shape: the new
// git_repo_root / git_branch keys are omitempty and survive a store
// roundtrip inside the EXISTING detection_context column (no schema change).
func TestGateGitCtxDetectionContextJSON(t *testing.T) {
	dc := DetectionContext{
		CWD:         "/tmp/repo/sub",
		GitRepoRoot: "/tmp/repo",
		GitBranch:   "main",
	}
	b, err := json.Marshal(dc)
	if err != nil {
		t.Fatalf("json.Marshal(DetectionContext): %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if m["git_repo_root"] != "/tmp/repo" {
		t.Errorf("json git_repo_root = %v, want /tmp/repo (keys: %v)", m["git_repo_root"], m)
	}
	if m["git_branch"] != "main" {
		t.Errorf("json git_branch = %v, want main (keys: %v)", m["git_branch"], m)
	}

	// omitempty: a DetectionContext with no git identity emits neither key.
	b2, err := json.Marshal(DetectionContext{CWD: "/tmp/x"})
	if err != nil {
		t.Fatalf("json.Marshal(empty git fields): %v", err)
	}
	if strings.Contains(string(b2), "git_repo_root") || strings.Contains(string(b2), "git_branch") {
		t.Errorf("empty git fields emitted: %s", b2)
	}

	// Roundtrip through the sessions table.
	store := newTestStore(t)
	defer store.Close()
	ctx := context.Background()

	sess, err := store.CreateSession(ctx, CreateParams{
		ID:               "session-gategitctx01",
		Name:             "gate-git-ctx",
		Origin:           OriginCLI,
		ProjectID:        "proj-gate",
		ProjectPath:      "/tmp/repo",
		DetectionContext: dc,
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if sess.DetectionContext == nil {
		t.Fatal("returned DetectionContext is nil")
	}
	if sess.DetectionContext.GitRepoRoot != "/tmp/repo" || sess.DetectionContext.GitBranch != "main" {
		t.Errorf("returned DetectionContext = %+v, want GitRepoRoot=/tmp/repo GitBranch=main", *sess.DetectionContext)
	}

	got := store.Get(sess.ID)
	if got == nil {
		t.Fatalf("Get(%s) = nil", sess.ID)
	}
	if got.DetectionContext == nil {
		t.Fatal("reloaded DetectionContext is nil")
	}
	if got.DetectionContext.GitRepoRoot != "/tmp/repo" {
		t.Errorf("reloaded GitRepoRoot = %q, want /tmp/repo", got.DetectionContext.GitRepoRoot)
	}
	if got.DetectionContext.GitBranch != "main" {
		t.Errorf("reloaded GitBranch = %q, want main", got.DetectionContext.GitBranch)
	}
	if got.DetectionContext.CWD != "/tmp/repo/sub" {
		t.Errorf("reloaded CWD = %q, want /tmp/repo/sub (pre-existing field lost)", got.DetectionContext.CWD)
	}

	// Raw column uses the exact JSON keys (no sessions schema change).
	var raw string
	if err := store.db.QueryRow(`SELECT detection_context FROM sessions WHERE id = ?`, sess.ID).Scan(&raw); err != nil {
		t.Fatalf("query detection_context: %v", err)
	}
	if !strings.Contains(raw, `"git_repo_root":"/tmp/repo"`) {
		t.Errorf("detection_context JSON missing git_repo_root key: %s", raw)
	}
	if !strings.Contains(raw, `"git_branch":"main"`) {
		t.Errorf("detection_context JSON missing git_branch key: %s", raw)
	}
}

// TestGateClearProjectRefClearsSessions pins C-B2 ClearProjectRef: sessions
// bound to the deleted project have project_id and project_path cleared,
// other sessions are untouched, git detection fields survive, and a
// zero-row call is a nil error.
func TestGateClearProjectRefClearsSessions(t *testing.T) {
	store := newTestStore(t)
	defer store.Close()
	ctx := context.Background()

	for _, id := range []string{"session-gateclear01", "session-gateclear02"} {
		if _, err := store.CreateSession(ctx, CreateParams{
			ID:               id,
			Name:             "gate-clear",
			Origin:           OriginCLI,
			ProjectID:        "proj-gate",
			ProjectPath:      "/tmp/gate",
			DetectionContext: DetectionContext{CWD: "/tmp/gate", GitRepoRoot: "/tmp/gate", GitBranch: "main"},
		}); err != nil {
			t.Fatalf("CreateSession(%s): %v", id, err)
		}
	}
	if _, err := store.CreateSession(ctx, CreateParams{
		ID:               "session-gateclear03",
		Name:             "gate-other",
		Origin:           OriginCLI,
		ProjectID:        "proj-other",
		ProjectPath:      "/tmp/other",
		DetectionContext: DetectionContext{CWD: "/tmp/other"},
	}); err != nil {
		t.Fatalf("CreateSession(other project): %v", err)
	}
	if _, err := store.CreateSession(ctx, CreateParams{
		ID:     "session-gateclear04",
		Name:   "gate-unbound",
		Origin: OriginCLI,
	}); err != nil {
		t.Fatalf("CreateSession(unbound): %v", err)
	}

	n, err := store.ClearProjectRef(ctx, "proj-gate")
	if err != nil {
		t.Fatalf("ClearProjectRef(proj-gate): %v", err)
	}
	if n != 2 {
		t.Errorf("ClearProjectRef rows = %d, want 2", n)
	}

	for _, id := range []string{"session-gateclear01", "session-gateclear02"} {
		got := store.Get(id)
		if got == nil {
			t.Fatalf("Get(%s) = nil after clear", id)
		}
		if got.ProjectID != "" {
			t.Errorf("%s project_id = %q, want empty", id, got.ProjectID)
		}
		if got.ProjectPath != "" {
			t.Errorf("%s project_path = %q, want empty", id, got.ProjectPath)
		}
		if got.DetectionContext == nil {
			t.Fatalf("%s detection_context dropped by ClearProjectRef", id)
		}
		if got.DetectionContext.GitRepoRoot != "/tmp/gate" || got.DetectionContext.GitBranch != "main" {
			t.Errorf("%s git detection fields changed: %+v", id, *got.DetectionContext)
		}
	}

	// Sessions bound to another project (or none) are untouched.
	other := store.Get("session-gateclear03")
	if other == nil {
		t.Fatal("Get(session-gateclear03) = nil")
	}
	if other.ProjectID != "proj-other" || other.ProjectPath != "/tmp/other" {
		t.Errorf("other-project session = (%q,%q), want (proj-other,/tmp/other)", other.ProjectID, other.ProjectPath)
	}

	// Zero-row call (project already cleared) is a nil error.
	if n2, err := store.ClearProjectRef(ctx, "proj-gate"); err != nil || n2 != 0 {
		t.Errorf("second ClearProjectRef = (%d, %v), want (0, nil)", n2, err)
	}
	// Unknown project id is also a nil error, zero rows.
	if n3, err := store.ClearProjectRef(ctx, "proj-does-not-exist"); err != nil || n3 != 0 {
		t.Errorf("ClearProjectRef(unknown) = (%d, %v), want (0, nil)", n3, err)
	}
}
