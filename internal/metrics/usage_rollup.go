// Package metrics: per-plan token/cost rollup over the llm_calls ledger
// (plans-projects-overview leaf 01).
//
// The data chain crosses two databases: plans live in plans.db
// (internal/plan), llm_calls rows live in metrics.db. There is no SQL join
// across files — the caller resolves plan attribution FIRST (plan_id ->
// task_id from the plan store) and passes PlanRef values in; this package
// then aggregates llm_calls rows in Go by mapping task_id -> plan and
// bucketing by day. Rows whose task_id matches no ref (or carries none)
// land in the Unattributed bucket. Cost is the stored cost_usd sum (0.0
// when uncosted — no invented pricing); tokens = tokens_sent +
// tokens_received, mirroring QueryModelUsage (cache reads are not spend).
package metrics

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/jmoiron/sqlx"
)

// PlanDayBucket is one day of a plan's (or the unattributed bucket's)
// usage. Date is YYYY-MM-DD. Days are sparse: only days with activity
// appear — the GUI zero-fills for display.
type PlanDayBucket struct {
	Date    string  `json:"date"`
	Tokens  int64   `json:"tokens"`
	CostUSD float64 `json:"cost_usd"`
}

// PlanUsageRollup is one plan's aggregated usage over the window. Days is
// sparse (only days with activity); the GUI zero-fills for display.
// ViaSession* carries the portion of Tokens/CostUSD attributed through the
// session-fallback heuristic (call session_id == plan source_session, no
// task attribution) rather than a hard task_id match — the GUI labels it
// as heuristic, not proof. Days include both portions.
type PlanUsageRollup struct {
	PlanID            string          `json:"plan_id"`
	Tokens            int64           `json:"tokens"`
	CostUSD           float64         `json:"cost_usd"`
	ViaSessionTokens  int64           `json:"via_session_tokens,omitempty"`
	ViaSessionCostUSD float64         `json:"via_session_cost_usd,omitempty"`
	Days              []PlanDayBucket `json:"days"`
}

// RollupTotals sums every bucket in the response.
type RollupTotals struct {
	Tokens  int64   `json:"tokens"`
	CostUSD float64 `json:"cost_usd"`
}

// RollupTotalsWithDays is totals plus that bucket's sparse day series
// (the pinned shape of the response's `unattributed` object).
type RollupTotalsWithDays struct {
	Tokens  int64           `json:"tokens"`
	CostUSD float64         `json:"cost_usd"`
	Days    []PlanDayBucket `json:"days"`
}

// UsageRollup is the response body of GET /api/v1/usage/rollup (pinned
// contract, plans-projects-overview master.md leaf 01). Days arrays are
// always emitted (never null). Warning is set only on the degrade path
// (metrics db unavailable) and omitted otherwise.
type UsageRollup struct {
	Plans        []PlanUsageRollup    `json:"plans"`
	Totals       RollupTotals         `json:"totals"`
	Window       RollupWindow         `json:"window"`
	Unattributed RollupTotalsWithDays `json:"unattributed"`
	Warning      string               `json:"warning,omitempty"`
}

// RollupWindow is the covered date range, inclusive.
type RollupWindow struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// PlanRef attributes usage to one plan: the plan's id, the task_id its
// rows carry in llm_calls (hard attribution), and the session_id its
// chat-created calls carry (session-fallback attribution — the plan's
// SourceSession; heuristic, surfaced separately as ViaSession*). A plan
// with neither can still be listed in the response (zero usage) but can
// never receive rows.
type PlanRef struct {
	PlanID    string
	TaskID    string
	SessionID string
}

// rollupCallRow is one llm_calls row reduced to the fields the rollup
// needs. Timestamp must carry the call's recorded time.
type rollupCallRow struct {
	TaskID    string
	SessionID string
	Timestamp time.Time
	Tokens    int64
	CostUSD   float64
}

// rollupQuery fetches the raw llm_calls rows for the window bound.
// The SQL bound mirrors QueryModelUsage's RFC3339-UTC byte-compare
// convention; exact window membership is re-checked in Go on parsed
// timestamps so offset-bearing stored values still bucket correctly.
const rollupQuery = `
SELECT task_id, session_id, timestamp,
       COALESCE(tokens_sent, 0) + COALESCE(tokens_received, 0) AS tokens,
       COALESCE(cost_usd, 0) AS cost_usd
FROM llm_calls
WHERE timestamp >= ?
ORDER BY timestamp ASC`

