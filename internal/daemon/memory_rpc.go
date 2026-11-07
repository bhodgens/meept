package daemon

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/bhodgens/meept/internal/memory"
	"github.com/bhodgens/meept/internal/rpc"
	"github.com/bhodgens/meept/internal/services"
)

// registerMemoryRPCHandlers registers direct RPC handlers for memory methods
// that previously relied on dead bus proxies. The proxy registered
// memory.vector.search and memory.export as bus request/response pairs, but no
// component ever subscribed to those topics, so every call timed out with
// "timeout waiting for response on memory.result" (and the daemon logged
// "bus: Publish with no subscribers").
//
// These handlers call the MemoryService directly — the same code path as the
// HTTP routes /api/v1/memory/vector/search and /api/v1/memory/export.
// Registered AFTER the proxy so these override the dead proxied versions.
// multiUser carries cfg.MultiUser.Enabled into the bridge-listing scope
// predicate (bughunt 2026-11-07 agent-fixes F-H). The Unix socket stays
// owner-trusted (AGENTS.md: no token auth), so the honest purview for this
// surface is USER scope: project rows are in purview, user rows match the
// empty owner identity when multiuser is off (single-user install:
// byte-identical full listing), and multiuser-on + unresolved identity fails
// closed on user rows (Flag 3). Global rows always stay visible.
func registerMemoryRPCHandlers(server *rpc.Server, memSvc *services.MemoryService, multiUser bool) {
	if server == nil || memSvc == nil {
		return
	}

	// memory.vector.search — semantic/vector similarity search with keyword
	// fallback (Manager.SearchSemantic).
	server.RegisterHandler("memory.vector.search", func(ctx context.Context, params json.RawMessage) (any, error) {
		var req services.VectorSearchRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, fmt.Errorf("invalid parameters: %w", err)
		}
		results, err := memSvc.VectorSearch(ctx, req)
		if err != nil {
			return nil, err
		}
		return map[string]any{"results": results}, nil
	})

	// memory.export — export all recent memories as JSON bytes. The HTTP
	// route writes raw bytes; over RPC we wrap in a result envelope so the
	// JSON-RPC response stays structured.
	server.RegisterHandler("memory.export", func(ctx context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Format   string `json:"format"`
			Category string `json:"category"`
		}
		if len(params) > 0 {
			if err := json.Unmarshal(params, &req); err != nil {
				return nil, fmt.Errorf("invalid parameters: %w", err)
			}
		}
		if req.Format == "" {
			req.Format = "json"
		}
		data, err := memSvc.Export(ctx, req.Format, req.Category)
		if err != nil {
			return nil, err
		}
		var parsed any
		if err := json.Unmarshal(data, &parsed); err != nil {
			// Non-JSON payload: return as a raw string field. The export
			// itself succeeded — only the JSON re-parse failed, so the raw
			// payload is the correct answer, not an error.
			return map[string]any{"data": string(data), "format": req.Format}, nil //nolint:nilerr // non-JSON export payload is returned raw by contract; the export itself succeeded
		}
		return map[string]any{"data": parsed, "format": req.Format}, nil
	})

	// memory.vector.stats — vector shard statistics. Previously a dead bus
	// proxy: the request was published to the bus but nothing subscribed to
	// "memory.result", so `meept memory vector stats` (cmd/meept/memory.go)
	// blocked 10s and then failed with a timeout error. This handler calls
	// MemoryService.VectorStats directly — the same code path as the HTTP
	// route GET /api/v1/memory/vector/stats.
	server.RegisterHandler("memory.vector.stats", func(_ context.Context, _ json.RawMessage) (any, error) {
		stats, err := memSvc.VectorStats()
		if err != nil {
			return nil, err
		}
		return stats, nil
	})

	// memory.bridges — bridge visibility surface (branch 09 B06). Lists
	// every persisted bridging fact with its verified flag and evidence
	// count; backs `meept memory --bridges` and the TUI memory browser's
	// bridge badge. Bridges live in the manager's BridgeStore (wired at
	// boot when memory.bridges is enabled); with no store wired this
	// returns "memory service unavailable", which the CLI renders as the
	// honest empty state.
	server.RegisterHandler("memory.bridges", func(ctx context.Context, _ json.RawMessage) (any, error) {
		// bughunt 2026-11-07 agent-fixes F-H: scope-gated listing (see
		// registerMemoryRPCHandlers doc).
		bridges, err := memSvc.Bridges(ctx,
			memory.WithScopeFilter(memory.ScopeUser, "", ""),
			memory.WithMultiUserEnabled(multiUser))
		if err != nil {
			return nil, err
		}
		return map[string]any{"bridges": bridges, "count": len(bridges)}, nil
	})
}
