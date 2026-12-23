package rpc

// C6 project scratch override wire surface (plan 20261221-worktree-hygiene
// 02-scratch-policy/03-project-scratch-override).
//
// The override is per-install state (ruling 3a): it stays column-side in
// the project store and rides the project.get / project.list payloads
// OUT-OF-BAND — the Project model itself carries no serialized scratch
// field, so no sync payload can ever pick it up.

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/bhodgens/meept/internal/project"
)

// ProjectScratchInfo is the out-of-band scratch override attached to
// project.get / project.list payloads. Kept out of project.Project so the
// override can never join a cluster sync payload (ruling 3a).
type ProjectScratchInfo struct {
	ProjectID   string `json:"project_id"`
	ScratchPath string `json:"scratch_path"`
}

// withScratch returns the project as a JSON-ready map with the per-install
// scratch override merged in out-of-band. A store read failure is logged-
// soft: the wire surface degrades to scratch_path="" rather than failing
// the whole payload. The key order carries the base model's json fields
// verbatim so existing consumers stay unaffected.
func (h *ProjectHandler) withScratch(ctx context.Context, p *project.Project) (map[string]any, error) {
	if p == nil {
		return nil, fmt.Errorf("nil project")
	}
	base, err := json.Marshal(p)
	if err != nil {
		return nil, fmt.Errorf("encode project: %w", err)
	}
	var m map[string]any
	if err := json.Unmarshal(base, &m); err != nil {
		return nil, fmt.Errorf("decode project: %w", err)
	}
	scratch := ""
	if pm, pmErr := h.pmOrErr(); pmErr == nil {
		if v, gErr := pm.GetScratchPath(ctx, p.ID); gErr == nil {
			scratch = v
		}
	}
	m["scratch_path"] = scratch
	return m, nil
}

// handleScratchSet handles project.scratch.set RPC calls. Params:
// {project_id, scratch_path}. An empty scratch_path CLEARS the override.
func (h *ProjectHandler) handleScratchSet(ctx context.Context, params json.RawMessage) (any, error) {
	pm, err := h.pmOrErr()
	if err != nil {
		return nil, err
	}

	var req struct {
		ProjectID   string `json:"project_id"`
		ScratchPath string `json:"scratch_path"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if req.ProjectID == "" {
		return nil, fmt.Errorf("project_id is required")
	}

	// Unknown project id must error (never a silent no-op write).
	if _, err := pm.Get(ctx, req.ProjectID); err != nil {
		return nil, fmt.Errorf("get project: %w", err)
	}

	if err := pm.SetScratchPath(ctx, req.ProjectID, req.ScratchPath); err != nil {
		return nil, fmt.Errorf("set scratch path: %w", err)
	}

	cleared := req.ScratchPath == ""
	return map[string]any{
		"project_id":   req.ProjectID,
		"scratch_path": req.ScratchPath,
		"cleared":      cleared,
	}, nil
}
