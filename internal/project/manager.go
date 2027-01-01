package project

import (
	"context"
	crypto_rand "crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/google/uuid"
)

// ProjectManager manages project registration, detection, and git operations.
type ProjectManager struct {
	store        *Store
	recentsStore *RecentsStore
	cfg          config.ProjectsConfig
	logger       *slog.Logger
	sessionStore SessionPathUpdater
	// autoProjectRoot is the auto-project mint/cleanup root (absolute;
	// empty = feature unwired). Set via SetAutoProjectRoot at boot.
	autoProjectRoot string
	// autoProjectRemovedHook, when non-nil, runs after SweepAutoProjects
	// deletes a project row (best-effort cross-DB cleanup, e.g. clearing
	// dangling session project references). Wired at boot via
	// SetAutoProjectRemovedHook; package project must not import package
	// session, so the daemon supplies the closure.
	autoProjectRemovedHook func(ctx context.Context, projectID string) error
}

// SessionPathUpdater is the narrow interface needed for bulk session path updates.
type SessionPathUpdater interface {
	UpdateSessionsProjectPath(ctx context.Context, oldPath, newPath string) error
}

// NewProjectManager creates a new ProjectManager.
func NewProjectManager(store *Store, recents *RecentsStore, cfg config.ProjectsConfig, logger *slog.Logger) *ProjectManager {
	if logger == nil {
		logger = slog.Default()
	}
	return &ProjectManager{
		store:        store,
		recentsStore: recents,
		cfg:          cfg,
		logger:       logger,
	}
}

// SetSessionStore wires the session store for bulk path updates on rename.
func (pm *ProjectManager) SetSessionStore(s SessionPathUpdater) {
	if s != nil {
		pm.sessionStore = s
	}
}

// SetWorktreeRoot overrides the per-project worktrees dir with a daemon-level
// root (issue #318): when non-empty, CreateWorktree places worktrees under
// <root>/<projectID>/<id> instead of <project>/.git-worktrees. Empty is a
// no-op — the boot site only calls this when hygiene.worktree_root is set.
func (pm *ProjectManager) SetWorktreeRoot(root string) {
	if root != "" {
		pm.cfg.WorktreeRoot = root
	}
}

// WorktreeRoot returns the daemon-level worktrees dir (empty when worktrees
// live under <project>/.git-worktrees). Read by the import binding validator,
// which must allow a worktree path under <root>/<projectID>.
func (pm *ProjectManager) WorktreeRoot() string {
	if pm == nil {
		return ""
	}
	return pm.cfg.WorktreeRoot
}

// validateShortName rejects shorthand project names that contain path
// separators or '..' to prevent directory traversal outside base_dir.
// This mirrors the guard in RegisterGit.
func validateShortName(name string) error {
	if name == "" {
		return fmt.Errorf("project name must not be empty")
	}
	if strings.Contains(name, "..") || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("invalid project name %q: must not contain path separators or '..'", name)
	}
	return nil
}

