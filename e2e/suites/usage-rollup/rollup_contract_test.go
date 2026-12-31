//go:build e2e

// usage-rollup-01 (plans-projects-overview leaf 01): the cross-package
// contract the unit tiers cannot see end to end.
//
//	Given a sandbox daemon whose plans.db carries two plans for one
//	project (plan-a -> task-a, plan-b -> task-b) and whose metrics.db
//	carries llm_calls rows attributed to those tasks plus empty- and
//	unknown-task rows;
//	When GET /api/v1/usage/rollup?project_id=&days=7 is called over the
//	live HTTPS transport;
//	Then the response matches the pinned leaf-01 contract exactly:
//	attributed sums per plan, sparse days, unattributed bucket, window,
//	and grand totals — the daemon resolved the plan_id -> task_id map
//	from ITS plan service and aggregated ITS metrics.db (no fabricated
//	attribution).
package usage_rollup

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"

	_ "modernc.org/sqlite" // pure-Go sqlite driver (module dep of the daemon)
)

// openSandboxDBx opens a sandbox DB file read-write (the goal-cost-rollup
// helper idiom): the daemon owns the migrated schema; the suite only
// inserts fixture rows.
func openSandboxDBx(t *testing.T, path string) (*sql.DB, error) {
	t.Helper()
	return sql.Open("sqlite", path)
}

// rollupResponse mirrors the pinned leaf-01 contract (only the fields the
// assertions read).
type rollupResponse struct {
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
			Date string `json:"date"`
		} `json:"days"`
	} `json:"unattributed"`
	Warning string `json:"warning"`
}

func getRollup(t *testing.T, s *harness.Stack, query string) (int, rollupResponse) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.HTTPBaseURL()+"/api/v1/usage/rollup"+query, nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // self-signed scratch cert
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET /api/v1/usage/rollup: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out rollupResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode rollup body %s: %v", body, err)
	}
	return resp.StatusCode, out
}

func seedDB(t *testing.T, s *harness.Stack) {
	t.Helper()
	// plans.db: two plans in one project, one task-linked each, plus a
	// task-less plan that must list with empty days.
	pdb, err := openSandboxDBx(t, s.StateDir+"/plans.db")
	if err != nil {
		t.Fatalf("open plans.db: %v", err)
	}
	defer pdb.Close()
	now := time.Now().UTC().Format(time.RFC3339)
	for _, p := range []struct{ id, task string }{
		{"ur-plan-a", "ur-task-a"},
		{"ur-plan-b", "ur-task-b"},
		{"ur-plan-c", ""},
	} {
		if _, err := pdb.Exec(
			`INSERT INTO plans (id, title, description, file_path, project_id, state, task_id, created_at, updated_at)
			 VALUES (?, ?, 'usage-rollup e2e fixture', '/tmp/`+p.id+`.md', 'ur-project', 'planning', ?, ?, ?)`,
			p.id, p.id, p.task, now, now); err != nil {
			t.Fatalf("seed plan %s: %v", p.id, err)
		}
	}
	// metrics.db: attributed, empty-task, unknown-task rows today.
	mdb, err := openSandboxDBx(t, s.StateDir+"/metrics.db")
	if err != nil {
		t.Fatalf("open metrics.db: %v", err)
	}
	defer mdb.Close()
	rows := []struct {
		task       string
		sent, recv int64
		cost       float64
	}{
		{"ur-task-a", 100, 20, 0.5},
		{"ur-task-b", 7, 3, 0.01},
		{"", 4, 0, 0.001},         // empty task_id -> unattributed
		{"ur-task-none", 6, 0, 0}, // unknown task_id -> unattributed
	}
	for i, r := range rows {
		if _, err := mdb.Exec(
			`INSERT INTO llm_calls (provider, model_id, tokens_sent, tokens_received, cost_usd, task_id, span_id)
			 VALUES ('usage-rollup', 'ur-model', ?, ?, ?, ?, ?)`,
			r.sent, r.recv, r.cost, r.task,
			"ur-span-"+string(rune('a'+i))); err != nil {
			t.Fatalf("seed llm_call %d: %v", i, err)
		}
	}
}

func TestUsageRollupEndpointContract(t *testing.T) {
	s := harness.Start(t)
	seedDB(t, s)

	code, got := getRollup(t, s, "?project_id=ur-project&days=7")
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if got.Warning != "" {
		t.Errorf("warning = %q, want empty on the healthy path", got.Warning)
	}

	today := time.Now().Format("2006-01-02")
	from := time.Now().AddDate(0, 0, -6).Format("2006-01-02")
	if got.Window.To != today || got.Window.From != from {
		t.Errorf("window = %+v, want 7-day span ending %s", got.Window, today)
	}

	if len(got.Plans) != 3 {
		t.Fatalf("plans = %d, want 3", len(got.Plans))
	}
	ids := []string{got.Plans[0].PlanID, got.Plans[1].PlanID, got.Plans[2].PlanID}
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	for i := range ids {
		if ids[i] != sorted[i] {
			t.Fatalf("plans not sorted by plan_id: %v", ids)
		}
	}

	a, b, c := got.Plans[0], got.Plans[1], got.Plans[2]
	if a.PlanID != "ur-plan-a" || a.Tokens != 120 || a.CostUSD != 0.5 {
		t.Errorf("plan-a = %+v, want tokens=120 cost=0.5", a)
	}
	if len(a.Days) != 1 || a.Days[0].Date != today || a.Days[0].Tokens != 120 {
		t.Errorf("plan-a days = %+v, want 1 sparse day %s tokens=120", a.Days, today)
	}
	if b.PlanID != "ur-plan-b" || b.Tokens != 10 || b.CostUSD != 0.01 {
		t.Errorf("plan-b = %+v, want tokens=10 cost=0.01", b)
	}
	if c.PlanID != "ur-plan-c" || c.Tokens != 0 || len(c.Days) != 0 {
		t.Errorf("plan-c = %+v, want empty (no task)", c)
	}

	if got.Totals.Tokens != 140 {
		t.Errorf("totals.tokens = %d, want 140", got.Totals.Tokens)
	}
	if diff := got.Totals.CostUSD - 0.511; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("totals.cost_usd = %f, want ~0.511", got.Totals.CostUSD)
	}
	if got.Unattributed.Tokens != 10 || len(got.Unattributed.Days) != 1 {
		t.Errorf("unattributed = %+v, want tokens=10, 1 day", got.Unattributed)
	}
}
