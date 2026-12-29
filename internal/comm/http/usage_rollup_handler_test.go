package http

// Handler tests for GET /api/v1/usage/rollup (plans-projects-overview
// leaf 01). House pattern: live_metrics_usage_test.go / plan_reject_test.go
// — a real metrics.Store seeded with llm_calls rows and a real plan store,
// both in temp dirs, driven through the registered mux. Degradation is
// exercised through a never-opened metrics.db path.
//
// The cross-package e2e coverage for this surface lives in
// e2e/suites/usage-rollup (hermetic tier).

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/task"
)

func defaultTestLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

// newRollupFixture builds a plan store (two plans: plan-a -> task-a,
// plan-b -> task-b, one plan with no task) and a metrics store seeded with
// attributed, empty-task, unknown-task and cost-0 rows across two days.
func newRollupFixture(t *testing.T, metricsPath string) (*services.ServiceRegistry, *metrics.Store) {
	t.Helper()
	logger := defaultTestLogger()
	dir := t.TempDir()

	pstore, err := plan.NewSQLiteStore(filepath.Join(dir, "plans.db"), logger)
	if err != nil {
		t.Fatalf("plan store: %v", err)
	}
	t.Cleanup(func() { pstore.Close() })

	cfg := config.PlansConfig{
		Mode: "threshold",
		Storage: config.PlansStorageConfig{
			DefaultPath:      dir,
			FilenameTemplate: "{{slug}}.md",
		},
	}
	mgr := plan.NewPlanManager(pstore, nil, cfg, nil, logger)
	reg := &services.ServiceRegistry{Plan: services.NewPlanService(mgr, pstore)}

	ctx := t.Context()
	for _, spec := range []struct{ id, title, taskID string }{
		{"plan-a", "plan a", "task-a"},
		{"plan-b", "plan b", "task-b"},
		{"plan-c", "no task", ""},
	} {
		if err := pstore.CreatePlan(ctx, &plan.Plan{
			ID:       spec.id,
			Title:    spec.title,
			State:    plan.StatePlanning,
			TaskID:   spec.taskID,
			FilePath: filepath.Join(dir, spec.id+".md"),
		}); err != nil {
			t.Fatalf("create plan %s: %v", spec.id, err)
		}
	}

	mstore, err := metrics.NewStore(&metrics.StoreConfig{
		DatabasePath:  metricsPath,
		BatchSize:     1,
		FlushInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("metrics store: %v", err)
	}
	t.Cleanup(func() { _ = mstore.Close() })

	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 10, 0, 0, 0, time.Local)
	yesterday := today.AddDate(0, 0, -1)
	for _, rec := range []metrics.LLMCallRecord{
		// plan-a today: two rows bucketed together, one cost 0.
		{Timestamp: today, TaskID: "task-a", TokensSent: 100, TokensRecv: 20, CostUSD: 0.5},
		{Timestamp: today.Add(time.Hour), TaskID: "task-a", TokensSent: 10, TokensRecv: 0, CostUSD: 0},
		// plan-a yesterday (sparse second day).
		{Timestamp: yesterday, TaskID: "task-a", TokensSent: 30, TokensRecv: 5, CostUSD: 0.2},
		// plan-b today.
		{Timestamp: today, TaskID: "task-b", TokensSent: 7, TokensRecv: 3, CostUSD: 0.01},
		// empty task_id -> unattributed.
		{Timestamp: today, TokensSent: 4, TokensRecv: 0, CostUSD: 0.001},
		// unknown task_id -> unattributed.
		{Timestamp: today, TaskID: "task-none", TokensSent: 6, TokensRecv: 0},
	} {
		mstore.RecordLLMCall(rec)
	}
	return reg, mstore
}

