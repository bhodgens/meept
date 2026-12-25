package lifecycle

// Leaf 08-proposal-type (contract C8): the promote_workflow evolver action,
// end-to-end EXCEPT the promotion actuator itself (leaf 07/09 own applying
// approved promote plans via internal/integrations/n8n/promotion). Tests
// here pin: the reflection-type mapping (T1), the proposer prompt addition
// (T2), the proposal-id name-recovery round-trip for the underscored action
// word (T3), plan provenance passthrough (T4), and the applyProposal guard
// that refuses to write a skill file for promote_workflow.
//
// NOTE: evolver_promote_test.go (00T gate leaf) may overlap on the mapping
// assertions; this file is the leaf-08 fine-grained suite and avoids
// redeclaring gate helpers.

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/skills"
	"log/slog"
)

// TestMapReflectionType_Promote pins C8: n8n_promote maps to ProposalPromote
// with verifier action "promote_workflow", and the existing mappings are
// unchanged (byte-identical tuples).
func TestMapReflectionType_Promote(t *testing.T) {
	cases := []struct {
		reflType   string
		wantAction EvolutionProposalAction
		wantVerify string
		wantOK     bool
	}{
		{"n8n_promote", ProposalPromote, "promote_workflow", true},
		{"skill_create", ProposalCreate, "create_skill", true},
		{"skill_update", ProposalRefine, "improve_skill", true},
		{"agent_prompt", "", "", false},
		{"project_instruction", "", "", false},
		{"prompt_component", "", "", false},
		{"", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.reflType, func(t *testing.T) {
			a, v, ok := mapReflectionType(tc.reflType)
			if a != tc.wantAction || v != tc.wantVerify || ok != tc.wantOK {
				t.Errorf("mapReflectionType(%q) = (%q, %q, %v), want (%q, %q, %v)",
					tc.reflType, a, v, ok, tc.wantAction, tc.wantVerify, tc.wantOK)
			}
		})
	}
	if string(ProposalPromote) != "promote_workflow" {
		t.Errorf("ProposalPromote = %q, want %q", string(ProposalPromote), "promote_workflow")
	}
}

// TestReflectionPrompt_N8nPromoteDocumented pins T2: the reflection-proposer
// prompts (bundled config/prompts/reflection/*.md) enumerate n8n_promote as
// an allowed type and carry the when/not-when guidance text.
func TestReflectionPrompt_N8nPromoteDocumented(t *testing.T) {
	_, currentFile, _, _ := runtime.Caller(0)
	promptsDir := filepath.Join(filepath.Dir(currentFile), "..", "..", "..", "config", "prompts", "reflection")

	for _, name := range []string{"turn.md", "session.md"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(promptsDir, name)) //nolint:gosec // repo fixture path
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			text := string(data)
			if !strings.Contains(text, "skill_create|skill_update|n8n_promote|agent_prompt|project_instruction|prompt_component") {
				t.Errorf("%s: type enum does not list n8n_promote:\n%s", name, text)
			}
			for _, needle := range []string{
				"deterministic",
				"schedule- or webhook-triggerable",
				"retry semantics",
				"persistent cursors",
				"does NOT need per-run judgment",
				"n8n Workflow SDK code",
			} {
				if !strings.Contains(text, needle) {
					t.Errorf("%s: n8n_promote guidance missing %q", name, needle)
				}
			}
		})
	}
}

// TestPromoteProposalIDRoundTrip pins T3 (the split-trap): proposal ids are
// evo-<action>-<sanitized-skill>-<seq>, and the action word "promote_workflow"
// contains an UNDERSCORE. The recovery split is on hyphens only, so the
// underscore must not corrupt skill-name recovery. Round-trip both a
// multi-hyphen skill name and the existing (non-underscored) actions as a
// back-compat regression.
func TestPromoteProposalIDRoundTrip(t *testing.T) {
	cases := []struct {
		name    string
		action  EvolutionProposalAction
		skill   string // raw skill name fed to sanitizeIDPart
		recover string // expected recovered (sanitized) name
	}{
		{"promote underscored action", ProposalPromote, "daily-digest-pusher", "daily-digest-pusher"},
		{"promote raw underscores in skill", ProposalPromote, "my_skill_name", "my-skill-name"},
		{"improve regression", ProposalRefine, "apply-refine-skill", "apply-refine-skill"},
		{"archive regression", ProposalArchive, "apply-archive-skill", "apply-archive-skill"},
		{"fill_gap underscore regression", ProposalFillGap, "gap-target", "gap-target"},
		{"empty skill", ProposalPromote, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := evolverProposalID(EvolutionProposal{Action: tc.action, SkillName: tc.skill})
			if !strings.HasPrefix(id, "evo-"+string(tc.action)+"-") {
				t.Fatalf("proposal id shape wrong: %q", id)
			}
			got := evolverSkillNameFromAction(id)
			if got != tc.recover {
				t.Errorf("evolverSkillNameFromAction(%q) = %q, want %q", id, got, tc.recover)
			}
		})
	}
}