// RegisterGit clones a git repository and registers it as a project.
// The repo is cloned into baseDir/id.
func (pm *ProjectManager) RegisterGit(ctx context.Context, id, name, gitURL string) (*Project, error) {
	if id == "" {
		id = uuid.New().String()
	}
	// Reject IDs that contain path separators or `..` to prevent path
	// traversal outside BaseDir.
	if strings.Contains(id, "..") || strings.ContainsAny(id, `/\`) {
		return nil, fmt.Errorf("invalid project id %q: must not contain path separators or '..'", id)
	}
	// Reject URLs that begin with '-' to prevent option injection into
	// git clone (e.g. "--upload-pack=..."). Keep the raw URL for the clone
	// call; identity uses the normalized form.
	if strings.HasPrefix(gitURL, "-") {
		return nil, fmt.Errorf("clone URL %q starts with '-' (refusing ambiguous git arg)", gitURL)
	}
	normURL := NormalizeGitURL(gitURL)
	if normURL != "" {
		if existing, ok, err := pm.store.GetProjectByGitURL(ctx, normURL); err != nil {
			return nil, fmt.Errorf("lookup project by git url: %w", err)
		} else if ok && existing != nil {
			return existing, nil
		}
	}

	localPath := filepath.Join(pm.cfg.BaseDir, id)

	// Check if directory already exists
	if _, err := os.Stat(localPath); err == nil {
		// Validate it's actually a git repository before reusing it.
		if _, gitErr := os.Stat(filepath.Join(localPath, ".git")); gitErr != nil {
			return nil, fmt.Errorf("project directory %q already exists but is not a git repository", localPath)
		}
		pm.logger.Info("project directory already exists, skipping clone", "path", localPath)
	} else {
		// Clone the repo. Use '--' to separate git options from the URL/path.
		if err := pm.runGit(ctx, "", "clone", "--", gitURL, localPath); err != nil {
			return nil, fmt.Errorf("git clone: %w", err)
		}
	}

	// Determine current branch
	branch := pm.branchOrDefault(pm.currentBranch(ctx, localPath))

	p := &Project{
		ID:        id,
		Name:      name,
		Mode:      ModeGit,
		GitURL:    normURL,
		Branch:    branch,
		LocalPath: localPath,
		GitRoot:   localPath,
		Status:    "active",
	}

	// Dedupe: same path already registered -> return the existing record.
	if existing, err := pm.store.GetProjectByPath(ctx, localPath); err == nil && existing != nil {
		return existing, nil
	}

	if err := pm.store.CreateProject(ctx, p); err != nil {
		return nil, fmt.Errorf("store project: %w", err)
	}
	return p, nil
}

// RegisterLocal registers a local-directory project. Idempotent: if a
// project already exists at the same absolute local_path, it is returned
// instead of creating a duplicate row (name is updated to match).
//
// The path is probed with the shared git resolver: when it lives inside a
// git repository the project is registered (or upgraded) as ModeGit with
// git_root, branch and normalized git_url populated. A non-git directory
// keeps the existing ModeLocal behavior.
func (pm *ProjectManager) RegisterLocal(ctx context.Context, id, name, path string) (*Project, error) {
	if id == "" {
		id = uuid.New().String()
	}

	// Resolve to absolute path
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve path: %w", err)
	}

	info, isGit := resolveGitRepoInfo(ctx, absPath)

	// Dedupe: same path already registered -> return (and upgrade) the
	// existing record.
	existing, err := pm.store.GetProjectByPath(ctx, absPath)
	if err == nil && existing != nil {
		changed := false
		if name != "" && existing.Name != name {
			existing.Name = name
			changed = true
		}
		if pm.applyGitProbe(existing, absPath, info, isGit) {
			changed = true
		}
		if changed {
			if err := pm.store.UpdateProject(ctx, existing); err != nil {
				return nil, fmt.Errorf("update project: %w", err)
			}
		}
		return existing, nil
	}

	// Identity dedupe by normalized git_url: a second clone/worktree of the
	// same remote resolves to the existing project row.
	if isGit && info.URL != "" {
		if existing, ok, err := pm.store.GetProjectByGitURL(ctx, info.URL); err != nil {
			return nil, fmt.Errorf("lookup project by git url: %w", err)
		} else if ok && existing != nil {
			if name != "" && existing.Name != name {
				existing.Name = name
				if err := pm.store.UpdateProject(ctx, existing); err != nil {
					return nil, fmt.Errorf("update project: %w", err)
				}
			}
			return existing, nil
		}
	}

	p := &Project{
		ID:        id,
		Name:      name,
		Mode:      ModeLocal,
		LocalPath: absPath,
		Status:    "active",
	}
	if isGit {
		p.Mode = ModeGit
		p.GitRoot = info.Root
		p.GitURL = info.URL
		p.Branch = pm.branchOrDefault(info.Branch)
	}

	if err := pm.store.CreateProject(ctx, p); err != nil {
		return nil, fmt.Errorf("store project: %w", err)
	}
	return p, nil
}

// applyGitProbe upgrades/refreshes an existing project row from a git probe.
// It reports whether any field changed. A local project is never downgraded
// (a temporarily missing .git must not lose ModeGit); a local project that
// gains a git repo is upgraded to ModeGit with its git identity populated.
func (pm *ProjectManager) applyGitProbe(p *Project, _ string, info *gitRepoInfo, isGit bool) bool {
	if !isGit {
		return false
	}
	changed := false
	if p.Mode != ModeGit {
		p.Mode = ModeGit
		changed = true
	}
	if p.GitRoot != info.Root {
		p.GitRoot = info.Root
		changed = true
	}
	if info.URL != "" && p.GitURL != info.URL {
		p.GitURL = info.URL
		changed = true
	}
	if info.Branch != "" && p.Branch != info.Branch {
		p.Branch = info.Branch
		changed = true
	}
	return changed
}

// Unregister removes a project from the store. It does not delete files.
func (pm *ProjectManager) Unregister(ctx context.Context, id string) error {
	return pm.store.DeleteProject(ctx, id)
}

// Get retrieves a project by ID.
func (pm *ProjectManager) Get(ctx context.Context, id string) (*Project, error) {
	return pm.store.GetProject(ctx, id)
}

// List returns all registered projects.
func (pm *ProjectManager) List(ctx context.Context) ([]*Project, error) {
	return pm.store.ListProjects(ctx)
}

// DetectFromPath resolves path to the git project containing it using the
// shared walk-up resolver (resolveGitRepoInfo). If the repo is not already
// known it is auto-registered. Identity is the normalized git_url when the
// repo has an origin remote; repos without a remote fall back to path lookup.
func (pm *ProjectManager) DetectFromPath(ctx context.Context, path string) (*Project, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve path: %w", err)
	}

	info, ok := resolveGitRepoInfo(ctx, absPath)
	if !ok {
		return nil, fmt.Errorf("no git repository found above %s", absPath)
	}
	return pm.detectOrRegisterGit(ctx, info)
}

// detectOrRegisterGit returns the existing project for a resolved git repo or
// auto-registers a new one. Shared by DetectFromPath and CreateOrResolve.
func (pm *ProjectManager) detectOrRegisterGit(ctx context.Context, info *gitRepoInfo) (*Project, error) {
	// Identity is the normalized git_url: two clones of one remote collapse
	// to one project row.
	if info.URL != "" {
		existing, ok, err := pm.store.GetProjectByGitURL(ctx, info.URL)
		if err != nil {
			return nil, fmt.Errorf("lookup project by git url: %w", err)
		}
		if ok && existing != nil {
			return existing, nil
		}
	}

	// Path / git-root lookup covers repos without an origin remote.
	if existing, err := pm.store.GetProjectByPath(ctx, info.Root); err == nil && existing != nil {
		return existing, nil
	}
	if existing, err := pm.store.GetProjectByGitRoot(ctx, info.Root); err == nil && existing != nil {
		return existing, nil
	}

	// Auto-register.
	name := filepath.Base(info.Root)
	branch := pm.branchOrDefault(info.Branch)
	id := uuid.New().String()
	p := &Project{
		ID:        id,
		Name:      name,
		Mode:      ModeGit,
		GitURL:    info.URL,
		Branch:    branch,
		LocalPath: info.Root,
		GitRoot:   info.Root,
		Status:    "active",
	}

	if err := pm.store.CreateProject(ctx, p); err != nil {
		// A concurrent insert may have won the git_url unique index; reuse it.
		if info.URL != "" {
			if existing, ok, lerr := pm.store.GetProjectByGitURL(ctx, info.URL); lerr == nil && ok && existing != nil {
				return existing, nil
			}
		}
		return nil, fmt.Errorf("auto-register project: %w", err)
	}

	pm.logger.Info("auto-detected and registered project",
		"id", id,
		"name", name,
		"path", info.Root,
	)
	return p, nil
}

// Status returns the runtime git status of a project.
func (pm *ProjectManager) Status(ctx context.Context, id string) (*ProjectStatus, error) {
	p, err := pm.store.GetProject(ctx, id)
	if err != nil {
		return nil, err
	}

	status := &ProjectStatus{}

	// Current branch
	status.Branch = pm.currentBranch(ctx, p.LocalPath)

	// Dirty check (porcelain output)
	out, _ := pm.gitOutput(ctx, p.LocalPath, "status", "--porcelain")
	lines := strings.TrimSpace(out)
	if lines != "" {
		status.Dirty = true
		status.ModifiedFiles = len(strings.Split(lines, "\n"))
	}

	// Ahead/behind
	if status.Branch != "" {
		aheadBehind, _ := pm.gitOutput(ctx, p.LocalPath, "rev-list", "--left-right", "--count", "origin/"+status.Branch+"...HEAD")
		parts := strings.Fields(aheadBehind)
		if len(parts) == 2 {
			// --left-right: left = commits in origin but not local (behind),
			// right = commits in local but not origin (ahead).
			// A parse failure leaves the zero value, which is the desired
			// default when git's output is malformed.
			status.Behind, _ = strconv.Atoi(parts[0])
			status.Ahead, _ = strconv.Atoi(parts[1])
		}
	}

	return status, nil
}

// Sync performs a git pull on the project.
func (pm *ProjectManager) Sync(ctx context.Context, id string) error {
	p, err := pm.store.GetProject(ctx, id)
	if err != nil {
		return err
	}
	if p.Mode != ModeGit {
		return fmt.Errorf("cannot sync non-git project %s", id)
	}

	if err := pm.runGit(ctx, p.LocalPath, "pull", "--ff-only"); err != nil {
		return fmt.Errorf("git pull: %w", err)
	}

	// Update last_sync
	p.LastSync = pm.now()
	return pm.store.UpdateProject(ctx, p)
}

// now returns the current time in UTC.
func (pm *ProjectManager) now() time.Time {
	return time.Now().UTC()
}

// ---------- git helpers ----------

// gitProbeTimeout bounds the git probe commands the resolver runs so a hung
// git process can never stall project resolution/session creation.
const gitProbeTimeout = 5 * time.Second

// gitRepoInfo is the git identity resolved for a directory by the single
// walk-up resolver (resolveGitRepoInfo).
type gitRepoInfo struct {
	Root   string // absolute repo root (lexical path when it matches the on-disk repo)
	Branch string // current branch; "" on detached HEAD
	URL    string // normalized origin remote URL; "" when no origin remote
}

// resolveGitRepoInfo is THE single walk-up resolver shared by CreateOrResolve,
// DetectFromPath and RegisterLocal: it walks up from absPath looking for a
// .git entry (directory or worktree file), then asks git for the repo root
// (`rev-parse --show-toplevel`), the current branch (`symbolic-ref --short
// HEAD`; detached HEAD -> "") and the normalized origin remote URL. Any git
// failure degrades to ok=false (ModeLocal behavior); it never panics.
func resolveGitRepoInfo(ctx context.Context, absPath string) (*gitRepoInfo, bool) {
	if absPath == "" {
		return nil, false
	}
	clean := filepath.Clean(absPath)
	// A nonexistent path cannot be inside a work tree; avoid walking up from
	// a phantom path into an unrelated parent repository.
	if fi, err := os.Stat(clean); err != nil || !fi.IsDir() {
		return nil, false
	}

	// Walk up looking for .git (dir for a repo, file for a worktree/submodule).
	found := ""
	dir := clean
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			found = dir
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break // reached filesystem root
		}
		dir = parent
	}
	if found == "" {
		return nil, false
	}

	if ctx == nil {
		ctx = context.Background()
	}
	root, err := gitOutputTimeout(ctx, found, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, false // git unavailable/broken -> degrade to local
	}
	root = filepath.Clean(strings.TrimSpace(root))
	if root == "" || root == "." {
		return nil, false
	}
	// git resolves symlinked paths (e.g. /var -> /private/var on macOS); when
	// the walked-up directory IS the repo root, keep the caller's lexical
	// path so LocalPath/GitRoot match the path the user passed.
	if resolved, rerr := filepath.EvalSymlinks(found); rerr == nil && resolved == root {
		root = found
	}

	branch, _ := gitOutputTimeout(ctx, root, "symbolic-ref", "--short", "HEAD")
	rawURL, _ := gitOutputTimeout(ctx, root, "remote", "get-url", "origin")

	return &gitRepoInfo{
		Root:   root,
		Branch: strings.TrimSpace(branch),
		URL:    NormalizeGitURL(strings.TrimSpace(rawURL)),
	}, true
}