type rollupScanRow struct {
	TaskID    string  `db:"task_id"`
	SessionID string  `db:"session_id"`
	TimeRaw   string  `db:"timestamp"`
	Tokens    int64   `db:"tokens"`
	CostUSD   float64 `db:"cost_usd"`
}

// RollupWindowDays returns the [from, to] date range for a request asking
// for `days` days: the last `days` local calendar dates, today inclusive.
func RollupWindowDays(days int) RollupWindow {
	today := time.Now()
	to := today.Format("2006-01-02")
	from := today.AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	return RollupWindow{From: from, To: to}
}

// BuildPlanUsageRollup attributes calls to plan refs and buckets by day.
// Pure so the attribution/bucketing rules are table-testable without a
// database. Calls outside [window.From, window.To] (inclusive, local
// dates) are dropped. The returned Days slices are sparse and sorted by
// date; plans are sorted by PlanID for stable output.
func BuildPlanUsageRollup(refs []PlanRef, calls []rollupCallRow, window RollupWindow) *UsageRollup {
	from, _ := time.ParseInLocation("2006-01-02", window.From, time.Local)
	to, _ := time.ParseInLocation("2006-01-02", window.To, time.Local)
	toEnd := to.AddDate(0, 0, 1) // exclusive

	byTask := make(map[string]string, len(refs))
	bySession := make(map[string]string, len(refs))
	for _, ref := range refs {
		if ref.TaskID != "" {
			// First ref wins on a duplicate task_id; a task maps to at
			// most one plan in practice (master.md attribution chain).
			if _, dup := byTask[ref.TaskID]; !dup {
				byTask[ref.TaskID] = ref.PlanID
			}
		}
		if ref.SessionID != "" {
			// Same first-ref-wins rule for session ids: a session can
			// plausibly span plan work, so the earliest ref in the list
			// owns the heuristic bucket (plan-service List order).
			if _, dup := bySession[ref.SessionID]; !dup {
				bySession[ref.SessionID] = ref.PlanID
			}
		}
	}

	planDays := make(map[string]map[string]*PlanDayBucket, len(refs))
	planViaTokens := make(map[string]int64, len(refs))
	planViaCost := make(map[string]float64, len(refs))
	var unattr map[string]*PlanDayBucket

	add := func(planID, date string, tokens int64, cost float64) {
		var m map[string]*PlanDayBucket
		if planID == "" {
			if unattr == nil {
				unattr = make(map[string]*PlanDayBucket)
			}
			m = unattr
		} else {
			if planDays[planID] == nil {
				planDays[planID] = make(map[string]*PlanDayBucket)
			}
			m = planDays[planID]
		}
		b, ok := m[date]
		if !ok {
			b = &PlanDayBucket{Date: date}
			m[date] = b
		}
		b.Tokens += tokens
		b.CostUSD += cost
	}

	totals := RollupTotals{}
	unattrTotals := RollupTotals{}
	seenDates := make(map[string]bool)

	for _, call := range calls {
		local := call.Timestamp.Local()
		if local.Before(from) || !local.Before(toEnd) {
			continue
		}
		date := local.Format("2006-01-02")
		seenDates[date] = true
		totals.Tokens += call.Tokens
		totals.CostUSD += call.CostUSD
		planID := byTask[call.TaskID] // "" for empty or unknown task_id
		if planID == "" && call.TaskID == "" && call.SessionID != "" {
			// Session-fallback heuristic: no task attribution at all,
			// but the call's session matches a plan's source_session.
			// Attributed (labeled via_session), never unattributed.
			planID = bySession[call.SessionID]
			if planID != "" {
				planViaTokens[planID] += call.Tokens
				planViaCost[planID] += call.CostUSD
			}
		}
		if planID == "" {
			unattrTotals.Tokens += call.Tokens
			unattrTotals.CostUSD += call.CostUSD
		}
		add(planID, date, call.Tokens, call.CostUSD)
	}

	buckets := func(m map[string]*PlanDayBucket) []PlanDayBucket {
		out := make([]PlanDayBucket, 0, len(m))
		for _, b := range m {
			out = append(out, *b)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Date < out[j].Date })
		return out
	}

	resp := &UsageRollup{
		Plans:  make([]PlanUsageRollup, 0, len(refs)),
		Totals: totals,
		Window: window,
		Unattributed: RollupTotalsWithDays{
			Tokens:  unattrTotals.Tokens,
			CostUSD: unattrTotals.CostUSD,
			Days:    []PlanDayBucket{},
		},
	}
	for _, ref := range refs {
		pr := PlanUsageRollup{PlanID: ref.PlanID, Days: []PlanDayBucket{}}
		if m := planDays[ref.PlanID]; m != nil {
			pr.Days = buckets(m)
			for _, b := range pr.Days {
				pr.Tokens += b.Tokens
				pr.CostUSD += b.CostUSD
			}
		}
		// Session-fallback split (heuristic attribution, plans->projects
		// overview follow-up): omitted when the plan had no
		// session-attributed rows (omitempty keys).
		pr.ViaSessionTokens = planViaTokens[ref.PlanID]
		pr.ViaSessionCostUSD = planViaCost[ref.PlanID]
		resp.Plans = append(resp.Plans, pr)
	}
	sort.Slice(resp.Plans, func(i, j int) bool { return resp.Plans[i].PlanID < resp.Plans[j].PlanID })
	if unattr != nil {
		resp.Unattributed.Days = buckets(unattr)
	}
	return resp
}

