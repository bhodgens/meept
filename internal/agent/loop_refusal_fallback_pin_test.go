package agent

import (
	"testing"
)

// TestLoopRefusalFallbackRef_GlobalSlotPrecedence pins the precedence rule
// the registry feed relies on: spec.RefusalModel outranks the global slot,
// and the global slot fills an empty spec field. The same test doubles as
// the daemon-wiring observable: registry-built loops get the global slot
// via WithGlobalRefusalModel (createLoop) and the daemon template via
// SetGlobalRefusalModel — both end in l.globalRefusalModel, so this
// precedence table covers both wiring lanes.
func TestLoopRefusalFallbackRef_GlobalSlotPrecedence(t *testing.T) {
	t.Run("global_slot_used_when_spec_empty", func(t *testing.T) {
		l := &AgentLoop{globalRefusalModel: "prov/global-fallback"}
		if got := l.refusalFallbackRef(); got != "prov/global-fallback" {
			t.Fatalf("refusalFallbackRef = %q, want the global slot %q", got, "prov/global-fallback")
		}
	})
	t.Run("spec_outranks_global", func(t *testing.T) {
		l := &AgentLoop{globalRefusalModel: "prov/global-fallback", spec: &AgentSpec{RefusalModel: "prov/spec-fallback"}}
		if got := l.refusalFallbackRef(); got != "prov/spec-fallback" {
			t.Fatalf("refusalFallbackRef = %q, want the spec ref %q (frozen precedence)", got, "prov/spec-fallback")
		}
	})
	t.Run("both_empty_feature_off", func(t *testing.T) {
		l := &AgentLoop{}
		if got := l.refusalFallbackRef(); got != "" {
			t.Fatalf("refusalFallbackRef = %q, want \"\" (feature off; no synthesized ref)", got)
		}
	})
}

// TestWithGlobalRefusalModel_EmptyNoOp pins the option's non-empty-only
// guard: an empty slot (flag-off wiring) never clobbers a value an earlier
// wiring step set.
func TestWithGlobalRefusalModel_EmptyNoOp(t *testing.T) {
	l := &AgentLoop{globalRefusalModel: "prov/already-set"}
	WithGlobalRefusalModel("")(l)
	if l.globalRefusalModel != "prov/already-set" {
		t.Fatalf("globalRefusalModel = %q after an empty WithGlobalRefusalModel, want %q (empty must be a no-op)", l.globalRefusalModel, "prov/already-set")
	}
}
