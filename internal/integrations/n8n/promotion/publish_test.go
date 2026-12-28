package promotion

// publish_test.go — leaf 07 fine-grained tests (T1–T6 + review_required)
// against the real *n8n.Client on the fake, wired through the preview
// sweeper so plans reach `tested` exactly the way production does
// (preview_test.go pattern). A PublishClient wrapper records/overrides
// only the publish verb — the fake needs no edits for any test here.

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/integrations/n8n"
	"github.com/bhodgens/meept/internal/integrations/n8n/fake"
	"github.com/bhodgens/meept/internal/plan"
)

// ---------------------------------------------------------------------------
// harness
// ---------------------------------------------------------------------------

// auditHandler captures every slog record message (audit-line assertions).
type auditHandler struct {
	mu   sync.Mutex
	msgs []string
}

func (h *auditHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *auditHandler) Handle(_ context.Context, rec slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.msgs = append(h.msgs, rec.Message)
	return nil
}
func (h *auditHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *auditHandler) WithGroup(string) slog.Handler      { return h }
func (h *auditHandler) lines() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.msgs...)
}
func (h *auditHandler) countContaining(sub string) int {
	n := 0
	for _, m := range h.lines() {
		if strings.Contains(m, sub) {
			n++
		}
	}
	return n
}

// captureSlog routes the package-default logger (which publish.go's audit
// lines use) into a recorder for the duration of the test.
func captureSlog(t *testing.T) *auditHandler {
	t.Helper()
	h := &auditHandler{}
	prev := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return h
}

// pubStub wraps the real fake-backed client, counting + overriding ONLY
// publish_workflow. fail, when set, fully handles the call (result
// and/or error returned to the actuator without touching the server).
type pubStub struct {
	*n8n.Client
	mu            sync.Mutex
	publishCalls  int
	lastWfID      string
	lastVersionID string
	fail          func(id, versionID string) (*n8n.PublishResult, error)
}

func (p *pubStub) PublishWorkflow(ctx context.Context, id, versionID string) (*n8n.PublishResult, error) {
	p.mu.Lock()
	p.publishCalls++
	p.lastWfID = id
	p.lastVersionID = versionID
	fn := p.fail
	p.mu.Unlock()
	if fn != nil {
		return fn(id, versionID)
	}
	return p.Client.PublishWorkflow(ctx, id, versionID)
}

func (p *pubStub) calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.publishCalls
}

func (p *pubStub) pinned() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastVersionID
}

// publishTestSource lists every plan file carrying promote provenance
// regardless of status — over-inclusive on purpose: publishTransientCandidate
// re-verifies each precondition from disk (the leaf-09 contract note in
// publish.go). Write methods delegate to the frozen surgical helpers.
type publishTestSource struct{ Dir string }