// queryPlanRollupRows scans the raw llm_calls rows in the window bound.
// Rows with an unparseable timestamp are skipped (they cannot be placed
// on a day). The result is always non-nil.
func queryPlanRollupRows(ctx context.Context, db *sqlx.DB, since time.Time) ([]rollupCallRow, error) {
	rows := []rollupScanRow{}
	if err := db.SelectContext(ctx, &rows, rollupQuery, since.UTC().Format(time.RFC3339)); err != nil {
		return nil, fmt.Errorf("query plan usage rollup: %w", err)
	}
	out := make([]rollupCallRow, 0, len(rows))
	for _, r := range rows {
		ts, err := time.Parse(time.RFC3339, r.TimeRaw)
		if err != nil {
			// Legacy rows may store a non-RFC3339 timestamp; try the
			// SQLite default format before dropping.
			if ts2, err2 := time.Parse(sqliteSpaceTimeLayout, r.TimeRaw); err2 == nil {
				ts = ts2
			} else {
				continue
			}
		}
		out = append(out, rollupCallRow{
			TaskID:    r.TaskID,
			SessionID: r.SessionID,
			Timestamp: ts,
			Tokens:    r.Tokens,
			CostUSD:   r.CostUSD,
		})
	}
	return out, nil
}

// QueryPlanUsageRollup aggregates llm_calls over the last `days` local
// dates and attributes rows to refs by task_id. Rows whose task_id is
// empty or matches no ref land in Unattributed. days is clamped to >= 1.
func QueryPlanUsageRollup(ctx context.Context, db *sqlx.DB, refs []PlanRef, days int) (*UsageRollup, error) {
	if days < 1 {
		days = 1
	}
	window := RollupWindowDays(days)
	if db == nil {
		return BuildPlanUsageRollup(refs, nil, window), nil
	}
	since, err := time.ParseInLocation("2006-01-02", window.From, time.Local)
	if err != nil {
		return nil, fmt.Errorf("parse rollup window: %w", err)
	}
	calls, err := queryPlanRollupRows(ctx, db, since)
	if err != nil {
		return nil, err
	}
	// Drop rows the SQL byte-compare admitted but that fall outside the
	// true window once parsed (offset-bearing timestamps).
	from, _ := time.ParseInLocation("2006-01-02", window.From, time.Local)
	toEnd, _ := time.ParseInLocation("2006-01-02", window.To, time.Local)
	toEnd = toEnd.AddDate(0, 0, 1)
	kept := calls[:0]
	for _, c := range calls {
		if !c.Timestamp.Before(from) && c.Timestamp.Before(toEnd) {
			kept = append(kept, c)
		}
	}
	return BuildPlanUsageRollup(refs, kept, window), nil
}

// PlanUsageRollup answers the rollup over the live store.
func (s *Store) PlanUsageRollup(ctx context.Context, refs []PlanRef, days int) (*UsageRollup, error) {
	return QueryPlanUsageRollup(ctx, s.db, refs, days)
}

// PlanUsageRollup answers the rollup over the read-only handle.
func (r *ReadOnlyStore) PlanUsageRollup(ctx context.Context, refs []PlanRef, days int) (*UsageRollup, error) {
	if r == nil || r.db == nil {
		return BuildPlanUsageRollup(refs, nil, RollupWindowDays(days)), nil
	}
	return QueryPlanUsageRollup(ctx, r.db, refs, days)
}
