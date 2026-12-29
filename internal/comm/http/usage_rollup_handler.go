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
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/services"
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

	refs := s.rollupPlanRefs(r.Context(), plans)

	rollup := s.usageRollup(r.Context(), refs, days)
	if rollup.Warning != "" {
		s.logger.Warn("usage rollup: metrics data unavailable", "warning", rollup.Warning)
	}

	s.writeJSON(w, http.StatusOK, rollup)
}

// rollupPlanRefs builds the metrics.PlanRef set for the rollup, including the
// session_tasks arm (session-fidelity C-D3): llm_calls.session_id ->
// session_tasks.task_id -> plans.task_id.
//
// The metrics rollup attributes by call task_id (hard) and by call session_id
// against a PlanRef.SessionID (session-fallback, labelled via_session). A
// plan's work sessions are not always its SourceSession: a session linked to
// the plan's task through session_tasks must also register as a session
// fallback target. The task's linked sessions are read through the existing
// task service (TaskService.Get hydrates LinkedSessions from session_tasks) —
// no cross-DB SQL from internal/metrics. One base ref is always emitted per
// plan; extra session refs reuse the same PlanID and the caller de-duplicates
// the resulting plan rows (BuildPlanUsageRollup writes the plan's full totals
// onto every ref it sees).
func (s *Server) rollupPlanRefs(ctx context.Context, plans []*plan.Plan) []metrics.PlanRef {
	refs := make([]metrics.PlanRef, 0, len(plans))
	for _, p := range plans {
		if p == nil {
			continue
		}
		refs = append(refs, metrics.PlanRef{PlanID: p.ID, TaskID: p.TaskID, SessionID: p.SourceSession})
		if p.TaskID == "" || s.services == nil || s.services.Task == nil {
			continue
		}
		tk, err := s.services.Task.Get(ctx, services.GetTaskRequest{ID: p.TaskID})
		if err != nil || tk == nil {
			if err != nil && s.logger != nil {
				s.logger.Debug("usage rollup: task lookup for session arm failed",
					"plan_id", p.ID, "task_id", p.TaskID, "error", err)
			}
			continue
		}
		for _, sid := range tk.LinkedSessions {
			if sid == "" || sid == p.SourceSession {
				continue
			}
			refs = append(refs, metrics.PlanRef{PlanID: p.ID, TaskID: p.TaskID, SessionID: sid})
		}
	}
	return refs
}

// dedupeRollupPlans collapses duplicate PlanUsageRollup rows produced when a
// plan contributes several PlanRefs (session_tasks arm). Each duplicate row
// carries the same full plan totals (the builder indexes Days by PlanID), so
// keeping the first row is lossless.
func dedupeRollupPlans(r *metrics.UsageRollup) {
	if r == nil || len(r.Plans) < 2 {
		return
	}
	seen := make(map[string]struct{}, len(r.Plans))
	out := make([]metrics.PlanUsageRollup, 0, len(r.Plans))
	for _, p := range r.Plans {
		if _, dup := seen[p.PlanID]; dup {
			continue
		}
		seen[p.PlanID] = struct{}{}
		out = append(out, p)
	}
	r.Plans = out
}

// usageRollup resolves the metrics source (mirroring usageProvider:
// wired provider, MetricsService, read-only <meept home>/metrics.db) and
// queries it. Any failure degrades to the plan refs carried at zero usage
// with a Warning field set; the caller returns it with HTTP 200.
func (s *Server) usageRollup(ctx context.Context, refs []metrics.PlanRef, days int) *metrics.UsageRollup {
	empty := func(reason string) *metrics.UsageRollup {
		// Degrade keeps the plan list (leaf 01: the GUI renders every
		// plan row with empty burn) but zeroes every bucket. De-dupe by
		// plan id: the session_tasks arm can contribute several refs per
		// plan.
		seen := make(map[string]struct{}, len(refs))
		plans := make([]metrics.PlanUsageRollup, 0, len(refs))
		for _, ref := range refs {
			if _, dup := seen[ref.PlanID]; dup {
				continue
			}
			seen[ref.PlanID] = struct{}{}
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
	dedupeRollupPlans(rollup)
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
