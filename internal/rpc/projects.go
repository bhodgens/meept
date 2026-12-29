package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/project"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/pkg/models"
)

// ArtifactInvalidator is called when a session's project binding changes.
// Implementations should invalidate cached artifacts for the old project path.
type ArtifactInvalidator interface {
	InvalidateCache(dir string)
}

// ReadDirRequest is the request for project.readdir RPC.
type ReadDirRequest struct {
	Prefix string `json:"prefix"`
}

// ReadDirResponse is the response for project.readdir RPC.
type ReadDirResponse struct {
	Recents  []string `json:"recents"`
	Matches  []string `json:"matches"`
	GitRoots []string `json:"git_roots"`
}

// ProjectHandler provides native RPC methods for project management.
type ProjectHandler struct {
	pm           *project.ProjectManager
	sessionStore session.Store
	artifactInv  ArtifactInvalidator
	msgBus       *bus.MessageBus
	logger       *slog.Logger
}

// NewProjectHandler creates a new project handler.
func NewProjectHandler(pm *project.ProjectManager, store session.Store) *ProjectHandler {
	return &ProjectHandler{pm: pm, sessionStore: store, logger: slog.Default()}
}

// SetArtifactInvalidator sets the artifact invalidator called when a session's project changes.
func (h *ProjectHandler) SetArtifactInvalidator(inv ArtifactInvalidator) {
	if h == nil {
		return
	}
	h.artifactInv = inv
}

// SetMessageBus wires the message bus for project lifecycle events.
func (h *ProjectHandler) SetMessageBus(b *bus.MessageBus) {
	if h == nil {
		return
	}
	h.msgBus = b
}

// pm returns the ProjectManager or an error if not available.
func (h *ProjectHandler) pmOrErr() (*project.ProjectManager, error) {
	if h.pm == nil {
		return nil, fmt.Errorf("project manager not available")
	}
	return h.pm, nil
}

// RegisterProjectMethods registers all project RPC methods on the server.
func (h *ProjectHandler) RegisterProjectMethods(server *Server) {
	server.RegisterHandler("project.list", h.handleList)
	server.RegisterHandler("project.get", h.handleGet)
	server.RegisterHandler("project.register", h.handleRegister)
	server.RegisterHandler("project.unregister", h.handleUnregister)
	server.RegisterHandler("project.set", h.handleSet)
	server.RegisterHandler("project.sync", h.handleSync)
	server.RegisterHandler("project.status", h.handleStatus)
	server.RegisterHandler("project.detect", h.handleDetect)
	server.RegisterHandler("project.readdir", h.handleReadDir)
	server.RegisterHandler("project.rename", h.handleRename)
	server.RegisterHandler("project.rebind", h.handleProjectRebind)
	server.RegisterHandler("project.mkdir", h.handleProjectMkdir)
	server.RegisterHandler("project.worktree.create", h.handleWorktreeCreate)
	server.RegisterHandler("project.worktree.remove", h.handleWorktreeRemove)
	server.RegisterHandler("project.scratch.set", h.handleScratchSet)
}

// handleList handles project.list RPC calls.
func (h *ProjectHandler) handleList(ctx context.Context, params json.RawMessage) (any, error) {
	pm, err := h.pmOrErr()
	if err != nil {
		return nil, err
	}

	projects, err := pm.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}

	// The per-install scratch override rides each row out-of-band (C6,
	// ruling 3a): project.Project carries no serialized scratch field,
	// so nothing here can leak it into a sync path.
	encoded := make([]map[string]any, 0, len(projects))
	for _, p := range projects {
		m, err := h.withScratch(ctx, p)
		if err != nil {
			return nil, err
		}
		encoded = append(encoded, m)
	}

	return map[string]any{
		"projects":  encoded,
		RPCKeyCount: len(encoded),
	}, nil
}

// handleGet handles project.get RPC calls.
func (h *ProjectHandler) handleGet(ctx context.Context, params json.RawMessage) (any, error) {
	pm, err := h.pmOrErr()
	if err != nil {
		return nil, err
	}

	var req struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if req.ID == "" {
		return nil, fmt.Errorf("id is required")
	}

	p, err := pm.Get(ctx, req.ID)
	if err != nil {
		return nil, fmt.Errorf("get project: %w", err)
	}
	// The per-install scratch override rides the payload out-of-band
	// (C6, ruling 3a): project.Project carries no serialized scratch
	// field, so nothing here can leak it into a sync path.
	return h.withScratch(ctx, p)
}

