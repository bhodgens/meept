// Package http: GET /api/v1/usage/rollup — per-plan token/cost rollup for
// the GUI projects-overview surface (plans-projects-overview leaf 01).
//
// Contract (pinned in plans/20261226-plans-projects-overview/master.md):
//
//	GET /api/v1/usage/rollup?project_id=<id>&days=<30>
//	{"plans":[{plan_id,tokens,cost_usd,days:[{date,tokens,cost_usd}]}],
//	 "totals":{tokens,cost_usd},
//	 "window":{from,to},
//	 "unattributed":{tokens,cost_usd,days:[...]}}
//
// Attribution crosses two databases: plans come from the plan service
// (plans.db), llm_calls rows from metrics.db. The plan_id -> task_id map
// is built first (one plan-service List), then rows are grouped in Go —
// no SQL join across DB files. The metrics source resolves in the same
// priority order as the live-metrics usage extension (wired provider,
// MetricsService, read-only <meept home>/metrics.db); the wired path
// reuses the daemon's live store handle, so no second connection is
// opened either way.
//
// Degrade posture (leaf 01): metrics data unavailable -> HTTP 200, the
// plan list still renders (zero tokens, empty day arrays), totals zero,
// and a `warning` field explains the empty burn. The GUI renders empty
// burn, not an error.
package http

import (
	"context"
	"net/http"

	"github.com/bhodgens/meept/internal/metrics"
)

// usageRollupMaxDays bounds the window parameter (GUI pins a 30-day view).
const usageRollupMaxDays = 365

// usageRollupDefaultDays is the default window when `days` is absent.
const usageRollupDefaultDays = 30

// usageRollupPlanLimit caps the plan-service List (the /api/v1/plans
// handler's own max is 1000).
const usageRollupPlanLimit = 1000

// handleUsageRollup handles GET /api/v1/usage/rollup.
func (s *Server) handleUsageRollup(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Plan == nil {
		s.writeError(w, http.StatusServiceUnavailable, "plan service not available")
		return
	}

	projectID := r.URL.Query().Get("project_id")
	days, err := parseIntParam(r, "days", usageRollupDefaultDays, 1, usageRollupMaxDays)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	plans, err := s.services.Plan.List(r.Context(), projectID, usageRollupPlanLimit)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	refs := make([]metrics.PlanRef, 0, len(plans))
	for _, p := range plans {
		if p == nil {
			continue
		}
		refs = append(refs, metrics.PlanRef{PlanID: p.ID, TaskID: p.TaskID, SessionID: p.SourceSession})
	}

	rollup := s.usageRollup(r.Context(), refs, days)
	if rollup.Warning != "" {
		s.logger.Warn("usage rollup: metrics data unavailable", "warning", rollup.Warning)
	}

	s.writeJSON(w, http.StatusOK, rollup)
}

// usageRollup resolves the metrics source (mirroring usageProvider:
// wired provider, MetricsService, read-only <meept home>/metrics.db) and
// queries it. Any failure degrades to the plan refs carried at zero usage
// with a Warning field set; the caller returns it with HTTP 200.
func (s *Server) usageRollup(ctx context.Context, refs []metrics.PlanRef, days int) *metrics.UsageRollup {
	empty := func(reason string) *metrics.UsageRollup {
		// Degrade keeps the plan list (leaf 01: the GUI renders every
		// plan row with empty burn) but zeroes every bucket.
		plans := make([]metrics.PlanUsageRollup, 0, len(refs))
		for _, ref := range refs {
			plans = append(plans, metrics.PlanUsageRollup{
				PlanID: ref.PlanID,
				Days:   []metrics.PlanDayBucket{},
			})
		}
		return &metrics.UsageRollup{
			Plans:  plans,
			Window: metrics.RollupWindowDays(days),
			Unattributed: metrics.RollupTotalsWithDays{
				Days: []metrics.PlanDayBucket{},
			},
			Warning: reason,
		}
	}

	provider := s.rollupUsageSource()
	if provider == nil {
		return empty("metrics database unavailable")
	}
	rollup, err := provider.PlanUsageRollup(ctx, refs, days)
	if err != nil {
		s.logger.Debug("usage rollup: query failed", "error", err)
		return empty("metrics query failed")
	}
	return rollup
}

// rollupUsageSource resolves the metrics source in the same priority
// order as usageProvider: the explicitly wired provider (which today is
// the daemon's live metrics store wrapper), the MetricsService when it
// implements the rollup method, then the lazily-opened read-only
// metrics.db handle (cached on the server, same discipline as
// readOnlyUsageStore — no I/O under the mutex, the loser's extra handle
// is closed). Returns nil when no source is available.
func (s *Server) rollupUsageSource() ModelAgentUsageProvider {
	if s.metricsUsage != nil {
		return s.metricsUsage
	}
	if p, ok := s.metricsService.(ModelAgentUsageProvider); ok {
		return p
	}
	if cached := s.readOnlyUsageStore(); cached != nil {
		return cached
	}
	return nil
}

// compile-time proof the read-only fallback handle serves the rollup
// (plans-projects-overview leaf 01); if the metrics method signature
// drifts, the build fails here.
var _ ModelAgentUsageProvider = (*metrics.ReadOnlyStore)(nil)