// ProbeGitInfo exposes the shared walk-up git probe to other packages
// (services, session): it wraps resolveGitRepoInfo and returns the repo root
// and current branch ("" on detached HEAD). A non-git or non-existent
// directory, or any git failure, degrades to ok=false.
func ProbeGitInfo(ctx context.Context, dir string) (root, branch string, ok bool) {
	info, isGit := resolveGitRepoInfo(ctx, dir)
	if !isGit || info == nil {
		return "", "", false
	}
	return info.Root, info.Branch, true
}

// gitOutputTimeout runs a git command with the probe timeout, returning stdout.
//
// The inherited environment is scrubbed of git repository-discovery overrides
// (GIT_DIR, GIT_WORK_TREE, GIT_INDEX_FILE, ...): when meept runs inside another
// repository's hook or any tool that exports these, the probe would resolve
// the caller's repository instead of dir — a project directory with its own
// .git then read as non-git/local (delegate-seam session-fork gate: project
// mode "local" under a linked-worktree pre-push hook).
func gitOutputTimeout(ctx context.Context, dir string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, gitProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = gitProbeEnv()
	out, err := cmd.Output()
	return string(out), err
}

// gitProbeEnv returns the process environment without git repository discovery
// overrides, so a probe always discovers the repository at dir.
func gitProbeEnv() []string {
	drop := map[string]bool{
		"GIT_DIR":                          true,
		"GIT_WORK_TREE":                    true,
		"GIT_INDEX_FILE":                   true,
		"GIT_COMMON_DIR":                   true,
		"GIT_OBJECT_DIRECTORY":             true,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
		"GIT_PREFIX":                       true,
		"GIT_NAMESPACE":                    true,
	}
	env := os.Environ()
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if i := strings.IndexByte(kv, '='); i > 0 && drop[kv[:i]] {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// currentBranch returns the checked-out branch name for dir via
// `git symbolic-ref --short HEAD` ("" on detached HEAD or git failure).
func (pm *ProjectManager) currentBranch(ctx context.Context, dir string) string {
	if ctx == nil {
		ctx = context.Background()
	}
	out, err := gitOutputTimeout(ctx, dir, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// branchOrDefault returns branch, else the configured default, else "main".
func (pm *ProjectManager) branchOrDefault(branch string) string {
	if branch != "" {
		return branch
	}
	if pm.cfg.DefaultBranch != "" {
		return pm.cfg.DefaultBranch
	}
	return "main"
}

func (pm *ProjectManager) runGit(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, string(out))
	}
	return nil
}

func (pm *ProjectManager) gitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.Output()
	return string(out), err
}

// TouchRecent updates the recents table for a project path.
func (pm *ProjectManager) TouchRecent(ctx context.Context, path string) error {
	if pm.recentsStore == nil {
		return nil // recents not wired, silently ignore
	}
	return pm.recentsStore.TouchRecent(ctx, path)
}

// ListRecents returns the top N recent project paths.
func (pm *ProjectManager) ListRecents(ctx context.Context, limit int) ([]string, error) {
	if pm.recentsStore == nil {
		return nil, nil
	}
	return pm.recentsStore.ListRecents(ctx, limit)
}

// RecentsStore returns the internal recents store for scheduled maintenance.
// Returns nil if recents was not wired during construction.
func (pm *ProjectManager) RecentsStore() *RecentsStore {
	return pm.recentsStore
}

// ---------- sidecar helpers ----------

// sidecarDir is the subdirectory inside a project for meept metadata.
const sidecarDir = ".meept"

// sidecarFile is the filename storing the project's UUID.
const sidecarFile = "project_id"

// sidecarPath returns the full path to the sidecar file for a project directory.
func sidecarPath(projectDir string) string {
	return filepath.Join(projectDir, sidecarDir, sidecarFile)
}

// WriteSidecarID writes the project's UUID into .meept/project_id inside
// the project directory. Creates .meept/ if it doesn't exist.
func (pm *ProjectManager) WriteSidecarID(projectDir, projectID string) error {
	meeptDir := filepath.Join(projectDir, sidecarDir)
	if err := os.MkdirAll(meeptDir, 0o755); err != nil {
		return fmt.Errorf("create sidecar dir: %w", err)
	}
	data := []byte(projectID)
	if err := os.WriteFile(sidecarPath(projectDir), data, 0o644); err != nil {
		return fmt.Errorf("write sidecar: %w", err)
	}
	return nil
}

// ReadSidecarID reads the project UUID from .meept/project_id. Returns
// empty string if the file does not exist (not an error).
func (pm *ProjectManager) ReadSidecarID(projectDir string) (string, error) {
	data, err := os.ReadFile(sidecarPath(projectDir))
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("read sidecar: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}

// ---------- active project management ----------

// GetActive returns the currently active project, or nil if none.
func (pm *ProjectManager) GetActive(ctx context.Context) (*Project, error) {
	return pm.store.GetActive(ctx)
}

// DeactivateActive sets all active projects to inactive.
func (pm *ProjectManager) DeactivateActive(ctx context.Context) error {
	return pm.store.DeactivateActive(ctx)
}

// EnsureDefault ensures at least one active project exists. If none exists,
// creates a new project under base_dir/<short-uuid>, initializes git, writes
// the sidecar, and registers it as active. If an active project already
// exists, returns it without creating a new one.
func (pm *ProjectManager) EnsureDefault(ctx context.Context) (*Project, error) {
	// Check if an active project already exists.
	existing, err := pm.GetActive(ctx)
	if err != nil {
		return nil, fmt.Errorf("check active project: %w", err)
	}
	if existing != nil {
		// Verify the active project's directory still exists. If it was
		// removed externally, deactivate it and create a new default.
		if _, statErr := os.Stat(existing.LocalPath); statErr != nil {
			pm.logger.Warn("active project directory missing, creating new default",
				"project_id", existing.ID,
				"path", existing.LocalPath,
				"stat_error", statErr,
			)
			if err := pm.DeactivateActive(ctx); err != nil {
				pm.logger.Warn("failed to deactivate stale project", "error", err)
			}
			// Fall through to create a new default.
		} else {
			return existing, nil
		}
	}

	// Generate a short hex ID (8 chars = 4 bytes, enough for uniqueness
	// within a single user's project directory).
	shortID := pm.generateShortID()
	localPath := filepath.Join(pm.cfg.BaseDir, shortID)

	// Create the directory.
	if err := os.MkdirAll(localPath, 0o755); err != nil {
		return nil, fmt.Errorf("create project dir: %w", err)
	}

	// Initialize git.
	if err := pm.runGit(ctx, localPath, "init"); err != nil {
		return nil, fmt.Errorf("git init: %w", err)
	}

	// Set default branch.
	branch := pm.cfg.DefaultBranch
	if branch == "" {
		branch = "main"
	}
	// Configure git to use the desired default branch.
	_ = pm.runGit(ctx, localPath, "symbolic-ref", "HEAD", "refs/heads/"+branch)

	// Configure user if not set (best-effort, ignore errors).
	_ = pm.runGit(ctx, localPath, "config", "user.email", "meept@local")
	_ = pm.runGit(ctx, localPath, "config", "user.name", "meept")

	// Write sidecar.
	if err := pm.WriteSidecarID(localPath, shortID); err != nil {
		return nil, fmt.Errorf("write sidecar: %w", err)
	}

	p := &Project{
		ID:        shortID,
		Name:      shortID,
		Mode:      ModeGit,
		LocalPath: localPath,
		GitRoot:   localPath,
		Branch:    branch,
		Status:    "active",
	}

	if err := pm.store.CreateProject(ctx, p); err != nil {
		return nil, fmt.Errorf("create default project: %w", err)
	}

	pm.logger.Info("created default project",
		"id", shortID,
		"path", localPath,
	)

	return p, nil
}

// generateShortID returns an 8-character hex string using crypto/rand.
func (pm *ProjectManager) generateShortID() string {
	b := make([]byte, 4)
	if _, err := crypto_rand.Read(b); err != nil {
		return "00000000"
	}
	return hex.EncodeToString(b)
}

// ---------- project resolution ----------

// CreateOrResolve resolves a user-provided project argument.
//
//   - Absolute path with .git -> DetectFromPath (auto-register or return existing)
//   - Absolute path without .git -> check for sidecar (adopt if found),
//     otherwise RegisterLocal
//   - Shorthand name (not absolute) -> resolve to base_dir/<name>, mkdir -p,
//     git init if no .git, write sidecar, register as git project
//
// For all paths, if a sidecar file exists inside the directory, the project
// is adopted (DB local_path and name updated) rather than re-registered.
func (pm *ProjectManager) CreateOrResolve(ctx context.Context, arg string) (*Project, error) {
	// Check if arg is an absolute path.
	if filepath.IsAbs(arg) {
		absPath, err := filepath.Abs(arg)
		if err != nil {
			return nil, fmt.Errorf("resolve path: %w", err)
		}

		// Shared walk-up git resolver: one probe serves sidecar adoption,
		// git auto-registration and local fallback alike.
		info, isGit := resolveGitRepoInfo(ctx, absPath)

		// Check for sidecar — enables adoption of renamed directories.
		sidecarID, err := pm.ReadSidecarID(absPath)
		if err != nil {
			return nil, fmt.Errorf("read sidecar: %w", err)
		}

		if sidecarID != "" {
			// Sidecar exists — look up in DB.
			existing, err := pm.store.GetProject(ctx, sidecarID)
			if err == nil && existing != nil {
				// Adopt: update path, name and git identity if changed.
				name := filepath.Base(absPath)
				changed := false
				if existing.LocalPath != absPath {
					existing.LocalPath = absPath
					changed = true
				}
				if existing.Name != name {
					existing.Name = name
					changed = true
				}
				if pm.applyGitProbe(existing, absPath, info, isGit) {
					changed = true
				}
				if changed {
					if err := pm.store.UpdateProject(ctx, existing); err != nil {
						return nil, fmt.Errorf("adopt project path: %w", err)
					}
				}
				return existing, nil
			}
			// Sidecar exists but project not in DB — re-register with the
			// sidecar's UUID.
			name := filepath.Base(absPath)
			p := &Project{
				ID:        sidecarID,
				Name:      name,
				Mode:      ModeLocal,
				LocalPath: absPath,
				Branch:    pm.branchOrDefault(""),
				Status:    "active",
			}
			if isGit {
				p.Mode = ModeGit
				p.GitRoot = info.Root
				p.GitURL = info.URL
				p.Branch = pm.branchOrDefault(info.Branch)
			}
			if err := pm.store.CreateProject(ctx, p); err != nil {
				return nil, fmt.Errorf("re-register from sidecar: %w", err)
			}
			return p, nil
		}

		// No sidecar: the shared walk-up resolver decides. A git repo (or
		// any subdirectory inside one) resolves to the repo-root project;
		// anything else keeps the existing local-path behavior.
		if isGit {
			return pm.detectOrRegisterGit(ctx, info)
		}

		name := filepath.Base(absPath)
		return pm.RegisterLocal(ctx, "", name, absPath)
	}

	// Shorthand name: resolve to base_dir/<arg>.
	// Reject names containing path separators or '..' to prevent traversal
	// outside base_dir (same threat model as RegisterGit's id guard).
	if err := validateShortName(arg); err != nil {
		return nil, err
	}
	localPath := filepath.Join(pm.cfg.BaseDir, arg)

	// Check if directory already exists with a sidecar.
	sidecarID, _ := pm.ReadSidecarID(localPath)
	if sidecarID != "" {
		existing, err := pm.store.GetProject(ctx, sidecarID)
		if err == nil && existing != nil {
			return existing, nil
		}
	}

	// Check if already registered by path.
	existing, err := pm.store.GetProjectByPath(ctx, localPath)
	if err == nil && existing != nil {
		return existing, nil
	}

	return pm.MintGitProject(ctx, localPath, arg)
}

// MintGitProject provisions a project directory and registers it: mkdir,
// git init (when no .git), sidecar write, store register. This is the
// SHORTHAND lane's tail of CreateOrResolve, extracted so the auto-project
// mint (absolute root/<slug> dirs, whose lane skips the shorthand branch)
// provisions identically — one mint implementation, never a fork.
// Idempotent-ish: an already-registered path is caught by the caller's
// GetProjectByPath probe; an existing sidecar reuses its project id.
func (pm *ProjectManager) MintGitProject(ctx context.Context, localPath, name string) (*Project, error) {
	// Already registered (or adopted via sidecar): return as-is.
	if existing, err := pm.store.GetProjectByPath(ctx, localPath); err == nil && existing != nil {
		return existing, nil
	}
	if sidecarID, _ := pm.ReadSidecarID(localPath); sidecarID != "" {
		if existing, err := pm.store.GetProject(ctx, sidecarID); err == nil && existing != nil {
			return existing, nil
		}
	}

	// Create directory, git init, write sidecar, register.
	if err := os.MkdirAll(localPath, 0o755); err != nil {
		return nil, fmt.Errorf("create project dir: %w", err)
	}

	// Initialize git if .git doesn't exist.
	if _, err := os.Stat(filepath.Join(localPath, ".git")); os.IsNotExist(err) {
		if err := pm.runGit(ctx, localPath, "init"); err != nil {
			return nil, fmt.Errorf("git init: %w", err)
		}
		branch := pm.cfg.DefaultBranch
		if branch == "" {
			branch = "main"
		}
		_ = pm.runGit(ctx, localPath, "symbolic-ref", "HEAD", "refs/heads/"+branch)
		_ = pm.runGit(ctx, localPath, "config", "user.email", "meept@local")
		_ = pm.runGit(ctx, localPath, "config", "user.name", "meept")
	}

	// Determine branch.
	branch := pm.branchOrDefault(pm.currentBranch(ctx, localPath))

	// Use the sidecar ID if it exists, otherwise generate a new one.
	id, _ := pm.ReadSidecarID(localPath)
	if id == "" {
		id = pm.generateShortID()
	}

	// Write sidecar.
	if err := pm.WriteSidecarID(localPath, id); err != nil {
		return nil, fmt.Errorf("write sidecar: %w", err)
	}

	p := &Project{
		ID:        id,
		Name:      name,
		Mode:      ModeGit,
		LocalPath: localPath,
		GitRoot:   localPath,
		Branch:    branch,
		Status:    "active",
	}

	if err := pm.store.CreateProject(ctx, p); err != nil {
		return nil, fmt.Errorf("create project: %w", err)
	}

	pm.logger.Info("minted git project",
		"id", id,
		"name", name,
		"path", localPath,
	)

	return p, nil
}

// ---------- rename ----------

// Rename renames a project's directory and updates the DB.
// Only projects whose local_path is under base_dir can be renamed.
// The sidecar file travels with the directory. All sessions pointing
// at the old path are updated to the new path.
func (pm *ProjectManager) Rename(ctx context.Context, projectID, newName string) (*Project, error) {
	p, err := pm.store.GetProject(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("get project for rename: %w", err)
	}

	// Only allow renaming projects under base_dir.
	baseDir, err := filepath.Abs(pm.cfg.BaseDir)
	if err != nil {
		return nil, fmt.Errorf("resolve base_dir: %w", err)
	}
	projPath, err := filepath.Abs(p.LocalPath)
	if err != nil {
		return nil, fmt.Errorf("resolve project path: %w", err)
	}
	if !strings.HasPrefix(projPath, baseDir+string(filepath.Separator)) {
		return nil, fmt.Errorf("cannot rename external project %q: only projects under base_dir can be renamed", p.LocalPath)
	}

	// Reject new names containing path separators or '..' to prevent the
	// renamed directory from escaping base_dir.
	if err := validateShortName(newName); err != nil {
		return nil, fmt.Errorf("invalid new name: %w", err)
	}

	newPath := filepath.Join(baseDir, newName)
	oldPath := p.LocalPath

	// Move the directory.
	if err := os.Rename(p.LocalPath, newPath); err != nil {
		return nil, fmt.Errorf("rename directory: %w", err)
	}

	// Update DB.
	if err := pm.store.UpdateProjectPath(ctx, projectID, newPath, newName); err != nil {
		// Best-effort: try to move the directory back on DB failure.
		if rbErr := os.Rename(newPath, p.LocalPath); rbErr != nil {
			pm.logger.Warn("failed to rollback directory rename after DB error",
				"project_id", projectID,
				"new_path", newPath,
				"old_path", p.LocalPath,
				"db_error", err,
				"rollback_error", rbErr,
			)
		}
		return nil, fmt.Errorf("update project path in DB: %w", err)
	}

	// Update sessions pointing at old path. A failed follow-up must not be
	// reported as a successful rename: undo the DB row and move the directory
	// back, then return the error (the RPC answers the failure, never
	// "renamed" with sessions still pinned to the old path).
	if pm.sessionStore != nil {
		if err := pm.sessionStore.UpdateSessionsProjectPath(ctx, oldPath, newPath); err != nil {
			pm.logger.Warn("failed to update sessions after rename; rolling rename back",
				"project_id", projectID,
				"old_path", oldPath,
				"new_path", newPath,
				"error", err,
			)
			if rbErr := pm.store.UpdateProjectPath(ctx, projectID, oldPath, p.Name); rbErr != nil {
				return nil, fmt.Errorf("update sessions after rename: %w (project row rollback FAILED: %v; row stands at %q with sessions at %q)",
					err, rbErr, newPath, oldPath)
			}
			if rbErr := os.Rename(newPath, oldPath); rbErr != nil {
				return nil, fmt.Errorf("update sessions after rename: %w (directory rollback FAILED, tree still at %q: %v)",
					err, newPath, rbErr)
			}
			return nil, fmt.Errorf("update sessions after rename: %w (rename rolled back; nothing was renamed)", err)
		}
	}

	p.LocalPath = newPath
	p.Name = newName

	pm.logger.Info("renamed project",
		"id", projectID,
		"old_path", oldPath,
		"new_path", newPath,
		"new_name", newName,
	)

	return p, nil
}

// SetStatus updates a project's status.
func (pm *ProjectManager) SetStatus(ctx context.Context, id, status string) error {
	p, err := pm.store.GetProject(ctx, id)
	if err != nil {
		return err
	}
	p.Status = status
	return pm.store.UpdateProject(ctx, p)
}

// Config returns the project manager's configuration.
func (pm *ProjectManager) Config() config.ProjectsConfig {
	return pm.cfg
}

// Branch operations are in manager_branches.go
