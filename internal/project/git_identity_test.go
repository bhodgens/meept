package project

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func localRequireGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
}

func localGitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v in %s: %s: %v", args, dir, string(out), err)
	}
}

func localGitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v in %s: %v", args, dir, err)
	}
	return strings.TrimSpace(string(out))
}

func localNewGitRepo(t *testing.T, name, origin string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	initGitRepo(t, dir)
	if origin != "" {
		localGitRun(t, dir, "remote", "add", "origin", origin)
	}
	return dir
}

func TestLocalGitIdentityNormalizeGitURL(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", ""},
		{"   ", ""},
		{" https://GitHub.COM/Org/Repo.git ", "https://github.com/Org/Repo"},
		{"https://github.com/Org/Repo", "https://github.com/Org/Repo"},
		{"https://github.com/Org/Repo/", "https://github.com/Org/Repo"},
		{"HTTPS://GitHub.com/Org/Repo.GIT", "https://github.com/Org/Repo"},
		{"git@GitHub.com:Org/Repo.git", "git@github.com:Org/Repo"},
		{"/tmp/Some/Path", "/tmp/Some/Path"},
	}
	for _, tc := range cases {
		if got := NormalizeGitURL(tc.in); got != tc.want {
			t.Errorf("NormalizeGitURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// Path case is preserved: mixed-case path is a distinct identity.
	if NormalizeGitURL("https://github.com/Org/Repo") == NormalizeGitURL("https://github.com/org/repo") {
		t.Error("NormalizeGitURL must keep path case")
	}
}

func TestLocalGitIdentityWalkUpResolution(t *testing.T) {
	localRequireGit(t)
	pm, _ := newTestManager(t)
	ctx := context.Background()

	repo := localNewGitRepo(t, "repo", "https://GitHub.com/Org/Repo.git")
	wantBranch := localGitOut(t, repo, "symbolic-ref", "--short", "HEAD")

	sub := filepath.Join(repo, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	p, err := pm.CreateOrResolve(ctx, sub)
	if err != nil {
		t.Fatalf("CreateOrResolve(subdir): %v", err)
	}
	if p.Mode != ModeGit {
		t.Errorf("Mode = %q, want %q", p.Mode, ModeGit)
	}
	if p.GitRoot != repo {
		t.Errorf("GitRoot = %q, want %q", p.GitRoot, repo)
	}
	if p.LocalPath != repo {
		t.Errorf("LocalPath = %q, want %q", p.LocalPath, repo)
	}
	if p.GitURL != "https://github.com/Org/Repo" {
		t.Errorf("GitURL = %q, want normalized %q", p.GitURL, "https://github.com/Org/Repo")
	}
	if p.Branch != wantBranch {
		t.Errorf("Branch = %q, want %q", p.Branch, wantBranch)
	}

	// DetectFromPath uses the same resolver and returns the same row.
	d, err := pm.DetectFromPath(ctx, sub)
	if err != nil {
		t.Fatalf("DetectFromPath(subdir): %v", err)
	}
	if d.ID != p.ID {
		t.Errorf("DetectFromPath ID = %q, want %q", d.ID, p.ID)
	}

	// Non-git directory keeps existing ModeLocal behavior.
	plain := filepath.Join(t.TempDir(), "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	lp, err := pm.CreateOrResolve(ctx, plain)
	if err != nil {
		t.Fatalf("CreateOrResolve(plain): %v", err)
	}
	if lp.Mode != ModeLocal {
		t.Errorf("plain Mode = %q, want %q", lp.Mode, ModeLocal)
	}
	if lp.GitURL != "" {
		t.Errorf("plain GitURL = %q, want empty", lp.GitURL)
	}
	if lp.GitRoot != "" {
		t.Errorf("plain GitRoot = %q, want empty for local project", lp.GitRoot)
	}
	if _, err := pm.DetectFromPath(ctx, plain); err == nil {
		t.Error("DetectFromPath(non-git) succeeded, want error")
	}
}

func TestLocalGitIdentityURLDedupe(t *testing.T) {
	localRequireGit(t)
	pm, store := newTestManager(t)
	ctx := context.Background()

	repo1 := localNewGitRepo(t, "clone1", "https://GitHub.com/Org/Repo.git")
	repo2 := localNewGitRepo(t, "clone2", "https://github.com/Org/Repo/")

	p1, err := pm.CreateOrResolve(ctx, repo1)
	if err != nil {
		t.Fatalf("CreateOrResolve(clone1): %v", err)
	}
	p2, err := pm.CreateOrResolve(ctx, repo2)
	if err != nil {
		t.Fatalf("CreateOrResolve(clone2): %v", err)
	}
	if p2.ID != p1.ID {
		t.Errorf("second clone resolved to ID %q, want %q (git_url identity)", p2.ID, p1.ID)
	}
	all, err := store.ListProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Errorf("ListProjects = %d rows, want 1", len(all))
	}

	found, ok, err := store.GetProjectByGitURL(ctx, "https://GITHUB.COM/Org/Repo.git")
	if err != nil {
		t.Fatalf("GetProjectByGitURL: %v", err)
	}
	if !ok || found == nil || found.ID != p1.ID {
		t.Errorf("GetProjectByGitURL = (%+v, %v), want ID %q", found, ok, p1.ID)
	}
	if _, ok, err := store.GetProjectByGitURL(ctx, "https://github.com/other/thing"); err != nil || ok {
		t.Errorf("GetProjectByGitURL(unknown) = (_, %v, %v), want false, nil", ok, err)
	}
	if _, ok, err := store.GetProjectByGitURL(ctx, ""); err != nil || ok {
		t.Errorf("GetProjectByGitURL(empty) = (_, %v, %v), want false, nil", ok, err)
	}

	// The partial unique index rejects a duplicate normalized git_url.
	err = store.CreateProject(ctx, &Project{
		ID:        "dup-url",
		Name:      "dup",
		Mode:      ModeGit,
		GitURL:    "https://github.com/Org/Repo",
		LocalPath: "/tmp/somewhere",
	})
	if err == nil {
		t.Error("CreateProject with duplicate normalized git_url succeeded, want unique-index error")
	}
}

func TestLocalGitIdentityMigrationAndBackfill(t *testing.T) {
	localRequireGit(t)
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy.db")

	repoDir := localNewGitRepo(t, "legacy-repo", "")
	plainDir := filepath.Join(t.TempDir(), "legacy-plain")
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatal(err)
	}

	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	// Legacy schema: no scratch_path, no git_root column.
	if _, err := raw.Exec(`
		CREATE TABLE projects (
			id         TEXT PRIMARY KEY,
			name       TEXT NOT NULL,
			mode       TEXT NOT NULL,
			git_url    TEXT DEFAULT '',
			branch     TEXT DEFAULT '',
			local_path TEXT NOT NULL,
			status     TEXT NOT NULL DEFAULT 'active',
			last_sync  TEXT DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE project_worktrees (
			id         TEXT PRIMARY KEY,
			project_id TEXT NOT NULL,
			session_id TEXT DEFAULT '',
			plan_id    TEXT DEFAULT '',
			path       TEXT NOT NULL,
			branch     TEXT NOT NULL,
			status     TEXT NOT NULL DEFAULT 'active',
			created_at TEXT NOT NULL
		);`); err != nil {
		t.Fatalf("create legacy schema: %v", err)
	}
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	insert := func(id, mode, url, localPath, created string) {
		t.Helper()
		if _, err := raw.Exec(
			`INSERT INTO projects (id, name, mode, git_url, branch, local_path, status, last_sync, created_at, updated_at)
			 VALUES (?, ?, ?, ?, 'main', ?, 'active', '', ?, ?)`,
			id, id, mode, url, localPath, created, created); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	older := formatTime(base)
	newer := formatTime(base.Add(time.Hour))
	// Oldest row keeps the URL in unnormalized form.
	insert("old-row", "git", "https://GitHub.com/Old/Repo.git", repoDir, older)
	// Newer duplicate normalizes to the same URL -> merged into old-row.
	insert("new-row", "git", "https://github.com/Old/Repo", plainDir, newer)
	// Local row with empty git_url: git_root backfills to local_path.
	insert("local-row", "local", "", plainDir, newer)
	if _, err := raw.Exec(
		`INSERT INTO project_worktrees (id, project_id, session_id, plan_id, path, branch, status, created_at)
		 VALUES ('wt-1', 'new-row', 'sess-1', '', '/tmp/wt', 'b', 'active', ?)`, newer); err != nil {
		t.Fatalf("insert worktree: %v", err)
	}
	raw.Close()

	// First open: migrations add columns and the backfill runs.
	store, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("NewStore (legacy): %v", err)
	}

	keeper, err := store.GetProject(ctx, "old-row")
	if err != nil {
		t.Fatalf("GetProject(old-row): %v", err)
	}
	if keeper.GitURL != "https://github.com/Old/Repo" {
		t.Errorf("keeper GitURL = %q, want normalized", keeper.GitURL)
	}
	if keeper.GitRoot != repoDir {
		t.Errorf("keeper GitRoot = %q, want probed %q", keeper.GitRoot, repoDir)
	}
	if _, err := store.GetProject(ctx, "new-row"); !errors.Is(err, ErrNotFound) {
		t.Errorf("duplicate row new-row still present: err=%v", err)
	}
	wt, err := store.GetWorktree(ctx, "wt-1")
	if err != nil {
		t.Fatalf("GetWorktree(wt-1): %v", err)
	}
	if wt.ProjectID != "old-row" {
		t.Errorf("worktree project_id = %q, want %q", wt.ProjectID, "old-row")
	}
	localRow, err := store.GetProject(ctx, "local-row")
	if err != nil {
		t.Fatalf("GetProject(local-row): %v", err)
	}
	if localRow.GitRoot != plainDir {
		t.Errorf("local-row GitRoot = %q, want %q", localRow.GitRoot, plainDir)
	}
	// Index exists.
	var idxCount int
	if err := store.pool.WithConn(ctx, func(db *sql.DB) error {
		return db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_projects_git_url'`).Scan(&idxCount)
	}); err != nil {
		t.Fatal(err)
	}
	if idxCount != 1 {
		t.Errorf("idx_projects_git_url count = %d, want 1", idxCount)
	}

	// Re-open: idempotent no-op.
	store.Close()
	store2, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("NewStore (reopen): %v", err)
	}
	defer store2.Close()
	again, err := store2.GetProject(ctx, "old-row")
	if err != nil {
		t.Fatalf("GetProject after reopen: %v", err)
	}
	if again.ID != keeper.ID || again.GitRoot != keeper.GitRoot || again.GitURL != keeper.GitURL {
		t.Errorf("reopen changed keeper: got %+v, want GitRoot=%q GitURL=%q", again, keeper.GitRoot, keeper.GitURL)
	}
	projs, err := store2.ListProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(projs) != 2 {
		t.Errorf("ListProjects after reopen = %d rows, want 2", len(projs))
	}
}

func TestLocalGitIdentityRegisterLocalProbe(t *testing.T) {
	localRequireGit(t)
	pm, _ := newTestManager(t)
	ctx := context.Background()

	repo := localNewGitRepo(t, "local-git", "https://GitHub.com/Org/Local.git")
	wantBranch := localGitOut(t, repo, "symbolic-ref", "--short", "HEAD")

	p, err := pm.RegisterLocal(ctx, "local-git-1", "local-git", repo)
	if err != nil {
		t.Fatalf("RegisterLocal(git): %v", err)
	}
	if p.Mode != ModeGit {
		t.Errorf("Mode = %q, want %q", p.Mode, ModeGit)
	}
	if p.GitRoot != repo {
		t.Errorf("GitRoot = %q, want %q", p.GitRoot, repo)
	}
	if p.GitURL != "https://github.com/Org/Local" {
		t.Errorf("GitURL = %q, want normalized", p.GitURL)
	}
	if p.Branch != wantBranch {
		t.Errorf("Branch = %q, want %q", p.Branch, wantBranch)
	}

	plain := filepath.Join(t.TempDir(), "not-git")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	lp, err := pm.RegisterLocal(ctx, "local-plain-1", "plain", plain)
	if err != nil {
		t.Fatalf("RegisterLocal(plain): %v", err)
	}
	if lp.Mode != ModeLocal {
		t.Errorf("plain Mode = %q, want %q", lp.Mode, ModeLocal)
	}
	if lp.GitRoot != "" {
		t.Errorf("plain GitRoot = %q, want empty for local project", lp.GitRoot)
	}

	// Upgrading an existing local row when the path later becomes a repo.
	localGitRun(t, plain, "init")
	up, err := pm.RegisterLocal(ctx, "ignored-id", "plain", plain)
	if err != nil {
		t.Fatalf("RegisterLocal(upgrade): %v", err)
	}
	if up.ID != lp.ID {
		t.Errorf("upgrade returned ID %q, want %q", up.ID, lp.ID)
	}
	if up.Mode != ModeGit {
		t.Errorf("upgraded Mode = %q, want %q", up.Mode, ModeGit)
	}
}

func TestLocalGitIdentityRebind(t *testing.T) {
	localRequireGit(t)
	pm, store := newTestManager(t)
	ctx := context.Background()

	repoA := localNewGitRepo(t, "repoA", "https://GitHub.com/Org/A.git")
	repoB := localNewGitRepo(t, "repoB", "https://GitHub.com/Org/B.git")
	wantBranchB := localGitOut(t, repoB, "symbolic-ref", "--short", "HEAD")

	p, err := pm.CreateOrResolve(ctx, repoA)
	if err != nil {
		t.Fatalf("CreateOrResolve(repoA): %v", err)
	}
	rebound, err := pm.Rebind(ctx, p.ID, repoB)
	if err != nil {
		t.Fatalf("Rebind(repoB): %v", err)
	}
	if rebound.LocalPath != repoB || rebound.GitRoot != repoB {
		t.Errorf("rebound paths = (%q, %q), want repoB %q", rebound.LocalPath, rebound.GitRoot, repoB)
	}
	if rebound.Mode != ModeGit {
		t.Errorf("rebound Mode = %q, want %q", rebound.Mode, ModeGit)
	}
	if rebound.GitURL != "https://github.com/Org/B" {
		t.Errorf("rebound GitURL = %q, want normalized B", rebound.GitURL)
	}
	if rebound.Branch != wantBranchB {
		t.Errorf("rebound Branch = %q, want %q", rebound.Branch, wantBranchB)
	}
	stored, err := store.GetProject(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.GitRoot != repoB || stored.GitURL != "https://github.com/Org/B" {
		t.Errorf("stored identity = (GitRoot %q, GitURL %q), want repoB/normalized B", stored.GitRoot, stored.GitURL)
	}

	// Idempotent same-path rebind.
	again, err := pm.Rebind(ctx, p.ID, repoB)
	if err != nil {
		t.Fatalf("Rebind(same): %v", err)
	}
	if again.LocalPath != repoB || again.GitRoot != repoB || again.GitURL != rebound.GitURL {
		t.Errorf("idempotent rebind mutated project: %+v", again)
	}

	// Rebinding a git project to a non-repository directory is refused.
	plain := filepath.Join(t.TempDir(), "not-a-repo")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := pm.Rebind(ctx, p.ID, plain); err == nil {
		t.Error("Rebind(git project -> non-repo) succeeded, want error")
	}

	// A local project rebinding to a git repo upgrades to ModeGit.
	localDir := filepath.Join(t.TempDir(), "local-only")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}
	lp, err := pm.RegisterLocal(ctx, "local-rebind", "local-only", localDir)
	if err != nil {
		t.Fatal(err)
	}
	if lp.Mode != ModeLocal {
		t.Fatalf("precondition: Mode = %q, want %q", lp.Mode, ModeLocal)
	}
	repoC := localNewGitRepo(t, "repoC", "https://GitHub.com/Org/C.git")
	up, err := pm.Rebind(ctx, lp.ID, repoC)
	if err != nil {
		t.Fatalf("Rebind(local -> repoC): %v", err)
	}
	if up.Mode != ModeGit {
		t.Errorf("upgraded Mode = %q, want %q", up.Mode, ModeGit)
	}
	if up.GitRoot != repoC || up.GitURL != "https://github.com/Org/C" {
		t.Errorf("upgraded identity = (GitRoot %q, GitURL %q), want repoC/normalized C", up.GitRoot, up.GitURL)
	}
}
