//go:build e2e && harden_routing_pending

// TestUnrated_PolicyFlagged is the G-RTS F9 pin for finding K (leaf 11):
// config llm.unrated_policy = warn (default, today's outcome pinned) |
// floor | exclude changes how a model whose Quality block is entirely
// zero ("unrated") participates in selection. RED form: compile-RED on
// config.LLMConfig.UnratedPolicy + the llm-side policy enum the leaf ships.
package harden_routing

import (
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
)

func TestUnrated_PolicyFlagged(t *testing.T) {
	// Config seam (compile-RED until leaf 11): the three documented values.
	var cfg config.LLMConfig
	cfg.UnratedPolicy = "warn"
	if cfg.UnratedPolicy != "warn" {
		t.Fatalf("config.LLMConfig.UnratedPolicy did not round-trip")
	}

	// Behavior seam: leaf 11 exposes the policy as a typed enum + a
	// per-model classifier so the chain (posture -> quality -> admission
	// + unrated step) is testable without a live resolver. Table pins the
	// three outcomes for an unrated model on a quality-critical lane
	// (difficulty-derived floor > 0):
	//   warn    -> served (today's outcome, logged once)
	//   floor   -> cannot satisfy a non-zero floor (blocked on the lane)
	//   exclude -> dropped from candidates, last-resort serve if sole
	policyOf := map[string]llm.UnratedPolicy{
		"warn":    llm.UnratedPolicyWarn,
		"floor":   llm.UnratedPolicyFloor,
		"exclude": llm.UnratedPolicyExclude,
	}
	if len(policyOf) != 3 {
		t.Fatalf("unrated policy vocabulary incomplete")
	}

	unrated := llm.Quality{} // zero = unmeasured (quality.go:10 path)
	rated := llm.Quality{Code: 4}

	cases := []struct {
		name   string
		policy llm.UnratedPolicy
		// satisfies reports whether the policy lets an unrated model
		// through a difficulty-derived code floor of 2 (difficulty 3).
		ratedOK, unratedOK bool
	}{
		{"warn_serves", llm.UnratedPolicyWarn, true, true},
		{"floor_blocks_quality_lane", llm.UnratedPolicyFloor, true, false},
		{"exclude_drops", llm.UnratedPolicyExclude, true, false},
	}
	floor := llm.QualityFloorFor(3, "code")
	if floor != 2 {
		t.Fatalf("QualityFloorFor(3, code) = %d, want 2 (frozen C2 table drifted?)", floor)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := llm.UnratedPasses(tc.policy, rated, floor); got != tc.ratedOK {
				t.Errorf("UnratedPasses(%v, rated, floor=%d) = %v, want %v", tc.policy, floor, got, tc.ratedOK)
			}
			if got := llm.UnratedPasses(tc.policy, unrated, floor); got != tc.unratedOK {
				t.Errorf("UnratedPasses(%v, zero Quality, floor=%d) = %v, want %v", tc.policy, floor, got, tc.unratedOK)
			}
		})
	}
}
