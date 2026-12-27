package metrics

// Unit tests for BuildPlanUsageRollup (plans-projects-overview leaf 01):
// task_id -> plan attribution mapping and day bucketing. Pure-function
// coverage of an already-tested aggregation package (QueryModelUsage
// lineage); the HTTP surface carries the e2e-tier coverage per
// docs/workflows/e2e-testing.md.

import (
	"math"
	"testing"
	"time"
)

func ts(year int, month time.Month, day int, hour int) time.Time {
	return time.Date(year, month, day, hour, 0, 0, 0, time.Local)
}

// TestBuildPlanUsageRollup_AttributionAndBucketing is the table-driven
// sweep over the pinned rules: empty task_id -> unattributed, unknown
// task_id -> unattributed, sparse days (no zero fill), cost 0 rows kept at
// 0.0, window edges inclusive/exclusive.
func TestBuildPlanUsageRollup_AttributionAndBucketing(t *testing.T) {
	window := RollupWindow{From: "2026-12-01", To: "2026-12-03"}

	calls := []rollupCallRow{
		// plan-a: two days, sparse (12-01 and 12-03; 12-02 absent).
		{TaskID: "task-a", Timestamp: ts(2026, 12, 1, 9), Tokens: 100, CostUSD: 0.5},
		{TaskID: "task-a", Timestamp: ts(2026, 12, 3, 10), Tokens: 50, CostUSD: 0},
		// plan-b: one day.
		{TaskID: "task-b", Timestamp: ts(2026, 12, 2, 12), Tokens: 10, CostUSD: 0.25},
		// empty task_id -> unattributed.
		{TaskID: "", Timestamp: ts(2026, 12, 2, 13), Tokens: 7, CostUSD: 0.1},
		// unknown task_id -> unattributed.
		{TaskID: "task-zzz", Timestamp: ts(2026, 12, 1, 14), Tokens: 3, CostUSD: 0},
		// same-day second row for plan-a (bucketed together).
		{TaskID: "task-a", Timestamp: ts(2026, 12, 1, 15), Tokens: 20, CostUSD: 0.1},
		// outside the window (before from / after to) -> dropped entirely.
		{TaskID: "task-a", Timestamp: ts(2026, 11, 30, 23), Tokens: 999, CostUSD: 9},
		{TaskID: "task-a", Timestamp: ts(2026, 12, 4, 0), Tokens: 888, CostUSD: 8},
	}

	refs := []PlanRef{
		{PlanID: "plan-b", TaskID: "task-b"},
		{PlanID: "plan-a", TaskID: "task-a"},
		// zero-usage plan: listed with empty days.
		{PlanID: "plan-c", TaskID: "task-c"},
		// empty-TaskID ref: can never receive rows.
		{PlanID: "plan-d", TaskID: ""},
	}

	got := BuildPlanUsageRollup(refs, calls, window)

	if got.Window != window {
		t.Errorf("window = %+v, want %+v", got.Window, window)
	}
	if len(got.Plans) != 4 {
		t.Fatalf("plans len = %d, want 4 (%+v)", len(got.Plans), got.Plans)
	}

	// Sorted by plan id.
	if got.Plans[0].PlanID != "plan-a" || got.Plans[1].PlanID != "plan-b" ||
		got.Plans[2].PlanID != "plan-c" || got.Plans[3].PlanID != "plan-d" {
		t.Fatalf("plan order = %s,%s,%s,%s; want plan-a..d",
			got.Plans[0].PlanID, got.Plans[1].PlanID, got.Plans[2].PlanID, got.Plans[3].PlanID)
	}

	a := got.Plans[0]
	if a.Tokens != 170 || a.CostUSD != 0.6 {
		t.Errorf("plan-a totals = (%d, %f), want (170, 0.6)", a.Tokens, a.CostUSD)
	}
	if len(a.Days) != 2 {
		t.Fatalf("plan-a days len = %d (%+v), want 2 (sparse)", len(a.Days), a.Days)
	}
	if a.Days[0].Date != "2026-12-01" || a.Days[0].Tokens != 120 || a.Days[0].CostUSD != 0.6 {
		t.Errorf("plan-a day0 = %+v, want 2026-12-01 tokens=120 cost=0.6", a.Days[0])
	}
	if a.Days[1].Date != "2026-12-03" || a.Days[1].Tokens != 50 || a.Days[1].CostUSD != 0 {
		t.Errorf("plan-a day1 = %+v, want 2026-12-03 tokens=50 cost=0", a.Days[1])
	}

	b := got.Plans[1]
	if b.Tokens != 10 || b.CostUSD != 0.25 || len(b.Days) != 1 || b.Days[0].Date != "2026-12-02" {
		t.Errorf("plan-b = %+v, want 1 day 2026-12-02 tokens=10 cost=0.25", b)
	}
	if got.Plans[2].Tokens != 0 || got.Plans[2].CostUSD != 0 || len(got.Plans[2].Days) != 0 {
		t.Errorf("plan-c = %+v, want zero totals + empty days", got.Plans[2])
	}
	if got.Plans[3].Tokens != 0 || len(got.Plans[3].Days) != 0 {
		t.Errorf("plan-d = %+v, want empty", got.Plans[3])
	}

	// Unattributed: empty + unknown task rows.
	if got.Unattributed.Tokens != 10 || got.Unattributed.CostUSD != 0.1 {
		t.Errorf("unattributed totals = (%d, %f), want (10, 0.1)",
			got.Unattributed.Tokens, got.Unattributed.CostUSD)
	}
	if len(got.Unattributed.Days) != 2 {
		t.Fatalf("unattributed days = %+v, want 2", got.Unattributed.Days)
	}
	if got.Unattributed.Days[0].Date != "2026-12-01" || got.Unattributed.Days[0].Tokens != 3 {
		t.Errorf("unattributed day0 = %+v, want 2026-12-01 tokens=3", got.Unattributed.Days[0])
	}
	if got.Unattributed.Days[1].Date != "2026-12-02" || got.Unattributed.Days[1].Tokens != 7 {
		t.Errorf("unattributed day1 = %+v, want 2026-12-02 tokens=7", got.Unattributed.Days[1])
	}

	// Grand totals exclude the dropped out-of-window rows.
	if got.Totals.Tokens != 190 || got.Totals.CostUSD != 0.95 {
		t.Errorf("totals = (%d, %f), want (190, 0.95)", got.Totals.Tokens, got.Totals.CostUSD)
	}
}

