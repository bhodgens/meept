package rpc

// budget_trip_test.go — issue #290 pins (rpc half): the rollup carries
// the goal cap (goal.graph + project.missions) and the attention feed
// publishes the budget_cap item exactly once per crossing episode,
// re-arming when spend drops back under the cap.
//
// RED-proof: before #290 GoalGraphRollup had no BudgetCapUSD field and
// AttentionDeps had no GoalBudgetCaps/GoalSpend seams; this file fails
// to compile against the pre-change tree.

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/task"
)

// ---------------------------------------------------------------------------
// Rollup carries the cap
// ---------------------------------------------------------------------------

func graph290Handler(node *GoalGraphNode) *GoalGraphHandler {
	return NewGoalGraphHandler(GoalGraphDeps{
		GetGoal: func(context.Context, string) (*GoalGraphNode, error) { return node, nil },
	})
}

func TestGoalGraphRollup_CarriesBudgetCap(t *testing.T) {
	h := graph290Handler(&GoalGraphNode{
		ID: "g-290", EmployeeID: "e-290", State: "active",
		Objective: "cap pin", Health: "ok", BudgetCapUSD: 30,
	})
	res, err := h.buildGraph(context.Background(), "g-290")
	if err != nil {
		t.Fatalf("buildGraph: %v", err)
	}
	resp := res.(*GoalGraphResponse)
	if resp.Rollup.BudgetCapUSD != 30 {
		t.Errorf("rollup.BudgetCapUSD = %v, want 30", resp.Rollup.BudgetCapUSD)
	}
	raw, err := json.Marshal(resp.Rollup)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if v, ok := m["budget_cap_usd"].(float64); !ok || v != 30 {
		t.Errorf("wire budget_cap_usd = %v (%s), want 30", m["budget_cap_usd"], raw)
	}
}

func TestGoalGraphRollup_NoCapOmitsKey(t *testing.T) {
	h := graph290Handler(&GoalGraphNode{
		ID: "g-290b", EmployeeID: "e-290", State: "active",
		Objective: "no-cap pin", Health: "ok",
	})
	res, err := h.buildGraph(context.Background(), "g-290b")
	if err != nil {
		t.Fatalf("buildGraph: %v", err)
	}
	raw, err := json.Marshal(res.(*GoalGraphResponse).Rollup)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, present := m["budget_cap_usd"]; present {
		t.Errorf("budget_cap_usd emitted with no cap: %s (want omitempty absence)", raw)
	}
}

func TestMissionsRollup_CarriesBudgetCap(t *testing.T) {
	f := newMissionsFixture(t)
	defer f.closeAll()

	// Give the fixture goal a cap via the node the GetGoal seam returns.
	// (The fixture's GetGoal returns a fixed node; wrap it.)
	f.handler.deps.GetGoal = func(_ context.Context, goalID string) (*GoalGraphNode, error) {
		return &GoalGraphNode{
			ID: goalID, EmployeeID: "e-291", State: "active",
			Objective: "291 fixture goal", Health: "ok", BudgetCapUSD: 2.00,
		}, nil
	}
	seed291Plan(t, f, "p-290", "", "g-291")

	raw := json.RawMessage(`{"project_id": ""}`)
	res, err := f.handler.handleProjectMissions(context.Background(), raw)
	if err != nil {
		t.Fatalf("project.missions: %v", err)
	}
	missions := res.(*ProjectMissionsResponse).Missions
	if len(missions) != 1 {
		t.Fatalf("missions len = %d, want 1", len(missions))
	}
	if missions[0].Rollup.BudgetCapUSD != 2.00 {
		t.Errorf("mission rollup BudgetCapUSD = %v, want 2.00", missions[0].Rollup.BudgetCapUSD)
	}
}

// ---------------------------------------------------------------------------
// The trip: publish once per crossing, re-arm under the cap
// ---------------------------------------------------------------------------

