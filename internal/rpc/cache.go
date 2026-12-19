package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// CacheHandler handles cache RPC methods.
type CacheHandler struct {
	cache  *llm.TokenCacheCoordinator
	logger *slog.Logger
}

// NewCacheHandler creates a new cache handler.
func NewCacheHandler(cache *llm.TokenCacheCoordinator, logger *slog.Logger) *CacheHandler {
	return &CacheHandler{
		cache:  cache,
		logger: logger.With("component", "cache_handler"),
	}
}

// RegisterCacheMethods registers all cache RPC methods.
func (h *CacheHandler) RegisterCacheMethods(server *Server) {
	server.RegisterHandler("cache.stats", h.handleStats)
	server.RegisterHandler("cache.clear", h.handleClear)
	server.RegisterHandler("cache.invalidate", h.handleInvalidate)
	server.RegisterHandler("cache.inspect", h.handleInspect)
}

// handleStats returns cache statistics.
func (h *CacheHandler) handleStats(ctx context.Context, params json.RawMessage) (any, error) {
	if h.cache == nil {
		return nil, fmt.Errorf("cache not enabled")
	}

	//nolint:contextcheck // TokenCacheCoordinator.Stats (internal/llm) has no
	// ctx parameter; L2 Count queries create their own Background+timeout ctx.
	// Follow-up: thread ctx through Stats/Clear/Inspect -> L2Cache.
	stats := h.cache.Stats()

	return map[string]any{
		"l1_entries": stats.L1Entries,
		"l1_hits":    stats.L1Hits,
		"l1_misses":  stats.L1Misses,
		"evictions":  stats.Evictions,
		"l2_entries": stats.L2Entries,
		"l2_hits":    stats.L2Hits,
		"l2_misses":  stats.L2Misses,
		"total_hits": stats.L1Hits + stats.L2Hits,
		"hit_rate":   stats.HitRate,
	}, nil
}

// handleClear clears all cache entries.
func (h *CacheHandler) handleClear(ctx context.Context, params json.RawMessage) (any, error) {
	if h.cache == nil {
		return nil, fmt.Errorf("cache not enabled")
	}

	//nolint:contextcheck // see handleStats above: L2Cache.Clear takes no ctx
	// (own Background+timeout internally); follow-up tracked with Stats lane.
	h.cache.Clear()
	h.logger.Info("cache cleared")

	return map[string]any{
		RPCKeyStatus: "cleared",
	}, nil
}

// handleInvalidate invalidates cache entries for a specific file.
func (h *CacheHandler) handleInvalidate(ctx context.Context, params json.RawMessage) (any, error) {
	if h.cache == nil {
		return nil, fmt.Errorf("cache not enabled")
	}

	var req struct {
		FilePath string `json:"file_path"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}

	if req.FilePath == "" {
		return nil, fmt.Errorf("file_path is required")
	}

	h.cache.InvalidateByFile(ctx, req.FilePath)
	h.logger.Info("cache entries invalidated", "file", req.FilePath)

	return map[string]any{
		RPCKeyStatus: "invalidated",
		"file":       req.FilePath,
	}, nil
}

// handleInspect inspects cache entries matching a prompt hash.
func (h *CacheHandler) handleInspect(ctx context.Context, params json.RawMessage) (any, error) {
	if h.cache == nil {
		return nil, fmt.Errorf("cache not enabled")
	}

	var req struct {
		PromptHash string `json:"prompt_hash"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}

	if req.PromptHash == "" {
		return nil, fmt.Errorf("prompt_hash is required")
	}

	//nolint:contextcheck // see handleStats above: L2Cache.Inspect takes no ctx
	// (own Background+timeout internally); follow-up tracked with Stats lane.
	results := h.cache.Inspect(req.PromptHash)
	if len(results) == 0 {
		return map[string]any{
			"found":     false,
			RPCKeyCount: 0,
			"entries":   []any{},
		}, nil
	}

	entries := make([]any, 0, len(results))
	for _, r := range results {
		responseContent := ""
		if r.Response != nil {
			responseContent = r.Response.Content
		}
		entries = append(entries, map[string]any{
			"prompt_hash": r.PromptHash,
			"model_id":    r.ModelID,
			"response":    responseContent,
			"created_at":  r.CreatedAt.Format(time.RFC3339),
			"expires_at":  r.ExpiresAt.Format(time.RFC3339),
			"hit_count":   r.HitCount,
			"file_hashes": r.FileHashes,
			"source":      r.Source,
		})
	}

	return map[string]any{
		"found":     true,
		RPCKeyCount: len(entries),
		"entries":   entries,
	}, nil
}