// TestBuildPlanUsageRollup_DuplicateTaskIDFirstRefWins pins the duplicate
// task_id rule (a task maps to at most one plan; first mapping wins).
func TestBuildPlanUsageRollup_DuplicateTaskIDFirstRefWins(t *testing.T) {
	window := RollupWindow{From: "2026-12-01", To: "2026-12-01"}
	refs := []PlanRef{
		{PlanID: "plan-2", TaskID: "task-x"},
		{PlanID: "plan-1", TaskID: "task-x"},
	}
	calls := []rollupCallRow{
		{TaskID: "task-x", Timestamp: ts(2026, 12, 1, 9), Tokens: 5, CostUSD: 1},
	}
	got := BuildPlanUsageRollup(refs, calls, window)
	// plan-2 is the FIRST ref carrying task-x, so it wins the mapping.
	if got.Plans[1].PlanID != "plan-2" || got.Plans[1].Tokens != 5 {
		t.Errorf("plan-2 = %+v, want tokens=5 (first ref wins)", got.Plans[1])
	}
	if got.Plans[0].PlanID != "plan-1" || got.Plans[0].Tokens != 0 {
		t.Errorf("plan-1 = %+v, want tokens=0", got.Plans[0])
	}
}

// TestBuildPlanUsageRollup_SessionFallback pins the session-fallback
// heuristic (plans->projects overview follow-up): a call with NO task_id
// whose session_id matches a plan's SourceSession attributes to that plan
// as via_session (counted in Tokens/CostUSD AND labeled ViaSession*);
// a call with an unknown task_id NEVER falls back (hard task attribution
// wins over the heuristic); unknown sessions stay unattributed.
func TestBuildPlanUsageRollup_SessionFallback(t *testing.T) {
	window := RollupWindow{From: "2026-12-01", To: "2026-12-02"}
	refs := []PlanRef{
		{PlanID: "plan-s", TaskID: "", SessionID: "sess-1"},
		{PlanID: "plan-t", TaskID: "task-t", SessionID: "sess-2"},
	}
	calls := []rollupCallRow{
		// session-only call matching plan-s: via_session attribution.
		{TaskID: "", SessionID: "sess-1", Timestamp: ts(2026, 12, 1, 9), Tokens: 200, CostUSD: 0.4},
		// task-attributed call for plan-t: hard attribution, NOT via_session.
		{TaskID: "task-t", SessionID: "sess-2", Timestamp: ts(2026, 12, 1, 10), Tokens: 50, CostUSD: 0.1},
		// unknown task_id (non-empty): stays unattributed, no fallback.
		{TaskID: "task-zzz", SessionID: "sess-1", Timestamp: ts(2026, 12, 2, 9), Tokens: 30, CostUSD: 0.05},
		// empty task + session matching NO plan: unattributed.
		{TaskID: "", SessionID: "sess-9", Timestamp: ts(2026, 12, 2, 10), Tokens: 10, CostUSD: 0.01},
	}
	got := BuildPlanUsageRollup(refs, calls, window)

	s := got.Plans[0] // plan-s (sorted first)
	if s.Tokens != 200 || s.CostUSD != 0.4 {
		t.Errorf("plan-s totals = (%d, %f), want (200, 0.4)", s.Tokens, s.CostUSD)
	}
	if s.ViaSessionTokens != 200 || s.ViaSessionCostUSD != 0.4 {
		t.Errorf("plan-s via_session = (%d, %f), want (200, 0.4)", s.ViaSessionTokens, s.ViaSessionCostUSD)
	}
	if len(s.Days) != 1 || s.Days[0].Date != "2026-12-01" {
		t.Errorf("plan-s days = %+v, want one 2026-12-01 bucket", s.Days)
	}

	tt := got.Plans[1] // plan-t
	if tt.Tokens != 50 || tt.ViaSessionTokens != 0 {
		t.Errorf("plan-t = (tokens %d, via %d), want (50, 0) — task rows never count as via_session", tt.Tokens, tt.ViaSessionTokens)
	}

	// Unknown task_id beats the session heuristic: stays unattributed.
	// Float sums compare with epsilon (repo float rule: no exact !=).
	if got.Unattributed.Tokens != 40 || math.Abs(got.Unattributed.CostUSD-0.06) > 1e-9 {
		t.Errorf("unattributed = (%d, %f), want (40, 0.06)", got.Unattributed.Tokens, got.Unattributed.CostUSD)
	}
}

