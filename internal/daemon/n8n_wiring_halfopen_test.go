package daemon

// n8n_wiring_halfopen_test.go — pins for the halfOpen quiet-system
// deadlock fix (live finding 2026-12-28, T6 acceptance). The recovery
// sweep and the drift loop used to skip every pass while
// BreakerState() != "closed". But halfOpen only closes on a successful
// real METHOD call (breaker.go: the probe opens the episode, then
// callWithBreaker admits exactly ONE trial which closes it on success)
// — and in a quiet daemon the only callers left are these very sweeps.
// Gating on "closed" therefore deadlocked the breaker at halfOpen
// forever after an outage: approved-unapplied plans were never
// auto-re-driven. The fix: sweeps skip ONLY on "open".
//
// Seam: both loops now drive through the daemon-local n8nSweepClient
// interface (promotion.PublishClient + BreakerState), satisfied by the
// concrete *n8n.Client (compile assertion in n8n_wiring.go), so these
// tests inject a state-stubbable fake instead of needing a real client
// parked in halfOpen.

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/integrations/n8n"
	"github.com/bhodgens/meept/internal/integrations/n8n/promotion"
)

// sweepStubClient is an n8nSweepClient with a programmable breaker
// state and a call ledger. Only GetWorkflowDetails/PublishWorkflow/
// SearchWorkflows carry behaviour the sweeps exercise; the rest answer
// zero values (reached only by code paths these tests do not drive).
type sweepStubClient struct {
	mu     sync.Mutex
	state  string
	calls  map[string]int
	wf     *n8n.Workflow // returned by GetWorkflowDetails (nil -> not-found APIError)
	pubRes *n8n.PublishResult
	pubErr error
}

func newSweepStub(state string) *sweepStubClient {
	return &sweepStubClient{state: state, calls: map[string]int{}}
}

func (s *sweepStubClient) setBreakerState(state string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = state
}

func (s *sweepStubClient) BreakerState() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *sweepStubClient) record(tool string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[tool]++
}

// callCount returns the total number of ledgered client calls (tools
// matching prefix; "" counts everything).
func (s *sweepStubClient) callCount(prefix string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for tool, c := range s.calls {
		if prefix == "" || strings.HasPrefix(tool, prefix) {
			n += c
		}
	}
	return n
}

func (s *sweepStubClient) CreateFromCode(context.Context, string, string, string, []string) (*n8n.CreateResult, error) {
	s.record("create_from_code")
	return nil, nil
}

func (s *sweepStubClient) SearchWorkflows(context.Context, n8n.SearchQuery) ([]n8n.WorkflowPreview, error) {
	s.record("search_workflows")
	return nil, nil
}

func (s *sweepStubClient) GetWorkflowDetails(_ context.Context, id, _ string) (*n8n.Workflow, error) {
	s.record("get_workflow_details")
	s.mu.Lock()
	wf := s.wf
	s.mu.Unlock()
	if wf == nil {
		return nil, &n8n.APIError{Tool: "get_workflow_details", Code: "HTTP_404", Message: "stub: not found"}
	}
	return wf, nil
}

func (s *sweepStubClient) PreparePinData(context.Context, string) (*n8n.PinSchemas, error) {
	s.record("prepare_pin_data")
	return nil, nil
}

func (s *sweepStubClient) TestWorkflow(context.Context, string, map[string]json.RawMessage, int) (*n8n.TestResult, error) {
	s.record("test_workflow")
	return nil, nil
}

func (s *sweepStubClient) PublishWorkflow(context.Context, string, string) (*n8n.PublishResult, error) {
	s.record("publish_workflow")
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pubRes, s.pubErr
}

// stubPlanSource lists exactly one parked plan path and delegates the
// write half to the promotion package's surgical writers (same posture
// as n8nPlanSource).
type stubPlanSource struct {
	paths []string
}

func (s stubPlanSource) ListPendingPromotions(context.Context) ([]promotion.PromotionPlan, error) {
	out := make([]promotion.PromotionPlan, 0, len(s.paths))
	for _, p := range s.paths {
		out = append(out, promotion.PromotionPlan{
			Path:       p,
			ProposalID: strings.TrimSuffix(filepath.Base(p), ".md"),
		})
	}
	return out, nil
}

func (s stubPlanSource) WriteMeta(_ context.Context, path string, updates map[string]string) error {
	return promotion.WritePromoMeta(path, updates)
}

func (s stubPlanSource) ReplaceSection(_ context.Context, path, heading, body string) error {
	return promotion.ReplacePlanSection(path, heading, body)
}

