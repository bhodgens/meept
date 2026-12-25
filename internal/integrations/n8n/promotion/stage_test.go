package promotion

// stage_test.go — gate tests for master.md C4 + C7 consumption (leaf 00T, T5).
// C4's six `promo-*` Meta keys and their frozen values are a WIRE contract
// (explicitly allowed by the gate rule's exception), and internal/plan's
// ExtraMeta round-trip is the substrate that makes crash-safe stage
// transitions possible.
//
// Parts of this file:
//  A. Round-trip substrate (real public plan API): promo Meta lines survive
//     parse -> UpdatePlanStatus rewrite byte-exact. Expected GREEN now —
//     it guards the dependency leaf 06 consumes (writer_extra_meta_test.go
//     precedent).
//  B. Stage helpers `readStage`/`writeStage` + name convention
//     `promoWorkflowName`: named in leaf 06's interface sketch ("stage.go,
//     THIS leaf creates it", branch Q1 ruling) and not yet authored —
//     RED by compile failure until leaf 06 lands.
//     SIGNATURE ASSUMPTION (reported to orchestrator, behavior is the
//     frozen part):
//       func readStage(meta []plan.ParsedMetaKV) string
//         // frozen stage value; "none" when promo-stage key absent
//       func writeStage(meta []plan.ParsedMetaKV, updates map[string]string) []plan.ParsedMetaKV
//         // sets/overwrites the named promo-* keys, preserves everything else
//       func promoWorkflowName(proposalID string) string
//         // C4: "meept-promotion/<proposal-id>" (deterministic)
//  C. C7 transient-vs-terminal routing table as the stage machine consumes
//     it (pure APIError predicate — RED until leaf 01; already-frozen
//     matrix lives in n8n/breaker + n8n/client_contract tests, here it is
//     asserted from the promotion package's consumption side).
//
// Adopt-on-crashed-create (C4: re-preview at stage=created first calls
// SearchWorkflows for the deterministic name and adopts the found id) is
// fake-driven behavior owned by leaf 06's own preview tests — 00T may not
// depend on the leaf-02 fake (branch ordering rule). Part B pins its
// preconditions: the deterministic name function + the created stage
// recording promo-wfid the moment create returns.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/integrations/n8n"
	"github.com/bhodgens/meept/internal/plan"
)

// frozen C4 stage values (master.md §C4 verbatim).
const (
	stageNone              = "none"
	stageCreated           = "created"
	stageTested            = "tested"
	stageApprovedUnapplied = "approved-unapplied"
	stagePublished         = "published"
	stageFailed            = "failed"
)

// ---------------------------------------------------------------------------
// A. plan-Meta round-trip substrate
// ---------------------------------------------------------------------------

// TestStageMetaRoundTrip stamps the six C4 keys on a real plan file, drives
// the public UpdatePlanStatus rewrite, and re-parses: every promo-* line
// must survive byte-exact (this is what makes the stage machine crash-safe).
func TestStageMetaRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "skill-evolution-promote-x.md")
	p := plan.NewPlan("Skill evolution: promote x", "d", "", path, "")
	if err := plan.WritePlanMarkdown(path, p, nil); err != nil {
		t.Fatalf("WritePlanMarkdown: %v", err)
	}
	base, err := os.ReadFile(path) //nolint:gosec // test fixture
	if err != nil {
		t.Fatal(err)
	}
	lines := "- promo-stage: created\n" +
		"- promo-error: test\n" +
		"- promo-wfid: WF123\n" +
		"- promo-versionid: VER456\n" +
		"- promo-execid: EXEC789\n" +
		"- promo-applied: 2026-12-25T00:00:00Z\n"
	stamped := strings.Replace(string(base),
		"- status: planning\n", "- status: planning\n"+lines, 1)
	if stamped == string(base) {
		t.Fatalf("fixture anchor '- status: planning' not found in writer output:\n%s", base)
	}
	if err := os.WriteFile(path, []byte(stamped), 0o644); err != nil { //nolint:gosec // test fixture
		t.Fatal(err)
	}

	if err := plan.UpdatePlanStatus(path, plan.StateApproved, nil); err != nil {
		t.Fatalf("UpdatePlanStatus: %v", err)
	}

	after, err := os.ReadFile(path) //nolint:gosec // test fixture
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"promo-stage: created",
		"promo-error: test",
		"promo-wfid: WF123",
		"promo-versionid: VER456",
		"promo-execid: EXEC789",
		"promo-applied: 2026-12-25T00:00:00Z",
		"status: approved",
	} {
		if !strings.Contains(string(after), want) {
			t.Errorf("round-trip lost or mangled %q\nfile:\n%s", want, after)
		}
	}

	// And through the parser's ExtraMeta directly.
	parsed, err := plan.ParsePlanContent(string(after))
	if err != nil {
		t.Fatalf("ParsePlanContent: %v", err)
	}
	got := map[string]string{}
	for _, kv := range parsed.ExtraMeta {
		got[kv.Key] = kv.Value
	}
	for k, v := range map[string]string{
		"promo-stage":     "created",
		"promo-error":     "test",
		"promo-wfid":      "WF123",
		"promo-versionid": "VER456",
		"promo-execid":    "EXEC789",
		"promo-applied":   "2026-12-25T00:00:00Z",
	} {
		if got[k] != v {
			t.Errorf("ExtraMeta[%q] = %q, want %q", k, got[k], v)
		}
	}
}