// handleRegister handles project.register RPC calls.
func (h *ProjectHandler) handleRegister(ctx context.Context, params json.RawMessage) (any, error) {
	pm, err := h.pmOrErr()
	if err != nil {
		return nil, err
	}

	var req struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		GitURL    string `json:"git_url"`
		LocalPath string `json:"local_path"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if req.Name == "" {
		return nil, fmt.Errorf("name is required")
	}

	var p *project.Project
	if req.GitURL != "" {
		p, err = pm.RegisterGit(ctx, req.ID, req.Name, req.GitURL)
	} else if req.LocalPath != "" {
		p, err = pm.RegisterLocal(ctx, req.ID, req.Name, req.LocalPath)
	} else {
		return nil, fmt.Errorf("git_url or local_path is required")
	}
	if err != nil {
		return nil, fmt.Errorf("register project: %w", err)
	}

	h.publishProjectChanged("", p.LocalPath)

	return p, nil
}

// handleUnregister handles project.unregister RPC calls.
func (h *ProjectHandler) handleUnregister(ctx context.Context, params json.RawMessage) (any, error) {
	pm, err := h.pmOrErr()
	if err != nil {
		return nil, err
	}

	var req struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if req.ID == "" {
		return nil, fmt.Errorf("id is required")
	}

	if err := pm.Unregister(ctx, req.ID); err != nil {
		return nil, fmt.Errorf("unregister project: %w", err)
	}

	// Cross-DB cleanup (C-B2): clear dangling session references to the
	// removed project so no session keeps pointing at a dead project id.
	if h.sessionStore != nil {
		if clearer, ok := h.sessionStore.(session.ProjectRefClearer); ok && clearer != nil {
			if n, cerr := clearer.ClearProjectRef(ctx, req.ID); cerr != nil {
				h.logger.Warn("project.unregister: failed to clear session project refs",
					"project_id", req.ID, "error", cerr)
			} else if n > 0 {
				h.logger.Info("project.unregister: cleared session project refs",
					"project_id", req.ID, "sessions", n)
			}
		}
	}

	// Removing a project can change which project is active.
	h.publishProjectChanged("", "")

	return map[string]string{
		RPCKeyStatus: "unregistered",
	}, nil
}

// handleSet handles project.set RPC calls - binds a project to a session.
func (h *ProjectHandler) handleSet(ctx context.Context, params json.RawMessage) (any, error) {
	pm, err := h.pmOrErr()
	if err != nil {
		return nil, err
	}

	var req struct {
		SessionID string `json:"session_id"`
		ProjectID string `json:"project_id"`
		Path      string `json:"path"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}

	var p *project.Project

	// NOTE: We intentionally do NOT call pm.DeactivateActive(ctx) here.
	// A project being bound to one session does not require it to be the
	// globally "active" project, and deactivating all other projects would
	// reset every other session's displayed project (B1). The session
	// binding via h.sessionStore.SetProject() is sufficient. We still mark
	// this project as active so new sessions have a sensible default.

	if req.Path != "" {
		// Expand ~ in the path before resolving (B4).
		req.Path = expandTilde(req.Path)
		// Use CreateOrResolve which handles both shorthand names and
		// absolute paths, including sidecar-based adoption.
		p, err = pm.CreateOrResolve(ctx, req.Path)
		if err != nil {
			return nil, fmt.Errorf("resolve project: %w", err)
		}
	} else if req.SessionID == "" || req.ProjectID == "" {
		return nil, fmt.Errorf("session_id and project_id, or path, are required")
	} else {
		// Verify project exists
		p, err = pm.Get(ctx, req.ProjectID)
		if err != nil {
			return nil, fmt.Errorf("get project: %w", err)
		}
	}

	// GAP FIX: After resolving/creating the project, reject session binding
	// when session_id is empty. Without this, SetProject would be called with
	// an empty sessionID, silently binding the project to a bogus session key.
	if req.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}

	// Mark this project as active so new sessions have a default project.
	// CreateOrResolve may have already set it, but for existing projects
	// returned from Get we set it here. Other projects are left untouched
	// so they remain visible/detected for their own sessions (B1).
	p.Status = "active"
	if err := pm.SetStatus(ctx, p.ID, "active"); err != nil {
		h.logger.Warn("failed to set project active", "error", err)
	}

	// Bind to session
	if h.sessionStore == nil {
		return nil, fmt.Errorf("session store not available")
	}

	// Capture old project path before update so we can invalidate its artifact cache.
	var oldProjectPath string
	if existing := h.sessionStore.Get(req.SessionID); existing != nil {
		oldProjectPath = existing.ProjectPath
	}

	if err := h.sessionStore.SetProject(req.SessionID, p.ID, p.LocalPath); err != nil {
		return nil, fmt.Errorf("set project: %w", err)
	}

	// Invalidate cached artifacts for the old project path.
	if h.artifactInv != nil && oldProjectPath != "" && oldProjectPath != p.LocalPath {
		h.artifactInv.InvalidateCache(oldProjectPath)
	}

	// Touch recents so the /project typeahead surface remembers this path.
	if err := pm.TouchRecent(ctx, p.LocalPath); err != nil {
		h.logger.Warn("project.set: TouchRecent failed", "error", err, "path", p.LocalPath)
	}

	h.publishProjectChanged(req.SessionID, p.LocalPath)

	return map[string]any{
		RPCKeyStatus: "bound",
		"session_id": req.SessionID,
		"project_id": p.ID,
		"path":       p.LocalPath,
	}, nil
}

