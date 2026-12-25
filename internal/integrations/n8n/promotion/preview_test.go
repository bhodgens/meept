package promotion

// preview_test.go — leaf 06-preview fine-grained tests (T2 happy path +
// disclosure sections, T3 fail-open with the REAL breaker against the
// fake down-mode, T4 terminal surfacing with zero retry traffic, plus the
// C4 name-adoption matrix). Fake-driven per the branch ordering rule:
// 02-fake is committed before this leaf runs.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/integrations/n8n"
	"github.com/bhodgens/meept/internal/integrations/n8n/fake"
	"github.com/bhodgens/meept/internal/plan"
)

const previewSDKCode = `import { workflow, trigger, node } from "@n8n/workflow-sdk";

export default workflow("Daily Report", {
  plan: "manual",
})
  .add(trigger("schedule", "Schedule Trigger"))
  .add(node("httpRequest", "Fetch Data").credentials("httpHeaderAuth", "ReportHeader"))
  .add(node("set", "Shape Output"))
  .to("Shape Output");`

// writePromotePlan writes a realistic pending evolver promote_workflow
// plan file (CreatePlan + StampEvolverPlan output shape) and returns its
// path.
func writePromotePlan(t *testing.T, dir, proposalID, skill, rationale, candidate string) string {
	t.Helper()
	path := filepath.Join(dir, "skill-evolution-promote-"+skill+".md")
	desc := rationale
	if candidate != "" {
		desc += "\n\nCandidate content:\n" + candidate
	}
	p := plan.NewPlan("Skill evolution: promote_workflow "+skill, desc, "", path, "")
	if err := plan.WritePlanMarkdown(path, p, nil); err != nil {
		t.Fatalf("WritePlanMarkdown: %v", err)
	}
	content, err := os.ReadFile(path) //nolint:gosec // test fixture
	if err != nil {
		t.Fatal(err)
	}
	stamped := strings.Replace(string(content),
		"- status: planning\n",
		"- status: planning\n"+
			"- origin: skill-evolver\n"+
			"- proposal_id: "+proposalID+"\n"+
			"- action: promote_workflow\n"+
			"- status: pending_approval\n", 1)
	if stamped == string(content) {
		t.Fatal("fixture anchor '- status: planning' not found")
	}
	if err := os.WriteFile(path, []byte(stamped), 0o644); err != nil { //nolint:gosec // test fixture
		t.Fatal(err)
	}
	return path
}

// stageOf reads the plan file's C4 stage through the SAME parser the
// daemon uses (proves the round-trip substrate end-to-end, not just
// surgical writes).
func stageOf(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // test fixture
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := plan.ParsePlanContent(string(data))
	if err != nil {
		t.Fatal(err)
	}
	return readStage(parsed.ExtraMeta)
}

func metaOf(t *testing.T, path, key string) string {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // test fixture
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := plan.ParsePlanContent(string(data))
	if err != nil {
		t.Fatal(err)
	}
	return metaValue(parsed.ExtraMeta, key)
}

func newFakeClient(t *testing.T, s *fake.Server) *n8n.Client {
	t.Helper()
	return n8n.NewClient(n8n.Config{BaseURL: s.URL(), APIToken: "test-token"})
}

