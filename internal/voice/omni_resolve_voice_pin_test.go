package voice

// omni_resolve_voice_pin_test.go — bughunt 2026-12-11 (call-out): the
// schema documents employee_leg.omni_voice as a row selector ("row >
// global, the tts_voice chain", internal/config/schema.go:7488), but
// ResolveOmni read cfg.OmniVoice ONLY — a row-configured enrolled clone
// id never reached the keys line, the child's SessionConfig.VoiceID
// stayed empty, and the adapter fell back to its vendor default
// (qwenDefaultVoice "Tina", internal/voicechild/providers/qwen.go:444).
// Untagged on purpose: the omni_director_pending gate file carries a
// build tag no make target compiles — a pin there cannot fail anything.

import (
	"testing"

	"github.com/bhodgens/meept/internal/config"
)

func TestOmniVoiceRowOverridesGlobal(t *testing.T) {
	cfg := config.VoiceConfig{
		OmniProvider: "qwen",
		OmniVoice:    "Tina",
		EmployeeLeg: []config.EmployeeLegConfig{
			{Employee: "call-out", OmniVoice: "qwen-omni-vc-caimlas-voice-20261211135444588-0f46"},
		},
	}
	got := ResolveOmni(cfg, "call-out")
	if got.Voice != "qwen-omni-vc-caimlas-voice-20261211135444588-0f46" {
		t.Fatalf("ResolveOmni Voice = %q, want the row clone id (row > global)", got.Voice)
	}
	// Employees with no row voice keep resolving the global.
	if g := ResolveOmni(cfg, "nobody"); g.Voice != "Tina" {
		t.Fatalf("ResolveOmni Voice (no row) = %q, want global Tina", g.Voice)
	}
	// Neither row nor global ⇒ empty (the adapter's vendor default stays
	// the child-side contract, not a daemon-invented value).
	empty := config.VoiceConfig{EmployeeLeg: []config.EmployeeLegConfig{{Employee: "x"}}}
	if e := ResolveOmni(empty, "x"); e.Voice != "" {
		t.Fatalf("ResolveOmni Voice (all empty) = %q, want \"\"", e.Voice)
	}
}