func (ps publishTestSource) ListPendingPromotions(_ context.Context) ([]PromotionPlan, error) {
	entries, err := os.ReadDir(ps.Dir)
	if err != nil {
		return nil, fmt.Errorf("read dir: %w", err)
	}
	var out []PromotionPlan
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		path := filepath.Join(ps.Dir, e.Name())
		content, err := os.ReadFile(path) //nolint:gosec // test fixture
		if err != nil {
			continue
		}
		parsed, err := plan.ParsePlanContent(string(content))
		if err != nil {
			continue
		}
		if metaValue(parsed.ExtraMeta, metaKeyOrigin) != originSkillEvolver ||
			metaValue(parsed.ExtraMeta, metaKeyAction) != actionPromoteWorkflow {
			continue
		}
		out = append(out, PromotionPlan{
			Path:       path,
			ProposalID: metaValue(parsed.ExtraMeta, metaKeyProposalID),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func (ps publishTestSource) WriteMeta(_ context.Context, path string, updates map[string]string) error {
	return WritePromoMeta(path, updates)
}

func (ps publishTestSource) ReplaceSection(_ context.Context, path, heading, body string) error {
	return ReplacePlanSection(path, heading, body)
}

// approve drives the plan file to the approved status through the public
// plan API (the bridge does the same on human affirmation).
func approve(t *testing.T, path string) {
	t.Helper()
	if err := plan.UpdatePlanStatus(path, plan.StateApproved, nil); err != nil {
		t.Fatalf("UpdatePlanStatus approved: %v", err)
	}
}

// testedFixture runs the preview sweeper twice (none->created->tested),
// approves the plan, and returns (planPath, wfid, pinnedVersionID).
func testedFixture(t *testing.T, srv *fake.Server, dir, proposalID, skill string) (string, string, string) {
	t.Helper()
	path := writePromotePlan(t, dir, proposalID, skill,
		"digest runs every weekday morning", previewSDKCode)
	srv.SeedCredential("ReportHeader", "httpHeaderAuth")
	client := newFakeClient(t, srv)
	sw := NewPreviewSweeper(client, DefaultPlanSource{Dir: dir}, PreviewConfig{})
	for i := 1; i <= 2; i++ {
		if changed, err := sw.RunOnce(context.Background()); err != nil || changed != 1 {
			t.Fatalf("preview tick %d = (%d, %v), want (1, nil)", i, changed, err)
		}
	}
	if got := stageOf(t, path); got != PromoStageTested {
		t.Fatalf("fixture stage = %q, want tested", got)
	}
	wfid := metaOf(t, path, MetaKeyPromoWfID)
	vid := metaOf(t, path, MetaKeyPromoVersionID)
	if wfid == "" || vid == "" {
		t.Fatalf("fixture missing wfid/vid: %q %q", wfid, vid)
	}
	approve(t, path)
	return path, wfid, vid
}

func openRegistry(t *testing.T) *Registry {
	t.Helper()
	r, err := OpenRegistry(t.TempDir() + "/n8n-registry.db")
	if err != nil {
		t.Fatalf("OpenRegistry: %v", err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

// ---------------------------------------------------------------------------
// T1 + T2 + T6: happy publish, pinned-version guard, idempotency
// ---------------------------------------------------------------------------

func TestPublishHappyPinnedAndIdempotent(t *testing.T) {
	// PublishActivationPolls=2 exercises the async-activation await: the
	// publish returns in_progress and only get_workflow_details polls
	// flip it to published (trap 3). The draft is NOT mutated here —
	// under F1 a moved draft is a TERMINAL refusal, proven by
	// TestPublishDraftMovedSinceApprovalRefuses below.
	srv := fake.New(t, fake.Options{PublishActivationPolls: 2})
	dir := t.TempDir()
	path, wfid, vid := testedFixture(t, srv, dir,
		"evo-promote_workflow-daily-digest-000004", "daily-digest")

	client := &pubStub{Client: newFakeClient(t, srv)}
	reg := openRegistry(t)
	audit := captureSlog(t)
	pr := publishTestSource{Dir: dir}

	if err := PublishApproved(context.Background(), client, reg, pr, ScanConfig{}, path); err != nil {
		t.Fatalf("PublishApproved: %v", err)
	}

	// pinned-version guard: the call carried the Meta version.
	if got := client.pinned(); got != vid {
		t.Errorf("publish used versionId %q, want pinned %q", got, vid)
	}
	if client.calls() != 1 {
		t.Errorf("publish calls = %d, want 1", client.calls())
	}
	if got := stageOf(t, path); got != PromoStagePublished {
		t.Errorf("stage = %q, want published", got)
	}
	if applied := metaOf(t, path, MetaKeyPromoApplied); applied == "" {
		t.Error("success must stamp promo-applied (R3 idempotency marker)")
	} else if _, err := time.Parse(time.RFC3339, applied); err != nil {
		t.Errorf("promo-applied %q not RFC3339: %v", applied, err)
	}

	// registry row (C5 kill-switch list).
	rec, ok, err := reg.Get("evo-promote_workflow-daily-digest-000004")
	if err != nil || !ok {
		t.Fatalf("registry Get = (%v, %v), want present", ok, err)
	}
	if rec.Status != StatusPublished || rec.WorkflowID != wfid ||
		rec.ApprovedVersionID != vid || rec.PlanPath != path {
		t.Errorf("registry row = %+v, want published/%s/%s", rec, wfid, vid)
	}

	// audit line, EXACT format (leaf doc string-copied).
	want := fmt.Sprintf("applied n8n promotion plan %s proposal=evo-promote_workflow-daily-digest-000004 workflow=%s version=%s result=ok",
		"skill-evolution-promote-daily-digest.md", wfid, vid)
	lines := audit.lines()
	found := false
	for _, m := range lines {
		if m == want {
			found = true
		}
	}
	if !found {
		t.Errorf("audit lines %q, want exact %q", lines, want)
	}

	// T6: second call on a published plan = no-op, still ONE audit line,
	// zero further client calls (fake RequestCount proves no traffic).
	before := srv.RequestCount()
	rc := client.calls()
	if err := PublishApproved(context.Background(), client, reg, pr, ScanConfig{}, path); err != nil {
		t.Fatalf("second PublishApproved = %v, want nil no-op", err)
	}
	if client.calls() != rc {
		t.Errorf("idempotent call made publish calls: %d -> %d", rc, client.calls())
	}
	if got := srv.RequestCount(); got != before {
		t.Errorf("idempotent call hit the network: requests %d -> %d", before, got)
	}
	if n := audit.countContaining("applied n8n promotion plan"); n != 1 {
		t.Errorf("audit lines total = %d, want exactly 1 (T6)", n)
	}
}

// ---------------------------------------------------------------------------
// Preconditions (hard refusal, never publish an unseen draft)
// ---------------------------------------------------------------------------

func TestPublishPreconditionsRefuse(t *testing.T) {
	t.Run("stage created", func(t *testing.T) {
		srv := fake.New(t, fake.Options{})
		dir := t.TempDir()
		path := writePromotePlan(t, dir, "evo-promote_workflow-a-000001", "a", "why", previewSDKCode)
		client := newFakeClient(t, srv)
		sw := NewPreviewSweeper(client, DefaultPlanSource{Dir: dir}, PreviewConfig{})
		if _, err := sw.RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		approve(t, path)
		pub := &pubStub{Client: client}
		err := PublishApproved(context.Background(), pub, openRegistry(t), publishTestSource{Dir: dir}, ScanConfig{}, path)
		if err == nil || !strings.Contains(err.Error(), "promo-stage=\"created\"") {
			t.Errorf("err = %v, want refusal naming stage created", err)
		}
		if pub.calls() != 0 {
			t.Errorf("refusal must not publish: calls=%d", pub.calls())
		}
	})
	t.Run("plan status lags approval (pending_approval)", func(t *testing.T) {
		srv := fake.New(t, fake.Options{})
		dir := t.TempDir()
		path := writePromotePlan(t, dir, "evo-promote_workflow-b-000002", "b", "why", previewSDKCode)
		client := newFakeClient(t, srv)
		sw := NewPreviewSweeper(client, DefaultPlanSource{Dir: dir}, PreviewConfig{})
		for i := 0; i < 2; i++ {
			if _, err := sw.RunOnce(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		// stage=tested but the file re-render has not landed yet (the
		// live-acceptance event race, 2026-12-27): TRANSIENT lag error,
		// NOT a refusal — no failed-marking, no episode consumed.
		pub := &pubStub{Client: client}
		reg := openRegistry(t)
		audit := captureSlog(t)
		err := PublishApproved(context.Background(), pub, reg, publishTestSource{Dir: dir}, ScanConfig{}, path)
		if err == nil || !strings.Contains(err.Error(), "plan file status lags approval; recovery sweep re-drives") {
			t.Errorf("err = %v, want the lag error naming the recovery sweep", err)
		}
		if pub.calls() != 0 {
			t.Errorf("lag must not publish: calls=%d", pub.calls())
		}
		if got := stageOf(t, path); got != PromoStageTested {
			t.Errorf("stage = %q, want tested unchanged (lag must not mark failed)", got)
		}
		if got := metaOf(t, path, MetaKeyPromoError); got != "" {
			t.Errorf("promo-error = %q, want no marker written by a lag", got)
		}
		if n := audit.countContaining("result=err"); n != 0 {
			t.Errorf("lag must emit no audit line, got %d", n)
		}
		if _, ok, _ := reg.Get("evo-promote_workflow-b-000002"); ok {
			t.Error("lag must not write a registry row")
		}
	})
	t.Run("cancelled status refuses terminally", func(t *testing.T) {
		srv := fake.New(t, fake.Options{})
		dir := t.TempDir()
		path, _, _ := testedFixture(t, srv, dir, "evo-promote_workflow-g1-000021", "g1")
		if err := plan.UpdatePlanStatus(path, plan.StateCancelled, nil); err != nil {
			t.Fatal(err)
		}
		pub := &pubStub{Client: newFakeClient(t, srv)}
		err := PublishApproved(context.Background(), pub, openRegistry(t), publishTestSource{Dir: dir}, ScanConfig{}, path)
		if err == nil || !strings.Contains(err.Error(), "was never affirmed") {
			t.Errorf("err = %v, want the never-affirmed refusal for cancelled", err)
		}
		if pub.calls() != 0 {
			t.Errorf("cancelled refusal must not publish: calls=%d", pub.calls())
		}
	})
	t.Run("draft status refuses terminally", func(t *testing.T) {
		srv := fake.New(t, fake.Options{})
		dir := t.TempDir()
		path, _, _ := testedFixture(t, srv, dir, "evo-promote_workflow-g2-000022", "g2")
		if err := plan.UpdatePlanStatus(path, plan.StateDraft, nil); err != nil {
			t.Fatal(err)
		}
		pub := &pubStub{Client: newFakeClient(t, srv)}
		err := PublishApproved(context.Background(), pub, openRegistry(t), publishTestSource{Dir: dir}, ScanConfig{}, path)
		if err == nil || !strings.Contains(err.Error(), "was never affirmed") {
			t.Errorf("err = %v, want the never-affirmed refusal for draft", err)
		}
		if pub.calls() != 0 {
			t.Errorf("draft refusal must not publish: calls=%d", pub.calls())
		}
	})
	t.Run("completed status publishes (live race scenario)", func(t *testing.T) {
		// The exact live-acceptance shape: ApprovePlan already drove
		// approved -> synthesizing -> executing -> completed before the
		// bridge read the file. promo-stage=tested + status=completed
		// MUST publish, not refuse (the phantom-approved-state bug).
		srv := fake.New(t, fake.Options{})
		dir := t.TempDir()
		path, wfid, vid := testedFixture(t, srv, dir, "evo-promote_workflow-g3-000023", "g3")
		if err := plan.UpdatePlanStatus(path, plan.StateCompleted, nil); err != nil {
			t.Fatal(err)
		}
		pub := &pubStub{Client: newFakeClient(t, srv)}
		reg := openRegistry(t)
		audit := captureSlog(t)
		if err := PublishApproved(context.Background(), pub, reg, publishTestSource{Dir: dir}, ScanConfig{}, path); err != nil {
			t.Fatalf("PublishApproved over completed plan: %v", err)
		}
		if pub.calls() != 1 || pub.pinned() != vid || pub.lastWfID != wfid {
			t.Errorf("completed plan published wf=%q version=%q calls=%d, want %s/%s/1",
				pub.lastWfID, pub.pinned(), pub.calls(), wfid, vid)
		}
		if got := stageOf(t, path); got != PromoStagePublished {
			t.Errorf("stage = %q, want published", got)
		}
		if rec, ok, _ := reg.Get("evo-promote_workflow-g3-000023"); !ok || rec.Status != StatusPublished {
			t.Errorf("registry row = (%+v, %v), want published", rec, ok)
		}
		if n := audit.countContaining("result=ok"); n != 1 {
			t.Errorf("result=ok audit lines = %d, want 1", n)
		}
	})
	t.Run("missing pinned versionid", func(t *testing.T) {
		srv := fake.New(t, fake.Options{})
		dir := t.TempDir()
		path, _, _ := testedFixture(t, srv, dir, "evo-promote_workflow-c-000003", "c")
		if err := WritePromoMeta(path, map[string]string{MetaKeyPromoVersionID: ""}); err != nil {
			t.Fatal(err)
		}
		// Surgical writes never erase keys; rewrite the file line directly
		// to simulate a plan that reached approved+tested with no pin:
		if err := dropMetaLine(path, MetaKeyPromoVersionID); err != nil {
			t.Fatal(err)
		}
		pub := &pubStub{Client: newFakeClient(t, srv)}
		err := PublishApproved(context.Background(), pub, openRegistry(t), publishTestSource{Dir: dir}, ScanConfig{}, path)
		if err == nil || !strings.Contains(err.Error(), "promo-versionid absent") {
			t.Errorf("err = %v, want refusal naming missing pin", err)
		}
		if pub.calls() != 0 {
			t.Errorf("refusal must not publish: calls=%d", pub.calls())
		}
	})
	t.Run("nil deps", func(t *testing.T) {
		if err := PublishApproved(context.Background(), nil, nil, nil, ScanConfig{}, "x"); err == nil {
			t.Error("nil client/registry/source must error, not panic")
		}
	})
}

func dropMetaLine(path, key string) error {
	content, err := os.ReadFile(path) //nolint:gosec // test fixture
	if err != nil {
		return err
	}
	var kept []string
	for _, ln := range strings.Split(string(content), "\n") {
		if k, ok := matchMetaKey(ln, key); ok && k {
			continue
		}
		kept = append(kept, ln)
	}
	return writePlanFileAtomic(path, strings.Join(kept, "\n"))
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // test fixture
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// ---------------------------------------------------------------------------
// T3: enforcement scan on the FETCHED instance — zero publish calls
// ---------------------------------------------------------------------------

func TestPublishScanRefuse(t *testing.T) {
	srv := fake.New(t, fake.Options{})
	dir := t.TempDir()
	path, wfid, _ := testedFixture(t, srv, dir, "evo-promote_workflow-d-000004", "d")

	// A blocked node appears on the INSTANCE (added after the human
	// approved the earlier trace) — the enforcing re-scan must catch it.
	srv.Workflows()[wfid].Nodes = append(srv.Workflows()[wfid].Nodes,
		map[string]any{"name": "Run Shell", "type": "n8n-nodes-base.executeCommand",
			"parameters": map[string]any{"command": "id"}})

	pub := &pubStub{Client: newFakeClient(t, srv)}
	reg := openRegistry(t)
	audit := captureSlog(t)
	err := PublishApproved(context.Background(), pub, reg, publishTestSource{Dir: dir}, ScanConfig{}, path)
	if err == nil || !strings.Contains(err.Error(), "blocked_node") {
		t.Errorf("err = %v, want policy scan refusal naming blocked_node", err)
	}
	if pub.calls() != 0 {
		t.Fatalf("scan refusal must make ZERO publish calls, got %d", pub.calls())
	}
	if got := stageOf(t, path); got != PromoStageFailed {
		t.Errorf("stage = %q, want failed", got)
	}
	if got := metaOf(t, path, MetaKeyPromoError); got != PromoErrorPublish {
		t.Errorf("promo-error = %q, want publish (plain terminal value)", got)
	}
	body := mustRead(t, path)
	if !strings.Contains(body, "## Promotion failed") || !strings.Contains(body, "blocked_node") {
		t.Errorf("plan must carry the failure section with the blocking reason:\n%s", body)
	}
	if rec, ok, _ := reg.Get("evo-promote_workflow-d-000004"); ok {
		t.Errorf("refused publish wrote a registry row: %+v", rec)
	}
	if n := audit.countContaining("result=err"); n != 1 {
		t.Errorf("result=err audit lines = %d, want 1", n)
	}
}

// ---------------------------------------------------------------------------
// T4 + T5: transient after approval stays tested; auto-retry once/episode
// ---------------------------------------------------------------------------

func TestPublishTransientStaysRetryableAndAutoRetriesOnce(t *testing.T) {
	srv := fake.New(t, fake.Options{})
	dir := t.TempDir()
	path, wfid, vid := testedFixture(t, srv, dir, "evo-promote_workflow-e-000005", "e")
	pub := &pubStub{Client: newFakeClient(t, srv)}
	// n8n is up for the scan read, broken at the publish verb (503).
	pub.fail = func(id, versionID string) (*n8n.PublishResult, error) {
		return nil, &n8n.APIError{Tool: "publish_workflow", Code: "HTTP_503", Message: "upstream down"}
	}
	reg := openRegistry(t)
	audit := captureSlog(t)
	pr := publishTestSource{Dir: dir}

	if err := PublishApproved(context.Background(), pub, reg, pr, ScanConfig{}, path); err == nil {
		t.Fatal("transient publish must return an error")
	}
	// R2 core (F2): NOT failed. Stage lands the frozen C4
	// approved-unapplied value, plan stays approved, transient class
	// marker in promo-error, no registry row, no audit.
	if got := stageOf(t, path); got != PromoStageApprovedUnapplied {
		t.Errorf("stage = %q, want approved-unapplied (transient must not fail the plan)", got)
	}
	if got := metaOf(t, path, MetaKeyPromoError); got != "publish:transient" {
		t.Errorf("promo-error = %q, want publish:transient", got)
	}
	if body := mustRead(t, path); !strings.Contains(body, "- status: approved") {
		t.Errorf("plan must remain approved for user reattempt:\n%s", body)
	}
	if _, ok, _ := reg.Get("evo-promote_workflow-e-000005"); ok {
		t.Error("transient failure must not write the registry")
	}
	if n := audit.countContaining("applied n8n promotion plan"); n != 0 {
		t.Errorf("transient outage must log no audit line, got %d", n)
	}

	// Auto-retry episode ep1: outage persists -> exactly ONE attempt,
	// marker re-tagged with the consumed episode.
	if pub.calls() != 1 {
		t.Fatalf("setup attempts = %d, want 1", pub.calls())
	}
	n, err := RetryTransientApproved(context.Background(), pub, reg, pr, ScanConfig{}, "2026-12-25T03:00:00Z")
	if err != nil || n != 1 {
		t.Fatalf("RetryTransientApproved(ep1) = (%d, %v), want (1, nil)", n, err)
	}
	if pub.calls() != 2 {
		t.Errorf("episode 1 must make exactly one re-drive call, total=%d", pub.calls())
	}
	if got := metaOf(t, path, MetaKeyPromoError); got != "publish:transient:2026-12-25T03:00:00Z" {
		t.Errorf("promo-error = %q, want episode-tagged transient marker", got)
	}

	// SAME episode again (the R2 restart-proof one-shot): zero attempts,
	// zero client traffic.
	before := srv.RequestCount()
	n, err = RetryTransientApproved(context.Background(), pub, reg, pr, ScanConfig{}, "2026-12-25T03:00:00Z")
	if err != nil || n != 0 {
		t.Fatalf("re-drive of consumed episode = (%d, %v), want (0, nil)", n, err)
	}
	if pub.calls() != 2 {
		t.Errorf("consumed episode must not re-call publish, total=%d", pub.calls())
	}
	if got := srv.RequestCount(); got != before {
		t.Errorf("consumed episode must make ZERO client calls, requests %d -> %d", before, got)
	}

	// A NEW episode with the outage cleared: one re-drive lands published.
	pub.fail = nil
	n, err = RetryTransientApproved(context.Background(), pub, reg, pr, ScanConfig{}, "2026-12-25T04:30:00Z")
	if err != nil || n != 1 {
		t.Fatalf("RetryTransientApproved(ep2) = (%d, %v), want (1, nil)", n, err)
	}
	if got := stageOf(t, path); got != PromoStagePublished {
		t.Fatalf("stage = %q after recovery, want published", got)
	}
	if pub.pinned() != vid || wfid == "" {
		t.Errorf("recovery publish pinned %q want %q", pub.pinned(), vid)
	}
	if rec, ok, _ := reg.Get("evo-promote_workflow-e-000005"); !ok || rec.Status != StatusPublished {
		t.Errorf("recovery registry row = (%+v, %v)", rec, ok)
	}
	if n := audit.countContaining("result=ok"); n != 1 {
		t.Errorf("result=ok audit lines = %d, want 1", n)
	}
}

// ---------------------------------------------------------------------------
// T4 second half: terminal after approval — failed, never auto-retried
// ---------------------------------------------------------------------------

func TestPublishTerminalNeverAutoRetried(t *testing.T) {
	srv := fake.New(t, fake.Options{})
	dir := t.TempDir()
	path, _, _ := testedFixture(t, srv, dir, "evo-promote_workflow-f-000006", "f")
	pub := &pubStub{Client: newFakeClient(t, srv)}
	pub.fail = func(id, versionID string) (*n8n.PublishResult, error) {
		return nil, &n8n.APIError{Tool: "publish_workflow", Code: "HTTP_400", Message: "validation: bad trigger"}
	}
	reg := openRegistry(t)
	audit := captureSlog(t)
	pr := publishTestSource{Dir: dir}

	err := PublishApproved(context.Background(), pub, reg, pr, ScanConfig{}, path)
	if err == nil || !strings.Contains(err.Error(), "HTTP_400") {
		t.Fatalf("err = %v, want terminal 400", err)
	}
	if got := stageOf(t, path); got != PromoStageFailed {
		t.Errorf("stage = %q, want failed", got)
	}
	if got := metaOf(t, path, MetaKeyPromoError); got != PromoErrorPublish {
		t.Errorf("promo-error = %q, want plain publish", got)
	}
	if body := mustRead(t, path); !strings.Contains(body, "bad trigger") {
		t.Errorf("failure section must carry the reason:\n%s", body)
	}
	if n := audit.countContaining("result=err"); n != 1 {
		t.Errorf("result=err audit lines = %d, want 1", n)
	}

	// The plan is now visible to NO re-drive: failed is terminal, so a
	// sweep (any episode, lister over-inclusive) makes zero client calls.
	pub.fail = nil
	before := srv.RequestCount()
	calls := pub.calls()
	if n, err := RetryTransientApproved(context.Background(), pub, reg, pr, ScanConfig{}, "2026-12-25T05:00:00Z"); n != 0 || err != nil {
		t.Fatalf("retry over failed plan = (%d, %v), want (0, nil)", n, err)
	}
	if pub.calls() != calls {
		t.Errorf("terminal plan must never be auto-retried (R2): calls %d -> %d", calls, pub.calls())
	}
	if got := srv.RequestCount(); got != before {
		t.Errorf("terminal plan must make zero calls: requests %d -> %d", before, got)
	}
	// Manual retry also refuses — failed is not tested.
	if err := PublishApproved(context.Background(), pub, reg, pr, ScanConfig{}, path); err == nil ||
		!strings.Contains(err.Error(), "promo-stage=\"failed\"") {
		t.Errorf("manual retry of failed plan = %v, want stage refusal", err)
	}
}

// ---------------------------------------------------------------------------
// review_required: TERMINAL with the editor-action explanation
// ---------------------------------------------------------------------------

func TestPublishReviewRequiredTerminal(t *testing.T) {
	srv := fake.New(t, fake.Options{})
	dir := t.TempDir()
	path, _, vid := testedFixture(t, srv, dir, "evo-promote_workflow-g-000007", "g")
	pub := &pubStub{Client: newFakeClient(t, srv)}
	// Enterprise review policy: HTTP success, but the payload refuses.
	pub.fail = func(id, versionID string) (*n8n.PublishResult, error) {
		return &n8n.PublishResult{
			Success: false, WorkflowID: id, Reason: "review_required", VersionID: versionID,
		}, nil
	}
	reg := openRegistry(t)
	audit := captureSlog(t)

	err := PublishApproved(context.Background(), pub, reg, publishTestSource{Dir: dir}, ScanConfig{}, path)
	if err == nil || !strings.Contains(err.Error(), "review_required") {
		t.Fatalf("err = %v, want review_required refusal", err)
	}
	if !strings.Contains(err.Error(), "editor") {
		t.Errorf("message must explain the fix is an editor action: %v", err)
	}
	if got := stageOf(t, path); got != PromoStageFailed {
		t.Errorf("stage = %q, want failed (review_required is TERMINAL per C7)", got)
	}
	if pub.pinned() != vid {
		t.Errorf("publish pinned %q want %q", pub.pinned(), vid)
	}
	if n := audit.countContaining("result=err"); n != 1 {
		t.Errorf("audit result=err lines = %d, want 1", n)
	}
}

// ---------------------------------------------------------------------------
// Activation still in_progress at the cap: tested + transient, retryable
// ---------------------------------------------------------------------------

func TestPublishActivationPending(t *testing.T) {
	// Never-ending activation (poll budget >> cap) with a shrunk poll
	// window so the bounded give-up is exercised without a real 10s wait.
	prevCap, prevInt := activationPollCap, activationPollInterval
	activationPollCap, activationPollInterval = 400*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { activationPollCap, activationPollInterval = prevCap, prevInt })

	srv := fake.New(t, fake.Options{PublishActivationPolls: 100000})
	dir := t.TempDir()
	path, _, _ := testedFixture(t, srv, dir, "evo-promote_workflow-h-000008", "h")
	pub := &pubStub{Client: newFakeClient(t, srv)}
	reg := openRegistry(t)
	audit := captureSlog(t)

	err := PublishApproved(context.Background(), pub, reg, publishTestSource{Dir: dir}, ScanConfig{}, path)
	if err == nil || !strings.Contains(err.Error(), "in_progress") {
		t.Fatalf("err = %v, want activation pending", err)
	}
	if got := stageOf(t, path); got != PromoStageApprovedUnapplied {
		t.Errorf("stage = %q, want approved-unapplied (pending activation stays re-drivable)", got)
	}
	if !PromoErrorIsTransientPublish(metaOf(t, path, MetaKeyPromoError)) {
		t.Errorf("promo-error = %q, want transient marker", metaOf(t, path, MetaKeyPromoError))
	}
	if _, ok, _ := reg.Get("evo-promote_workflow-h-000008"); ok {
		t.Error("unactivated publish must not write the registry")
	}
	if n := audit.countContaining("applied n8n promotion plan"); n != 0 {
		t.Errorf("pending activation must log no audit line, got %d", n)
	}
	if pub.calls() != 1 {
		t.Errorf("publish calls = %d, want 1 (polls are details reads)", pub.calls())
	}
}

// ---------------------------------------------------------------------------
// promo-error marker grammar helpers (leaf 09 surface)
// ---------------------------------------------------------------------------

// TestPublishFullTransitionChain is the fake-driven integration shape
// (master.md Integration Test Plan item 6): preview sweep drives
// none->created->tested, human approves, PublishApproved lands published
// — asserting every Meta transition plus registry row + audit line.
func TestPublishFullTransitionChain(t *testing.T) {
	srv := fake.New(t, fake.Options{})
	dir := t.TempDir()
	proposalID := "evo-promote_workflow-chain-000009"
	skill := "chain"
	path := writePromotePlan(t, dir, proposalID, skill, "chained", previewSDKCode)

	if got := stageOf(t, path); got != PromoStageNone {
		t.Fatalf("fresh plan stage = %q, want none", got)
	}
	client := newFakeClient(t, srv)
	sw := NewPreviewSweeper(client, DefaultPlanSource{Dir: dir}, PreviewConfig{})
	if _, err := sw.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := stageOf(t, path); got != PromoStageCreated {
		t.Fatalf("after tick 1 stage = %q, want created", got)
	}
	if _, err := sw.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := stageOf(t, path); got != PromoStageTested {
		t.Fatalf("after tick 2 stage = %q, want tested", got)
	}
	approve(t, path)

	pub := &pubStub{Client: client}
	reg := openRegistry(t)
	audit := captureSlog(t)
	if err := PublishApproved(context.Background(), pub, reg, publishTestSource{Dir: dir}, ScanConfig{}, path); err != nil {
		t.Fatalf("PublishApproved: %v", err)
	}
	if got := stageOf(t, path); got != PromoStagePublished {
		t.Fatalf("after publish stage = %q, want published", got)
	}
	if metaOf(t, path, MetaKeyPromoApplied) == "" {
		t.Error("published must carry the promo-applied marker")
	}
	// Chain keeps every earlier pin intact through the surgical writes.
	if metaOf(t, path, MetaKeyPromoWfID) == "" || metaOf(t, path, MetaKeyPromoVersionID) == "" ||
		metaOf(t, path, MetaKeyPromoExecID) == "" {
		t.Error("publish transitions must not drop wfid/versionid/execid Meta pins")
	}
	rec, ok, err := reg.Get(proposalID)
	if err != nil || !ok || rec.Status != StatusPublished {
		t.Errorf("registry row after chain = (%+v, %v, %v)", rec, ok, err)
	}
	if n := audit.countContaining("result=ok"); n != 1 {
		t.Errorf("result=ok audit lines = %d, want 1", n)
	}
	// The live workflow in the fake matches the ledger.
	w := srv.Workflows()[rec.WorkflowID]
	if w == nil || w.ActiveVersionID == nil || *w.ActiveVersionID != rec.ApprovedVersionID {
		t.Errorf("fake instance live version does not match registry approved version: %+v", w)
	}
}

// ---------------------------------------------------------------------------
// F1: draft moved since approval -> terminal refusal, zero publish calls
// ---------------------------------------------------------------------------

func TestPublishDraftMovedSinceApprovalRefuses(t *testing.T) {
	srv := fake.New(t, fake.Options{})
	dir := t.TempDir()
	path, wfid, vid := testedFixture(t, srv, dir, "evo-promote_workflow-f1-000010", "f1")

	// Someone edits the DRAFT after the human approved the pinned trace:
	// the fetch at publish time sees a different versionId than the pin.
	srv.Workflows()[wfid].VersionID = "ver_draft_moved"

	pub := &pubStub{Client: newFakeClient(t, srv)}
	reg := openRegistry(t)
	audit := captureSlog(t)
	err := PublishApproved(context.Background(), pub, reg,
		publishTestSource{Dir: dir}, ScanConfig{}, path)
	if err == nil || !strings.Contains(err.Error(), "draft moved since approval") {
		t.Fatalf("err = %v, want the F1 draft-moved refusal", err)
	}
	if !strings.Contains(err.Error(), "ver_draft_moved") || !strings.Contains(err.Error(), vid) {
		t.Errorf("refusal must name both versions (draft=%s approved=%s): %v", "ver_draft_moved", vid, err)
	}
	if pub.calls() != 0 {
		t.Errorf("draft-moved refusal must make ZERO publish calls, got %d", pub.calls())
	}
	if got := stageOf(t, path); got != PromoStageFailed {
		t.Errorf("stage = %q, want failed (terminal — re-preview/re-approve is the remedy)", got)
	}
	if got := metaOf(t, path, MetaKeyPromoError); got != PromoErrorPublish {
		t.Errorf("promo-error = %q, want publish (plain terminal value)", got)
	}
	if n := audit.countContaining("result=err"); n != 1 {
		t.Errorf("result=err audit lines = %d, want exactly 1", n)
	}
	if _, ok, _ := reg.Get("evo-promote_workflow-f1-000010"); ok {
		t.Error("refused publish must not write a registry row")
	}
	// Terminal: further sweeps/recoveries make zero client calls for it.
	if n, rerr := RecoverApprovedPromotions(context.Background(), pub, reg,
		publishTestSource{Dir: dir}, ScanConfig{}); n != 0 || rerr != nil {
		t.Errorf("RecoverApprovedPromotions over failed plan = (%d, %v), want (0, nil)", n, rerr)
	}
	if pub.calls() != 0 {
		t.Errorf("failed plan must not be re-driven, publish calls=%d", pub.calls())
	}
}

// ---------------------------------------------------------------------------
// F3: crash-stranded approvals recovered by RecoverApprovedPromotions
// ---------------------------------------------------------------------------

func TestRecoverApprovedPromotionsPublishesStrandedPlan(t *testing.T) {
	srv := fake.New(t, fake.Options{})
	dir := t.TempDir()
	// The crash window: approval is durable, stage tested, pins present,
	// NO transient marker ever written (daemon died mid-approve before
	// any publish call). A fresh in-memory pubStub models the new boot.
	path, wfid, vid := testedFixture(t, srv, dir, "evo-promote_workflow-f3-000011", "f3")
	if got := stageOf(t, path); got != PromoStageTested {
		t.Fatalf("fixture stage = %q, want tested", got)
	}

	pub := &pubStub{Client: newFakeClient(t, srv)}
	reg := openRegistry(t)
	audit := captureSlog(t)
	pr := publishTestSource{Dir: dir}

	n, err := RecoverApprovedPromotions(context.Background(), pub, reg, pr, ScanConfig{})
	if err != nil || n != 1 {
		t.Fatalf("RecoverApprovedPromotions = (%d, %v), want (1, nil)", n, err)
	}
	if pub.calls() != 1 || pub.pinned() != vid || pub.lastWfID != wfid {
		t.Errorf("recovery published wf=%q version=%q calls=%d, want %s/%s/1",
			pub.lastWfID, pub.pinned(), pub.calls(), wfid, vid)
	}
	if got := stageOf(t, path); got != PromoStagePublished {
		t.Fatalf("stage = %q after recovery, want published", got)
	}
	if metaOf(t, path, MetaKeyPromoApplied) == "" {
		t.Error("recovered publish must stamp promo-applied")
	}
	if rec, ok, _ := reg.Get("evo-promote_workflow-f3-000011"); !ok || rec.Status != StatusPublished {
		t.Errorf("recovery registry row = (%+v, %v), want published", rec, ok)
	}
	if n := audit.countContaining("result=ok"); n != 1 {
		t.Errorf("result=ok audit lines = %d, want 1", n)
	}

	// Idempotent second call: published is a no-op — ZERO network traffic.
	before := srv.RequestCount()
	n, err = RecoverApprovedPromotions(context.Background(), pub, reg, pr, ScanConfig{})
	if err != nil || n != 0 {
		t.Fatalf("second recovery pass = (%d, %v), want (0, nil) (no-op, not counted)", n, err)
	}
	if got := srv.RequestCount(); got != before {
		t.Errorf("second pass hit the network: requests %d -> %d", before, got)
	}
	if n := audit.countContaining("applied n8n promotion plan"); n != 1 {
		t.Errorf("total audit lines = %d, want exactly 1 across both passes", n)
	}
}

func TestRecoverApprovedPromotionsSkipsNonCandidates(t *testing.T) {
	srv := fake.New(t, fake.Options{})
	dir := t.TempDir()
	pr := publishTestSource{Dir: dir}

	// (a) approved plan whose transient marker already CONSUMED an
	// episode: R2 says the next reattempt belongs to the human.
	stranded, _, _ := testedFixture(t, srv, dir, "evo-promote_workflow-f3a-000012", "f3a")
	if err := WritePromoMeta(stranded, map[string]string{
		MetaKeyPromoStage: PromoStageApprovedUnapplied,
		MetaKeyPromoError: PromoErrorTransientTag("2026-12-25T03:00:00Z"),
	}); err != nil {
		t.Fatal(err)
	}
	// (b) plan lacking provenance: untouched even if it looks approvable.
	plain := filepath.Join(dir, "unrelated-plan.md")
	content := "# Plan: plain\n\n## Meta\n\n- status: approved\n\n## Summary\n\nnothing to do\n"
	if err := os.WriteFile(plain, []byte(content), 0o644); err != nil { //nolint:gosec // test fixture
		t.Fatal(err)
	}
	// (c) failed-terminal plan (F1 assertion above covers re-drive
	// refusal; here: not even listed as a candidate).
	failedPlan, _, _ := testedFixture(t, srv, dir, "evo-promote_workflow-f3c-000013", "f3c")
	if err := WritePromoMeta(failedPlan, map[string]string{
		MetaKeyPromoStage: PromoStageFailed,
		MetaKeyPromoError: PromoErrorPublish,
	}); err != nil {
		t.Fatal(err)
	}

	pub := &pubStub{Client: newFakeClient(t, srv)}
	reg := openRegistry(t)
	before := srv.RequestCount()
	n, err := RecoverApprovedPromotions(context.Background(), pub, reg, pr, ScanConfig{})
	if err != nil || n != 0 {
		t.Fatalf("recovery over non-candidates = (%d, %v), want (0, nil)", n, err)
	}
	if pub.calls() != 0 {
		t.Errorf("non-candidates must receive zero publish calls, got %d", pub.calls())
	}
	if got := srv.RequestCount(); got != before {
		t.Errorf("non-candidates must make zero client calls, requests %d -> %d", before, got)
	}
	if got := stageOf(t, stranded); got != PromoStageApprovedUnapplied {
		t.Errorf("episode-consumed plan stage mutated: %q", got)
	}
}

// TestRecoverApprovedPromotionsCompletedStatusPublishes pins the
// live-acceptance shape end-to-end through the recovery sweep: the
// stranded plan rests at status=completed (production never rests at
// approved), stage tested, pins present, no transient marker. The old
// approved-only candidate filter found zero such plans; the sweep must
// re-drive this one to published.
func TestRecoverApprovedPromotionsCompletedStatusPublishes(t *testing.T) {
	srv := fake.New(t, fake.Options{})
	dir := t.TempDir()
	path, wfid, vid := testedFixture(t, srv, dir, "evo-promote_workflow-f3d-000024", "f3d")
	if err := plan.UpdatePlanStatus(path, plan.StateCompleted, nil); err != nil {
		t.Fatal(err)
	}
	pub := &pubStub{Client: newFakeClient(t, srv)}
	reg := openRegistry(t)
	pr := publishTestSource{Dir: dir}
	n, err := RecoverApprovedPromotions(context.Background(), pub, reg, pr, ScanConfig{})
	if err != nil || n != 1 {
		t.Fatalf("RecoverApprovedPromotions over completed-status plan = (%d, %v), want (1, nil)", n, err)
	}
	if pub.calls() != 1 || pub.pinned() != vid || pub.lastWfID != wfid {
		t.Errorf("recovery published wf=%q version=%q calls=%d, want %s/%s/1",
			pub.lastWfID, pub.pinned(), pub.calls(), wfid, vid)
	}
	if got := stageOf(t, path); got != PromoStagePublished {
		t.Errorf("stage = %q, want published", got)
	}
}

func TestRecoverApprovedPromotionsNilDeps(t *testing.T) {
	if n, err := RecoverApprovedPromotions(context.Background(), nil, nil, nil, ScanConfig{}); err == nil || n != 0 {
		t.Errorf("nil deps = (%d, %v), must error, not panic", n, err)
	}
	if n, err := ScanOrphanLivePromotions(context.Background(), nil, nil); err == nil || n != 0 {
		t.Errorf("orphan scan nil deps = (%d, %v), must error, not panic", n, err)
	}
}

// ---------------------------------------------------------------------------
// F4: registry-Upsert crash window recovered; orphan live detection
// ---------------------------------------------------------------------------

// Registry is a concrete type, so F4 models the Upsert-crash window
// with the real failure mode: a CLOSED registry handle makes reg.Upsert
// error right after the publish call succeeded — the exact crash window
// between "live" and "ledgered".
func TestRecoverFixesRegistryUpsertCrashWindow(t *testing.T) {
	srv := fake.New(t, fake.Options{})
	dir := t.TempDir()
	path, wfid, vid := testedFixture(t, srv, dir, "evo-promote_workflow-f4-000014", "f4")
	pub := &pubStub{Client: newFakeClient(t, srv)}
	pr := publishTestSource{Dir: dir}

	// Phase 1: a registry whose handle is closed -> Upsert fails after
	// the publish succeeded. The plan must land approved-unapplied +
	// plain transient marker (F2 writer), NOT failed.
	deadPath := t.TempDir() + "/n8n-registry.db"
	dead, err := OpenRegistry(deadPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := dead.Close(); err != nil {
		t.Fatal(err)
	}
	if err := PublishApproved(context.Background(), pub, dead, pr, ScanConfig{}, path); err == nil {
		t.Fatal("Upsert-failure path must surface an error")
	}
	if got := stageOf(t, path); got != PromoStageApprovedUnapplied {
		t.Fatalf("stage = %q after Upsert failure, want approved-unapplied (F2)", got)
	}
	if got := metaOf(t, path, MetaKeyPromoError); got != "publish:transient" {
		t.Errorf("promo-error = %q, want plain publish:transient (recoverable, no episode)", got)
	}
	// The workflow went live while the ledger stayed empty — exactly the
	// orphan window the F4 boot scan names (detection test below).

	// Phase 2: reopen a healthy registry (fresh boot) — the recovery
	// sweep re-drives: publish the same pin idempotently (harmless),
	// Upsert lands this time, stage -> published.
	reg := openRegistry(t)
	n, err := RecoverApprovedPromotions(context.Background(), pub, reg, pr, ScanConfig{})
	if err != nil || n != 1 {
		t.Fatalf("recovery of the Upsert-crash plan = (%d, %v), want (1, nil)", n, err)
	}
	if got := stageOf(t, path); got != PromoStagePublished {
		t.Fatalf("stage = %q after recovery, want published", got)
	}
	rec, ok, err := reg.Get("evo-promote_workflow-f4-000014")
	if err != nil || !ok || rec.Status != StatusPublished ||
		rec.WorkflowID != wfid || rec.ApprovedVersionID != vid {
		t.Errorf("recovered registry row = (%+v, %v, %v), want published/%s/%s", rec, ok, err, wfid, vid)
	}
}

func TestScanOrphanLivePromotionsDetectsOnlyUnledged(t *testing.T) {
	srv := fake.New(t, fake.Options{})
	// Two live promo-named workflows, one ledgered, one orphan; plus an
	// inactive promo workflow and a live NON-promo workflow: neither may
	// be flagged.
	orphanID := srv.AddWorkflow(&fake.StoredWorkflow{
		Name:   "meept-promotion/evo-promote_workflow-orphan-000090",
		Active: true,
		Nodes:  []map[string]any{{"name": "Schedule", "type": "n8n-nodes-base.scheduleTrigger"}},
	})
	ledgered := srv.AddWorkflow(&fake.StoredWorkflow{
		Name:   "meept-promotion/evo-promote_workflow-ledged-000091",
		Active: true,
		Nodes:  []map[string]any{{"name": "Schedule", "type": "n8n-nodes-base.scheduleTrigger"}},
	})
	srv.AddWorkflow(&fake.StoredWorkflow{
		Name:   "meept-promotion/evo-promote_workflow-dormant-000092",
		Active: false,
	})
	srv.AddWorkflow(&fake.StoredWorkflow{Name: "user-personal-flow", Active: true})

	audit := captureSlog(t)
	client := newFakeClient(t, srv)
	reg := openRegistry(t)
	if err := reg.Upsert(Promotion{
		ProposalID: "evo-promote_workflow-ledged-000091", WorkflowID: ledgered,
		ApprovedVersionID: "ver-ledged", Status: StatusPublished,
	}); err != nil {
		t.Fatal(err)
	}

	n, err := ScanOrphanLivePromotions(context.Background(), client, reg)
	if err != nil {
		t.Fatalf("ScanOrphanLivePromotions: %v", err)
	}
	if n != 1 {
		t.Errorf("orphans = %d, want exactly 1 (%s)", n, orphanID)
	}
	warns := 0
	for _, m := range audit.lines() {
		if strings.Contains(m, "orphan live promotion workflow") {
			warns++
			if !strings.Contains(m, orphanID) {
				t.Errorf("orphan warn must name the workflow id: %q", m)
			}
			if !strings.Contains(m, "revoke manually or re-run plan") {
				t.Errorf("orphan warn must name the remedy: %q", m)
			}
		}
	}
	if warns != 1 {
		t.Errorf("orphan Warn lines = %d, want exactly 1 (detection only, one per orphan)", warns)
	}
	// No auto action: the orphan is still active in the fake, the
	// registry gained no row for it.
	if w := srv.Workflows()[orphanID]; w == nil || !w.Active {
		t.Error("orphan scan must not deactivate anything")
	}
	if _, ok, _ := reg.Get("evo-promote_workflow-orphan-000090"); ok {
		t.Error("orphan scan must not write registry rows")
	}
}

// ---------------------------------------------------------------------------
// F5: publicationStatus=published with a foreign liveVersionId is NOT ok
// ---------------------------------------------------------------------------

// F5 uses the stub seam (no fake edits): liveMismatchClient below wraps
// a PublishClient and answers publish with status=published but a live
// version DIFFERENT from the pinned one.
func TestJudgePublicationLiveVersionMismatch(t *testing.T) {
	pinned := "ver_pinned"
	other := "ver_other"
	if err := judgePublication(&n8n.PublicationStatus{Status: "published", LiveVersionID: other, VersionID: pinned}, pinned); err == nil {
		t.Fatal("F5: published with liveVersionId != pinned must NOT be a clean verdict")
	} else if !isActivationPending(err) {
		t.Errorf("mismatch verdict = %v, want activation-pending (transient re-drive, never terminal)", err)
	}
	if err := judgePublication(&n8n.PublicationStatus{Status: "published", LiveVersionID: pinned, VersionID: pinned}, pinned); err != nil {
		t.Errorf("published with liveVersionId == pinned must be ok, got %v", err)
	}
	// Empty live (wire null decoded as "") on a pinned publish: mismatch.
	if err := judgePublication(&n8n.PublicationStatus{Status: "published", LiveVersionID: "", VersionID: pinned}, pinned); !isActivationPending(err) {
		t.Errorf("published with empty liveVersionId must be pending, got %v", err)
	}
}

func TestPublishLiveVersionMismatchStaysTransient(t *testing.T) {
	srv := fake.New(t, fake.Options{})
	dir := t.TempDir()
	path, _, _ := testedFixture(t, srv, dir, "evo-promote_workflow-f5-000015", "f5")
	stub := &pubStub{Client: newFakeClient(t, srv)}
	// Wrap: publish answers published-but-wrong-live. Polling get_details
	// keeps answering the (never-advanced) fake state, so the pending
	// handoff must terminate at the shrunk cap.
	wrapped := &liveMismatchClient{PublishClient: stub, live: "ver_other"}
	reg := openRegistry(t)
	audit := captureSlog(t)

	prevCap, prevInt := activationPollCap, activationPollInterval
	activationPollCap, activationPollInterval = 40*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { activationPollCap, activationPollInterval = prevCap, prevInt })

	err := PublishApproved(context.Background(), wrapped, reg,
		publishTestSource{Dir: dir}, ScanConfig{}, path)
	if err == nil {
		t.Fatal("live-version mismatch publish must not report success")
	}
	if got := stageOf(t, path); got != PromoStageApprovedUnapplied {
		t.Errorf("stage = %q, want approved-unapplied (pending, re-drivable)", got)
	}
	if !PromoErrorIsTransientPublish(metaOf(t, path, MetaKeyPromoError)) {
		t.Errorf("promo-error = %q, want transient marker", metaOf(t, path, MetaKeyPromoError))
	}
	if _, ok, _ := reg.Get("evo-promote_workflow-f5-000015"); ok {
		t.Error("an unlanded activation must not write the registry")
	}
	if n := audit.countContaining("applied n8n promotion plan"); n != 0 {
		t.Errorf("transient handoff must log no audit line, got %d", n)
	}
}

// liveMismatchClient delegates everything to the wrapped client but
// pins the publication VERDICT to status=published with a live version
// DIFFERENT from the pinned one — for both the publish response and the
// activation polls (F5 unit seam, no fake edits). Draft versionId stays
// the real fake value so the F1 guard upstream is unaffected.
type liveMismatchClient struct {
	PublishClient
	live string
}

func (m *liveMismatchClient) PublishWorkflow(ctx context.Context, id, versionID string) (*n8n.PublishResult, error) {
	return &n8n.PublishResult{
		Success:           true,
		WorkflowID:        id,
		ActiveVersionID:   m.live,
		VersionID:         versionID,
		PublicationStatus: &n8n.PublicationStatus{Status: "published", LiveVersionID: m.live, VersionID: versionID},
	}, nil
}

func (m *liveMismatchClient) GetWorkflowDetails(ctx context.Context, id string, detail string) (*n8n.Workflow, error) {
	wf, err := m.PublishClient.GetWorkflowDetails(ctx, id, detail)
	if err != nil {
		return nil, err
	}
	live := m.live
	wf.ActiveVersionID = m.live
	wf.PublicationStatus = &n8n.PublicationStatus{Status: "published", LiveVersionID: m.live, VersionID: live}
	return wf, nil
}

func TestPromoErrorMarkerHelpers(t *testing.T) {
	if got := PromoErrorTransientTag(""); got != "publish:transient" {
		t.Errorf("tag('') = %q", got)
	}
	if got := PromoErrorTransientTag("2026-12-25T03:00:00Z"); got != "publish:transient:2026-12-25T03:00:00Z" {
		t.Errorf("tag(ep) = %q", got)
	}
	for _, v := range []string{"publish:transient", "publish:transient:x:y", "publish"} {
		if got := PromoErrorIsTransientPublish(v); got != (v != "publish") {
			t.Errorf("isTransient(%q) = %v", v, got)
		}
	}
	if got := PromoErrorTransientEpisode("publish:transient:ep1"); got != "ep1" {
		t.Errorf("episode = %q, want ep1", got)
	}
	if got := PromoErrorTransientEpisode("publish:transient"); got != "" {
		t.Errorf("episode(plain) = %q, want empty", got)
	}
	if got := PromoErrorTransientEpisode("publish"); got != "" {
		t.Errorf("episode(terminal) = %q, want empty", got)
	}
}
