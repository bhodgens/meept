package rpc

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/bhodgens/meept/internal/metrics"
)

// RegisterToolsetHandlers exposes the tool-schema blob read endpoint on the
// RPC server (session-fidelity C-C3): metrics.toolset.get {hash} ->
// {hash, json, tool_count}. Unknown hashes answer an error (the HTTP twin
// answers 404). A nil store is a no-op (the daemon may run without a metrics
// store).
//
// DEPRECATED SURFACE (delta-C C-05, 2026-12-29): this RPC has NO caller
// anywhere in the tree — not the CLI, the TUI, the GUI or the WS relay. The
// identical data is served end to end by GET /api/v1/metrics/toolsets/{hash}
// (internal/comm/http/toolset_handler.go, provider wired at
// internal/daemon/daemon.go WithToolSchemaProvider), which is the surface
// every client actually uses. The registration is kept (a registered handler
// costs nothing until called, and removing a public method breaks any
// out-of-tree client) but must not be treated as a live edge: do not point new
// work at it, and delete it only on the owner's call.
func RegisterToolsetHandlers(server *Server, store *metrics.Store) {
	if server == nil || store == nil {
		return
	}

	server.RegisterHandler("metrics.toolset.get", func(_ context.Context, params json.RawMessage) (any, error) {
		var p struct {
			Hash string `json:"hash"`
		}
		if len(params) > 0 {
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, fmt.Errorf("invalid params: %w", err)
			}
		}
		if p.Hash == "" {
			return nil, fmt.Errorf("hash is required")
		}
		blob, err := store.GetToolSchemaBlob(p.Hash)
		if err != nil {
			return nil, fmt.Errorf("metrics.toolset.get failed: %w", err)
		}
		if blob == nil {
			return nil, fmt.Errorf("toolset %s not found", p.Hash)
		}
		return map[string]any{
			"hash":       blob.Hash,
			"json":       blob.JSON,
			"tool_count": blob.ToolCount,
		}, nil
	})
}