// ---------------------------------------------------------------------------
// B. stage helpers (RED: undefined until leaf 06's stage.go)
// ---------------------------------------------------------------------------

func metaKV(pairs ...string) []plan.ParsedMetaKV {
	var out []plan.ParsedMetaKV
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, plan.ParsedMetaKV{Key: pairs[i], Value: pairs[i+1]})
	}
	return out
}

// TestStageReadDefaultNone: an evolver promote plan without any promo-stage
// line starts at stage=none (C4: "promo-stage: none" is the initial value;
// all keys optional).
func TestStageReadDefaultNone(t *testing.T) {
	if got := readStage(metaKV("action", "promote_workflow")); got != stageNone {
		t.Errorf("readStage(no promo keys) = %q, want %q (C4 default)", got, stageNone)
	}
}

// TestStageReadFrozenValues pins the exact value set C4 allows.
func TestStageReadFrozenValues(t *testing.T) {
	for _, stage := range []string{stageNone, stageCreated, stageTested,
		stageApprovedUnapplied, stagePublished, stageFailed} {
		got := readStage(metaKV("promo-stage", stage))
		if got != stage {
			t.Errorf("readStage(promo-stage: %s) = %q, want %q (C4 frozen value)", stage, got, stage)
		}
	}
}

// TestStageWriteTransitions exercises the C4 transition table through the
// PRODUCTION writer (setMetaLines + planMetaFromContent round-trip).
// Orchestrator edit 2026-12-25: the gate originally called a dead-twin
// helper writeStage that production never used (deadcode-gate finding);
// harness redirected to the real seam, ALL cases and assertions verbatim.
// none -> created (recording wfid the moment create returns, C4),
// created -> tested (recording versionid + execid),
// tested -> published (promo-applied marker mirrors evolver "- applied:"),
// any stage failure -> failed + promo-error,
// post-approval failure -> approved-unapplied (C3 publish row, NOT failed).
func TestStageWriteTransitions(t *testing.T) {
	harness := func(t *testing.T, start []plan.ParsedMetaKV, updates map[string]string, want map[string]string) {
		t.Helper()
		var sb strings.Builder
		sb.WriteString("## Meta\n")
		for _, kv := range start {
			sb.WriteString("- " + kv.Key + ": " + kv.Value + "\n")
		}
		sb.WriteString("\n## Steps\n1. do\n")
		content, err := setMetaLines(sb.String(), updates)
		if err != nil {
			t.Fatalf("setMetaLines: %v", err)
		}
		got := map[string]string{}
		for _, kv := range planMetaFromContent(content) {
			got[kv.Key] = kv.Value
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("after transition %q[%s] = %q, want %q", t.Name(), k, got[k], v)
			}
		}
		// Non-promo keys must never be dropped by a stage write.
		if got["action"] != "promote_workflow" {
			t.Errorf("stage write dropped unrelated Meta key action = %q", got["action"])
		}
	}

	base := metaKV("action", "promote_workflow")

	t.Run("none->created records wfid", func(t *testing.T) {
		harness(t, append(base, plan.ParsedMetaKV{Key: "promo-stage", Value: stageNone}),
			map[string]string{"promo-stage": stageCreated, "promo-wfid": "WF1"},
			map[string]string{"promo-stage": stageCreated, "promo-wfid": "WF1"})
	})
	t.Run("created->tested records version+exec ids", func(t *testing.T) {
		harness(t, append(base,
			plan.ParsedMetaKV{Key: "promo-stage", Value: stageCreated},
			plan.ParsedMetaKV{Key: "promo-wfid", Value: "WF1"}),
			map[string]string{"promo-stage": stageTested,
				"promo-versionid": "V1", "promo-execid": "E1"},
			map[string]string{"promo-stage": stageTested,
				"promo-versionid": "V1", "promo-execid": "E1", "promo-wfid": "WF1"})
	})
	t.Run("tested->published sets promo-applied", func(t *testing.T) {
		harness(t, append(base, plan.ParsedMetaKV{Key: "promo-stage", Value: stageTested}),
			map[string]string{"promo-stage": stagePublished, "promo-applied": "2026-12-25T01:02:03Z"},
			map[string]string{"promo-stage": stagePublished, "promo-applied": "2026-12-25T01:02:03Z"})
	})
	t.Run("failure records failed + promo-error stage name", func(t *testing.T) {
		for _, errStage := range []string{"create", "test", "publish"} {
			harness(t, append(base, plan.ParsedMetaKV{Key: "promo-stage", Value: stageCreated}),
				map[string]string{"promo-stage": stageFailed, "promo-error": errStage},
				map[string]string{"promo-stage": stageFailed, "promo-error": errStage})
		}
	})
	t.Run("post-approval transient lands approved-unapplied not failed", func(t *testing.T) {
		// C3 fail-open matrix: breaker open post-approval => plan lands
		// approved-unapplied, NOT failed.
		harness(t, append(base, plan.ParsedMetaKV{Key: "promo-stage", Value: stageTested}),
			map[string]string{"promo-stage": stageApprovedUnapplied, "promo-error": "publish"},
			map[string]string{"promo-stage": stageApprovedUnapplied, "promo-error": "publish"})
	})
}