// strandedPromotePlan writes an approved-unapplied stranded plan file
// (the exact F3 shape: promote provenance + tested stage + pinned
// wfid/versionid + approved-family status).
func strandedPromotePlan(t *testing.T, dir, proposalID string) (path, wfid, versionID string) {
	t.Helper()
	wfid = "wf_stranded_" + proposalID
	versionID = "ver_pinned_" + proposalID
	path = filepath.Join(dir, proposalID+".md")
	content := "# Plan: promote stranded\n\n" +
		"## Meta\n\n" +
		"- origin: skill-evolver\n" +
		"- proposal_id: " + proposalID + "\n" +
		"- action: promote_workflow\n" +
		"- status: approved\n" +
		"- promo-stage: tested\n" +
		"- promo-wfid: " + wfid + "\n" +
		"- promo-versionid: " + versionID + "\n\n" +
		"## Summary\n\nrecovery deadlock fixture\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil { //nolint:gosec // test fixture
		t.Fatal(err)
	}
	return path, wfid, versionID
}

func openTestRegistry(t *testing.T) *promotion.Registry {
	t.Helper()
	reg, err := promotion.OpenRegistry(filepath.Join(t.TempDir(), "n8n-registry.db"))
	if err != nil {
		t.Fatalf("OpenRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })
	return reg
}

// liveWorkflow makes the stub answer the recovery success shape: draft
// == pin (F1 guard passes), publication already live for the pin
// (classifyPublishState -> publishStateLive: no publish call needed —
// the recovery re-drive completes the bookkeeping), clean scan.
func (s *sweepStubClient) liveWorkflow(wfid, versionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.wf = &n8n.Workflow{
		ID: wfid, Name: "meept-promotion/old", VersionID: versionID,
		ActiveVersionID: versionID,
		PublicationStatus: &n8n.PublicationStatus{
			Status: "published", LiveVersionID: versionID,
		},
	}
}

// startRecoveryForTest shortens the boot settle, starts the recovery
// loop on fresh components, and returns a stop func that joins the loop.
func startRecoveryForTest(t *testing.T, cl n8nSweepClient, pr promotion.PlanSource, reg *promotion.Registry, interval time.Duration, h *memHandler) {
	t.Helper()
	origSettle := n8nBootRecoverySettle
	n8nBootRecoverySettle = 5 * time.Millisecond
	t.Cleanup(func() { n8nBootRecoverySettle = origSettle })

	c, _ := wiringTestComponents(t)
	c.N8nRegistry = reg
	hnd := h
	if hnd == nil {
		hnd = &memHandler{}
		c.Logger = slog.New(hnd)
	}
	c.startN8nRecoverySweep(cl, pr, interval, c.Logger)
	t.Cleanup(func() {
		c.cancel()
		done := make(chan struct{})
		go func() { c.n8nLoops.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("recovery loop did not join on cancel")
		}
	})
}

// TestRecoverySweepHalfOpenRuns is the deadlock proof: breaker parked
// at halfOpen (the state a quiet daemon reaches after the probe
// succeeds but no method call follows) — the sweep must RUN, not skip,
// and re-drive the stranded approved plan to published.
func TestRecoverySweepHalfOpenRuns(t *testing.T) {
	dir := t.TempDir()
	path, wfid, vid := strandedPromotePlan(t, dir, "evo-promote_workflow-halfopen-000001")
	stub := newSweepStub("halfOpen")
	stub.liveWorkflow(wfid, vid)
	reg := openTestRegistry(t)

	startRecoveryForTest(t, stub, stubPlanSource{paths: []string{path}}, reg, time.Hour, nil)

	if err := waitForCondition(5*time.Second, func() bool {
		data, err := os.ReadFile(path) //nolint:gosec // fixture path
		return err == nil && strings.Contains(string(data), "- promo-stage: published")
	}); err != nil {
		data, _ := os.ReadFile(path)
		t.Fatalf("halfOpen breaker must NOT park the recovery sweep; plan never reached published: %v\nfile:\n%s", err, data)
	}
	if stub.callCount("get_workflow_details") == 0 {
		t.Fatal("halfOpen pass made zero client calls — the sweep skipped as if open")
	}
	if _, ok, err := reg.Get("evo-promote_workflow-halfopen-000001"); !ok || err != nil {
		t.Errorf("recovered publish must ledger the registry row (ok=%v err=%v)", ok, err)
	}
}

// TestRecoverySweepOpenSkips is the other side of the gate: with the
// breaker open the pass still skips silently — zero client calls, the
// plan file untouched.
func TestRecoverySweepOpenSkips(t *testing.T) {
	dir := t.TempDir()
	path, wfid, vid := strandedPromotePlan(t, dir, "evo-promote_workflow-open-000002")
	stub := newSweepStub("open")
	stub.liveWorkflow(wfid, vid)
	reg := openTestRegistry(t)

	startRecoveryForTest(t, stub, stubPlanSource{paths: []string{path}}, reg, 5*time.Millisecond, nil)

	// Let several ticks fire, then prove nothing was touched.
	time.Sleep(100 * time.Millisecond)
	if n := stub.callCount(""); n != 0 {
		t.Fatalf("open breaker: sweep made %d client calls, want 0 (fail-open)", n)
	}
	data, err := os.ReadFile(path) //nolint:gosec // fixture path
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "- promo-stage: published") {
		t.Fatal("open breaker: plan mutated despite the skip gate")
	}
}

// TestRecoverySweepHalfOpenToOpenGateFlip proves the gate reads the
// LIVE state per pass: open skips, then the probe moving it to
// halfOpen unblocks the re-drive without restarting anything.
func TestRecoverySweepHalfOpenToOpenGateFlip(t *testing.T) {
	dir := t.TempDir()
	path, wfid, vid := strandedPromotePlan(t, dir, "evo-promote_workflow-flip-000003")
	stub := newSweepStub("open")
	stub.liveWorkflow(wfid, vid)
	reg := openTestRegistry(t)

	startRecoveryForTest(t, stub, stubPlanSource{paths: []string{path}}, reg, 5*time.Millisecond, nil)
	time.Sleep(50 * time.Millisecond)
	if n := stub.callCount(""); n != 0 {
		t.Fatalf("still-open window made %d calls, want 0", n)
	}
	stub.setBreakerState("halfOpen")
	if err := waitForCondition(5*time.Second, func() bool {
		data, err := os.ReadFile(path) //nolint:gosec // fixture path
		return err == nil && strings.Contains(string(data), "- promo-stage: published")
	}); err != nil {
		t.Fatalf("after open->halfOpen the sweep never re-drove: %v", err)
	}
}

// driftTestRegistryRow seeds one published registry row so CheckDrift
// has an active record to query through the client seam.
func driftTestRegistryRow(t *testing.T, reg *promotion.Registry, proposalID, wfid, versionID string) {
	t.Helper()
	if err := reg.Upsert(promotion.Promotion{
		ProposalID:        proposalID,
		PlanPath:          filepath.Join(t.TempDir(), proposalID+".md"),
		WorkflowID:        wfid,
		ApprovedVersionID: versionID,
		Status:            promotion.StatusPublished,
	}); err != nil {
		t.Fatalf("registry upsert: %v", err)
	}
}

func startDriftForTest(t *testing.T, cl n8nSweepClient, reg *promotion.Registry, interval time.Duration) {
	t.Helper()
	c, _ := wiringTestComponents(t)
	c.N8nRegistry = reg
	c.startN8nDriftLoop(cl, interval, c.Logger)
	t.Cleanup(func() {
		c.cancel()
		done := make(chan struct{})
		go func() { c.n8nLoops.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("drift loop did not join on cancel")
		}
	})
}

// TestDriftLoopHalfOpenTicksAndOpenSkips: the drift loop shares the
// fixed gate — halfOpen ticks reach the instance (the drift call is
// itself a closer for the episode), open ticks stay silent.
func TestDriftLoopHalfOpenTicksAndOpenSkips(t *testing.T) {
	t.Run("halfOpen ticks run", func(t *testing.T) {
		reg := openTestRegistry(t)
		driftTestRegistryRow(t, reg, "evo-promote_workflow-drift-ho-01", "wf_drift_ho", "ver_drift_ho")
		stub := newSweepStub("halfOpen")
		stub.mu.Lock()
		stub.wf = &n8n.Workflow{ID: "wf_drift_ho", VersionID: "ver_drift_ho", ActiveVersionID: "ver_drift_ho"}
		stub.mu.Unlock()
		startDriftForTest(t, stub, reg, 5*time.Millisecond)
		if err := waitForCondition(5*time.Second, func() bool {
			return stub.callCount("get_workflow_details") > 0
		}); err != nil {
			t.Fatalf("halfOpen drift tick never reached the client: %v", err)
		}
	})
	t.Run("open skips", func(t *testing.T) {
		reg := openTestRegistry(t)
		driftTestRegistryRow(t, reg, "evo-promote_workflow-drift-op-02", "wf_drift_op", "ver_drift_op")
		stub := newSweepStub("open")
		startDriftForTest(t, stub, reg, 5*time.Millisecond)
		time.Sleep(100 * time.Millisecond)
		if n := stub.callCount(""); n != 0 {
			t.Fatalf("open breaker: drift loop made %d client calls, want 0", n)
		}
	})
}