// TestPreviewHappyPathToTested is T2: RunOnce twice drives
// none -> created -> tested against the fake, and the plan file shows all
// four disclosure subsections; the workflow stays UNPUBLISHED (preview
// never activates anything).
func TestPreviewHappyPathToTested(t *testing.T) {
	dir := t.TempDir()
	path := writePromotePlan(t, dir,
		"evo-promote_workflow-daily-digest-000004", "daily-digest",
		"digest runs every weekday morning", previewSDKCode)

	srv := fake.New(t, fake.Options{})
	srv.SeedCredential("ReportHeader", "httpHeaderAuth")
	client := newFakeClient(t, srv)
	sweeper := NewPreviewSweeper(client, DefaultPlanSource{Dir: dir}, PreviewConfig{})

	if changed, err := sweeper.RunOnce(context.Background()); err != nil || changed != 1 {
		t.Fatalf("RunOnce #1 = (%d, %v), want (1, nil)", changed, err)
	}
	if got := stageOf(t, path); got != "created" {
		t.Fatalf("after tick 1 stage = %q, want created", got)
	}
	wfid := metaOf(t, path, MetaKeyPromoWfID)
	if wfid == "" {
		t.Fatal("created step must record promo-wfid (C4: the moment create returns)")
	}

	if changed, err := sweeper.RunOnce(context.Background()); err != nil || changed != 1 {
		t.Fatalf("RunOnce #2 = (%d, %v), want (1, nil)", changed, err)
	}
	if got := stageOf(t, path); got != "tested" {
		t.Fatalf("after tick 2 stage = %q, want tested", got)
	}
	if metaOf(t, path, MetaKeyPromoExecID) == "" {
		t.Error("tested step must record promo-execid")
	}
	if metaOf(t, path, MetaKeyPromoVersionID) == "" {
		t.Error("tested step must record promo-versionid (C4: trace pinned version)")
	}

	// Third tick: tested is preview-terminal -> zero further advancement.
	if changed, err := sweeper.RunOnce(context.Background()); err != nil || changed != 0 {
		t.Errorf("RunOnce #3 = (%d, %v), want (0, nil)", changed, err)
	}

	// Disclosure sections, exact headings.
	data, err := os.ReadFile(path) //nolint:gosec // test fixture
	if err != nil {
		t.Fatal(err)
	}
	body := string(data)
	for _, want := range []string{
		"## Preview",
		"### SDK code",
		"### Assigned credentials",
		"### Egress + graph scan findings",
		"### Dry-run trace",
		"Daily Report",            // from the SDK code fence
		"ReportHeader",            // auto-assigned credential surfaced
		"Schedule Trigger",        // dry-run node line
		"Execution `",             // trace names the execution id
		"- origin: skill-evolver", // provenance survived the surgical writes
		"- action: promote_workflow",
		"- status: pending_approval",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("plan file missing %q\n---\n%s", want, body)
		}
	}
	if strings.Count(body, "## Preview") != 1 {
		t.Errorf("expected exactly one ## Preview heading, got %d", strings.Count(body, "## Preview"))
	}

	// The fake: exactly ONE workflow exists and it was never published.
	if n := len(srv.Workflows()); n != 1 {
		t.Errorf("fake holds %d workflows, want 1", n)
	}
	for _, w := range srv.Workflows() {
		if w.Active {
			t.Error("preview must never activate a workflow")
		}
		if w.ActiveVersionID != nil {
			t.Error("preview must never publish a version")
		}
		if w.Name != promoWorkflowName("evo-promote_workflow-daily-digest-000004") {
			t.Errorf("workflow name = %q, want the C4 deterministic name", w.Name)
		}
	}
}

// TestPreviewNoDoubleCreate pins C4's crash-safety core: re-running the
// sweep against a fake that ALREADY has the workflow (promo-wfid Meta
// lost, e.g. a crash before the write) must adopt, never create a
// duplicate. Second half: stage=created WITH a wfid must never search or
// create again at all.
func TestPreviewNoDoubleCreate(t *testing.T) {
	dir := t.TempDir()
	path := writePromotePlan(t, dir,
		"evo-promote_workflow-dup-guard-000001", "dup-guard",
		"intent", previewSDKCode)
	srv := fake.New(t, fake.Options{})
	sweeper := NewPreviewSweeper(newFakeClient(t, srv), DefaultPlanSource{Dir: dir}, PreviewConfig{})
	ctx := context.Background()

	// Tick 1 creates.
	if _, err := sweeper.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(srv.Workflows()); n != 1 {
		t.Fatalf("after tick 1 fake holds %d workflows, want 1", n)
	}
	// Simulate the crash window: stage=created, promo-wfid line removed.
	stripLine(t, path, MetaKeyPromoWfID)
	if metaOf(t, path, MetaKeyPromoWfID) != "" {
		t.Fatal("fixture failed to strip promo-wfid")
	}

	// Tick 2 adopts via the name search (re-stamps the id; one C4 step
	// per plan per tick), tick 3 tests. No second workflow, ever.
	if changed, err := sweeper.RunOnce(ctx); err != nil || changed != 1 {
		t.Fatalf("RunOnce (adopt) = (%d, %v), want (1, nil)", changed, err)
	}
	if n := len(srv.Workflows()); n != 1 {
		t.Fatalf("adoption created a duplicate: fake holds %d workflows", n)
	}
	if got := stageOf(t, path); got != "created" {
		t.Fatalf("stage after adoption tick = %q, want created", got)
	}
	if metaOf(t, path, MetaKeyPromoWfID) == "" {
		t.Fatal("adoption must re-stamp promo-wfid")
	}
	if changed, err := sweeper.RunOnce(ctx); err != nil || changed != 1 {
		t.Fatalf("RunOnce (test) = (%d, %v), want (1, nil)", changed, err)
	}
	if got := stageOf(t, path); got != "tested" {
		t.Fatalf("stage after test tick = %q, want tested", got)
	}
	if n := len(srv.Workflows()); n != 1 {
		t.Fatalf("fake holds %d workflows, want 1", n)
	}
}

