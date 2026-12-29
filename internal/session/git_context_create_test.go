package session

// Focused coverage for the C-B2 session git-context create path on the RPC
// handler (handleCreate) and the DetectionContext.isZero git fields.

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/pkg/models"
)

func gitCtxRequireGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available in PATH")
	}
}

func gitCtxRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// gitCtxNewRepo initialises a committed repo on branch "main" and returns
// its root plus a nested subdirectory.
func gitCtxNewRepo(t *testing.T) (repo, sub string) {
	t.Helper()
	gitCtxRequireGit(t)
	repo = filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	gitCtxRun(t, repo, "init", "-q")
	gitCtxRun(t, repo, "symbolic-ref", "HEAD", "refs/heads/main")
	gitCtxRun(t, repo, "config", "user.email", "gitctx@test.local")
	gitCtxRun(t, repo, "config", "user.name", "GitCtx Test")
	gitCtxRun(t, repo, "config", "commit.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("gitctx\n"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	gitCtxRun(t, repo, "add", ".")
	gitCtxRun(t, repo, "commit", "-q", "-m", "initial")
	sub = filepath.Join(repo, "sub", "inner")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	return repo, sub
}

func gitCtxSamePath(a, b string) bool {
	ra, erra := filepath.EvalSymlinks(a)
	if erra != nil {
		ra = a
	}
	rb, errb := filepath.EvalSymlinks(b)
	if errb != nil {
		rb = b
	}
	return filepath.Clean(ra) == filepath.Clean(rb)
}

func gitCtxCreatePayload(t *testing.T, fields map[string]any) *models.BusMessage {
	t.Helper()
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("json.Marshal(create payload): %v", err)
	}
	return &models.BusMessage{Payload: raw}
}

// TestHandlerCreate_GitContextUnboundLiveProbe: the RPC create path with no
// resolver still probes git live from the client CWD and records the repo
// root + branch in the persisted detection context.
func TestHandlerCreate_GitContextUnboundLiveProbe(t *testing.T) {
	repo, sub := gitCtxNewRepo(t)
	store := newTestStore(t)
	defer store.Close()
	handler := NewHandler(store, nil, slog.Default())

	msg := gitCtxCreatePayload(t, map[string]any{
		"name":              "gitctx-unbound",
		"detection_context": map[string]string{"cwd": sub},
	})
	result, err := handler.handleCreate(msg)
	if err != nil {
		t.Fatalf("handleCreate: %v", err)
	}
	sess := result.(*Session)
	if sess.DetectionContext == nil {
		t.Fatal("DetectionContext is nil, want live-probed git fields")
	}
	if !gitCtxSamePath(sess.DetectionContext.GitRepoRoot, repo) {
		t.Errorf("GitRepoRoot = %q, want repo root %q", sess.DetectionContext.GitRepoRoot, repo)
	}
	if sess.DetectionContext.GitBranch != "main" {
		t.Errorf("GitBranch = %q, want main", sess.DetectionContext.GitBranch)
	}
	if sess.DetectionContext.CWD != sub {
		t.Errorf("CWD = %q, want %q (pre-existing field lost)", sess.DetectionContext.CWD, sub)
	}

	reloaded := store.Get(sess.ID)
	if reloaded == nil || reloaded.DetectionContext == nil {
		t.Fatal("reloaded session missing DetectionContext")
	}
	if !gitCtxSamePath(reloaded.DetectionContext.GitRepoRoot, repo) {
		t.Errorf("persisted GitRepoRoot = %q, want %q", reloaded.DetectionContext.GitRepoRoot, repo)
	}
	if reloaded.DetectionContext.GitBranch != "main" {
		t.Errorf("persisted GitBranch = %q, want main", reloaded.DetectionContext.GitBranch)
	}
}

// TestHandlerCreate_GitContextDetachedHead: a detached HEAD records the repo
// root and an EMPTY branch.
func TestHandlerCreate_GitContextDetachedHead(t *testing.T) {
	repo, sub := gitCtxNewRepo(t)
	sha := gitCtxRun(t, repo, "rev-parse", "HEAD")
	if sha == "" {
		t.Fatal("rev-parse HEAD returned empty sha")
	}
	gitCtxRun(t, repo, "checkout", "-q", "--detach", sha)

	store := newTestStore(t)
	defer store.Close()
	handler := NewHandler(store, nil, slog.Default())

	msg := gitCtxCreatePayload(t, map[string]any{
		"name":              "gitctx-detached",
		"detection_context": map[string]string{"cwd": sub},
	})
	result, err := handler.handleCreate(msg)
	if err != nil {
		t.Fatalf("handleCreate(detached HEAD): %v", err)
	}
	sess := result.(*Session)
	if sess.DetectionContext == nil {
		t.Fatal("DetectionContext is nil, want GitRepoRoot set")
	}
	if !gitCtxSamePath(sess.DetectionContext.GitRepoRoot, repo) {
		t.Errorf("GitRepoRoot = %q, want %q", sess.DetectionContext.GitRepoRoot, repo)
	}
	if sess.DetectionContext.GitBranch != "" {
		t.Errorf("GitBranch = %q, want empty on detached HEAD", sess.DetectionContext.GitBranch)
	}
}

