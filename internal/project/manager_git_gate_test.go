package project

// Branch 02 test gate (00T-project-git-tests.md): C-B1 project git binding.
//
// RED intent: Project.GitRoot, NormalizeGitURL, (*Store).GetProjectByGitURL,
// the shared walk-up resolver used by CreateOrResolve/DetectFromPath, the
// additive git_root column + backfill migration, and rebind git
// verification are planned symbols that do not exist yet. These tests fail
// RED on compile until leaf 01 lands; the assertions encode the exact C-B1
// shape.
//
// Features covered: F3a (walk-up git root resolution), F3b (git_url identity
// + git_root column).

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite" // SQLite driver
)

// ---------- fixtures ----------

func gateRequireGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available in PATH")
	}
}

func gateGitRun(t *testing.T, dir string, args ...string) string {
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

// gateNewGitRepo initialises a committed git repository in its own temp dir
// with a local identity, the requested initial branch, and (when non-empty)
// an origin remote. Returns the repo root path.
func gateNewGitRepo(t *testing.T, branch, originURL string) string {
	t.Helper()
	gateRequireGit(t)
	dir := t.TempDir()
	gateGitRun(t, dir, "init", "-q")
	if branch != "" {
		gateGitRun(t, dir, "symbolic-ref", "HEAD", "refs/heads/"+branch)
	}
	gateGitRun(t, dir, "config", "user.email", "gate@test.local")
	gateGitRun(t, dir, "config", "user.name", "Gate Test")
	gateGitRun(t, dir, "config", "commit.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("gate\n"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	gateGitRun(t, dir, "add", ".")
	gateGitRun(t, dir, "commit", "-q", "-m", "initial")
	if originURL != "" {
		gateGitRun(t, dir, "remote", "add", "origin", originURL)
	}
	return dir
}

// gateGitSubdir creates <repo>/sub/inner and returns it.
func gateGitSubdir(t *testing.T, repo string) string {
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

// gatePlainDir creates a directory that is not inside any git repository.
func gatePlainDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "plain", "dir")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir plain dir: %v", err)
	}
	return dir
}