// TestPreviewCreatedWithWfidNeverCreates: a created plan that already
// carries promo-wfid goes straight to the test step; CreateFromCode and
// SearchWorkflows are structurally unreachable (stub counts).
func TestPreviewCreatedWithWfidNeverCreates(t *testing.T) {
	dir := t.TempDir()
	path := writePromotePlan(t, dir, "evo-promote_workflow-x-000002", "x", "intent", previewSDKCode)
	if err := WritePromoMeta(path, map[string]string{
		MetaKeyPromoStage: PromoStageCreated,
		MetaKeyPromoWfID:  "wf_preexisting",
	}); err != nil {
		t.Fatal(err)
	}
	stub := &countingStub{details: &n8n.Workflow{ID: "wf_preexisting", VersionID: "ver_preexisting"}}
	sweeper := NewPreviewSweeper(stub, DefaultPlanSource{Dir: dir}, PreviewConfig{})
	if changed, err := sweeper.RunOnce(context.Background()); err != nil || changed != 1 {
		t.Fatalf("RunOnce = (%d, %v), want (1, nil)", changed, err)
	}
	if stub.callsFor("create") != 0 || stub.callsFor("search") != 0 {
		t.Errorf("created+wfid plan triggered create/search: %v", stub.callList())
	}
	if got := stageOf(t, path); got != "tested" {
		t.Errorf("stage = %q, want tested", got)
	}
	if metaOf(t, path, MetaKeyPromoVersionID) != "ver_preexisting" {
		t.Errorf("promo-versionid = %q, want ver_preexisting (pinned from details)", metaOf(t, path, MetaKeyPromoVersionID))
	}
}

// TestPreviewFailOpen is T3 (R1): with the fake down long enough to trip
// the REAL C3 breaker, each RunOnce returns nil error, changes nothing,
// and the sweeper itself emits zero warn logs per plan (the breaker owns
// the single episode line).
func TestPreviewFailOpen(t *testing.T) {
	dir := t.TempDir()
	path := writePromotePlan(t, dir, "evo-promote_workflow-down-000003", "down", "intent", previewSDKCode)

	srv := fake.New(t, fake.Options{})
	client := newFakeClient(t, srv)
	h := &previewCountHandler{}
	sweeper := NewPreviewSweeper(client, DefaultPlanSource{Dir: dir},
		PreviewConfig{Logger: slog.New(h)})

	srv.SetDown(true)
	// Down-mode answers HTTP_503 (transient, NOT transport), which C7
	// treats as retryable but does not count toward the breaker's
	// transport threshold — both the 503 path and the open-breaker path
	// must be fail-open. Force the open state via a dead port client for
	// the breaker leg below; first assert the 503 leg.
	for i := 0; i < 3; i++ {
		changed, err := sweeper.RunOnce(context.Background())
		if err != nil {
			t.Fatalf("RunOnce during outage returned error (R1 violation): %v", err)
		}
		if changed != 0 {
			t.Fatalf("outage changed %d plans, want 0", changed)
		}
		if got := stageOf(t, path); got != "none" {
			t.Fatalf("outage advanced stage to %q, want none (zero Meta churn)", got)
		}
	}
	if warns, _ := h.snapshot(); warns != 0 {
		t.Errorf("sweeper logged %d warn lines during outage, want 0 (breaker owns episode logging)", warns)
	}

	// Breaker-open leg: a client whose base URL dials nothing trips the
	// breaker after 3 transport failures; every method then answers
	// breaker_open, which must behave identically (transient, skipped).
	dead := n8n.NewClient(n8n.Config{BaseURL: "http://127.0.0.1:1", APIToken: "t", Timeout: 2 * time.Second})
	for i := 0; i < n8nBreakerTripCalls; i++ {
		_, _ = dead.SearchWorkflows(context.Background(), n8n.SearchQuery{})
	}
	if dead.BreakerState() != "open" {
		t.Fatalf("test fixture did not open the breaker (state %q)", dead.BreakerState())
	}
	sweeper2 := NewPreviewSweeper(dead, DefaultPlanSource{Dir: dir}, PreviewConfig{Logger: slog.New(h)})
	if changed, err := sweeper2.RunOnce(context.Background()); err != nil || changed != 0 {
		t.Fatalf("breaker-open RunOnce = (%d, %v), want (0, nil)", changed, err)
	}
	if got := stageOf(t, path); got != "none" {
		t.Errorf("breaker-open tick changed stage to %q", got)
	}
	if errs := h.errCount(); errs != 0 {
		t.Errorf("sweeper logged %d error lines, want 0", errs)
	}

	// Recovery: back up -> next tick advances (fail-open then re-drive).
	srv.SetDown(false)
	if changed, err := sweeper.RunOnce(context.Background()); err != nil || changed != 1 {
		t.Fatalf("post-recovery RunOnce = (%d, %v), want (1, nil)", changed, err)
	}
	if got := stageOf(t, path); got != "created" {
		t.Errorf("post-recovery stage = %q, want created", got)
	}
}

// n8nBreakerTripCalls is C3's breakerThreshold + margin to guarantee the
// open state in the fixture (transport failures on the dead port).
const n8nBreakerTripCalls = 5