// TestHandlerCreate_GitContextBoundFromBinding: a bound session takes the git
// identity from the resolved project binding when the resolver supplies it.
func TestHandlerCreate_GitContextBoundFromBinding(t *testing.T) {
	repo, _ := gitCtxNewRepo(t)
	store := NewMemoryStore(slog.Default())
	handler := NewHandler(store, nil, slog.Default())
	handler.SetProjectResolver(stubProjectResolver{get: &ProjectBinding{
		ID: "proj-gitctx", Path: repo, GitRoot: repo, Branch: "main",
	}})

	msg := gitCtxCreatePayload(t, map[string]any{"name": "gitctx-bound", "project_id": "proj-gitctx"})
	result, err := handler.handleCreate(msg)
	if err != nil {
		t.Fatalf("handleCreate(bound): %v", err)
	}
	sess := result.(*Session)
	if sess.ProjectID != "proj-gitctx" {
		t.Errorf("ProjectID = %q, want proj-gitctx", sess.ProjectID)
	}
	if sess.DetectionContext == nil {
		t.Fatal("DetectionContext is nil, want binding git fields")
	}
	if !gitCtxSamePath(sess.DetectionContext.GitRepoRoot, repo) {
		t.Errorf("GitRepoRoot = %q, want %q", sess.DetectionContext.GitRepoRoot, repo)
	}
	if sess.DetectionContext.GitBranch != "main" {
		t.Errorf("GitBranch = %q, want main", sess.DetectionContext.GitBranch)
	}
}

// TestHandlerCreate_GitContextNonGitAndProbeFailure: a non-git CWD and a
// nonexistent CWD both create cleanly with empty git fields — a git probe
// failure must never fail the create.
func TestHandlerCreate_GitContextNonGitAndProbeFailure(t *testing.T) {
	gitCtxRequireGit(t)
	plain := filepath.Join(t.TempDir(), "plain", "dir")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatalf("mkdir plain: %v", err)
	}
	store := newTestStore(t)
	defer store.Close()
	handler := NewHandler(store, nil, slog.Default())

	for _, tc := range []struct {
		name string
		cwd  string
	}{
		{name: "gitctx-plain", cwd: plain},
		{name: "gitctx-missing", cwd: filepath.Join(t.TempDir(), "does", "not", "exist")},
	} {
		msg := gitCtxCreatePayload(t, map[string]any{
			"name":              tc.name,
			"detection_context": map[string]string{"cwd": tc.cwd},
		})
		result, err := handler.handleCreate(msg)
		if err != nil {
			t.Fatalf("handleCreate(%s): %v", tc.name, err)
		}
		sess := result.(*Session)
		if sess.DetectionContext == nil {
			t.Fatalf("%s: DetectionContext is nil, want CWD preserved", tc.name)
		}
		if sess.DetectionContext.CWD != tc.cwd {
			t.Errorf("%s: CWD = %q, want %q", tc.name, sess.DetectionContext.CWD, tc.cwd)
		}
		if sess.DetectionContext.GitRepoRoot != "" || sess.DetectionContext.GitBranch != "" {
			t.Errorf("%s: git fields = (%q,%q), want empty",
				tc.name, sess.DetectionContext.GitRepoRoot, sess.DetectionContext.GitBranch)
		}
	}
}

// TestDetectionContextIsZeroIncludesGitFields: a detection context carrying
// ONLY git fields is not zero and must survive CreateSession persistence.
func TestDetectionContextIsZeroIncludesGitFields(t *testing.T) {
	if !(DetectionContext{}).isZero() {
		t.Error("empty DetectionContext isZero() = false, want true")
	}
	if (DetectionContext{GitRepoRoot: "/tmp/repo"}).isZero() {
		t.Error("GitRepoRoot-only DetectionContext isZero() = true, want false")
	}
	if (DetectionContext{GitBranch: "main"}).isZero() {
		t.Error("GitBranch-only DetectionContext isZero() = true, want false")
	}
	if (DetectionContext{CWD: "/tmp/x"}).isZero() {
		t.Error("CWD-only DetectionContext isZero() = true, want false")
	}

	store := newTestStore(t)
	defer store.Close()
	sess, err := store.CreateSession(context.Background(), CreateParams{
		ID:               "session-gitonly01",
		Name:             "git-only-dc",
		Origin:           OriginCLI,
		DetectionContext: DetectionContext{GitRepoRoot: "/tmp/repo", GitBranch: "main"},
	})
	if err != nil {
		t.Fatalf("CreateSession(git-only detection context): %v", err)
	}
	if sess.DetectionContext == nil {
		t.Fatal("returned DetectionContext is nil — git-only context dropped as zero")
	}
	reloaded := store.Get(sess.ID)
	if reloaded == nil || reloaded.DetectionContext == nil {
		t.Fatal("reloaded DetectionContext is nil — git-only context not persisted")
	}
	if reloaded.DetectionContext.GitRepoRoot != "/tmp/repo" || reloaded.DetectionContext.GitBranch != "main" {
		t.Errorf("reloaded DetectionContext = %+v, want GitRepoRoot=/tmp/repo GitBranch=main", *reloaded.DetectionContext)
	}
}
