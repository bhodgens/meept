package voice

// omni_resolve_sysinstr_pin_test.go — bughunt 2026-12-11 cluster F4:
// (M20) ResolveOmni threads omni_system_instruction with row > global
// precedence (the omni_voice chain shape; the keys lane stamps
// kw.OmniSystemInstruction from this resolution — the daemon-half stamp
// pin lives in internal/daemon/voice_keys_omni_wire_pin_test.go).
// (L23) Provider/Model resolve through the SAME row-first chain as
// OmniModelRef so a future reader can never get global-over-row from
// OmniProfile. Untagged (ordinary test) per the wave-1 rule.

import (
	"testing"

	"github.com/bhodgens/meept/internal/config"
)

func TestResolveOmniSystemInstructionRowPrecedencePin(t *testing.T) {
	cfg := config.VoiceConfig{
		OmniSystemInstruction: "global instruction",
		EmployeeLeg: []config.EmployeeLegConfig{
			{Employee: "sec", OmniSystemInstruction: "row instruction"},
			{Employee: "bare"},
		},
	}
	if got := ResolveOmni(cfg, "sec").SystemInstruction; got != "row instruction" {
		t.Fatalf("ResolveOmni SystemInstruction = %q, want the row value (row > global)", got)
	}
	if got := ResolveOmni(cfg, "nobody").SystemInstruction; got != "global instruction" {
		t.Fatalf("ResolveOmni SystemInstruction (no row) = %q, want global", got)
	}
	// Bare row (empty override) inherits the global, exactly like omni_voice.
	if got := ResolveOmni(cfg, "bare").SystemInstruction; got != "global instruction" {
		t.Fatalf("ResolveOmni SystemInstruction (bare row) = %q, want global inherit", got)
	}
	var empty config.VoiceConfig
	if got := ResolveOmni(empty, "x").SystemInstruction; got != "" {
		t.Fatalf("ResolveOmni SystemInstruction (all empty) = %q, want \"\"", got)
	}
}

func TestResolveOmniProviderModelRowPrecedencePin(t *testing.T) {
	// L23: the dead global-only Provider/Model fields now resolve
	// row-first, matching OmniModelRef's chain for the same config.
	cfg := config.VoiceConfig{
		OmniProvider: "google",
		OmniModel:    "global-model",
		EmployeeLeg: []config.EmployeeLegConfig{
			{Employee: "sec", OmniProvider: "dashscope", OmniModel: "row-model"},
			{Employee: "bare"},
		},
	}
	p := ResolveOmni(cfg, "sec")
	if p.Provider != "dashscope" || p.Model != "row-model" {
		t.Fatalf("ResolveOmni row Provider/Model = %q/%q, want dashscope/row-model (row > global)", p.Provider, p.Model)
	}
	g := ResolveOmni(cfg, "nobody")
	if g.Provider != "google" || g.Model != "global-model" {
		t.Fatalf("ResolveOmni global Provider/Model = %q/%q, want google/global-model", g.Provider, g.Model)
	}
	b := ResolveOmni(cfg, "bare")
	if b.Provider != "google" || b.Model != "global-model" {
		t.Fatalf("ResolveOmni bare-row Provider/Model = %q/%q, want global inherit", b.Provider, b.Model)
	}
	// The Provider/Model fields must agree with the OmniModelRef lane's
	// row-first selection for the same config (same chain, no drift).
	if ref := OmniModelRef(cfg, "sec"); ref != "dashscope/row-model" {
		t.Fatalf("OmniModelRef = %q, want dashscope/row-model", ref)
	}
}