func tripHandler(t *testing.T, caps map[string]float64, spend []GoalSpendEntry) *AttentionHandler {
	t.Helper()
	tasks, err := task.NewStore(filepath.Join(t.TempDir(), "tasks.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("task store: %v", err)
	}
	return NewAttentionHandler(AttentionDeps{
		TasksDB:        func() *sql.DB { return tasks.DB() },
		GoalBudgetCaps: func(context.Context) (map[string]float64, error) { return caps, nil },
		GoalSpend:      func(context.Context) ([]GoalSpendEntry, error) { return spend, nil },
	})
}

// attention290 calls attention.list all-scope and returns the
// budget_cap items.
func attention290(t *testing.T, h *AttentionHandler) []AttentionItem {
	t.Helper()
	res, err := h.handleAttentionList(context.Background(), []byte(`{}`))
	if err != nil {
		t.Fatalf("attention.list: %v", err)
	}
	items := res.(map[string]any)["items"].([]AttentionItem)
	out := []AttentionItem{}
	for _, it := range items {
		if it.Kind == AttentionKindBudgetCap {
			out = append(out, it)
		}
	}
	return out
}

func TestBudgetCapTrip_PublishesOncePerEpisode(t *testing.T) {
	h := tripHandler(t,
		map[string]float64{"g-cap": 10},
		[]GoalSpendEntry{{GoalID: "g-cap", SpentUSD: 12.5}},
	)

	// First poll: the crossing publishes ONE item.
	first := attention290(t, h)
	if len(first) != 1 {
		t.Fatalf("first poll items = %d, want 1 (%+v)", len(first), first)
	}
	item := first[0]
	if item.ID != "att:budget_cap:g-cap" {
		t.Errorf("item id = %q, want att:budget_cap:g-cap", item.ID)
	}
	if item.GoalID != "g-cap" {
		t.Errorf("goal_id = %q, want g-cap", item.GoalID)
	}
	if item.Resolve == nil || item.Resolve.RPC != "agents.goals.set_budget_cap" {
		t.Errorf("resolve = %+v, want agents.goals.set_budget_cap", item.Resolve)
	}
	// The raise params propose 2x the current cap, past the spent amount.
	if v, ok := item.Resolve.Params["budget_cap_usd"].(float64); !ok || v != 20 {
		t.Errorf("resolve budget_cap_usd = %v, want 20 (2x cap)", item.Resolve.Params["budget_cap_usd"])
	}

	// Second poll: the SAME item again (idempotent — no duplicate, no
	// new id, the crossing does not re-fire).
	second := attention290(t, h)
	if len(second) != 1 || second[0].ID != item.ID {
		t.Fatalf("second poll items = %+v, want the same single item", second)
	}
}

func TestBudgetCapTrip_ReArmsAfterRaise(t *testing.T) {
	caps := map[string]float64{"g-re": 10}
	spend := []GoalSpendEntry{{GoalID: "g-re", SpentUSD: 12.5}}
	h := tripHandler(t, caps, spend)

	if got := attention290(t, h); len(got) != 1 {
		t.Fatalf("first poll = %+v, want 1 item", got)
	}

	// The operator raises the cap past the spend (#292/#290 path): spend
	// drops back under -> the armed key clears (re-arm).
	caps["g-re"] = 50
	if got := attention290(t, h); len(got) != 0 {
		t.Fatalf("post-raise poll = %+v, want 0 items (spend under cap)", got)
	}

	// Spend crosses the NEW cap: the item publishes again (re-armed).
	spend[0].SpentUSD = 55
	if got := attention290(t, h); len(got) != 1 {
		t.Fatalf("re-cross poll = %+v, want 1 item (trip re-armed)", got)
	}
}

func TestBudgetCapTrip_NoCapOrUnderCapNoItem(t *testing.T) {
	h := tripHandler(t,
		map[string]float64{"g-ok": 10, "g-zero": 0},
		[]GoalSpendEntry{{GoalID: "g-ok", SpentUSD: 5}, {GoalID: "g-zero", SpentUSD: 99}},
	)
	if got := attention290(t, h); len(got) != 0 {
		t.Fatalf("items = %+v, want none (under cap / zero cap)", got)
	}
}

func TestBudgetCapTrip_NilSeamsKindAbsent(t *testing.T) {
	tasks, err := task.NewStore(filepath.Join(t.TempDir(), "tasks.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("task store: %v", err)
	}
	h := NewAttentionHandler(AttentionDeps{
		TasksDB: func() *sql.DB { return tasks.DB() },
	})
	if got := attention290(t, h); len(got) != 0 {
		t.Fatalf("items = %+v, want none (seams unwired)", got)
	}
}
