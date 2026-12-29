package http

// Package http: GET /api/v1/usage/session/{id} — per-session token/cost
// surface (session-fidelity branch 04, contract C-D4).
//
// Contract:
//
//	GET /api/v1/usage/session/{id}?days=N
//	-> {session_id,
//	    totals: {calls, input_tokens, output_tokens, cached_tokens,
//	             reasoning_tokens, cost_usd, estimated, provider_reported,
//	             unpriced},
//	    by_model: [{model_id, provider, calls, input_tokens, output_tokens,
//	                cached_tokens, reasoning_tokens, cost_usd, cost_status}]}
//
// days defaults to 30 and is bounded to [1, 365]; a non-numeric or
// out-of-range value is a 400 naming the days parameter. An unknown session
// (or an unavailable metrics database) answers 200 with zero totals and an
// empty (non-null) by_model array.
//
// The aggregation itself lives in internal/rpc (QuerySessionUsage) so the
// RPC usage.session surface and this endpoint share one query; the metrics
// package is read-only for this leaf, and the live store handle is resolved
// through its exported DB() accessor (falling back to the default read-only
// <meept home>/metrics.db handle when the wired provider does not expose one).

import (
	"context"
	"net/http"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/bhodgens/meept/internal/rpc"
)

const (
	usageSessionDefaultDays = 30
	usageSessionMaxDays     = 365
)

// handleUsageSession handles GET /api/v1/usage/session/{id}.
func (s *Server) handleUsageSession(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	if sessionID == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	days, err := parseIntParam(r, "days", usageSessionDefaultDays, 1, usageSessionMaxDays)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Ownership filter (C-03): another owner's session is answered EXACTLY like
	// an unknown one — the documented C-D4 zero-totals body — so this endpoint
	// leaks neither the owner's token/cost rows nor the session's existence.
	if !s.sessionReadableByViewer(r.Context(), sessionID) {
		s.writeJSON(w, http.StatusOK, emptySessionUsage(sessionID))
		return
	}

	// Last `days` local calendar dates, today inclusive — same window
	// convention as the usage rollup (?days=30 covers today + 29 prior).
	from := time.Now().AddDate(0, 0, -(days - 1))
	since := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, from.Location())

	resp, err := s.sessionUsage(r.Context(), sessionID, since)
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("usage session query failed", "session_id", sessionID, "error", err)
		}
		s.writeError(w, http.StatusInternalServerError, "failed to aggregate session usage")
		return
	}
	s.writeJSON(w, http.StatusOK, resp)
}

// emptySessionUsage is the C-D4 zero-totals body: an unknown session and a
// session the caller cannot see both answer with it (non-null by_model).
func emptySessionUsage(sessionID string) *rpc.SessionUsageResponse {
	return &rpc.SessionUsageResponse{
		SessionID: sessionID,
		ByModel:   []rpc.SessionUsageModel{},
	}
}

// sessionUsage resolves the metrics database handle and aggregates one
// session's llm_calls rows. A nil handle degrades to zero totals with an
// empty by_model array (HTTP 200) rather than an error.
func (s *Server) sessionUsage(ctx context.Context, sessionID string, since time.Time) (*rpc.SessionUsageResponse, error) {
	empty := emptySessionUsage(sessionID)

	db, release := s.sessionUsageDB()
	if db == nil {
		return empty, nil
	}
	if release != nil {
		defer release()
	}
	return rpc.QuerySessionUsage(ctx, db, sessionID, since)
}

// sessionUsageDB resolves a *sqlx.DB for the session usage query:
//  1. a live MetricsService or wired usage provider that exposes its handle
//     (metrics.Store.DB()),
//  2. the default <meept home>/metrics.db read-only handle.
//
// The release func is nil when the caller does not own the handle (live
// store) and closes a fallback read-only handle otherwise.
func (s *Server) sessionUsageDB() (*sqlx.DB, func()) {
	type dbHandle interface {
		DB() *sqlx.DB
	}
	if p, ok := s.metricsService.(dbHandle); ok {
		if db := p.DB(); db != nil {
			return db, nil
		}
	}
	if p, ok := s.metricsUsage.(dbHandle); ok {
		if db := p.DB(); db != nil {
			return db, nil
		}
	}
	db, err := rpc.OpenUsageMetricsDB()
	if err != nil {
		if s.logger != nil {
			s.logger.Debug("usage session: metrics database unavailable", "error", err)
		}
		return nil, nil
	}
	return db, func() {
		if cerr := db.Close(); cerr != nil && s.logger != nil {
			s.logger.Debug("usage session: close read-only metrics db", "error", cerr)
		}
	}
}