// TestPreviewTerminalFailureSurfaced is T4 (R2): a FailCreate injection
// with VALIDATION_FAILED marks the plan failed with a human-readable
// reason, and the NEXT tick makes ZERO client calls for it.
func TestPreviewTerminalFailureSurfaced(t *testing.T) {
	dir := t.TempDir()
	path := writePromotePlan(t, dir, "evo-promote_workflow-bad-000005", "bad", "intent", previewSDKCode)

	srv := fake.New(t, fake.Options{
		FailCreate: func(code, name string) *fake.Failure {
			return &fake.Failure{
				Message:   "Invalid workflow code: missing workflow() export",
				ErrorCode: "VALIDATION_FAILED",
			}
		},
	})
	client := newFakeClient(t, srv)
	sweeper := NewPreviewSweeper(client, DefaultPlanSource{Dir: dir}, PreviewConfig{})

	if changed, err := sweeper.RunOnce(context.Background()); err != nil || changed != 1 {
		t.Fatalf("RunOnce = (%d, %v), want (1, nil)", changed, err)
	}
	if got := stageOf(t, path); got != "failed" {
		t.Fatalf("stage = %q, want failed", got)
	}
	if got := metaOf(t, path, MetaKeyPromoError); got != "create" {
		t.Errorf("promo-error = %q, want create", got)
	}
	data, err := os.ReadFile(path) //nolint:gosec // test fixture
	if err != nil {
		t.Fatal(err)
	}
	body := string(data)
	for _, want := range []string{"## Promotion failed", "VALIDATION_FAILED", "missing workflow() export"} {
		if !strings.Contains(body, want) {
			t.Errorf("failure surfacing missing %q", want)
		}
	}
	if strings.Contains(body, "## Preview") {
		t.Error("a create-failed plan must not carry a Preview section")
	}

	// Second tick: ZERO further client calls for the failed plan (R2 —
	// no auto-retry of terminal errors).
	before := srv.RequestCount()
	if changed, err := sweeper.RunOnce(context.Background()); err != nil || changed != 0 {
		t.Fatalf("retry RunOnce = (%d, %v), want (0, nil)", changed, err)
	}
	if after := srv.RequestCount(); after != before {
		t.Errorf("failed plan retried against n8n: %d requests in tick 2, want 0", after-before)
	}
}

// TestPreviewTerminalTestFailure: prepare/test terminal error routes to
// promo-error=test.
func TestPreviewTerminalTestFailure(t *testing.T) {
	dir := t.TempDir()
	path := writePromotePlan(t, dir, "evo-promote_workflow-t-000006", "t", "intent", previewSDKCode)
	if err := WritePromoMeta(path, map[string]string{
		MetaKeyPromoStage: PromoStageCreated,
		MetaKeyPromoWfID:  "wf-1",
	}); err != nil {
		t.Fatal(err)
	}
	stub := &countingStub{prepareErr: &n8n.APIError{Tool: "prepare_workflow_pin_data", Code: "HTTP_403", Message: "forbidden"}}
	sweeper := NewPreviewSweeper(stub, DefaultPlanSource{Dir: dir}, PreviewConfig{})
	if changed, err := sweeper.RunOnce(context.Background()); err != nil || changed != 1 {
		t.Fatalf("RunOnce = (%d, %v), want (1, nil)", changed, err)
	}
	if got := stageOf(t, path); got != "failed" || metaOf(t, path, MetaKeyPromoError) != "test" {
		t.Errorf("stage=%q promo-error=%q, want failed/test", stageOf(t, path), metaOf(t, path, MetaKeyPromoError))
	}
	// breaker_open on the test step is transient: no change.
	path2 := writePromotePlan(t, dir, "evo-promote_workflow-t-000007", "t2", "intent", previewSDKCode)
	if err := WritePromoMeta(path2, map[string]string{
		MetaKeyPromoStage: PromoStageCreated,
		MetaKeyPromoWfID:  "wf-2",
	}); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(path) // keep the lister single-plan for path2 checks
	stub2 := &countingStub{prepareErr: &n8n.APIError{Tool: "prepare_workflow_pin_data", Code: "breaker_open"}}
	s2 := NewPreviewSweeper(stub2, DefaultPlanSource{Dir: dir}, PreviewConfig{})
	if changed, err := s2.RunOnce(context.Background()); err != nil || changed != 0 {
		t.Errorf("breaker_open tick = (%d, %v), want (0, nil)", changed, err)
	}
	if got := stageOf(t, path2); got != "created" {
		t.Errorf("breaker_open must leave stage=created, got %q", got)
	}
}

