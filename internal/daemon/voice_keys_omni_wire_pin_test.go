package daemon

// voice_keys_omni_wire_pin_test.go — bughunt 2026-12-11 cluster F4
// daemon-half pins (untagged ordinary tests; wave-1 rule — the full
// gate-tagged repair lands in wave 2):
//   - H19: omniAdapterVendor maps the bundled models.json5 row ids
//     (google -> gemini, dashscope -> qwen) to the child's adapter
//     registry keys; overlay rows already named gemini/qwen pass
//     through, unknown ids pass through (the child WARN-fallback owns
//     that desync).
//   - H19b: a model ref that resolves to no registry row logs one INFO
//     omni_leg_unresolved_model_ref naming the ref (silent no-arm was
//     the old shape).
//   - M20: kw.OmniSystemInstruction is stamped from the ResolveOmni
//     row > global chain ONLY on an admitted leg.
//   - M22: the retention resolve passes the call's REAL registry leg
//     (not a hardcoded phone) into voice.ResolveAudioRetention.

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/voice"
)

func TestOmniAdapterVendorMapPin(t *testing.T) {
	cases := []struct{ row, want string }{
		{"google", "gemini"},       // bundled Gemini Live row (H19)
		{"dashscope", "qwen"},      // bundled DashScope realtime row (H19)
		{"gemini", "gemini"},       // overlay row already an adapter key
		{"qwen", "qwen"},           // e2e overlay shape
		{"somecloud", "somecloud"}, // unknown: passthrough, child WARN-falls-back
		{"", ""},
	}
	for _, tc := range cases {
		if got := omniAdapterVendor(tc.row); got != tc.want {
			t.Errorf("omniAdapterVendor(%q) = %q, want %q", tc.row, got, tc.want)
		}
	}
}

// newOmniWirePinWiring builds a hand-wired VoiceWiring whose omni seams
// (model ref / provider registry) are the fixture's, with a captured
// logger, for calling resolveOmniLeg directly (the keys-emit fixture in
// voice_keys_omni_posture_fixture_test.go is the socket-level shape;
// this pin needs only the resolver + wire struct).
func newOmniWirePinWiring(t *testing.T, ref string, cfg *llm.ProvidersConfig, vcfg config.VoiceConfig, buf *bytes.Buffer) *VoiceWiring {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	w := &VoiceWiring{logger: logger, cfg: vcfg}
	w.omniModelRef = func(ccid, employeeID string) string { return ref }
	w.omniProvidersConfig = func() *llm.ProvidersConfig { return cfg }
	return w
}

func omniPinProviders(posture llm.Posture) *llm.ProvidersConfig {
	return &llm.ProvidersConfig{
		Providers: map[string]llm.ProviderConfig{
			"google": {
				API: "openai",
				Options: llm.ProviderOptionsConfig{
					BaseURL: "https://generativelanguage.googleapis.com",
				},
				Models: map[string]llm.ModelDef{
					"gemini-live-pin": {Name: "gemini-live-pin", DataPosture: posture},
				},
			},
		},
	}
}

func TestOmniResolveLegUnresolvedRefLogsInfoPin(t *testing.T) {
	var buf bytes.Buffer
	w := newOmniWirePinWiring(t, "ghost/nope", omniPinProviders(llm.PosturePrivate), config.VoiceConfig{}, &buf)
	var kw keysWire
	w.resolveOmniLeg("cc-pin", "emp", voice.LegPhone, "hello", &kw)
	if kw.OmniVendor != "" {
		t.Fatalf("omni_vendor = %q on an unresolvable ref, want \"\" (fail-soft cascade)", kw.OmniVendor)
	}
	logged := buf.String()
	if !strings.Contains(logged, "omni_leg_unresolved_model_ref") {
		t.Fatalf("no INFO omni_leg_unresolved_model_ref logged (H19b: silent no-arm was the bug):\n%s", logged)
	}
	if !strings.Contains(logged, "ghost/nope") {
		t.Fatalf("INFO does not name the unresolved ref (config material, not secret):\n%s", logged)
	}
}