// publishProjectChanged emits the project.set lifecycle event so subscribers
// whose state follows the active project (agent working directories, the
// prompt service's project tier) re-read it. Registering or unregistering a
// project can also change which project is active, so those handlers publish
// too, with an empty session and path: subscribers read the active project
// themselves and ignore the payload. Safe to call with no bus wired.
func (h *ProjectHandler) publishProjectChanged(sessionID, path string) {
	if h.msgBus == nil {
		return
	}
	busMsg, err := models.NewBusMessage("project.set", "rpc.project.set", map[string]string{
		"session_id": sessionID,
		"path":       path,
	})
	if err == nil {
		h.msgBus.Publish("project.set", busMsg)
	}
}

// handleSync handles project.sync RPC calls.
func (h *ProjectHandler) handleSync(ctx context.Context, params json.RawMessage) (any, error) {
	pm, err := h.pmOrErr()
	if err != nil {
		return nil, err
	}

	var req struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if req.ID == "" {
		return nil, fmt.Errorf("id is required")
	}

	if err := pm.Sync(ctx, req.ID); err != nil {
		return nil, fmt.Errorf("sync project: %w", err)
	}

	return map[string]string{
		RPCKeyStatus: "synced",
	}, nil
}

// handleStatus handles project.status RPC calls.
func (h *ProjectHandler) handleStatus(ctx context.Context, params json.RawMessage) (any, error) {
	pm, err := h.pmOrErr()
	if err != nil {
		return nil, err
	}

	var req struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if req.ID == "" {
		return nil, fmt.Errorf("id is required")
	}

	status, err := pm.Status(ctx, req.ID)
	if err != nil {
		return nil, fmt.Errorf("project status: %w", err)
	}
	return status, nil
}

// handleDetect handles project.detect RPC calls.
func (h *ProjectHandler) handleDetect(ctx context.Context, params json.RawMessage) (any, error) {
	pm, err := h.pmOrErr()
	if err != nil {
		return nil, err
	}

	var req struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if req.Path == "" {
		return nil, fmt.Errorf("path is required")
	}

	// Expand ~ in the path before detection (B4).
	req.Path = expandTilde(req.Path)

	p, err := pm.DetectFromPath(ctx, req.Path)
	if err != nil {
		return nil, fmt.Errorf("detect project: %w", err)
	}
	return p, nil
}

// handleReadDir handles project.readdir RPC calls.
func (h *ProjectHandler) handleReadDir(ctx context.Context, params json.RawMessage) (any, error) {
	pm, err := h.pmOrErr()
	if err != nil {
		return nil, err
	}

	var req ReadDirRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}

	// Get top 5 recents and filter by prefix.
	var filteredRecents []string
	recents, err := pm.ListRecents(ctx, 5)
	if err == nil {
		for _, r := range recents {
			if req.Prefix == "" || strings.Contains(r, req.Prefix) {
				filteredRecents = append(filteredRecents, r)
			}
		}
	}

	// Filesystem fallback when recents have no matches and prefix is non-empty.
	var matches, gitRoots []string
	if len(filteredRecents) == 0 && req.Prefix != "" {
		expanded := expandTilde(req.Prefix)
		entries, err := os.ReadDir(expanded)
		if err == nil {
			for i, entry := range entries {
				if i >= 50 {
					break
				}
				if !entry.IsDir() {
					continue
				}
				path := filepath.Join(expanded, entry.Name())
				matches = append(matches, path)
				gitRoot, _ := findGitRoot(path)
				gitRoots = append(gitRoots, gitRoot)
			}
		}
	}

	return &ReadDirResponse{
		Recents:  filteredRecents,
		Matches:  matches,
		GitRoots: gitRoots,
	}, nil
}