// TestPreviewApprovedUnappliedUntouched: preview never touches
// approved-unapplied (the publish sweeper re-drives it) — gate-adjacent
// behavior check with zero client calls.
func TestPreviewApprovedUnappliedUntouched(t *testing.T) {
	dir := t.TempDir()
	path := writePromotePlan(t, dir, "evo-promote_workflow-a-000008", "a", "intent", previewSDKCode)
	if err := WritePromoMeta(path, map[string]string{
		MetaKeyPromoStage: PromoStageApprovedUnapplied,
		MetaKeyPromoWfID:  "wf-a",
	}); err != nil {
		t.Fatal(err)
	}
	stub := &countingStub{}
	sweeper := NewPreviewSweeper(stub, DefaultPlanSource{Dir: dir}, PreviewConfig{})
	if changed, err := sweeper.RunOnce(context.Background()); err != nil || changed != 0 {
		t.Fatalf("RunOnce = (%d, %v), want (0, nil)", changed, err)
	}
	if len(stub.callList()) != 0 {
		t.Errorf("approved-unapplied triggered client calls: %v", stub.callList())
	}
	if got := stageOf(t, path); got != PromoStageApprovedUnapplied {
		t.Errorf("preview rewrote approved-unapplied to %q", got)
	}
}

// TestPreviewCensusGuard: a plan that reached the lister WITHOUT evolver
// promote provenance is never written (review checklist).
func TestPreviewCensusGuard(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "human-plan.md")
	p := plan.NewPlan("Human plan", "body", "", path, "")
	if err := plan.WritePlanMarkdown(path, p, nil); err != nil {
		t.Fatal(err)
	}
	content := strings.Replace(readFileStr(t, path), "- status: planning\n", "- status: planning\n- promo-stage: none\n", 1)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil { //nolint:gosec // test fixture
		t.Fatal(err)
	}
	stub := &countingStub{}
	// Force the lister to return it via an in-memory PlanSource.
	ps := &slicePlanSource{plans: []PromotionPlan{{Path: path, ProposalID: "evo-promote_workflow-h-1", Candidate: previewSDKCode}}}
	sweeper := NewPreviewSweeper(stub, ps, PreviewConfig{})
	if changed, err := sweeper.RunOnce(context.Background()); err != nil || changed != 0 {
		t.Fatalf("RunOnce = (%d, %v), want (0, nil)", changed, err)
	}
	if len(stub.callList()) != 0 {
		t.Errorf("non-evolver plan triggered calls: %v", stub.callList())
	}
	if strings.Contains(readFileStr(t, path), "promo-stage: created") {
		t.Error("non-evolver plan was written")
	}
}

// TestPreviewBlockFindingsInformational: a workflow with a blocked node
// still advances to tested (preview never blocks) and the Preview section
// renders the WARNING line for the approver.
func TestPreviewBlockFindingsInformational(t *testing.T) {
	dir := t.TempDir()
	codeBlocker := `import { workflow, trigger, node } from "@n8n/workflow-sdk";
export default workflow("Blocker", { plan: "manual" })
  .add(trigger("schedule", "Tick"))
  .add(node("executeCommand", "Run Shell"));`
	path := writePromotePlan(t, dir, "evo-promote_workflow-blk-000009", "blk", "intent", codeBlocker)
	srv := fake.New(t, fake.Options{})
	sweeper := NewPreviewSweeper(newFakeClient(t, srv), DefaultPlanSource{Dir: dir}, PreviewConfig{})
	ctx := context.Background()
	if _, err := sweeper.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := sweeper.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if got := stageOf(t, path); got != "tested" {
		t.Fatalf("stage = %q, want tested (preview does not enforce the scan)", got)
	}
	body := readFileStr(t, path)
	for _, want := range []string{"WARNING: blocking findings present", "[block] blocked_node"} {
		if !strings.Contains(body, want) {
			t.Errorf("Preview section missing %q\n%s", want, body)
		}
	}
}

// TestPinFixtureMapping pins the deterministic JSON-Schema -> fixture map.
func TestPinFixtureMapping(t *testing.T) {
	cases := []struct{ schema, want string }{
		{`{"type":"string"}`, `"sample"`},
		{`{"type":"number"}`, "1"},
		{`{"type":"integer"}`, "1"},
		{`{"type":"boolean"}`, "false"},
		{`{"type":"null"}`, "null"},
		{`{"type":"array","items":{"type":"string"}}`, `["sample"]`},
		{`{"type":"array"}`, `[]`},
		{`{}`, `{}`},
		{`{"type":"object","properties":{"b":{"type":"string"},"a":{"type":"number"}}}`, `{"a":1,"b":"sample"}`},
	}
	for _, tc := range cases {
		got := fixtureFromSchema(json.RawMessage(tc.schema), 0)
		b, err := json.Marshal(got)
		if err != nil {
			t.Fatalf("marshal %s: %v", tc.schema, err)
		}
		if string(b) != tc.want {
			t.Errorf("fixture(%s) = %s, want %s", tc.schema, b, tc.want)
		}
	}
	// Determinism + node-name keys and envelope shape.
	schemas := &n8n.PinSchemas{
		NodeSchemasToGenerate: map[string]json.RawMessage{
			"Fetch Data": json.RawMessage(`{"type":"object","properties":{"json":{"type":"object"}}}`),
		},
		NodesWithoutSchema: []string{"Other"},
		NodesSkipped:       []string{"Shape"},
	}
	pd := buildPinData(schemas)
	if len(pd) != 2 {
		t.Fatalf("pinData has %d entries, want 2", len(pd))
	}
	if string(pd["Other"]) != `[{"json":{}}]` {
		t.Errorf("nodesWithoutSchema default = %s, want [{\"json\":{}}]", pd["Other"])
	}
	if string(pd["Fetch Data"]) != `[{"json":{"json":{}}}]` {
		t.Errorf("schema fixture = %s", pd["Fetch Data"])
	}
	pd2 := buildPinData(schemas)
	for k, v := range pd2 {
		if string(pd[k]) != string(v) {
			t.Errorf("pin data not deterministic for %s", k)
		}
	}
}

