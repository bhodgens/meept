// Package http: GET /api/v1/metrics/toolsets/{hash} (session-fidelity
// contract C-C3). Returns the content-addressed tool-declaration blob
// stored under the hash (sha256 hex of json.Marshal of the exact
// []llm.ToolDefinition slice passed to llm.WithTools): 200 with
// {hash, json, tool_count, created_at}; unknown hash answers 404.
package http

import (
	"net/http"

	"github.com/bhodgens/meept/internal/metrics"
)

// ToolSchemaProvider supplies content-addressed tool-schema blobs for
// GET /api/v1/metrics/toolsets/{hash}. *metrics.Store, *metrics.ReadOnlyStore
// and the daemon's metricsStoreWrapper implement it.
type ToolSchemaProvider interface {
	GetToolSchemaBlob(hash string) (*metrics.ToolSchemaBlob, error)
}

// WithToolSchemaProvider wires the tool-schema blob source used by
// GET /api/v1/metrics/toolsets/{hash}. When unset the endpoint falls back to
// the MetricsService when it implements ToolSchemaProvider, then to the
// read-only <meept home>/metrics.db handle. Nil-guarded per the setter
// convention.
func WithToolSchemaProvider(p ToolSchemaProvider) ServerOption {
	return func(s *Server) {
		if p != nil {
			s.toolSchemas = p
		}
	}
}

// toolSchemaProvider resolves the tool-schema blob source in priority order:
// an explicitly wired provider (WithToolSchemaProvider), the MetricsService
// when it implements ToolSchemaProvider, then a read-only handle on
// <meept home>/metrics.db.
func (s *Server) toolSchemaProvider() ToolSchemaProvider {
	if s.toolSchemas != nil {
		return s.toolSchemas
	}
	if p, ok := s.metricsService.(ToolSchemaProvider); ok && p != nil {
		return p
	}
	if ro := s.readOnlyUsageStore(); ro != nil {
		if p, ok := ro.(ToolSchemaProvider); ok && p != nil {
			return p
		}
	}
	return nil
}

// handleToolsetGet serves GET /api/v1/metrics/toolsets/{hash}. Known hashes
// answer 200 with the stored blob; unknown hashes and an unwired provider
// answer 404.
func (s *Server) handleToolsetGet(w http.ResponseWriter, r *http.Request) {
	hash := r.PathValue("hash")
	if hash == "" {
		s.writeError(w, http.StatusNotFound, "toolset not found")
		return
	}
	provider := s.toolSchemaProvider()
	if provider == nil {
		s.writeError(w, http.StatusNotFound, "toolset not found")
		return
	}
	blob, err := provider.GetToolSchemaBlob(hash)
	if err != nil {
		s.logger.Warn("toolset lookup failed", "hash", hash, "error", err)
		s.writeError(w, http.StatusInternalServerError, "toolset lookup failed")
		return
	}
	if blob == nil {
		s.writeError(w, http.StatusNotFound, "toolset not found")
		return
	}
	s.writeJSON(w, http.StatusOK, blob)
}