func TestUsageRollup_HandlerAttribution(t *testing.T) {
	metricsPath := filepath.Join(t.TempDir(), "metrics.db")
	reg, mstore := newRollupFixture(t, metricsPath)

	s := NewServer(ServerConfig{}, nil, nil, mstore, reg, nil)
	mux := http.NewServeMux()
	s.setupRESTRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/usage/rollup?project_id=&days=3", http.NoBody)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", w.Code, w.Body.String())
	}

	var body struct {
		Plans []struct {
			PlanID  string  `json:"plan_id"`
			Tokens  int64   `json:"tokens"`
			CostUSD float64 `json:"cost_usd"`
			Days    []struct {
				Date    string  `json:"date"`
				Tokens  int64   `json:"tokens"`
				CostUSD float64 `json:"cost_usd"`
			} `json:"days"`
		} `json:"plans"`
		Totals struct {
			Tokens  int64   `json:"tokens"`
			CostUSD float64 `json:"cost_usd"`
		} `json:"totals"`
		Window struct {
			From string `json:"from"`
			To   string `json:"to"`
		} `json:"window"`
		Unattributed struct {
			Tokens  int64   `json:"tokens"`
			CostUSD float64 `json:"cost_usd"`
			Days    []struct {
				Date   string `json:"date"`
				Tokens int64  `json:"tokens"`
			} `json:"days"`
		} `json:"unattributed"`
		Warning string `json:"warning"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v; body: %s", err, w.Body.String())
	}

	today := time.Now().Format("2006-01-02")
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	if body.Window.To != today || body.Window.From != time.Now().AddDate(0, 0, -2).Format("2006-01-02") {
		t.Errorf("window = %+v, want 3-day span ending today", body.Window)
	}
	if body.Warning != "" {
		t.Errorf("warning = %q, want empty on the healthy path", body.Warning)
	}
	if len(body.Plans) != 3 {
		t.Fatalf("plans = %d, want 3; body: %s", len(body.Plans), w.Body.String())
	}

	// Sorted by plan_id: plan-a, plan-b, plan-c.
	a, b, c := body.Plans[0], body.Plans[1], body.Plans[2]
	if a.PlanID != "plan-a" || a.Tokens != 165 || a.CostUSD != 0.7 {
		t.Errorf("plan-a = %+v, want tokens=165 cost=0.7", a)
	}
	if len(a.Days) != 2 {
		t.Fatalf("plan-a days = %+v, want 2 (sparse)", a.Days)
	}
	if a.Days[0].Date != yesterday || a.Days[0].Tokens != 35 || a.Days[0].CostUSD != 0.2 {
		t.Errorf("plan-a day0 = %+v, want %s tokens=35 cost=0.2", a.Days[0], yesterday)
	}
	if a.Days[1].Date != today || a.Days[1].Tokens != 130 || a.Days[1].CostUSD != 0.5 {
		t.Errorf("plan-a day1 = %+v, want %s tokens=130 cost=0.5", a.Days[1], today)
	}
	if b.PlanID != "plan-b" || b.Tokens != 10 || b.CostUSD != 0.01 || len(b.Days) != 1 {
		t.Errorf("plan-b = %+v, want tokens=10 cost=0.01 1 day", b)
	}
	if c.PlanID != "plan-c" || c.Tokens != 0 || len(c.Days) != 0 {
		t.Errorf("plan-c = %+v, want empty (no task)", c)
	}

	if body.Totals.Tokens != 185 {
		t.Errorf("totals tokens = %d, want 185", body.Totals.Tokens)
	}
	if diff := body.Totals.CostUSD - 0.711; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("totals cost = %f, want ~0.711", body.Totals.CostUSD)
	}
	if body.Unattributed.Tokens != 10 || len(body.Unattributed.Days) != 1 {
		t.Errorf("unattributed = %+v, want tokens=10 1 day", body.Unattributed)
	}
	if diff := body.Unattributed.CostUSD - 0.001; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("unattributed cost = %f, want ~0.001", body.Unattributed.CostUSD)
	}
}

// TestUsageRollup_MissingMetricsDB pins the degrade posture: no metrics.db
// -> HTTP 200, zero totals, empty day arrays, warning field set. MEEPT_HOME
// is pointed at a scratch dir so the fallback open cannot reach the real
// ~/.meept/metrics.db.
func TestUsageRollup_MissingMetricsDB(t *testing.T) {
	t.Setenv("MEEPT_HOME", t.TempDir())
	dir := t.TempDir()
	logger := defaultTestLogger()
	pstore, err := plan.NewSQLiteStore(filepath.Join(dir, "plans.db"), logger)
	if err != nil {
		t.Fatalf("plan store: %v", err)
	}
	t.Cleanup(func() { pstore.Close() })
	cfg := config.PlansConfig{
		Mode: "threshold",
		Storage: config.PlansStorageConfig{
			DefaultPath:      dir,
			FilenameTemplate: "{{slug}}.md",
		},
	}
	mgr := plan.NewPlanManager(pstore, nil, cfg, nil, logger)
	reg := &services.ServiceRegistry{Plan: services.NewPlanService(mgr, pstore)}

	// Seed three plans: degrade keeps the plan list at zero usage.
	ctx := t.Context()
	for _, id := range []string{"p1", "p2", "p3"} {
		if err := pstore.CreatePlan(ctx, &plan.Plan{
			ID:       id,
			Title:    id,
			State:    plan.StatePlanning,
			FilePath: filepath.Join(dir, id+".md"),
		}); err != nil {
			t.Fatalf("create plan %s: %v", id, err)
		}
	}

	// Server with NO wired metrics source and a metrics path that does not
	// exist: the handler must degrade, not error.
	s := NewServer(ServerConfig{}, nil, nil, nil, reg, nil)
	mux := http.NewServeMux()
	s.setupRESTRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/usage/rollup?project_id=", http.NoBody)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (degrade); body: %s", w.Code, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["warning"] == "" {
		t.Errorf("warning missing on degrade path: %s", w.Body.String())
	}
	// Degrade keeps the plan list (leaf 01: every plan row renders with
	// empty burn) but zeroes every bucket.
	plans, ok := body["plans"].([]any)
	if !ok || len(plans) != 3 {
		t.Fatalf("plans = %v, want 3 zero-usage rows on degrade", body["plans"])
	}
	for _, raw := range plans {
		p, pok := raw.(map[string]any)
		if !pok {
			t.Fatalf("plan row = %v, want object", raw)
		}
		if p["plan_id"] == "" {
			t.Errorf("plan row missing plan_id: %v", p)
		}
		if p["tokens"] != float64(0) || p["cost_usd"] != float64(0) {
			t.Errorf("plan row %v not zeroed", p)
		}
		if days, dok := p["days"].([]any); !dok || len(days) != 0 {
			t.Errorf("plan row %v days = %v, want empty array", p, p["days"])
		}
	}
	totals, _ := body["totals"].(map[string]any)
	if totals == nil || totals["tokens"] != float64(0) || totals["cost_usd"] != float64(0) {
		t.Errorf("totals = %v, want zeros", body["totals"])
	}
	unattr, _ := body["unattributed"].(map[string]any)
	if unattr == nil || unattr["tokens"] != float64(0) {
		t.Errorf("unattributed = %v, want zeroed", body["unattributed"])
	}
}

// TestUsageRollup_BadDaysParam: out-of-range days -> 400.
func TestUsageRollup_BadDaysParam(t *testing.T) {
	reg, _ := newRollupFixture(t, filepath.Join(t.TempDir(), "metrics.db"))
	s := NewServer(ServerConfig{}, nil, nil, nil, reg, nil)
	mux := http.NewServeMux()
	s.setupRESTRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/usage/rollup?days=0", http.NoBody)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body: %s", w.Code, w.Body.String())
	}
}

// TestUsageRollup_SessionTasksArm pins the session_tasks arm (session-fidelity
// C-D3): llm_calls.session_id -> session_tasks.task_id -> plans.task_id. A
// plan whose task is linked to a work session attributes task-less calls from
// that session to the plan (via_session_*), and the plan appears once even
// though the caller supplies several PlanRefs for it.
func TestUsageRollup_SessionTasksArm(t *testing.T) {
	logger := defaultTestLogger()
	dir := t.TempDir()

	// Real task registry backed by its own sqlite file: LinkSession writes
	// session_tasks and Get hydrates LinkedSessions.
	registry, err := task.NewRegistry(filepath.Join(dir, "tasks.db"), nil, logger)
	if err != nil {
		t.Fatalf("task registry: %v", err)
	}
	t.Cleanup(func() {
		if cerr := registry.Close(); cerr != nil {
			t.Logf("close task registry: %v", cerr)
		}
	})
	ctx := t.Context()
	tk, err := registry.Create(ctx, "linked work", "")
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if err := registry.LinkSession(ctx, tk.ID, "session-st-arm"); err != nil {
		t.Fatalf("link session: %v", err)
	}

	// Plan storing the task id (no SourceSession: the session comes solely
	// from session_tasks).
	pstore, err := plan.NewSQLiteStore(filepath.Join(dir, "plans.db"), logger)
	if err != nil {
		t.Fatalf("plan store: %v", err)
	}
	t.Cleanup(func() { pstore.Close() })
	cfg := config.PlansConfig{
		Mode: "threshold",
		Storage: config.PlansStorageConfig{
			DefaultPath:      dir,
			FilenameTemplate: "{{slug}}.md",
		},
	}
	mgr := plan.NewPlanManager(pstore, nil, cfg, nil, logger)
	if err := pstore.CreatePlan(ctx, &plan.Plan{
		ID:       "plan-st",
		Title:    "plan st",
		State:    plan.StatePlanning,
		TaskID:   tk.ID,
		FilePath: filepath.Join(dir, "plan-st.md"),
	}); err != nil {
		t.Fatalf("create plan: %v", err)
	}
	reg := &services.ServiceRegistry{
		Plan: services.NewPlanService(mgr, pstore),
		Task: services.NewTaskService(registry),
	}

	mstore, err := metrics.NewStore(&metrics.StoreConfig{
		DatabasePath:  filepath.Join(dir, "metrics.db"),
		BatchSize:     1,
		FlushInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("metrics store: %v", err)
	}
	t.Cleanup(func() {
		if cerr := mstore.Close(); cerr != nil {
			t.Logf("close metrics store: %v", cerr)
		}
	})
	// Task-less call in the linked session (session_tasks arm only).
	mstore.RecordLLMCall(metrics.LLMCallRecord{
		Timestamp:  time.Now(),
		Provider:   "prov",
		ModelID:    "model",
		SessionID:  "session-st-arm",
		TokensSent: 40,
		TokensRecv: 10,
		CostUSD:    0.25,
		CostStatus: "estimated",
		CostSource: "models_json5",
	})

	s := NewServer(ServerConfig{}, nil, nil, mstore, reg, nil)
	mux := http.NewServeMux()
	s.setupRESTRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/usage/rollup?project_id=&days=3", http.NoBody)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", w.Code, w.Body.String())
	}

	var body struct {
		Plans []struct {
			PlanID            string  `json:"plan_id"`
			Tokens            int64   `json:"tokens"`
			CostUSD           float64 `json:"cost_usd"`
			ViaSessionTokens  int64   `json:"via_session_tokens"`
			ViaSessionCostUSD float64 `json:"via_session_cost_usd"`
		} `json:"plans"`
		Unattributed struct {
			Tokens int64 `json:"tokens"`
		} `json:"unattributed"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v; body: %s", err, w.Body.String())
	}
	if len(body.Plans) != 1 {
		t.Fatalf("plans len = %d, want 1 (no duplicate plan rows): %+v", len(body.Plans), body.Plans)
	}
	p := body.Plans[0]
	if p.PlanID != "plan-st" || p.Tokens != 50 || p.CostUSD != 0.25 {
		t.Errorf("plan-st = %+v, want tokens=50 cost=0.25", p)
	}
	if p.ViaSessionTokens != 50 || p.ViaSessionCostUSD != 0.25 {
		t.Errorf("plan-st via_session = {tokens:%d cost:%v}, want {50 0.25}", p.ViaSessionTokens, p.ViaSessionCostUSD)
	}
	if body.Unattributed.Tokens != 0 {
		t.Errorf("unattributed tokens = %d, want 0 (session arm attributed)", body.Unattributed.Tokens)
	}
}
