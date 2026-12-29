package services

// Branch 02 test gate (00T-project-git-tests.md): C-B2 session git context
// at create + boot backfill, from the services layer.
//
// RED intent: session.DetectionContext.GitRepoRoot / GitBranch, the
// create-path population from the resolved project (or live walk-up when
// unbound), and (*SessionService).BackfillSessionGitContext are planned
// symbols that do not exist yet. These tests fail RED on compile until
// leaf 02 lands; the assertions encode the exact C-B2 shape.
//
// Features covered: F3c (session detection_context git fields at create,
// detached HEAD -> empty branch, unbound live probe), F3d (backfill
// idempotency).
//
// NOTE: the leaf 00T task table puts the backfill test in
// internal/session/project_git_gate_test.go, but the symbol lives in
// package services (services.backfillSessionGitContext per C-B2) and
// package session cannot import services; the test therefore lives here,
// matching leaf 02's own verify command
// (go test ./internal/services/ -run 'TestGateBackfill').

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/project"
	"github.com/bhodgens/meept/internal/session"
)

// ---------- fixtures ----------

func gateGitSvcRequireGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available in PATH")
	}
}

func gateGitSvcRun(t *testing.T, dir string, args ...string) string {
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

// gateGitSvcNewRepo initialises a committed git repo in its own temp dir
// with local identity, the given initial branch, and an origin remote.
func gateGitSvcNewRepo(t *testing.T, branch, originURL string) string {
	t.Helper()
	gateGitSvcRequireGit(t)
	dir := t.TempDir()
	gateGitSvcRun(t, dir, "init", "-q")
	if branch != "" {
		gateGitSvcRun(t, dir, "symbolic-ref", "HEAD", "refs/heads/"+branch)
	}
	gateGitSvcRun(t, dir, "config", "user.email", "gate@test.local")
	gateGitSvcRun(t, dir, "config", "user.name", "Gate Test")
	gateGitSvcRun(t, dir, "config", "commit.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("gate\n"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	gateGitSvcRun(t, dir, "add", ".")
	gateGitSvcRun(t, dir, "commit", "-q", "-m", "initial")
	if originURL != "" {
		gateGitSvcRun(t, dir, "remote", "add", "origin", originURL)
	}
	return dir
}

func gateGitSvcSubdir(t *testing.T, repo string) string {
	t.Helper()
	sub := filepath.Join(repo, "sub", "inner")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatalf("mkdir subdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sub, "file.txt"), []byte("gate\n"), 0o644); err != nil {
		t.Fatalf("write subdir file: %v", err)
	}
	return sub
}

func gateGitSvcPlainDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "plain", "dir")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir plain dir: %v", err)
	}
	return dir
}

