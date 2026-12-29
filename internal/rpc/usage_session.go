package rpc

// Per-session usage aggregation (session-fidelity branch 04, contract C-D4).
//
// The query is shared by the RPC surface (usage.session, the TUI /usage
// current-session block) and the HTTP surface (GET /api/v1/usage/session/{id},
// the Flutter session detail dialog). It reads the append-only llm_calls
// ledger and splits cost_usd by the C-D3 provenance column
// (cost_status: estimated | provider_reported | unpriced | unknown).
//
// The query lives here (rather than internal/metrics) because the branch-04
// surface leaf must not modify the metrics package; both transports already
// depend on internal/rpc (http imports rpc for instruction handlers), so one
// implementation serves both surfaces. Keep the SQL in lockstep with the C-D4
// JSON shape.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/bhodgens/meept/internal/config"
)

// SessionUsageTotals is the C-D4 totals block for one session.
type SessionUsageTotals struct {
	Calls            int64   `db:"calls" json:"calls"`
	InputTokens      int64   `db:"input_tokens" json:"input_tokens"`
	OutputTokens     int64   `db:"output_tokens" json:"output_tokens"`
	CachedTokens     int64   `db:"cached_tokens" json:"cached_tokens"`
	ReasoningTokens  int64   `db:"reasoning_tokens" json:"reasoning_tokens"`
	CostUSD          float64 `db:"cost_usd" json:"cost_usd"`
	Estimated        float64 `db:"estimated" json:"estimated"`
	ProviderReported float64 `db:"provider_reported" json:"provider_reported"`
	Unpriced         float64 `db:"unpriced" json:"unpriced"`
}

// SessionUsageModel is one C-D4 by_model entry (grouped by model, provider
// and cost provenance so each status gets its own labelled row).
type SessionUsageModel struct {
	ModelID         string  `db:"model_id" json:"model_id"`
	Provider        string  `db:"provider" json:"provider"`
	Calls           int64   `db:"calls" json:"calls"`
	InputTokens     int64   `db:"input_tokens" json:"input_tokens"`
	OutputTokens    int64   `db:"output_tokens" json:"output_tokens"`
	CachedTokens    int64   `db:"cached_tokens" json:"cached_tokens"`
	ReasoningTokens int64   `db:"reasoning_tokens" json:"reasoning_tokens"`
	CostUSD         float64 `db:"cost_usd" json:"cost_usd"`
	CostStatus      string  `db:"cost_status" json:"cost_status"`
}

// SessionUsageResponse is the C-D4 body of GET /api/v1/usage/session/{id} and
// the RPC usage.session result. ByModel is always non-nil so the JSON array
// is [] (never null) for an unknown session.
type SessionUsageResponse struct {
	SessionID string              `json:"session_id"`
	Totals    SessionUsageTotals  `json:"totals"`
	ByModel   []SessionUsageModel `json:"by_model"`
}

const sessionUsageTotalsQuery = `
SELECT
    COUNT(*) AS calls,
    COALESCE(SUM(tokens_sent), 0) AS input_tokens,
    COALESCE(SUM(tokens_received), 0) AS output_tokens,
    COALESCE(SUM(tokens_cached), 0) AS cached_tokens,
    COALESCE(SUM(reasoning_tokens), 0) AS reasoning_tokens,
    COALESCE(SUM(cost_usd), 0) AS cost_usd,
    COALESCE(SUM(CASE WHEN cost_status = 'estimated' THEN cost_usd ELSE 0 END), 0) AS estimated,
    COALESCE(SUM(CASE WHEN cost_status = 'provider_reported' THEN cost_usd ELSE 0 END), 0) AS provider_reported,
    COALESCE(SUM(CASE WHEN cost_status = 'unpriced' THEN cost_usd ELSE 0 END), 0) AS unpriced
FROM llm_calls
WHERE session_id = ? AND timestamp >= ?`

const sessionUsageByModelQuery = `
SELECT
    model_id,
    provider,
    COUNT(*) AS calls,
    COALESCE(SUM(tokens_sent), 0) AS input_tokens,
    COALESCE(SUM(tokens_received), 0) AS output_tokens,
    COALESCE(SUM(tokens_cached), 0) AS cached_tokens,
    COALESCE(SUM(reasoning_tokens), 0) AS reasoning_tokens,
    COALESCE(SUM(cost_usd), 0) AS cost_usd,
    cost_status
FROM llm_calls
WHERE session_id = ? AND timestamp >= ?
GROUP BY model_id, provider, cost_status
ORDER BY cost_usd DESC, model_id ASC, provider ASC, cost_status ASC`