// TestBuildPlanUsageRollup_DuplicateSessionFirstRefWins pins the session
// mapping rule: first ref carrying a session id owns it.
func TestBuildPlanUsageRollup_DuplicateSessionFirstRefWins(t *testing.T) {
	window := RollupWindow{From: "2026-12-01", To: "2026-12-01"}
	refs := []PlanRef{
		{PlanID: "plan-2", SessionID: "sess-x"},
		{PlanID: "plan-1", SessionID: "sess-x"},
	}
	calls := []rollupCallRow{
		{TaskID: "", SessionID: "sess-x", Timestamp: ts(2026, 12, 1, 9), Tokens: 5, CostUSD: 1},
	}
	got := BuildPlanUsageRollup(refs, calls, window)
	if got.Plans[1].PlanID != "plan-2" || got.Plans[1].Tokens != 5 || got.Plans[1].ViaSessionTokens != 5 {
		t.Errorf("plan-2 = %+v, want tokens=5 via=5 (first ref wins)", got.Plans[1])
	}
	if got.Plans[0].Tokens != 0 {
		t.Errorf("plan-1 = %+v, want zero", got.Plans[0])
	}
}

// TestBuildPlanUsageRollup_EmptyInputs: no refs + no calls -> empty but
// non-nil arrays and zero totals.
func TestBuildPlanUsageRollup_EmptyInputs(t *testing.T) {
	window := RollupWindow{From: "2026-12-01", To: "2026-12-01"}
	got := BuildPlanUsageRollup(nil, nil, window)
	if got.Plans == nil || got.Unattributed.Days == nil {
		t.Fatalf("nil arrays: plans=%v unattrDays=%v", got.Plans, got.Unattributed.Days)
	}
	if got.Totals.Tokens != 0 || got.Totals.CostUSD != 0 {
		t.Errorf("totals = %+v, want zero", got.Totals)
	}
	if got.Warning != "" {
		t.Errorf("warning = %q, want empty on the normal path", got.Warning)
	}
}

// TestRollupWindowDays pins the window math: N local dates, today
// inclusive.
func TestRollupWindowDays(t *testing.T) {
	w := RollupWindowDays(30)
	to, err := time.ParseInLocation("2006-01-02", w.To, time.Local)
	if err != nil {
		t.Fatalf("parse to: %v", err)
	}
	from, err := time.ParseInLocation("2006-01-02", w.From, time.Local)
	if err != nil {
		t.Fatalf("parse from: %v", err)
	}
	if to.Format("2006-01-02") != w.To || from.Format("2006-01-02") != w.From {
		t.Fatalf("window round-trip broken: %+v", w)
	}
	span := int(to.Sub(from).Hours()/24) + 1
	if span != 30 {
		t.Errorf("window span = %d days, want 30", span)
	}
	today := time.Now().Format("2006-01-02")
	if w.To != today {
		t.Errorf("window.To = %s, want today (%s)", w.To, today)
	}
}