// expandTilde expands ~ to user home directory.
func expandTilde(path string) string {
	if strings.HasPrefix(path, "~") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, strings.TrimPrefix(path[1:], "/"))
	}
	return path
}

// findGitRoot walks up from path looking for .git.
func findGitRoot(path string) (string, error) {
	for {
		if _, err := os.Stat(filepath.Join(path, ".git")); err == nil {
			return path, nil
		}
		parent := filepath.Dir(path)
		if parent == path {
			return "", fmt.Errorf("no git root found")
		}
		path = parent
	}
}

// handleRename handles project.rename RPC calls.
func (h *ProjectHandler) handleRename(ctx context.Context, params json.RawMessage) (any, error) {
	pm, err := h.pmOrErr()
	if err != nil {
		return nil, err
	}

	var req struct {
		ID      string `json:"id"`
		NewName string `json:"new_name"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if req.ID == "" || req.NewName == "" {
		return nil, fmt.Errorf("id and new_name are required")
	}

	p, err := pm.Rename(ctx, req.ID, req.NewName)
	if err != nil {
		return nil, fmt.Errorf("rename project: %w", err)
	}

	return map[string]any{
		RPCKeyStatus: "renamed",
		"id":         p.ID,
		"name":       p.Name,
		"local_path": p.LocalPath,
	}, nil
}

// handleWorktreeCreate creates a git worktree for the session's project and
// binds it to the session. The session must already have a project set.
func (h *ProjectHandler) handleWorktreeCreate(ctx context.Context, params json.RawMessage) (any, error) {
	pm, err := h.pmOrErr()
	if err != nil {
		return nil, err
	}

	var req struct {
		SessionID string `json:"session_id"`
		ProjectID string `json:"project_id"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if req.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}

	// Fall back to the session's stored ProjectID if the caller did not supply one.
	projectID := req.ProjectID
	if projectID == "" {
		sess := h.sessionStore.Get(req.SessionID)
		if sess == nil {
			return nil, fmt.Errorf("session not found: %s", req.SessionID)
		}
		projectID = sess.ProjectID
	}
	if projectID == "" {
		return nil, fmt.Errorf("no project bound to session; set a project first")
	}

	wt, err := pm.CreateWorktree(ctx, projectID, req.SessionID, "")
	if err != nil {
		return nil, fmt.Errorf("create worktree: %w", err)
	}

	if h.sessionStore != nil {
		if err := h.sessionStore.SetWorktree(req.SessionID, wt.ID, wt.Path); err != nil {
			// Best-effort: the worktree exists on disk, we just failed to
			// record it on the session. Log and continue.
			h.logger.Warn("failed to set worktree on session", "error", err, "session", req.SessionID)
		}
	}

	return map[string]any{
		"worktree_id": wt.ID,
		"path":        wt.Path,
		"branch":      wt.Branch,
	}, nil
}

// handleWorktreeRemove releases the worktree bound to a session and clears the
// session's worktree association.
func (h *ProjectHandler) handleWorktreeRemove(ctx context.Context, params json.RawMessage) (any, error) {
	pm, err := h.pmOrErr()
	if err != nil {
		return nil, err
	}

	var req struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if req.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}

	sess := h.sessionStore.Get(req.SessionID)
	if sess == nil {
		return nil, fmt.Errorf("session not found: %s", req.SessionID)
	}
	if sess.WorktreeID == "" {
		return nil, fmt.Errorf("session has no worktree")
	}

	if err := pm.ReleaseWorktree(ctx, sess.WorktreeID); err != nil {
		return nil, fmt.Errorf("release worktree: %w", err)
	}

	if h.sessionStore != nil {
		if err := h.sessionStore.SetWorktree(req.SessionID, "", ""); err != nil {
			h.logger.Warn("failed to clear worktree on session", "error", err, "session", req.SessionID)
		}
	}

	return map[string]string{RPCKeyStatus: "removed"}, nil
}

// HandleReadDirForTest is an exported wrapper for handleReadDir used in integration tests.
func (h *ProjectHandler) HandleReadDirForTest(ctx context.Context, params json.RawMessage) (any, error) {
	return h.handleReadDir(ctx, params)
}

// HandleSetForTest is an exported wrapper for handleSet used in integration tests.
func (h *ProjectHandler) HandleSetForTest(ctx context.Context, params json.RawMessage) (any, error) {
	return h.handleSet(ctx, params)
}

// ProjectManagerForTest returns the ProjectManager for use in integration tests.
func (h *ProjectHandler) ProjectManagerForTest() *project.ProjectManager {
	return h.pm
}