func TestOmniResolveLegSystemInstructionStampedPin(t *testing.T) {
	// M20: row > global through ResolveOmni, stamped ONLY on admitted legs.
	vcfg := config.VoiceConfig{
		OmniSystemInstruction: "global instruction",
		EmployeeLeg: []config.EmployeeLegConfig{
			{Employee: "sec", OmniSystemInstruction: "row instruction"},
		},
	}
	t.Run("admitted row override", func(t *testing.T) {
		var buf bytes.Buffer
		w := newOmniWirePinWiring(t, "google/gemini-live-pin", omniPinProviders(llm.PosturePrivate), vcfg, &buf)
		w.omniSensitiveScanner = omniPostureScanner{}
		var kw keysWire
		w.resolveOmniLeg("cc-pin", "sec", voice.LegPhone, "what time is it", &kw)
		if kw.OmniVendor != "gemini" {
			t.Fatalf("omni_vendor = %q, want gemini (H19: google row maps to the adapter key)", kw.OmniVendor)
		}
		if kw.OmniSystemInstruction != "row instruction" {
			t.Fatalf("omni_system_instruction = %q, want the row value (row > global)", kw.OmniSystemInstruction)
		}
	})
	t.Run("admitted global inherit", func(t *testing.T) {
		var buf bytes.Buffer
		w := newOmniWirePinWiring(t, "google/gemini-live-pin", omniPinProviders(llm.PosturePrivate), vcfg, &buf)
		var kw keysWire
		w.resolveOmniLeg("cc-pin", "nobody", voice.LegPhone, "what time is it", &kw)
		if kw.OmniSystemInstruction != "global instruction" {
			t.Fatalf("omni_system_instruction = %q, want global inherit", kw.OmniSystemInstruction)
		}
	})
	t.Run("posture-skipped leg emits zero", func(t *testing.T) {
		var buf bytes.Buffer
		w := newOmniWirePinWiring(t, "google/gemini-live-pin", omniPinProviders(llm.PosturePublicOnly), vcfg, &buf)
		w.omniSensitiveScanner = omniPostureScanner{}
		var kw keysWire
		// Sensitive turn + non-cleared posture => skipped (R4).
		w.resolveOmniLeg("cc-pin", "sec", voice.LegPhone, "my SECRET_MARKER key", &kw)
		if kw.OmniSystemInstruction != "" {
			t.Fatalf("omni_system_instruction = %q on a posture-skipped leg, want \"\" (keys ride admitted legs only)", kw.OmniSystemInstruction)
		}
		if kw.OmniVendor != "" {
			t.Fatalf("omni_vendor = %q on a posture-skipped leg, want \"\"", kw.OmniVendor)
		}
	})
}

func TestOmniResolveLegRetentionUsesRealLegPin(t *testing.T) {
	// M22: the retention resolve threads the call's registry leg, not a
	// hardcoded phone: local reads voice.local.record_audio, hosted legs
	// read voice.hosted.record_audio.
	vcfg := config.VoiceConfig{
		Local:  config.LocalConfig{RecordAudio: true},
		Hosted: config.VoiceHostedConfig{RecordAudio: false},
	}
	for _, tc := range []struct {
		leg  string
		want bool
	}{
		{voice.LegLocal, true},
		{voice.LegPhone, false},
		{voice.LegSignal, false},
	} {
		var buf bytes.Buffer
		w := newOmniWirePinWiring(t, "google/gemini-live-pin", omniPinProviders(llm.PosturePrivate), vcfg, &buf)
		var kw keysWire
		w.resolveOmniLeg("cc-pin", "emp", tc.leg, "what time is it", &kw)
		if kw.OmniVendor == "" {
			t.Fatalf("leg %q: omni leg not admitted — pin vacuous", tc.leg)
		}
		if kw.OmniRecordAudio != tc.want {
			t.Errorf("leg %q: omni_record_audio = %v, want %v (real leg selects the retention block, M22)", tc.leg, kw.OmniRecordAudio, tc.want)
		}
	}
}
