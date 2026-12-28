package daemon

// n8n_rpc_test.go — n8n.status pins. A2 (bughunt 2026-12-27): the status
// verb reports the INSTANCE workflow count, not the size of its own
// Limit:1 probe page. A two-workflow fake instance must answer 2 (the
// pre-fix code answered 1 whenever any workflow existed).

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/integrations/n8n"
	"github.com/bhodgens/meept/internal/integrations/n8n/fake"
	"github.com/bhodgens/meept/internal/integrations/n8n/promotion"
	"github.com/bhodgens/meept/internal/plan"
)

// statusOps builds an n8nOps over a real client pointed at srv (the same
// wiring Configured() requires: client + registry + plan source).
func statusOps(t *testing.T, srv *fake.Server) *n8nOps {
	t.Helper()
	reg, err := promotion.OpenRegistry(t.TempDir() + "/n8n-registry.db")
	if err != nil {
		t.Fatalf("OpenRegistry: %v", err)
	}
	t.Cleanup(func() { reg.Close() })
	c := &Components{
		Logger:      slog.New(&memHandler{}),
		Config:      config.DefaultConfig(),
		N8nClient:   n8n.NewClient(n8n.Config{BaseURL: srv.URL(), APIToken: "tok_status", Timeout: 5 * time.Second}),
		N8nRegistry: reg,
		N8nPlanSource: &n8nPlanSource{
			dir:      t.TempDir(),
			managers: func() []*plan.PlanManager { return nil },
		},
	}
	t.Cleanup(func() { c.N8nClient.Close() })
	return &n8nOps{c: c, logger: c.Logger}
}

// TestN8nStatusReportsInstanceWorkflowCount pins A2: two seeded workflows
// -> workflows == 2 (not the probe page length of 1), and an empty
// instance -> 0.
func TestN8nStatusReportsInstanceWorkflowCount(t *testing.T) {
	srv := fake.New(t, fake.Options{})
	for _, name := range []string{"wf-a", "wf-b"} {
		srv.AddWorkflow(&fake.StoredWorkflow{
			Name:           name,
			VersionID:      "ver_" + name,
			AvailableInMCP: true,
		})
	}
	view, err := statusOps(t, srv).Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if view.Breaker != "closed" {
		t.Fatalf("breaker = %q, want closed", view.Breaker)
	}
	if view.Error != "" {
		t.Fatalf("probe error = %q, want none", view.Error)
	}
	if view.Workflows != 2 {
		t.Fatalf("workflows = %d, want 2 (instance count from search_workflows.count, not the Limit:1 page length)", view.Workflows)
	}
}

// TestN8nStatusEmptyInstanceReportsZero is the other side of A2: an
// instance with no workflows answers 0, never -1 (probed) or 1.
func TestN8nStatusEmptyInstanceReportsZero(t *testing.T) {
	srv := fake.New(t, fake.Options{})
	view, err := statusOps(t, srv).Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if view.Workflows != 0 {
		t.Fatalf("workflows = %d, want 0 on an empty instance", view.Workflows)
	}
}