// TestSectionReplaceIdempotent: ReplacePlanSection keeps exactly one
// occurrence and preserves other sections + Meta.
func TestSectionReplaceIdempotent(t *testing.T) {
	dir := t.TempDir()
	path := writePromotePlan(t, dir, "evo-promote_workflow-s-000010", "s", "intent", previewSDKCode)
	for i := 0; i < 3; i++ {
		if err := ReplacePlanSection(path, "Preview", "body version "+fmt.Sprint(i)); err != nil {
			t.Fatal(err)
		}
	}
	body := readFileStr(t, path)
	if strings.Count(body, "## Preview") != 1 {
		t.Errorf("## Preview count = %d, want 1\n%s", strings.Count(body, "## Preview"), body)
	}
	if !strings.Contains(body, "body version 2") || strings.Contains(body, "body version 1") {
		t.Error("section not replaced with latest body")
	}
	if !strings.Contains(body, "## Summary") || !strings.Contains(body, "## Notes") {
		t.Error("surgical rewrite dropped other sections")
	}
	// Notes body survives: add a note and confirm replacement doesn't eat it.
	content := strings.Replace(body, "## Notes\n", "## Notes\n\n- keep me\n", 1)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil { //nolint:gosec // test fixture
		t.Fatal(err)
	}
	if err := ReplacePlanSection(path, "Preview", "again"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readFileStr(t, path), "- keep me") {
		t.Error("Notes content lost on section replace")
	}
}

// TestWritePromoMetaPreservesSections: Meta stamps survive even when the
// file carries extra sections, and vice versa (the UpdatePlanStatus-strip
// failure mode this package's write path exists to avoid).
func TestWritePromoMetaPreservesSections(t *testing.T) {
	dir := t.TempDir()
	path := writePromoPlanWithSection(t, dir)
	if err := WritePromoMeta(path, map[string]string{MetaKeyPromoStage: "tested", MetaKeyPromoExecID: "E9"}); err != nil {
		t.Fatal(err)
	}
	body := readFileStr(t, path)
	if !strings.Contains(body, "## Preview\n\nPRE-EXISTING") {
		t.Errorf("extra section lost on Meta write:\n%s", body)
	}
	if metaOf(t, path, MetaKeyPromoStage) != "tested" || metaOf(t, path, MetaKeyPromoExecID) != "E9" {
		t.Error("meta stamp missing after write")
	}
	if strings.Count(body, "promo-stage") != 1 {
		t.Error("promo-stage duplicated instead of updated in place")
	}
	// New keys append inside the Meta block, sorted, before the blank line.
	if err := WritePromoMeta(path, map[string]string{
		MetaKeyPromoApplied: "2026-12-25T00:00:00Z",
		MetaKeyPromoWfID:    "WF1",
	}); err != nil {
		t.Fatal(err)
	}
	if metaOf(t, path, MetaKeyPromoApplied) != "2026-12-25T00:00:00Z" {
		t.Error("appended key not readable after parse round-trip")
	}
}