// TestPromoWorkflowName pins C4's deterministic idempotency key:
// workflow NAME = "meept-promotion/<proposal-id>", <proposal-id> being the
// evolver id evo-<action>-<skill>-<seq>. Same input twice must give the same
// name (this is what makes adopt-on-crashed-create possible — leaf 06
// searches this exact string).
func TestPromoWorkflowName(t *testing.T) {
	got := promoWorkflowName("evo-promote_workflow-daily-digest-000004")
	want := "meept-promotion/evo-promote_workflow-daily-digest-000004"
	if got != want {
		t.Errorf("promoWorkflowName = %q, want %q (C4)", got, want)
	}
	if again := promoWorkflowName("evo-promote_workflow-daily-digest-000004"); again != got {
		t.Errorf("promoWorkflowName not deterministic: %q vs %q", again, got)
	}
}

// ---------------------------------------------------------------------------
// C. C7 routing as consumed by the stage machine
// ---------------------------------------------------------------------------

// TestStageFailureRouting pins the class decision that picks the
// transition: transient errors (incl. breaker_open) must NOT mark failed
// permanently; only terminal errors do. Uses the frozen C1/C7 APIError.
func TestStageFailureRouting(t *testing.T) {
	transient := []*n8n.APIError{
		{Tool: "create_workflow_from_code", Code: "TRANSPORT"},
		{Tool: "publish_workflow", Code: "breaker_open"},
		{Tool: "publish_workflow", Code: "HTTP_503"},
		{Tool: "test_workflow", Code: "HTTP_429"},
	}
	terminalErr := []*n8n.APIError{
		{Tool: "create_workflow_from_code", Code: "HTTP_400"},
		{Tool: "publish_workflow", Code: "review_required"},
		{Tool: "publish_workflow", Code: "HTTP_403"},
		{Tool: "archive_workflow", Code: "UNKNOWN_ERROR"},
	}
	for _, e := range transient {
		if !e.IsTransient() {
			t.Errorf("stage machine would terminally FAIL a retryable outage: %+v (C7)", e)
		}
	}
	for _, e := range terminalErr {
		if e.IsTransient() {
			t.Errorf("stage machine would auto-retry a terminal error (R2): %+v (C7)", e)
		}
	}
}
