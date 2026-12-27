package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/session"
)

// rebindMaxIdleWindow is how recently a session must have carried a USER
// message to count as having live work for the rebind guard (same D11
// default the interactive window uses). A session idle longer than this
// with no worktree and no foreground flag is safe to repoint.
const rebindMaxIdleWindow = 5 * time.Minute

// projectRebindLive reports whether any session bound to projectID still
// has live work: an active worktree (on-disk agent state tied to the old
// tree), the client-declared Foreground flag, or a user message inside the
// interactive window (session.IsInteractive, D11). Follows the sweep
// referencer pattern: the predicate scans the session store the same way
// SweepAutoProjects consults its `referenced` callback — fail-safe (an
// unreadable store votes LIVE: refuse rather than repoint under unknown
// sessions).
func (h *ProjectHandler) projectRebindLive(projectID string) bool {
	if h.sessionStore == nil {
		return false
	}
	sessions, err := h.sessionStore.List()
	if err != nil {
		return true
	}
	for _, s := range sessions {
		if s == nil || s.ProjectID != projectID {
			continue
		}
		if s.WorktreeID != "" {
			return true
		}
		if s.Foreground {
			return true
		}
		if session.IsInteractive(s, time.Now(), rebindMaxIdleWindow) {
			return true
		}
	}
	return false
}

// handleProjectRebind handles project.rebind RPC calls: repoint a
// registered project at a different local directory.
//
// METADATA-ONLY MOVE (the store supports it): local_path is mutable via
// Store.UpdateProjectPath — the same writer the directory-rename flow
// uses — so the rebind updates the store row only; no files move. Bound
// sessions:
//
//   - Sessions with live work (active worktree / foreground / user
//     message inside the interactive window) REFUSE the rebind here —
//     the guard runs BEFORE the store write, so a running agent's
//     session workdir is never repointed out from under it.
//   - Idle sessions bound to the old path FOLLOW the project via the
//     bulk project_path update (SessionPathUpdater) inside
//     ProjectManager.Rebind — best-effort, same as rename.
//
// A session carrying its own worktree can never reach the follow path:
// WorktreeID != "" is exactly the first live-work predicate.
func (h *ProjectHandler) handleProjectRebind(ctx context.Context, params json.RawMessage) (any, error) {
	pm, err := h.pmOrErr()
	if err != nil {
		return nil, err
	}

	var req struct {
		ID   string `json:"id"`
		Path string `json:"path"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if req.ID == "" || strings.TrimSpace(req.Path) == "" {
		return nil, fmt.Errorf("id and path are required")
	}
	req.Path = expandTilde(req.Path)

	// LIVE-WORK GUARD: refuse while any session with live work is bound
	// to the project (see the comment above for the predicate set).
	if h.projectRebindLive(req.ID) {
		return nil, fmt.Errorf("project %q has sessions with live work bound — "+
			"unbind or wait for them to go idle before rebinding", req.ID)
	}

	p, err := pm.Rebind(ctx, req.ID, req.Path)
	if err != nil {
		return nil, fmt.Errorf("rebind project: %w", err)
	}

	// publishProjectChanged so subscribers re-read the active project
	// (agents' working directories follow the rebind).
	h.publishProjectChanged("", p.LocalPath)

	return map[string]any{
		RPCKeyStatus: "rebound",
		"id":         p.ID,
		"name":       p.Name,
		"local_path": p.LocalPath,
	}, nil
}

// MkdirRequest is the request for project.mkdir RPC.
type MkdirRequest struct {
	Path string `json:"path"`
}

// handleProjectMkdir handles project.mkdir RPC calls: create a directory
// UNDER the projects.base_dir root (the GUI directory browser is rooted
// there). SAFETY: ResolveUnderBaseDir rejects `..` components, absolute
// escapes and any candidate outside base_dir; creation is idempotent (an
// existing directory is success).
func (h *ProjectHandler) handleProjectMkdir(ctx context.Context, params json.RawMessage) (any, error) {
	pm, err := h.pmOrErr()
	if err != nil {
		return nil, err
	}

	var req MkdirRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}

	target, err := pm.ResolveUnderBaseDir(req.Path)
	if err != nil {
		return nil, err
	}

	if err := pm.MkdirUnderBaseDir(ctx, target); err != nil {
		return nil, err
	}

	return map[string]any{
		RPCKeyStatus: "created",
		"path":       target,
	}, nil
}

// ProjectHandlerRebindForTest exposes handleProjectRebind for integration tests.
func (h *ProjectHandler) ProjectHandlerRebindForTest(ctx context.Context, params json.RawMessage) (any, error) {
	return h.handleProjectRebind(ctx, params)
}

// ProjectHandlerMkdirForTest exposes handleProjectMkdir for integration tests.
func (h *ProjectHandler) ProjectHandlerMkdirForTest(ctx context.Context, params json.RawMessage) (any, error) {
	return h.handleProjectMkdir(ctx, params)
}