// TestPromotePlanProvenancePassthrough pins T4: a promote_workflow proposal
// drained from reflection flows through processProposal into a real
// pending_approval plan whose file Meta carries origin=skill-evolver and
// action=promote_workflow, with the Workflow SDK code fence preserved as the
// candidate (evolverPlanCandidateContent must slice it unchanged).
func TestPromotePlanProvenancePassthrough(t *testing.T) {
	dir := t.TempDir()
	writer := NewWriter(dir, slog.Default())
	registry := skills.NewRegistry()
	usage := newStubUsageTracker()

	const codeFence = "```typescript\nexport default class extends Workflow { override async run(input: unknown) { return {} } }\n```"
	proposer := &stubReflectionProposer{proposals: []ReflectionProposal{{
		Type:          "n8n_promote",
		Target:        "daily-digest-pusher",
		Change:        codeFence,
		Justification: "daily digest, schedule — deterministic, no per-run judgment",
		Confidence:    0.9,
	}}}

	evolver, planMgr, store := newDedupeTestEvolver(t, usage, writer, registry)
	evolver.proposer = proposer

	report, err := evolver.RunCycle(context.Background())
	if err != nil {
		t.Fatalf("RunCycle: %v", err)
	}
	if report.Planned != 1 {
		t.Fatalf("expected Planned=1 for promote proposal, got %d (report: %+v)", report.Planned, report)
	}

	plans, err := store.ListPlansByState(context.Background(), plan.StatePendingApproval, 100)
	if err != nil {
		t.Fatalf("list plans: %v", err)
	}
	var found *plan.Plan
	for _, p := range plans {
		if strings.HasPrefix(p.Title, "Skill evolution: promote_workflow ") {
			found = p
			break
		}
	}
	if found == nil {
		t.Fatalf("no pending promote_workflow plan in %d plans", len(plans))
	}
	if !IsEvolverPlanFile(found.FilePath) {
		t.Fatalf("plan file %s not stamped evolver origin", found.FilePath)
	}
	if got := EvolverPlanActionFile(found.FilePath); got != "promote_workflow" {
		t.Errorf("plan action = %q, want promote_workflow", got)
	}
	if pid := EvolverPlanProposalIDFile(found.FilePath); !strings.HasPrefix(pid, "evo-promote_workflow-daily-digest-pusher-") {
		t.Errorf("proposal id = %q, want evo-promote_workflow-daily-digest-pusher-<seq>", pid)
	}
	// The candidate code fence must survive the plan-file round-trip intact.
	cand := evolverPlanCandidateContent(found.FilePath)
	if !strings.Contains(cand, "export default class extends Workflow") {
		t.Errorf("candidate SDK code lost; got %q", cand)
	}
	_ = planMgr
}

// TestApplyProposal_PromoteRefused pins the defense requirement: a
// promote_workflow proposal reaching the skill-writing path fails loudly
// with a clear "handled by the promotion actuator" error and writes NO skill
// file.
func TestApplyProposal_PromoteRefused(t *testing.T) {
	dir := t.TempDir()
	capture := &applyLogCapture{}
	evolver := newApplyTestEvolver(t, dir, capture)

	err := evolver.applyProposal(context.Background(), EvolutionProposal{
		Action:           ProposalPromote,
		SkillName:        "daily-digest-pusher",
		CandidateContent: "```typescript\nexport default class extends Workflow {}\n```",
	})
	if err == nil {
		t.Fatal("applyProposal(promote_workflow) = nil error, want refusal")
	}
	if !strings.Contains(err.Error(), "promotion actuator") || !strings.Contains(err.Error(), "promote_workflow") {
		t.Errorf("guard error should name the promotion actuator; got: %v", err)
	}
	// No skill file may have been written.
	if _, statErr := os.Stat(filepath.Join(dir, "daily-digest-pusher", "SKILL.md")); statErr == nil {
		t.Error("promote_workflow wrote a SKILL.md — the guard must prevent this")
	}
}

// TestApplyApprovedPlan_PromoteRefused pins the same guard through the
// approval actuator path: an approved promote plan errors with the
// actuator-naming message (result=err audit line) and stays unapplied.
func TestApplyApprovedPlan_PromoteRefused(t *testing.T) {
	dir := t.TempDir()
	capture := &applyLogCapture{}
	evolver := newApplyTestEvolver(t, dir, capture)

	planPath := writeApplyPlanFixture(t, dir, "Skill evolution: promote_workflow daily-digest-pusher", []string{
		"- origin: skill-evolver",
		"- proposal_id: evo-promote_workflow-daily-digest-pusher-000007",
		"- action: promote_workflow",
	}, "```typescript\nexport default class extends Workflow {}\n```")

	err := evolver.ApplyApprovedPlan(planPath)
	if err == nil {
		t.Fatal("ApplyApprovedPlan(promote_workflow) = nil error, want refusal")
	}
	if !strings.Contains(err.Error(), "promotion actuator") {
		t.Errorf("error should name the promotion actuator; got: %v", err)
	}
	// The applied marker must NOT have been written (plan stays actionable).
	if got := appliedEvolverPlanFromContent(readPromotePlanFixture(t, planPath)); got != "" {
		t.Errorf("refused plan carries applied marker %q; must stay unapplied", got)
	}
	assertAuditLine(t, capture, planPath, "promote_workflow", "evo-promote_workflow-daily-digest-pusher-000007", "err")
}

// readPromotePlanFixture reads a plan fixture (leaf-08 test helper; named
// distinctly to avoid collisions with the 00T gate test file).
func readPromotePlanFixture(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // test fixture path
	if err != nil {
		t.Fatalf("read plan: %v", err)
	}
	return string(data)
}