// gatePathEqual compares two paths after resolving symlinks (macOS t.TempDir
// lives under /var -> /private/var).
func gatePathEqual(a, b string) bool {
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

// ---------- F3b: NormalizeGitURL ----------

func TestGateGitURLNormalize(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"strips .git suffix", "https://github.com/Example/Repo.git", "https://github.com/Example/Repo"},
		{"already normalized is a no-op", "https://github.com/Example/Repo", "https://github.com/Example/Repo"},
		{"trims surrounding whitespace", "  https://github.com/Example/Repo.git  ", "https://github.com/Example/Repo"},
		{"lowercases scheme and host, keeps path case", "HTTPS://GitHub.COM/Example/Repo.git", "https://github.com/Example/Repo"},
		{"empty stays empty", "", ""},
		{"whitespace only stays empty", "   ", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeGitURL(tc.raw); got != tc.want {
				t.Errorf("NormalizeGitURL(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

// ---------- F3a: walk-up resolution ----------

// TestGateGitCreateOrResolveWalkUp: a session cwd two levels below the repo
// root resolves to the project at the git root with ModeGit, GitRoot,
// normalized GitURL, and the current branch.
func TestGateGitCreateOrResolveWalkUp(t *testing.T) {
	pm, _ := newTestManager(t)
	ctx := context.Background()

	repo := gateNewGitRepo(t, "main", "https://GitHub.com/Example/Repo.git")
	sub := gateGitSubdir(t, repo)

	p, err := pm.CreateOrResolve(ctx, sub)
	if err != nil {
		t.Fatalf("CreateOrResolve(subdir): %v", err)
	}
	if p.Mode != ModeGit {
		t.Errorf("Mode = %q, want %q (subdir must resolve to the git repo, not ModeLocal)", p.Mode, ModeGit)
	}
	if !gatePathEqual(p.GitRoot, repo) {
		t.Errorf("GitRoot = %q, want repo root %q", p.GitRoot, repo)
	}
	if !gatePathEqual(p.LocalPath, repo) {
		t.Errorf("LocalPath = %q, want repo root %q", p.LocalPath, repo)
	}
	if p.GitURL != "https://github.com/Example/Repo" {
		t.Errorf("GitURL = %q, want normalized %q", p.GitURL, "https://github.com/Example/Repo")
	}
	if p.Branch != "main" {
		t.Errorf("Branch = %q, want %q", p.Branch, "main")
	}

	// Persisted row carries the same git binding.
	stored, err := pm.Get(ctx, p.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", p.ID, err)
	}
	if !gatePathEqual(stored.GitRoot, repo) {
		t.Errorf("stored GitRoot = %q, want repo root %q", stored.GitRoot, repo)
	}
}

// TestGateGitDetectFromPathWalkUp: DetectFromPath uses the same walk-up
// resolver as CreateOrResolve (one implementation): both resolve a repo
// subdir to the same project row.
func TestGateGitDetectFromPathWalkUp(t *testing.T) {
	pm, _ := newTestManager(t)
	ctx := context.Background()

	repo := gateNewGitRepo(t, "main", "https://github.com/Example/Repo.git")
	sub := gateGitSubdir(t, repo)

	detected, err := pm.DetectFromPath(ctx, sub)
	if err != nil {
		t.Fatalf("DetectFromPath(subdir): %v", err)
	}
	if detected.Mode != ModeGit {
		t.Errorf("Mode = %q, want %q", detected.Mode, ModeGit)
	}
	if !gatePathEqual(detected.GitRoot, repo) {
		t.Errorf("GitRoot = %q, want repo root %q", detected.GitRoot, repo)
	}
	if detected.Branch != "main" {
		t.Errorf("Branch = %q, want %q", detected.Branch, "main")
	}
	if detected.GitURL != "https://github.com/Example/Repo" {
		t.Errorf("GitURL = %q, want %q", detected.GitURL, "https://github.com/Example/Repo")
	}

	// The shared resolver plus git_url identity means CreateOrResolve from
	// the same subdir returns the SAME project row (no duplicate).
	resolved, err := pm.CreateOrResolve(ctx, sub)
	if err != nil {
		t.Fatalf("CreateOrResolve(subdir): %v", err)
	}
	if resolved.ID != detected.ID {
		t.Errorf("CreateOrResolve ID = %q, want DetectFromPath ID %q (shared resolver + identity)", resolved.ID, detected.ID)
	}

	again, err := pm.DetectFromPath(ctx, filepath.Join(repo, "sub"))
	if err != nil {
		t.Fatalf("DetectFromPath(second subdir): %v", err)
	}
	if again.ID != detected.ID {
		t.Errorf("DetectFromPath from another subdir = %q, want %q", again.ID, detected.ID)
	}

	projects, err := pm.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(projects) != 1 {
		t.Errorf("project rows = %d, want 1 after resolving one repo from three paths", len(projects))
	}
}

// TestGateGitCreateOrResolveNonRepoStaysLocal: a directory outside any git
// repo keeps the existing ModeLocal behavior with no git identity.
func TestGateGitCreateOrResolveNonRepoStaysLocal(t *testing.T) {
	pm, _ := newTestManager(t)
	ctx := context.Background()

	plain := gatePlainDir(t)
	p, err := pm.CreateOrResolve(ctx, plain)
	if err != nil {
		t.Fatalf("CreateOrResolve(non-git dir): %v", err)
	}
	if p.Mode != ModeLocal {
		t.Errorf("Mode = %q, want %q for a non-git directory", p.Mode, ModeLocal)
	}
	if p.GitRoot != "" {
		t.Errorf("GitRoot = %q, want empty for ModeLocal", p.GitRoot)
	}
	if p.GitURL != "" {
		t.Errorf("GitURL = %q, want empty for ModeLocal", p.GitURL)
	}
}

// TestGateGitRegisterLocalUpgradesToGit: RegisterLocal probes git and
// upgrades a path that is a git repo to ModeGit with the git identity.
func TestGateGitRegisterLocalUpgradesToGit(t *testing.T) {
	pm, _ := newTestManager(t)
	ctx := context.Background()

	repo := gateNewGitRepo(t, "main", "https://github.com/Example/Repo.git")

	p, err := pm.RegisterLocal(ctx, "", "gate-local-upgrade", repo)
	if err != nil {
		t.Fatalf("RegisterLocal(git repo): %v", err)
	}
	if p.Mode != ModeGit {
		t.Errorf("Mode = %q, want %q (RegisterLocal must upgrade a git repo)", p.Mode, ModeGit)
	}
	if !gatePathEqual(p.GitRoot, repo) {
		t.Errorf("GitRoot = %q, want repo root %q", p.GitRoot, repo)
	}
	if p.GitURL != "https://github.com/Example/Repo" {
		t.Errorf("GitURL = %q, want %q", p.GitURL, "https://github.com/Example/Repo")
	}
	if p.Branch != "main" {
		t.Errorf("Branch = %q, want %q", p.Branch, "main")
	}
}

// ---------- F3b: git_url identity ----------

// TestGateGitURLIdentityDedupe: two clones/paths of one remote with URL
// variants (.git suffix, host case) collapse to ONE project row because
// identity is the normalized git_url, and GetProjectByGitURL finds it.
func TestGateGitURLIdentityDedupe(t *testing.T) {
	pm, store := newTestManager(t)
	ctx := context.Background()

	first := gateNewGitRepo(t, "main", "https://github.com/Example/Repo.git")
	second := gateNewGitRepo(t, "main", "https://GitHub.com/Example/Repo")

	p1, err := pm.CreateOrResolve(ctx, first)
	if err != nil {
		t.Fatalf("CreateOrResolve(first clone): %v", err)
	}
	p2, err := pm.CreateOrResolve(ctx, second)
	if err != nil {
		t.Fatalf("CreateOrResolve(second clone): %v", err)
	}
	if p2.ID != p1.ID {
		t.Errorf("second clone resolved to project %q, want existing %q (identity is normalized git_url)", p2.ID, p1.ID)
	}

	projects, err := pm.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(projects) != 1 {
		t.Errorf("project rows = %d, want 1 (two paths of one remote)", len(projects))
	}

	// Store lookup by normalized git_url.
	byURL, ok, err := store.GetProjectByGitURL(ctx, NormalizeGitURL("https://GitHub.com/Example/Repo.git"))
	if err != nil {
		t.Fatalf("GetProjectByGitURL: %v", err)
	}
	if !ok || byURL == nil {
		t.Fatalf("GetProjectByGitURL(found) = (%v, %v), want the existing project", byURL, ok)
	}
	if byURL.ID != p1.ID {
		t.Errorf("GetProjectByGitURL ID = %q, want %q", byURL.ID, p1.ID)
	}

	// Unknown URL: not found (bool false; nil or ErrNotFound error).
	missing, ok, err := store.GetProjectByGitURL(ctx, "https://github.com/Example/NotRegistered")
	if ok || missing != nil {
		t.Errorf("GetProjectByGitURL(unknown) = (%v, %v), want (nil, false)", missing, ok)
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		t.Errorf("GetProjectByGitURL(unknown) err = %v, want nil or ErrNotFound", err)
	}
}

// TestGateGitURLPartialUniqueIndex: the normalized git_url column carries a
// partial unique index (duplicate non-empty urls rejected; multiple empty
// urls allowed).
func TestGateGitURLPartialUniqueIndex(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	first := &Project{
		ID: "gate-url-1", Name: "gate-url-1", Mode: ModeGit,
		GitURL: "https://github.com/Example/Dup", Branch: "main",
		LocalPath: "/tmp/gate-url-1",
	}
	if err := s.CreateProject(ctx, first); err != nil {
		t.Fatalf("CreateProject(first): %v", err)
	}
	dup := &Project{
		ID: "gate-url-2", Name: "gate-url-2", Mode: ModeGit,
		GitURL: "https://github.com/Example/Dup", Branch: "main",
		LocalPath: "/tmp/gate-url-2",
	}
	if err := s.CreateProject(ctx, dup); err == nil {
		t.Error("CreateProject with duplicate git_url succeeded, want unique-index error")
	}

	// Partial index: empty git_url rows are not constrained.
	for _, id := range []string{"gate-url-local-1", "gate-url-local-2"} {
		p := &Project{ID: id, Name: id, Mode: ModeLocal, LocalPath: "/tmp/" + id}
		if err := s.CreateProject(ctx, p); err != nil {
			t.Errorf("CreateProject(%s, empty git_url): %v", id, err)
		}
	}
}

// ---------- F3b: git_root column + migration ----------

const gateLegacyProjectsDDL = `
CREATE TABLE projects (
	id           TEXT PRIMARY KEY,
	name         TEXT NOT NULL,
	mode         TEXT NOT NULL,
	git_url      TEXT DEFAULT '',
	branch       TEXT DEFAULT '',
	local_path   TEXT NOT NULL,
	status       TEXT NOT NULL DEFAULT 'active',
	last_sync    TEXT DEFAULT '',
	scratch_path TEXT DEFAULT '',
	created_at   TEXT NOT NULL,
	updated_at   TEXT NOT NULL
)`

// TestGateProjectGitRootMigration: an existing projects table that predates
// the git_root column is migrated additively: the column appears, legacy
// ModeGit rows get GitRoot populated (probe when .git present, else
// local_path) and git_url normalized, row IDs are unchanged, and re-opening
// the store is an idempotent no-op.
func TestGateProjectGitRootMigration(t *testing.T) {
	requireGit := exec.Command("git", "--version")
	if err := requireGit.Run(); err != nil {
		t.Skip("git not available in PATH")
	}

	repo := gateNewGitRepo(t, "main", "https://GitHub.com/Example/Repo.git")
	plain := gatePlainDir(t)

	dbPath := filepath.Join(t.TempDir(), "legacy-projects.db")
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if _, err := raw.Exec(gateLegacyProjectsDDL); err != nil {
		t.Fatalf("create legacy projects table: %v", err)
	}
	const ts = "2026-01-02T03:04:05.000000000Z"
	for _, row := range []struct {
		id, name, mode, gitURL, branch, path string
	}{
		{"legacy-git", "legacy-git", "git", "https://GitHub.com/Example/Repo.git", "main", repo},
		{"legacy-local", "legacy-local", "local", "", "", plain},
	} {
		if _, err := raw.Exec(
			`INSERT INTO projects (id, name, mode, git_url, branch, local_path, status, last_sync, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, 'active', '', ?, ?)`,
			row.id, row.name, row.mode, row.gitURL, row.branch, row.path, ts, ts,
		); err != nil {
			t.Fatalf("insert legacy row %s: %v", row.id, err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	ctx := context.Background()
	s, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("NewStore(migrating legacy db): %v", err)
	}

	// git_root column now exists.
	var hasGitRoot bool
	rows, err := s.pool.Query(ctx, `PRAGMA table_info(projects)`)
	if err != nil {
		t.Fatalf("PRAGMA table_info: %v", err)
	}
	for rows.Next() {
		var (
			cid       int
			name, typ string
			notNull   int
			dflt      sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			t.Fatalf("scan table_info: %v", err)
		}
		if name == "git_root" {
			hasGitRoot = true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("table_info rows: %v", err)
	}
	rows.Close()
	if !hasGitRoot {
		t.Fatalf("projects.git_root column missing after migration")
	}

	// ModeGit legacy row: git_root populated from the repo, url normalized,
	// ID unchanged.
	gitProj, err := s.GetProject(ctx, "legacy-git")
	if err != nil {
		t.Fatalf("GetProject(legacy-git): %v", err)
	}
	if gitProj.ID != "legacy-git" {
		t.Errorf("ID = %q, want %q (migration must not change IDs)", gitProj.ID, "legacy-git")
	}
	if !gatePathEqual(gitProj.GitRoot, repo) {
		t.Errorf("legacy-git GitRoot = %q, want repo root %q", gitProj.GitRoot, repo)
	}
	if gitProj.GitURL != "https://github.com/Example/Repo" {
		t.Errorf("legacy-git GitURL = %q, want normalized %q", gitProj.GitURL, "https://github.com/Example/Repo")
	}
	if gitProj.Branch != "main" {
		t.Errorf("legacy-git Branch = %q, want %q", gitProj.Branch, "main")
	}
	if gitProj.Mode != ModeGit {
		t.Errorf("legacy-git Mode = %q, want %q", gitProj.Mode, ModeGit)
	}

	// ModeLocal legacy row: git_root = local_path, no git identity.
	localProj, err := s.GetProject(ctx, "legacy-local")
	if err != nil {
		t.Fatalf("GetProject(legacy-local): %v", err)
	}
	if localProj.Mode != ModeLocal {
		t.Errorf("legacy-local Mode = %q, want %q", localProj.Mode, ModeLocal)
	}
	if !gatePathEqual(localProj.GitRoot, plain) {
		t.Errorf("legacy-local GitRoot = %q, want local_path %q", localProj.GitRoot, plain)
	}
	if localProj.GitURL != "" {
		t.Errorf("legacy-local GitURL = %q, want empty", localProj.GitURL)
	}

	// Migrated row is reachable by normalized git_url identity.
	byURL, ok, err := s.GetProjectByGitURL(ctx, "https://github.com/Example/Repo")
	if err != nil {
		t.Fatalf("GetProjectByGitURL: %v", err)
	}
	if !ok || byURL == nil || byURL.ID != "legacy-git" {
		t.Errorf("GetProjectByGitURL(migrated) = (%v, %v), want legacy-git", byURL, ok)
	}

	// Idempotent re-open: same values, same row count, no error.
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	s2, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("NewStore(re-open): %v", err)
	}
	defer s2.Close()

	again, err := s2.GetProject(ctx, "legacy-git")
	if err != nil {
		t.Fatalf("GetProject after re-open: %v", err)
	}
	if !gatePathEqual(again.GitRoot, repo) {
		t.Errorf("GitRoot after re-open = %q, want %q", again.GitRoot, repo)
	}
	if again.GitURL != "https://github.com/Example/Repo" {
		t.Errorf("GitURL after re-open = %q, want %q", again.GitURL, "https://github.com/Example/Repo")
	}
	all, err := s2.ListProjects(ctx)
	if err != nil {
		t.Fatalf("ListProjects after re-open: %v", err)
	}
	if len(all) != 2 {
		t.Errorf("project rows after re-open = %d, want 2 (migration must be idempotent)", len(all))
	}
}

// ---------- rebind verification ----------

// TestGateGitRebindRefreshesAndVerifies: rebinding a project to another git
// repo refreshes git_root, normalized git_url, and branch; rebinding to a
// non-git directory must not leave stale git identity (either the existing
// error contract rejects it, or the project degrades to ModeLocal with
// cleared git fields).
func TestGateGitRebindRefreshesAndVerifies(t *testing.T) {
	pm, _ := newTestManager(t)
	ctx := context.Background()

	repoA := gateNewGitRepo(t, "main", "https://github.com/Example/RepoA.git")
	repoB := gateNewGitRepo(t, "feature", "https://GitHub.com/Example/RepoB.git")

	p, err := pm.CreateOrResolve(ctx, repoA)
	if err != nil {
		t.Fatalf("CreateOrResolve(repoA): %v", err)
	}

	rebound, err := pm.Rebind(ctx, p.ID, repoB)
	if err != nil {
		t.Fatalf("Rebind(repoB): %v", err)
	}
	if !gatePathEqual(rebound.LocalPath, repoB) {
		t.Errorf("LocalPath = %q, want %q", rebound.LocalPath, repoB)
	}
	if !gatePathEqual(rebound.GitRoot, repoB) {
		t.Errorf("GitRoot = %q, want %q (rebind must refresh git_root)", rebound.GitRoot, repoB)
	}
	if rebound.Branch != "feature" {
		t.Errorf("Branch = %q, want %q (rebind must refresh the branch)", rebound.Branch, "feature")
	}
	if rebound.GitURL != "https://github.com/Example/RepoB" {
		t.Errorf("GitURL = %q, want %q (rebind must refresh git_url)", rebound.GitURL, "https://github.com/Example/RepoB")
	}
	if rebound.Mode != ModeGit {
		t.Errorf("Mode = %q, want %q", rebound.Mode, ModeGit)
	}

	// Persisted row agrees.
	stored, err := pm.Get(ctx, p.ID)
	if err != nil {
		t.Fatalf("Get after rebind: %v", err)
	}
	if !gatePathEqual(stored.GitRoot, repoB) || stored.Branch != "feature" || stored.GitURL != "https://github.com/Example/RepoB" {
		t.Errorf("stored after rebind = (git_root=%q branch=%q git_url=%q), want (%q feature https://github.com/Example/RepoB)",
			stored.GitRoot, stored.Branch, stored.GitURL, repoB)
	}

	// Rebind to a non-git directory: either rejected (project unchanged) or
	// degraded to ModeLocal with git fields cleared. A successful rebind
	// that keeps repoB's git identity is a bug.
	plain := gatePlainDir(t)
	degraded, derr := pm.Rebind(ctx, p.ID, plain)
	if derr == nil {
		if degraded.Mode != ModeLocal {
			t.Errorf("rebind to non-git dir: Mode = %q, want %q (or an error)", degraded.Mode, ModeLocal)
		}
		if degraded.GitRoot != "" {
			t.Errorf("rebind to non-git dir: GitRoot = %q, want empty", degraded.GitRoot)
		}
		if degraded.GitURL != "" {
			t.Errorf("rebind to non-git dir: GitURL = %q, want empty (stale identity)", degraded.GitURL)
		}
	} else {
		// Rejected: the project must still point at repoB with its git identity.
		after, gerr := pm.Get(ctx, p.ID)
		if gerr != nil {
			t.Fatalf("Get after rejected rebind: %v", gerr)
		}
		if !gatePathEqual(after.LocalPath, repoB) {
			t.Errorf("LocalPath after rejected rebind = %q, want %q", after.LocalPath, repoB)
		}
		if !gatePathEqual(after.GitRoot, repoB) {
			t.Errorf("GitRoot after rejected rebind = %q, want %q", after.GitRoot, repoB)
		}
	}
}
