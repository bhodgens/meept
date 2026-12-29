package rpc

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/bhodgens/meept/internal/session/archive"
)

// SessionRolloverFunc executes an archive rollover for the
// `session.rollover` RPC (session-fidelity C-H3 / master GC10).
type SessionRolloverFunc func(ctx context.Context, opts archive.RolloverOptions) (*archive.RolloverReport, error)

// RegisterSessionRolloverHandler registers the direct `session.rollover` RPC
// handler. Params: {dry_run?: bool, all?: bool, session_ids?: []string}.
// `all` (or an empty session_ids list) selects the eligible scan; a non-empty
// session_ids narrows the rollover to named sessions. Returns the
// archive.RolloverReport shape {rolled, skipped, archives, bytes_archived}.
func RegisterSessionRolloverHandler(server *Server, fn SessionRolloverFunc) {
	if server == nil || fn == nil {
		return
	}
	server.RegisterHandler("session.rollover", func(ctx context.Context, params json.RawMessage) (any, error) {
		var req struct {
			DryRun     bool     `json:"dry_run"`
			All        bool     `json:"all"`
			SessionIDs []string `json:"session_ids"`
		}
		if len(params) > 0 && string(params) != "null" {
			if err := json.Unmarshal(params, &req); err != nil {
				return nil, fmt.Errorf("invalid parameters: %w", err)
			}
		}
		opts := archive.RolloverOptions{DryRun: req.DryRun}
		if !req.All && len(req.SessionIDs) > 0 {
			opts.SessionIDs = req.SessionIDs
		}
		return fn(ctx, opts)
	})
}