// QuerySessionUsage aggregates one session's llm_calls rows since `since`
// (inclusive, RFC3339 UTC byte-compare). A nil db or a missing table degrades
// to zero totals with an empty (non-nil) by_model slice; any other query
// failure is returned.
func QuerySessionUsage(ctx context.Context, db *sqlx.DB, sessionID string, since time.Time) (*SessionUsageResponse, error) {
	resp := &SessionUsageResponse{
		SessionID: sessionID,
		ByModel:   []SessionUsageModel{},
	}
	if db == nil || sessionID == "" {
		return resp, nil
	}
	bound := since.UTC().Format(time.RFC3339)

	if err := db.GetContext(ctx, &resp.Totals, sessionUsageTotalsQuery, sessionID, bound); err != nil {
		if isMissingUsageTable(err) {
			return resp, nil
		}
		return nil, fmt.Errorf("query session usage totals: %w", err)
	}

	rows := []SessionUsageModel{}
	if err := db.SelectContext(ctx, &rows, sessionUsageByModelQuery, sessionID, bound); err != nil {
		if isMissingUsageTable(err) {
			return resp, nil
		}
		return nil, fmt.Errorf("query session usage by model: %w", err)
	}
	if rows != nil {
		resp.ByModel = rows
	}
	return resp, nil
}

func isMissingUsageTable(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no such table")
}

// OpenUsageMetricsDB opens the default <meept home>/metrics.db read-only for
// the session usage surfaces when no live *metrics.Store handle is reachable.
// Mirrors metrics.OpenReadOnly (busy_timeout + query_only) without importing
// the metrics query layer.
func OpenUsageMetricsDB() (*sqlx.DB, error) {
	path := config.MeeptPath("metrics.db")
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("metrics database not available at %s: %w", path, err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open metrics database %s: %w", path, err)
	}
	raw.SetMaxOpenConns(1)
	raw.SetMaxIdleConns(1)
	db := sqlx.NewDb(raw, "sqlite")
	if _, err := db.Exec("PRAGMA busy_timeout=5000;"); err != nil {
		if cerr := db.Close(); cerr != nil {
			return nil, fmt.Errorf("configure metrics database: %w (close: %v)", err, cerr)
		}
		return nil, fmt.Errorf("configure metrics database: %w", err)
	}
	if _, err := db.Exec("PRAGMA query_only=ON;"); err != nil {
		if cerr := db.Close(); cerr != nil {
			return nil, fmt.Errorf("mark metrics database read-only: %w (close: %v)", err, cerr)
		}
		return nil, fmt.Errorf("mark metrics database read-only: %w", err)
	}
	return db, nil
}

// registerUsageSessionHandler wires RPC usage.session {session_id} -> C-D4
// body. The metrics store is attached after registration (SetMetricsStore),
// so it is read at call time; a nil store falls back to the default
// <meept home>/metrics.db read-only handle, then to zero totals.
func (s *Server) registerUsageSessionHandler() {
	s.RegisterHandler("usage.session", func(ctx context.Context, params json.RawMessage) (any, error) {
		var p struct {
			SessionID string `json:"session_id"`
			Days      int    `json:"days"`
		}
		if len(params) > 0 {
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, fmt.Errorf("invalid params: %w", err)
			}
		}
		if p.SessionID == "" {
			return nil, fmt.Errorf("session_id is required")
		}
		days := p.Days
		if days <= 0 {
			days = 30
		}
		if days > 365 {
			days = 365
		}
		since := time.Now().AddDate(0, 0, -(days - 1))
		since = time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, since.Location())

		resp := &SessionUsageResponse{
			SessionID: p.SessionID,
			ByModel:   []SessionUsageModel{},
		}
		if s.metricsStore != nil {
			db := s.metricsStore.DB()
			out, err := QuerySessionUsage(ctx, db, p.SessionID, since)
			if err != nil {
				if s.logger != nil {
					s.logger.Warn("usage.session query failed", "session_id", p.SessionID, "error", err)
				}
				return nil, fmt.Errorf("usage.session failed: %w", err)
			}
			return out, nil
		}
		db, err := OpenUsageMetricsDB()
		if err != nil {
			return resp, nil
		}
		defer func() {
			if cerr := db.Close(); cerr != nil && s.logger != nil {
				s.logger.Debug("usage.session: close read-only metrics db", "error", cerr)
			}
		}()
		out, err := QuerySessionUsage(ctx, db, p.SessionID, since)
		if err != nil {
			if s.logger != nil {
				s.logger.Warn("usage.session query failed", "session_id", p.SessionID, "error", err)
			}
			return nil, fmt.Errorf("usage.session failed: %w", err)
		}
		return out, nil
	})
}
