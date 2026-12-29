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
