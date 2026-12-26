package lifecycle

// evolver_promote_test.go — gate tests for master.md C8 (leaf 00T, T6).
// Pins: reflection proposal type "n8n_promote" maps to ProposalPromote with
// verifier action string "promote_workflow" (passing the verifier gate
// unaltered — no skill-existence verification applies to a promotion);
// the pre-existing "skill_create"/"skill_update" mappings are unchanged;
// CandidateContent for promote proposals is the Workflow SDK code carried
// in the reflection proposal's Change field (C8).
//
// NOTE on the unexported call: T6's Given/When/Then (00T leaf doc) names
// mapReflectionType as the behavior under test and its RED reason as
// "mapReflectionType returns ok=false", so this gate file calls it
// directly, exactly like the package's existing mapping test. The general
// gate rule ("no unexported internals") explicitly yields to what the
// leaf doc freezes.
//
// Original RED: before leaf 08, "n8n_promote" hit the default case and
// returned ok=false. (Leaf 08 landed concurrently with this file — if you
// read these tests GREEN at gate-validation time, that is the expected
// post-08 state, not a 00T bug.)

import (
	"testing"
)

func TestGatePromoteReflectionMapping(t *testing.T) {
	cases := []struct {
		name       string
		reflType   string
		wantAction EvolutionProposalAction
		wantVerify string
		wantOK     bool
	}{
		// C8 verbatim: case "n8n_promote": return ProposalPromote,
		// "promote_workflow", true.
		{"n8n_promote", "n8n_promote", ProposalPromote, "promote_workflow", true},
		// Regression: existing mappings unchanged (T6 explicitly).
		{"skill_create", "skill_create", ProposalCreate, "create_skill", true},
		{"skill_update", "skill_update", ProposalRefine, "improve_skill", true},
		// Non-skill types stay unmapped (skip-and-log path in
		// handleReflectionProposal).
		{"agent_prompt unmapped", "agent_prompt", "", "", false},
		{"project_instruction unmapped", "project_instruction", "", "", false},
		{"prompt_component unmapped", "prompt_component", "", "", false},
		{"empty unmapped", "", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			action, verify, ok := mapReflectionType(tc.reflType)
			if ok != tc.wantOK {
				t.Fatalf("mapReflectionType(%q) ok = %v, want %v", tc.reflType, ok, tc.wantOK)
			}
			if !tc.wantOK {
				return
			}
			if action != tc.wantAction {
				t.Errorf("mapReflectionType(%q) action = %q, want %q", tc.reflType, action, tc.wantAction)
			}
			if verify != tc.wantVerify {
				t.Errorf("mapReflectionType(%q) verifyAction = %q, want %q (verifier gate string, C8)",
					tc.reflType, verify, tc.wantVerify)
			}
		})
	}
}

// TestGateProposalPromoteWireValue pins the frozen action string itself —
// it is what lands in plan Meta (action: promote_workflow), what the CLI
// dispatches on (leaf 09), and what the verifier receives.
func TestGateProposalPromoteWireValue(t *testing.T) {
	if string(ProposalPromote) != "promote_workflow" {
		t.Errorf("ProposalPromote = %q, want %q (C8 frozen)", string(ProposalPromote), "promote_workflow")
	}
	// C8: the verifier action string equals the proposal action string —
	// "promote_workflow passes the verifier gate unaltered".
	_, verify, ok := mapReflectionType("n8n_promote")
	if !ok || verify != string(ProposalPromote) {
		t.Errorf("verify action = %q (ok=%v), must equal string(ProposalPromote)=%q unaltered",
			verify, ok, string(ProposalPromote))
	}
}
