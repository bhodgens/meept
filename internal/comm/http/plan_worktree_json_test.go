package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/bhodgens/meept/internal/services"
)

// TestPlanWorktreeBindingJSON pins the plans API shape for the
// plan -> worktree/branch binding: both fields appear on a provisioned plan,
// and both are OMITTED (omitempty) on a plan that never provisioned a
// worktree, so old clients see no change.
func TestPlanWorktreeBindingJSON(t *testing.T) {
	tps := newTestPlanService(t)
	srv := NewServer(ServerConfig{}, nil, nil, nil,
		&services.ServiceRegistry{Plan: tps.PlanService}, nil)

	bound := createPendingPlan(t, tps)
	if won, err := tps.mgr.SetPlanWorktree(t.Context(), bound.ID,
		"/state/phase-worktrees/task-y-build", "feat/planwt"); err != nil || !won {
		t.Fatalf("SetPlanWorktree = (%v, %v); want (true, nil)", won, err)
	}
	unbound := createPendingPlan(t, tps)

	// Single-plan GET.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/plans/"+bound.ID, nil)
	req.SetPathValue("id", bound.ID)
	w := httptest.NewRecorder()
	srv.handlePlanGet(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET status = %d; body: %s", w.Code, w.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode GET body: %v", err)
	}
	if got["worktree_path"] != "/state/phase-worktrees/task-y-build" {
		t.Errorf("worktree_path = %v; want the provisioned path", got["worktree_path"])
	}
	if got["worktree_branch"] != "feat/planwt" {
		t.Errorf("worktree_branch = %v; want feat/planwt", got["worktree_branch"])
	}

	// Unbound plan: keys omitted entirely (not null, not "").
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/plans/"+unbound.ID, nil)
	req2.SetPathValue("id", unbound.ID)
	w2 := httptest.NewRecorder()
	srv.handlePlanGet(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("GET unbound status = %d; body: %s", w2.Code, w2.Body.String())
	}
	var unboundBody map[string]any
	if err := json.Unmarshal(w2.Body.Bytes(), &unboundBody); err != nil {
		t.Fatalf("decode unbound body: %v", err)
	}
	if _, ok := unboundBody["worktree_path"]; ok {
		t.Errorf("unbound plan carried worktree_path = %v; want key omitted", unboundBody["worktree_path"])
	}
	if _, ok := unboundBody["worktree_branch"]; ok {
		t.Errorf("unbound plan carried worktree_branch = %v; want key omitted", unboundBody["worktree_branch"])
	}

	// List shape: the bound row carries the fields, the unbound row omits them.
	req3 := httptest.NewRequest(http.MethodGet, "/api/v1/plans?limit=50", nil)
	w3 := httptest.NewRecorder()
	srv.handlePlanList(w3, req3)
	if w3.Code != http.StatusOK {
		t.Fatalf("LIST status = %d; body: %s", w3.Code, w3.Body.String())
	}
	var listBody struct {
		Plans []map[string]any `json:"plans"`
	}
	if err := json.Unmarshal(w3.Body.Bytes(), &listBody); err != nil {
		t.Fatalf("decode list body: %v", err)
	}
	seen := map[string]map[string]any{}
	for _, row := range listBody.Plans {
		if id, _ := row["id"].(string); id != "" {
			seen[id] = row
		}
	}
	boundRow, ok := seen[bound.ID]
	if !ok {
		t.Fatalf("bound plan %s missing from list", bound.ID)
	}
	if boundRow["worktree_branch"] != "feat/planwt" {
		t.Errorf("list worktree_branch = %v; want feat/planwt", boundRow["worktree_branch"])
	}
	unboundRow, ok := seen[unbound.ID]
	if !ok {
		t.Fatalf("unbound plan %s missing from list", unbound.ID)
	}
	if _, ok := unboundRow["worktree_path"]; ok {
		t.Errorf("list unbound row carried worktree_path = %v; want key omitted", unboundRow["worktree_path"])
	}
	if _, ok := unboundRow["worktree_branch"]; ok {
		t.Errorf("list unbound row carried worktree_branch = %v; want key omitted", unboundRow["worktree_branch"])
	}
}
