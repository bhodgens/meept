// Package http: per-session cache stats block for GET /api/v1/metrics/live.
package http

import "github.com/bhodgens/meept/internal/metrics"

// SessionCacheStatsProvider supplies the per-session cache-token block for
// GET /api/v1/metrics/live?session=<id> (contract C1) — *metrics.Store and
// the daemon's metricsStoreWrapper implement it.
type SessionCacheStatsProvider interface {
	SessionCacheStats(sessionID string) (metrics.CacheStats, bool)
}

// liveSessionCache is the JSON shape of the optional "cache" block on
// GET /api/v1/metrics/live?session=<id>.
type liveSessionCache struct {
	CachedTokens   int64   `json:"cached_tokens"`
	UncachedTokens int64   `json:"uncached_tokens"`
	OutputTokens   int64   `json:"output_tokens"`
	Calls          int64   `json:"calls"`
	HitRatio       float64 `json:"hit_ratio"`
}

// sessionCacheProvider resolves the C1 cache-stats source in the same
// priority order as usageProvider: an explicitly wired provider
// (WithMetricsUsageProvider), the MetricsService when it implements
// SessionCacheStatsProvider, then a read-only handle on
// <meept home>/metrics.db. Returns nil when nothing can answer (the daemon
// has no metrics store): the caller then emits an empty "cache" object.
func (s *Server) sessionCacheProvider() SessionCacheStatsProvider {
	if p, ok := s.metricsUsage.(SessionCacheStatsProvider); ok {
		return p
	}
	if p, ok := s.metricsService.(SessionCacheStatsProvider); ok {
		return p
	}
	if store := s.readOnlyUsageStore(); store != nil {
		if p, ok := store.(SessionCacheStatsProvider); ok {
			return p
		}
	}
	return nil
}

// appendSessionCache adds the optional per-session "cache" block to a live
// metrics response body. sessionID comes from the ?session= query param;
// the block is OMITTED entirely when the param is absent. When the metrics
// store cannot answer (nil store, unknown session, or provider error) the
// block degrades to an empty object rather than erroring.
func (s *Server) appendSessionCache(body map[string]any, sessionID string) {
	if sessionID == "" {
		return
	}
	var cache any = map[string]any{}
	if p := s.sessionCacheProvider(); p != nil {
		if stats, ok := p.SessionCacheStats(sessionID); ok {
			cache = liveSessionCache{
				CachedTokens:   stats.CachedTokens,
				UncachedTokens: stats.UncachedTokens,
				OutputTokens:   stats.OutputTokens,
				Calls:          stats.Calls,
				HitRatio:       stats.HitRatio,
			}
		}
	}
	body["cache"] = cache
}