// gateGitSvcSamePath compares paths after resolving symlinks (macOS temp
// dirs live under /var -> /private/var while git prints the resolved path).
func gateGitSvcSamePath(a, b string) bool {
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

func gateGitSvcNewSessionStore(t *testing.T) *session.SQLiteStore {
	t.Helper()
	store, err := session.NewSQLiteStore(filepath.Join(t.TempDir(), "sessions.db"), nil)
	if err != nil {
		t.Fatalf("session.NewSQLiteStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

// ---------- F3c: create-path population ----------

// TestGateGitCtxCreatePopulated: creating a session with a CWD two levels
// below a repo root resolves the git project and records
// detection_context.git_repo_root + git_branch on the session, both in the
// returned value and in the persisted detection_context JSON.
func TestGateGitCtxCreatePopulated(t *testing.T) {
	gateGitSvcRequireGit(t)
	repo := gateGitSvcNewRepo(t, "main", "https://GitHub.com/Example/Repo.git")
	sub := gateGitSvcSubdir(t, repo)

	store := gateGitSvcNewSessionStore(t)
	pm := newTestProjectManager(t)
	svc := NewSessionService(store)
	svc.SetProjectManager(pm)
	ctx := context.Background()

	sess, err := svc.CreateSession(ctx, CreateSessionRequest{
		Name:             "gate-gitctx-create",
		DetectionContext: &session.DetectionContext{CWD: sub},
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	if sess.ProjectID == "" {
		t.Fatalf("ProjectID is empty, want the resolved git project (DetectionContext=%+v)", sess.DetectionContext)
	}
	if !gateGitSvcSamePath(sess.ProjectPath, repo) {
		t.Errorf("ProjectPath = %q, want repo root %q", sess.ProjectPath, repo)
	}
	if sess.DetectionContext == nil {
		t.Fatal("DetectionContext is nil, want git_repo_root + git_branch")
	}
	if !gateGitSvcSamePath(sess.DetectionContext.GitRepoRoot, repo) {
		t.Errorf("DetectionContext.GitRepoRoot = %q, want repo root %q", sess.DetectionContext.GitRepoRoot, repo)
	}
	if sess.DetectionContext.GitBranch != "main" {
		t.Errorf("DetectionContext.GitBranch = %q, want main", sess.DetectionContext.GitBranch)
	}
	if sess.DetectionContext.CWD != sub {
		t.Errorf("DetectionContext.CWD = %q, want %q", sess.DetectionContext.CWD, sub)
	}

	// Resolved project is the git project at the repo root.
	p, err := pm.Get(ctx, sess.ProjectID)
	if err != nil {
		t.Fatalf("pm.Get(%s): %v", sess.ProjectID, err)
	}
	if p.Mode != project.ModeGit {
		t.Errorf("project Mode = %q, want %q", p.Mode, project.ModeGit)
	}
	if !gateGitSvcSamePath(p.GitRoot, repo) {
		t.Errorf("project GitRoot = %q, want repo root %q", p.GitRoot, repo)
	}

	// Persisted session carries the git fields in detection_context JSON.
	reloaded := store.Get(sess.ID)
	if reloaded == nil {
		t.Fatalf("store.Get(%s) = nil", sess.ID)
	}
	if reloaded.DetectionContext == nil {
		t.Fatal("reloaded DetectionContext is nil")
	}
	if !gateGitSvcSamePath(reloaded.DetectionContext.GitRepoRoot, repo) {
		t.Errorf("persisted GitRepoRoot = %q, want repo root %q", reloaded.DetectionContext.GitRepoRoot, repo)
	}
	if reloaded.DetectionContext.GitBranch != "main" {
		t.Errorf("persisted GitBranch = %q, want main", reloaded.DetectionContext.GitBranch)
	}
}

// TestGateGitCtxDetachedHead: a repo checked out at a detached HEAD records
// git_repo_root but an EMPTY git_branch.
func TestGateGitCtxDetachedHead(t *testing.T) {
	gateGitSvcRequireGit(t)
	repo := gateGitSvcNewRepo(t, "main", "https://github.com/Example/Repo.git")
	sha := gateGitSvcRun(t, repo, "rev-parse", "HEAD")
	if sha == "" {
		t.Fatal("rev-parse HEAD returned empty sha")
	}
	gateGitSvcRun(t, repo, "checkout", "-q", "--detach", sha)
	sub := gateGitSvcSubdir(t, repo)

	store := gateGitSvcNewSessionStore(t)
	pm := newTestProjectManager(t)
	svc := NewSessionService(store)
	svc.SetProjectManager(pm)
	ctx := context.Background()

	sess, err := svc.CreateSession(ctx, CreateSessionRequest{
		Name:             "gate-gitctx-detached",
		DetectionContext: &session.DetectionContext{CWD: sub},
	})
	if err != nil {
		t.Fatalf("CreateSession(detached HEAD): %v", err)
	}
	if sess.DetectionContext == nil {
		t.Fatal("DetectionContext is nil, want git_repo_root set")
	}
	if !gateGitSvcSamePath(sess.DetectionContext.GitRepoRoot, repo) {
		t.Errorf("GitRepoRoot = %q, want repo root %q", sess.DetectionContext.GitRepoRoot, repo)
	}
	if sess.DetectionContext.GitBranch != "" {
		t.Errorf("GitBranch = %q, want empty on detached HEAD", sess.DetectionContext.GitBranch)
	}

	reloaded := store.Get(sess.ID)
	if reloaded == nil || reloaded.DetectionContext == nil {
		t.Fatal("reloaded session missing DetectionContext")
	}
	if reloaded.DetectionContext.GitBranch != "" {
		t.Errorf("persisted GitBranch = %q, want empty on detached HEAD", reloaded.DetectionContext.GitBranch)
	}
	if !gateGitSvcSamePath(reloaded.DetectionContext.GitRepoRoot, repo) {
		t.Errorf("persisted GitRepoRoot = %q, want repo root %q", reloaded.DetectionContext.GitRepoRoot, repo)
	}
}

// TestGateGitCtxUnboundLiveProbe: with no project manager (so no project
// can resolve) the create path still probes git live from the client CWD
// and fills git_repo_root + git_branch; a non-git CWD stays empty.
func TestGateGitCtxUnboundLiveProbe(t *testing.T) {
	gateGitSvcRequireGit(t)
	repo := gateGitSvcNewRepo(t, "main", "")
	sub := gateGitSvcSubdir(t, repo)
	plain := gateGitSvcPlainDir(t)

	store := gateGitSvcNewSessionStore(t)
	svc := NewSessionService(store) // no project manager: unbound lane
	ctx := context.Background()

	sess, err := svc.CreateSession(ctx, CreateSessionRequest{
		Name:             "gate-gitctx-unbound",
		DetectionContext: &session.DetectionContext{CWD: sub},
	})
	if err != nil {
		t.Fatalf("CreateSession(unbound git cwd): %v", err)
	}
	if sess.ProjectID != "" {
		t.Errorf("ProjectID = %q, want empty without a project manager", sess.ProjectID)
	}
	if sess.DetectionContext == nil {
		t.Fatal("DetectionContext is nil, want live-probed git fields")
	}
	if !gateGitSvcSamePath(sess.DetectionContext.GitRepoRoot, repo) {
		t.Errorf("GitRepoRoot = %q, want repo root %q (live probe)", sess.DetectionContext.GitRepoRoot, repo)
	}
	if sess.DetectionContext.GitBranch != "main" {
		t.Errorf("GitBranch = %q, want main (live probe)", sess.DetectionContext.GitBranch)
	}

	// Non-git CWD: no git fields.
	plainSess, err := svc.CreateSession(ctx, CreateSessionRequest{
		Name:             "gate-gitctx-unbound-plain",
		DetectionContext: &session.DetectionContext{CWD: plain},
	})
	if err != nil {
		t.Fatalf("CreateSession(unbound plain cwd): %v", err)
	}
	if plainSess.DetectionContext == nil {
		t.Fatal("DetectionContext is nil for a non-git CWD, want CWD preserved")
	}
	if plainSess.DetectionContext.GitRepoRoot != "" {
		t.Errorf("GitRepoRoot = %q, want empty for a non-git CWD", plainSess.DetectionContext.GitRepoRoot)
	}
	if plainSess.DetectionContext.GitBranch != "" {
		t.Errorf("GitBranch = %q, want empty for a non-git CWD", plainSess.DetectionContext.GitBranch)
	}
}

// ---------- F3d: backfill ----------

// TestGateBackfillSessionGitContext: sessions bound to a project whose
// detection_context lacks the git fields are filled from the project's
// GitRoot/Branch exactly once; a second run is a no-op (0 rows); unbound
// sessions and sessions that already carry git fields are untouched.
func TestGateBackfillSessionGitContext(t *testing.T) {
	gateGitSvcRequireGit(t)
	repo := gateGitSvcNewRepo(t, "main", "https://github.com/Example/Backfill.git")
	sub := gateGitSvcSubdir(t, repo)

	store := gateGitSvcNewSessionStore(t)
	pm := newTestProjectManager(t)
	svc := NewSessionService(store)
	svc.SetProjectManager(pm)
	ctx := context.Background()

	proj, err := pm.CreateOrResolve(ctx, repo)
	if err != nil {
		t.Fatalf("CreateOrResolve(repo): %v", err)
	}
	if proj.GitRoot == "" || proj.Branch != "main" {
		t.Fatalf("resolved project GitRoot=%q Branch=%q, want repo root / main", proj.GitRoot, proj.Branch)
	}

	// Legacy bound session: project_id set, detection_context has only CWD.
	legacy, err := store.CreateSession(ctx, session.CreateParams{
		ID:               "session-gatebackfill01",
		Name:             "gate-backfill-legacy",
		Origin:           session.OriginCLI,
		ProjectID:        proj.ID,
		ProjectPath:      proj.LocalPath,
		DetectionContext: session.DetectionContext{CWD: sub},
	})
	if err != nil {
		t.Fatalf("CreateSession(legacy): %v", err)
	}
	// Unbound session: must not be touched.
	if _, err := store.CreateSession(ctx, session.CreateParams{
		ID:               "session-gatebackfill02",
		Name:             "gate-backfill-unbound",
		Origin:           session.OriginCLI,
		DetectionContext: session.DetectionContext{CWD: sub},
	}); err != nil {
		t.Fatalf("CreateSession(unbound): %v", err)
	}
	// Already-populated session: must not be overwritten.
	if _, err := store.CreateSession(ctx, session.CreateParams{
		ID:               "session-gatebackfill03",
		Name:             "gate-backfill-populated",
		Origin:           session.OriginCLI,
		ProjectID:        proj.ID,
		ProjectPath:      proj.LocalPath,
		DetectionContext: session.DetectionContext{CWD: sub, GitRepoRoot: "/old/root", GitBranch: "old-branch"},
	}); err != nil {
		t.Fatalf("CreateSession(populated): %v", err)
	}

	n, err := svc.BackfillSessionGitContext(ctx)
	if err != nil {
		t.Fatalf("BackfillSessionGitContext: %v", err)
	}
	if n != 1 {
		t.Errorf("BackfillSessionGitContext updated = %d, want 1 (only the legacy bound session)", n)
	}

	got := store.Get(legacy.ID)
	if got == nil {
		t.Fatalf("Get(%s) = nil", legacy.ID)
	}
	if got.DetectionContext == nil {
		t.Fatal("legacy session DetectionContext is nil after backfill")
	}
	if !gateGitSvcSamePath(got.DetectionContext.GitRepoRoot, repo) {
		t.Errorf("backfilled GitRepoRoot = %q, want repo root %q (project GitRoot)", got.DetectionContext.GitRepoRoot, repo)
	}
	if got.DetectionContext.GitBranch != "main" {
		t.Errorf("backfilled GitBranch = %q, want %q (project Branch)", got.DetectionContext.GitBranch, "main")
	}
	if got.DetectionContext.CWD != sub {
		t.Errorf("backfill clobbered DetectionContext.CWD = %q, want %q", got.DetectionContext.CWD, sub)
	}

	unbound := store.Get("session-gatebackfill02")
	if unbound == nil || unbound.DetectionContext == nil {
		t.Fatal("unbound session missing DetectionContext")
	}
	if unbound.DetectionContext.GitRepoRoot != "" || unbound.DetectionContext.GitBranch != "" {
		t.Errorf("unbound session was backfilled: %+v", *unbound.DetectionContext)
	}

	populated := store.Get("session-gatebackfill03")
	if populated == nil || populated.DetectionContext == nil {
		t.Fatal("populated session missing DetectionContext")
	}
	if populated.DetectionContext.GitRepoRoot != "/old/root" || populated.DetectionContext.GitBranch != "old-branch" {
		t.Errorf("already-populated session overwritten: (root=%q branch=%q), want (/old/root, old-branch)",
			populated.DetectionContext.GitRepoRoot, populated.DetectionContext.GitBranch)
	}

	// Idempotent: a second run changes nothing.
	n2, err2 := svc.BackfillSessionGitContext(ctx)
	if err2 != nil {
		t.Fatalf("second BackfillSessionGitContext: %v", err2)
	}
	if n2 != 0 {
		t.Errorf("second BackfillSessionGitContext updated = %d, want 0 (idempotent)", n2)
	}
	after := store.Get(legacy.ID)
	if after == nil || after.DetectionContext == nil {
		t.Fatal("legacy session missing after second backfill")
	}
	if !gateGitSvcSamePath(after.DetectionContext.GitRepoRoot, repo) || after.DetectionContext.GitBranch != "main" {
		t.Errorf("second backfill altered fields: root=%q branch=%q", after.DetectionContext.GitRepoRoot, after.DetectionContext.GitBranch)
	}
}

// TestGateGitCtxForeignCwdDoesNotMixProjectContext proves resolveCreateGitContext
// only accepts a live probe whose repo root equals the project's GitRoot (or
// LocalPath): a client CWD inside an unrelated repository must not overwrite
// the project's branch or mix a foreign root with the project pair.
func TestGateGitCtxForeignCwdDoesNotMixProjectContext(t *testing.T) {
	gateGitSvcRequireGit(t)
	repo := gateGitSvcNewRepo(t, "main", "")
	foreign := gateGitSvcNewRepo(t, "foreign-branch", "")

	store := gateGitSvcNewSessionStore(t)
	pm := newTestProjectManager(t)
	svc := NewSessionService(store)
	svc.SetProjectManager(pm)
	ctx := context.Background()

	proj, err := pm.CreateOrResolve(ctx, repo)
	if err != nil {
		t.Fatalf("CreateOrResolve(repo): %v", err)
	}
	if proj.GitRoot == "" && proj.LocalPath == "" {
		t.Fatal("project has neither GitRoot nor LocalPath")
	}

	sess, err := svc.CreateSession(ctx, CreateSessionRequest{
		Name:             "gate-gitctx-foreign-cwd",
		ProjectID:        proj.ID,
		DetectionContext: &session.DetectionContext{CWD: foreign},
	})
	if err != nil {
		t.Fatalf("CreateSession(project + foreign cwd): %v", err)
	}
	if sess.DetectionContext == nil {
		t.Fatal("DetectionContext is nil, want the project git pair")
	}
	wantRoot := proj.GitRoot
	if wantRoot == "" {
		wantRoot = proj.LocalPath
	}
	if !gateGitSvcSamePath(sess.DetectionContext.GitRepoRoot, wantRoot) {
		t.Errorf("GitRepoRoot = %q, want project root %q (foreign cwd probe must be rejected)",
			sess.DetectionContext.GitRepoRoot, wantRoot)
	}
	if gateGitSvcSamePath(sess.DetectionContext.GitRepoRoot, foreign) {
		t.Errorf("GitRepoRoot = %q leaked the foreign repo root %q", sess.DetectionContext.GitRepoRoot, foreign)
	}
	if sess.DetectionContext.GitBranch != proj.Branch {
		t.Errorf("GitBranch = %q, want project branch %q (foreign branch must not mix)",
			sess.DetectionContext.GitBranch, proj.Branch)
	}
	if sess.DetectionContext.GitBranch == "foreign-branch" {
		t.Errorf("GitBranch leaked the foreign repo branch %q", sess.DetectionContext.GitBranch)
	}
}
