package daemon

// n8n_bridge_test.go — leaf 09 dispatch-choice tests for the approval
// bridge (full approve->publish e2e-flavored coverage belongs to the
// 03-live-acceptance leaf; here: WHICH actuator the bridge chooses, and
// the nil-deps refusal UX per job 2/3).

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestBridgeDispatch_PromotePlanUnconfiguredRefusal: approving a
// promote_workflow plan on a daemon WITHOUT the n8n subsystem (all
// N8n* fields nil — the shipped enabled=false default) must route to the
// promotion branch, NOT the skill actuator: the durable C4 markers
// (promo-stage=failed, promo-error=publish — these survive the plan
// store's Meta round trip) must land on the plan, and the skill
// actuator's `- applied:` marker must never appear. The reason section
// itself is covered deterministically by the direct-call test below (the
// async bridge races the manager's synthesis-time re-render, which
// rewrites sections; see leaf report).
func TestBridgeDispatch_PromotePlanUnconfiguredRefusal(t *testing.T) {
	fixtureHome := t.TempDir()
	t.Setenv("HOME", fixtureHome)
	t.Setenv("USERPROFILE", fixtureHome)

	c, mgr := buildApprovalWiringComponents(t, fixtureHome)
	// Deliberately leave N8nClient/N8nRegistry/N8nPlanSource nil.
	if _, err := c.wireEvolverApprovalBridge(); err != nil {
		t.Fatalf("wireEvolverApprovalBridge: %v", err)
	}

	created := createSubmittedEvolverPlan(t, mgr,
		"evo-promote_workflow-nightly-report-000007", "promote_workflow")
	if err := mgr.ApprovePlan(context.Background(), created.ID, "sess-1", "reviewer"); err != nil {
		t.Fatalf("ApprovePlan: %v", err)
	}

	if err := waitForCondition(10*time.Second, func() bool {
		data, err := os.ReadFile(created.FilePath) //nolint:gosec // fixture path
		return err == nil && strings.Contains(string(data), "- promo-stage: failed")
	}); err != nil {
		if data, readErr := os.ReadFile(created.FilePath); readErr == nil {
			t.Logf("plan file at timeout:\n%s", data)
		}
		t.Fatalf("promo-stage=failed marker never landed (promotion branch did not run): %v", err)
	}

	// Give a (wrongly-wired) skill branch time to misfire, then assert it
	// never wrote its marker and never archived the skill.
	time.Sleep(150 * time.Millisecond)
	data, err := os.ReadFile(created.FilePath) //nolint:gosec // fixture path
	if err != nil {
		t.Fatalf("read plan: %v", err)
	}
	s := string(data)
	if !strings.Contains(s, "- promo-error: publish") {
		t.Errorf("promo-error=publish marker missing:\n%s", s)
	}
	if strings.Contains(s, "\n- applied: ") {
		t.Errorf("promote plan must never reach the skill actuator (applied marker present):\n%s", s)
	}
	if _, err := os.Stat(filepath.Join(fixtureHome, ".claude", "skills", "approval-wired-skill")); err != nil {
		t.Errorf("skill path must be untouched by the promotion branch (skill vanished: %v)", err)
	}
}

// TestBridgePromotion_UnconfiguredStampsReasonSection is the R2
// visibility proof for the nil-deps refusal, called DIRECTLY so no
// manager re-render races the section write: the `## Promotion failed`
// section must name the exact remedy (enable [n8n] or abandon).
func TestBridgePromotion_UnconfiguredStampsReasonSection(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "evo-promote_workflow-direct-000001.md")
	content := "# Plan: promote direct\n\n## Meta\n\n- origin: skill-evolver\n- proposal_id: evo-promote_workflow-direct-000001\n- action: promote_workflow\n- status: pending_approval\n\n## Summary\n\nPromote the nightly report skill.\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write plan: %v", err)
	}

	c := &Components{Logger: slog.New(slog.DiscardHandler)}
	c.markPromotionUnconfigured(path)

	data, err := os.ReadFile(path) //nolint:gosec // fixture path
	if err != nil {
		t.Fatalf("read plan: %v", err)
	}
	s := string(data)
	if !strings.Contains(s, "- promo-stage: failed") || !strings.Contains(s, "- promo-error: publish") {
		t.Errorf("C4 terminal markers missing:\n%s", s)
	}
	if !strings.Contains(s, "## Promotion failed") || !strings.Contains(s, "n8n not configured") {
		t.Errorf("promotion-failed section with visible reason missing:\n%s", s)
	}
	// Surgical rewrite must preserve the provenance keys (census guard).
	if !strings.Contains(s, "- action: promote_workflow") {
		t.Errorf("provenance Meta stripped by the surgical writer:\n%s", s)
	}
}

// TestBridgeDispatch_SkillActionStillUsesSkillActuator is the skill-path
// regression at the dispatch point: an evolver plan whose action is
// "archive" (a non-promote action) still routes to ApplyApprovedPlan —
// proven by the applied-marker landing — and never receives promo-*
// markers. (The full apply side effects are covered by
// TestApprovalWiring_EvolverPlanApprovalTriggersActuator.)
func TestBridgeDispatch_SkillActionStillUsesSkillActuator(t *testing.T) {
	fixtureHome := t.TempDir()
	t.Setenv("HOME", fixtureHome)
	t.Setenv("USERPROFILE", fixtureHome)

	c, mgr := buildApprovalWiringComponents(t, fixtureHome)
	if _, err := c.wireEvolverApprovalBridge(); err != nil {
		t.Fatalf("wireEvolverApprovalBridge: %v", err)
	}

	created := createSubmittedEvolverPlan(t, mgr,
		"evo-archive-approval-wired-skill-000011", "archive")
	if err := mgr.ApprovePlan(context.Background(), created.ID, "sess-1", "reviewer"); err != nil {
		t.Fatalf("ApprovePlan: %v", err)
	}

	if err := waitForCondition(10*time.Second, func() bool {
		data, err := os.ReadFile(created.FilePath) //nolint:gosec // fixture path
		return err == nil && strings.Contains(string(data), "\n- applied: ")
	}); err != nil {
		t.Fatalf("skill actuator applied marker never landed: %v", err)
	}
	data, err := os.ReadFile(created.FilePath) //nolint:gosec // fixture path
	if err != nil {
		t.Fatalf("read plan: %v", err)
	}
	if strings.Contains(string(data), "promo-") {
		t.Errorf("skill-path plan must never carry promo-* markers:\n%s", data)
	}
}
