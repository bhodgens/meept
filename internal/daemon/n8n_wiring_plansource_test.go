package daemon

// n8n_wiring_plansource_test.go — approved-FAMILY enumeration pin
// (live-acceptance fix 2026-12-27): n8nPlanSource.ListPendingPromotions
// must surface promote plans resting at any approved-family state
// (approved, synthesizing, executing, completed, confirmed), not just
// state=="approved". In production ApprovePlan races past approved into
// completed within seconds of the plan.approved event, so an
// approved-only listing made RetryTransientApproved and
// RecoverApprovedPromotions permanently blind; rejected/cancelled plans
// stay excluded by construction.

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/plan"
)

// stampPromoteProvenance injects the evolver promote_meta keys into a
// plan file's ## Meta block (the on-disk shape the evolver writes).
func stampPromoteProvenance(t *testing.T, path, proposalID string) {
	t.Helper()
	content, err := os.ReadFile(path) //nolint:gosec // test fixture
	if err != nil {
		t.Fatal(err)
	}
	stamped := strings.Replace(string(content),
		"- status: ",
		"- origin: skill-evolver\n"+
			"- proposal_id: "+proposalID+"\n"+
			"- action: promote_workflow\n"+
			"- status: ", 1)
	if stamped == string(content) {
		t.Fatalf("fixture anchor '- status:' not found in %s", path)
	}
	if err := os.WriteFile(path, []byte(stamped), 0o644); err != nil { //nolint:gosec // test fixture
		t.Fatal(err)
	}
}

func TestN8nPlanSource_ListsApprovedFamilyStates(t *testing.T) {
	dir := t.TempDir()
	store, err := plan.NewSQLiteStore(filepath.Join(dir, "plans.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("plan store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	// Zero config = RequireApproval=false: SubmitPlan auto-approves, so
	// each plan lands in StateApproved without an explicit ApprovePlan.
	pm := plan.NewPlanManager(store, nil, planConfigForAdapterTest(), nil, slog.New(slog.DiscardHandler))
	ctx := context.Background()

	// One plan resting at completed (the exact live shape: approval
	// already drove it through synthesizing -> executing -> completed)
	// and one rejected/cancelled plan that must never be listed.
	completed, err := pm.CreatePlan(ctx, "promote completed probe", "d", "proj", dir, "")
	if err != nil {
		t.Fatalf("create completed plan: %v", err)
	}
	stampPromoteProvenance(t, completed.FilePath, "evo-promote_workflow-comp-000001")
	if err := pm.SubmitPlan(ctx, completed.ID); err != nil {
		t.Fatalf("submit: %v", err)
	}
	// Production rest state after Synthesize: completed, NOT approved.
	if err := store.SetPlanState(ctx, completed.ID, plan.StateCompleted); err != nil {
		t.Fatalf("set completed: %v", err)
	}

	cancelled, err := pm.CreatePlan(ctx, "promote cancelled probe", "d", "proj", dir, "")
	if err != nil {
		t.Fatalf("create cancelled plan: %v", err)
	}
	stampPromoteProvenance(t, cancelled.FilePath, "evo-promote_workflow-canc-000002")
	if err := pm.CancelPlan(ctx, cancelled.ID, "human said no"); err != nil {
		t.Fatalf("cancel: %v", err)
	}

	// Non-promote provenance in the family: filtered by the disk census.
	plain, err := pm.CreatePlan(ctx, "plain approved probe", "d", "proj", dir, "")
	if err != nil {
		t.Fatalf("create plain plan: %v", err)
	}
	if err := pm.SubmitPlan(ctx, plain.ID); err != nil {
		t.Fatalf("submit: %v", err)
	}

	source := &n8nPlanSource{
		// The plans' own dir doubles as the sink dir: none of them are
		// pending_approval, so the base scan contributes nothing and the
		// listing is purely the manager-family enumeration under test.
		dir:      dir,
		managers: func() []*plan.PlanManager { return []*plan.PlanManager{pm} },
	}
	got, err := source.ListPendingPromotions(ctx)
	if err != nil {
		t.Fatalf("ListPendingPromotions: %v", err)
	}
	byPath := map[string]string{}
	for _, pp := range got {
		byPath[pp.Path] = pp.ProposalID
	}
	if pid, ok := byPath[completed.FilePath]; !ok {
		t.Errorf("completed-state promote plan missing from listing: %v", byPath)
	} else if pid != "evo-promote_workflow-comp-000001" {
		t.Errorf("proposal id = %q, want the stamped id", pid)
	}
	if _, ok := byPath[cancelled.FilePath]; ok {
		t.Error("cancelled promote plan must NOT be listed (excluded by construction)")
	}
	if _, ok := byPath[plain.FilePath]; ok {
		t.Error("plan without promote provenance must NOT be listed (disk census)")
	}
}