func writePromoPlanWithSection(t *testing.T, dir string) string {
	t.Helper()
	path := writePromotePlan(t, dir, "evo-promote_workflow-sec-000013", "sec", "intent", previewSDKCode)
	if err := WritePromoMeta(path, map[string]string{MetaKeyPromoStage: "created"}); err != nil {
		t.Fatal(err)
	}
	if err := ReplacePlanSection(path, "Preview", "PRE-EXISTING"); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestSweeperSingleFlight: a RunOnce already in flight makes the
// concurrent call return (0, nil) without listing again.
func TestSweeperSingleFlight(t *testing.T) {
	block := make(chan struct{})
	ps := &slowPlanSource{gate: block, listCalls: make(chan struct{}, 8)}
	stub := &countingStub{}
	s := NewPreviewSweeper(stub, ps, PreviewConfig{})

	var wg sync.WaitGroup
	wg.Add(1)
	first := make(chan int, 1)
	go func() {
		defer wg.Done()
		n, err := s.RunOnce(context.Background())
		if err != nil {
			t.Errorf("blocked RunOnce err = %v", err)
		}
		first <- n
	}()
	<-ps.listCalls // first pass is inside ListPendingPromotions
	if n, err := s.RunOnce(context.Background()); n != 0 || err != nil {
		t.Errorf("overlapping RunOnce = (%d, %v), want (0, nil)", n, err)
	}
	if ps.loadListCalls() > 1 {
		t.Error("second RunOnce hit the plan source despite single-flight")
	}
	close(block)
	wg.Wait()
	<-first
}

// TestStartTickerAndStop: Start ticks RunOnce on the configured interval
// and exits cleanly on ctx cancel (no goroutine leak past Wait).
func TestStartTickerAndStop(t *testing.T) {
	dir := t.TempDir()
	writePromotePlan(t, dir, "evo-promote_workflow-loop-000011", "loop", "intent", previewSDKCode)
	srv := fake.New(t, fake.Options{})
	s := NewPreviewSweeper(newFakeClient(t, srv), DefaultPlanSource{Dir: dir},
		PreviewConfig{Interval: 10 * time.Millisecond})
	if s.Started() {
		t.Error("sweeper started before Start")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	s.Start(ctx) // call-once: must not double-loop (would race two passes)
	deadline := time.After(5 * time.Second)
	for {
		if stageLooksAdvanced(t, dir) {
			break
		}
		select {
		case <-deadline:
			t.Fatal("ticker loop never advanced the plan")
		case <-time.After(20 * time.Millisecond):
		}
	}
	cancel()
	done := make(chan struct{})
	go func() { s.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Start loop goroutine did not exit on ctx cancel")
	}
	if !s.Started() {
		t.Error("Started() false after Start")
	}
}

func stageLooksAdvanced(t *testing.T, dir string) bool {
	t.Helper()
	ps := DefaultPlanSource{Dir: dir}
	plans, err := ps.ListPendingPromotions(context.Background())
	if err != nil || len(plans) != 1 {
		return false
	}
	return stageOf(t, plans[0].Path) != "none"
}

// TestDefaultPlanSourceFiltering: only pending_approval evolver promote
// plans surface, with Candidate/TriggerIntent/skill recovered.
func TestDefaultPlanSourceFiltering(t *testing.T) {
	dir := t.TempDir()
	good := writePromotePlan(t, dir, "evo-promote_workflow-gd-000012", "gd",
		"why this promotion", previewSDKCode)
	writeHumanPlanFile(t, dir)
	ps := DefaultPlanSource{Dir: dir}
	plans, err := ps.ListPendingPromotions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 1 || plans[0].Path != good {
		t.Fatalf("lister returned %+v, want exactly the promote plan", plans)
	}
	got := plans[0]
	if got.ProposalID != "evo-promote_workflow-gd-000012" {
		t.Errorf("ProposalID = %q", got.ProposalID)
	}
	if got.SkillName != "gd" {
		t.Errorf("SkillName = %q, want gd", got.SkillName)
	}
	if got.TriggerIntent != "why this promotion" {
		t.Errorf("TriggerIntent = %q", got.TriggerIntent)
	}
	if !strings.HasPrefix(got.Candidate, "import { workflow") || !strings.Contains(got.Candidate, `.to("Shape Output")`) {
		t.Errorf("Candidate = %q", got.Candidate)
	}
	// approved plan (status moved) drops out of the list.
	if err := plan.UpdatePlanStatus(good, plan.StateApproved, nil); err != nil {
		t.Fatal(err)
	}
	plans, err = ps.ListPendingPromotions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 0 {
		t.Errorf("approved plan still listed: %+v", plans)
	}
}

// ---------------------------------------------------------------------------
// test doubles
// ---------------------------------------------------------------------------

type countingStub struct {
	mu      sync.Mutex
	calls   []string
	details *n8n.Workflow
	// per-method error injection (nil -> default canned success).
	createErr  error
	searchErr  error
	prepareErr error
	testErr    error
	detailsErr error
	createdIDs int
}

func (st *countingStub) record(name string) {
	st.mu.Lock()
	st.calls = append(st.calls, name)
	st.mu.Unlock()
}

func (st *countingStub) callsFor(name string) int {
	st.mu.Lock()
	defer st.mu.Unlock()
	n := 0
	for _, c := range st.calls {
		if c == name {
			n++
		}
	}
	return n
}

func (st *countingStub) callList() []string {
	st.mu.Lock()
	defer st.mu.Unlock()
	return append([]string(nil), st.calls...)
}

func (st *countingStub) CreateFromCode(context.Context, string, string, string, []string) (*n8n.CreateResult, error) {
	st.record("create")
	if st.createErr != nil {
		return nil, st.createErr
	}
	st.mu.Lock()
	st.createdIDs++
	id := fmt.Sprintf("wf_stub_%03d", st.createdIDs)
	st.mu.Unlock()
	return &n8n.CreateResult{WorkflowID: id, Name: "stub"}, nil
}

func (st *countingStub) SearchWorkflows(context.Context, n8n.SearchQuery) ([]n8n.WorkflowPreview, error) {
	st.record("search")
	if st.searchErr != nil {
		return nil, st.searchErr
	}
	return nil, nil
}

func (st *countingStub) GetWorkflowDetails(context.Context, string, string) (*n8n.Workflow, error) {
	st.record("details")
	if st.detailsErr != nil {
		return nil, st.detailsErr
	}
	if st.details != nil {
		return st.details, nil
	}
	return &n8n.Workflow{ID: "wf_stub_001", VersionID: "ver_stub_001", Name: "stub"}, nil
}

func (st *countingStub) PreparePinData(context.Context, string) (*n8n.PinSchemas, error) {
	st.record("prepare")
	if st.prepareErr != nil {
		return nil, st.prepareErr
	}
	return &n8n.PinSchemas{
		NodeSchemasToGenerate: map[string]json.RawMessage{
			"Fetch Data": json.RawMessage(`{"type":"object","properties":{"json":{"type":"object"}}}`),
		},
	}, nil
}

func (st *countingStub) TestWorkflow(context.Context, string, map[string]json.RawMessage, int) (*n8n.TestResult, error) {
	st.record("test")
	if st.testErr != nil {
		return nil, st.testErr
	}
	return &n8n.TestResult{
		ExecutionID: "exec_stub_1",
		Status:      "success",
		NodeResults: []n8n.NodeResult{{NodeName: "Fetch Data", Status: "success", ItemCounts: []int{1}}},
	}, nil
}

type slicePlanSource struct {
	plans []PromotionPlan
	mu    sync.Mutex
}

func (ps *slicePlanSource) ListPendingPromotions(context.Context) ([]PromotionPlan, error) {
	return ps.plans, nil
}

func (ps *slicePlanSource) WriteMeta(_ context.Context, path string, updates map[string]string) error {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return WritePromoMeta(path, updates)
}

func (ps *slicePlanSource) ReplaceSection(_ context.Context, path, heading, body string) error {
	return ReplacePlanSection(path, heading, body)
}

type slowPlanSource struct {
	gate      chan struct{}
	listCalls chan struct{}
	entered   atomicFlag
}

func (ps *slowPlanSource) ListPendingPromotions(context.Context) ([]PromotionPlan, error) {
	if ps.entered.setOnce() {
		select {
		case ps.listCalls <- struct{}{}:
		default:
		}
	}
	<-ps.gate
	return nil, nil
}

func (ps *slowPlanSource) loadListCalls() int { return len(ps.listCalls) + boolInt(ps.entered.load()) }

func (ps *slowPlanSource) WriteMeta(context.Context, string, map[string]string) error { return nil }
func (ps *slowPlanSource) ReplaceSection(context.Context, string, string, string) error {
	return nil
}

type atomicFlag struct {
	mu sync.Mutex
	v  bool
}

func (f *atomicFlag) setOnce() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.v {
		return false
	}
	f.v = true
	return true
}

func (f *atomicFlag) load() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.v
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

type previewCountHandler struct {
	mu    sync.Mutex
	warns int
	errs  int
	texts []string
}

func (h *previewCountHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *previewCountHandler) Handle(_ context.Context, rec slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case rec.Level >= slog.LevelError:
		h.errs++
	case rec.Level >= slog.LevelWarn:
		h.warns++
		h.texts = append(h.texts, rec.Message)
	}
	return nil
}
func (h *previewCountHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *previewCountHandler) WithGroup(string) slog.Handler      { return h }

func (h *previewCountHandler) snapshot() (int, []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.warns, append([]string(nil), h.texts...)
}

func (h *previewCountHandler) errCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.errs
}

func readFileStr(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // test fixture
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// stripLine removes every `- key: ...` Meta line with the given key from a
// plan file (simulates the crash window between create returning and the
// promo-wfid Meta write landing).
func stripLine(t *testing.T, path, key string) {
	t.Helper()
	lines := strings.Split(readFileStr(t, path), "\n")
	out := make([]string, 0, len(lines))
	for _, ln := range lines {
		if k, ok := matchMetaKey(ln, key); ok && k {
			continue
		}
		out = append(out, ln)
	}
	if err := os.WriteFile(path, []byte(strings.Join(out, "\n")), 0o644); err != nil { //nolint:gosec // test fixture
		t.Fatal(err)
	}
}

func writeHumanPlanFile(t *testing.T, dir string) {
	t.Helper()
	path := filepath.Join(dir, "human.md")
	p := plan.NewPlan("Human plan", "no provenance", "", path, "")
	if err := plan.WritePlanMarkdown(path, p, nil); err != nil {
		t.Fatal(err)
	}
}
