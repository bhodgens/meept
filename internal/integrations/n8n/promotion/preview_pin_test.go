package promotion

// preview_pin_test.go — A3 (bughunt 2026-12-27): created -> tested must
// never land without promo-versionid. An instance that returns no draft
// versionId leaves nothing to pin, so every publish path refuses the plan
// ("promo-versionid absent") with no failure marker and no self-healing.
// Pin both branches: versionId present -> tested + pinned; absent ->
// failed + promo-error=test + a failure section naming the missing pin.

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/integrations/n8n"
	"github.com/bhodgens/meept/internal/integrations/n8n/fake"
)

// testCounter wraps the real fake-backed client and counts TestWorkflow
// calls (the fake exposes no execution list), so the A3 pin can assert the
// unpinnable draft never reaches a dry-run.
type testCounter struct {
	*n8n.Client
	mu    sync.Mutex
	tests int
}

func (tc *testCounter) TestWorkflow(ctx context.Context, id string, pinData map[string]json.RawMessage, timeoutS int) (*n8n.TestResult, error) {
	tc.mu.Lock()
	tc.tests++
	tc.mu.Unlock()
	return tc.Client.TestWorkflow(ctx, id, pinData, timeoutS)
}

func (tc *testCounter) testCalls() int {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	return tc.tests
}

// TestPreviewPinsVersionIDWhenPresent is the green branch: the normal fake
// returns a draft versionId, so the plan reaches tested WITH the pin and
// keeps its wfid/execid.
func TestPreviewPinsVersionIDWhenPresent(t *testing.T) {
	srv := fake.New(t, fake.Options{})
	dir := t.TempDir()
	path := writePromotePlan(t, dir, "evo-promote_workflow-pin-ok-000031", "pin-ok",
		"digest runs every weekday morning", previewSDKCode)
	srv.SeedCredential("ReportHeader", "httpHeaderAuth")
	sw := NewPreviewSweeper(newFakeClient(t, srv), DefaultPlanSource{Dir: dir}, PreviewConfig{})

	for i := 1; i <= 2; i++ {
		if changed, err := sw.RunOnce(context.Background()); err != nil || changed != 1 {
			t.Fatalf("preview tick %d = (%d, %v), want (1, nil)", i, changed, err)
		}
	}
	if got := stageOf(t, path); got != PromoStageTested {
		t.Fatalf("stage = %q, want tested", got)
	}
	if got := metaOf(t, path, MetaKeyPromoVersionID); got == "" {
		t.Fatal("tested plan must carry the pinned promo-versionid")
	}
	if got := metaOf(t, path, MetaKeyPromoWfID); got == "" {
		t.Fatal("tested plan must keep its promo-wfid")
	}
	if got := metaOf(t, path, MetaKeyPromoError); got != "" {
		t.Fatalf("promo-error = %q, want none on the happy branch", got)
	}
}

// TestPreviewRefusesTestedWithoutVersionID is the A3 pin: when the instance
// reports no draft versionId, the plan must NOT advance to tested. It lands
// at failed with promo-error=test and a visible failure section, so the
// human sees why the promotion cannot be applied instead of approving a
// plan every publish path silently refuses.
func TestPreviewRefusesTestedWithoutVersionID(t *testing.T) {
	srv := fake.New(t, fake.Options{})
	dir := t.TempDir()
	path := writePromotePlan(t, dir, "evo-promote_workflow-pin-missing-000032", "pin-missing",
		"digest runs every weekday morning", previewSDKCode)
	srv.SeedCredential("ReportHeader", "httpHeaderAuth")
	cl := &testCounter{Client: newFakeClient(t, srv)}
	sw := NewPreviewSweeper(cl, DefaultPlanSource{Dir: dir}, PreviewConfig{})

	// Tick 1: none -> created.
	if changed, err := sw.RunOnce(context.Background()); err != nil || changed != 1 {
		t.Fatalf("preview tick 1 = (%d, %v), want (1, nil)", changed, err)
	}
	if got := stageOf(t, path); got != PromoStageCreated {
		t.Fatalf("stage after create = %q, want created", got)
	}
	wfid := metaOf(t, path, MetaKeyPromoWfID)
	if wfid == "" {
		t.Fatal("create must record promo-wfid")
	}

	// The instance drops the draft version id (pre-versioning instance /
	// omitted field): nothing to pin.
	w := srv.Workflows()[wfid]
	if w == nil {
		t.Fatalf("workflow %q missing from the fake", wfid)
	}
	w.VersionID = ""

	// Tick 2 must refuse the transition instead of tracing an unpinnable
	// workflow.
	if _, err := sw.RunOnce(context.Background()); err != nil {
		t.Fatalf("preview tick 2: %v", err)
	}
	if got := stageOf(t, path); got != PromoStageFailed {
		t.Fatalf("stage = %q, want failed (never tested without a version pin)", got)
	}
	if got := metaOf(t, path, MetaKeyPromoVersionID); got != "" {
		t.Fatalf("promo-versionid = %q, want absent", got)
	}
	if got := metaOf(t, path, MetaKeyPromoError); got != PromoErrorTest {
		t.Fatalf("promo-error = %q, want %q", got, PromoErrorTest)
	}
	body := mustRead(t, path)
	if !strings.Contains(body, "## Promotion failed") {
		t.Errorf("failure section missing:\n%s", body)
	}
	if !strings.Contains(body, "versionId") {
		t.Errorf("failure section must name the missing versionId:\n%s", body)
	}
	// The dry-run is not even attempted: no trace whose execution id could
	// never be published.
	if got := cl.testCalls(); got != 0 {
		t.Errorf("TestWorkflow calls = %d, want 0 (no dry-run without a pin)", got)
	}
}
