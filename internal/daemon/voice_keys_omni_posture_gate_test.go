package daemon

// Gate test T4 (leaf 01/00T; master.md R4/C-O2 + leaf 01/02 behavior):
// posture admission of the omni selectors on the daemon's keys-line emit
// path. TESTS ONLY — the keysWire omni_* fields are added by a later
// leaf; per the leaf brief's Notes this file is an ORDINARY test
// expecting those fields, so it compile-fails RED until they land.
// Never edit these expectations to make an implementation pass; the
// implementation must match the gate.
//
// Posture semantics REUSE internal/llm/posture.go (never a second
// posture notion — review checklist):
//   - llm.Posture.AllowsSensitive() (posture.go:147) is the exact
//     predicate — true ONLY for PosturePrivate (no-training, cleared).
//   - llm.ParsePosture (posture.go:47): absent/unknown data_posture maps
//     to PosturePrivate — "no data_posture key anywhere routes
//     all-Private", the backward-compatible default. The unannotated
//     omni model case (leaf 01/02 T3) therefore pins ADMITTED on a
//     sensitive turn: the legacy posture.go default governs.
//   - postureFilter (posture.go:112-156): a sensitive turn never reaches
//     a non-cleared model; a NON-sensitive turn allows every posture.
// A5: the per-call keys emit IS the leg-selection gate point — posture
// is evaluated here ONCE, never per spoken turn.
//
// The omni model resolves through the SAME provider-registry lookup the
// text lane uses (llm.ProvidersConfig "google"-provider row with
// data_posture, ResolveModelRef) — no new config section (R4).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/secrets"
)

// omniPostureScanner flags any turn containing the marker; it mirrors
// the existing posture double (internal/llm/sticky_posture_pin_test.go
// stickyScanner): rule NAMES only, never matched text.
type omniPostureScanner struct{}

func (omniPostureScanner) Scan(text string) []string {
	if strings.Contains(text, "SECRET_MARKER") {
		return []string{"aws_key"}
	}
	return nil
}

// omniPostureModelRef is the models.json5 model ref the fixtures point
// the omni leg at (provider row "google", the master.md precedent).
const omniPostureModelRef = "google/gemini-live-omni-gate"

// TestPostureAllowsSensitivePredicateUnchanged pins the REUSED predicate:
// AllowsSensitive is true ONLY for PosturePrivate, and ParsePosture
// absent/unknown collapses to PosturePrivate (posture.go:47 default —
// what an unannotated models.json5 omni row parses to). If THIS pin
// breaks, internal/llm/posture.go changed under us and every omni
// admission case below changes meaning with it.
func TestPostureAllowsSensitivePredicateUnchanged(t *testing.T) {
	if !llm.PosturePrivate.AllowsSensitive() {
		t.Error("PosturePrivate.AllowsSensitive() = false, want true (the only cleared posture)")
	}
	if llm.PosturePublicOnly.AllowsSensitive() {
		t.Error("PosturePublicOnly.AllowsSensitive() = true, want false (provider may train)")
	}
	if llm.PostureNonSensitive.AllowsSensitive() {
		t.Error("PostureNonSensitive.AllowsSensitive() = true, want false (posture unclear = barred)")
	}
	if got := llm.ParsePosture(""); got != llm.PosturePrivate {
		t.Errorf("ParsePosture(\"\") = %v, want PosturePrivate (legacy all-Private default, posture.go:47)", got)
	}
	if got := llm.ParsePosture("nonsense-posture"); got != llm.PosturePrivate {
		t.Errorf("ParsePosture(nonsense) = %v, want PosturePrivate", got)
	}
}

// resolveOmniPostureModelForTest resolves the fixture omni model through
// the SAME provider-registry lookup the text lane uses — the exact
// resolution shape the emit-side admission must consult (leaf 01/02 T2:
// "the SAME provider-registry lookup the text lane uses").
func resolveOmniPostureModelForTest(t *testing.T, posture llm.Posture) *llm.ModelConfig {
	t.Helper()
	cfg := &llm.ProvidersConfig{
		Providers: map[string]llm.ProviderConfig{
			"google": {
				API: "openai",
				Options: llm.ProviderOptionsConfig{
					BaseURL: "https://generativelanguage.googleapis.com",
					APIKey:  "${OMNI_GATE_TEST_KEY}",
					NoAuth:  false,
				},
				Models: map[string]llm.ModelDef{
					"gemini-live-omni-gate": {
						Name:         "gemini-live-omni-gate",
						DataPosture:  posture,
						Capabilities: []string{"realtime", "audio"},
					},
				},
			},
		},
	}
	mc := llm.ResolveModelRef(omniPostureModelRef, cfg)
	if mc == nil {
		t.Fatalf("ResolveModelRef(%s) = nil through the text-lane registry lookup", omniPostureModelRef)
	}
	if mc.DataPosture != posture {
		t.Fatalf("resolved DataPosture = %v, want %v (ParsePosture resolution through modelConfigFrom)", mc.DataPosture, posture)
	}
	return mc
}

// assertOmniFieldsZero checks that EVERY omni_* keysWire field is at its
// zero value — the R4 compliance outcome: a sensitive turn + non-cleared
// hosted model must leave the whole omni leg unselected, so the child
// runs the cascade leg (byte-identical legacy behavior when the omni
// selectors are absent, C-O2).
func assertOmniFieldsZero(t *testing.T, kw keysWire) {
	t.Helper()
	if kw.OmniKey != "" {
		t.Errorf("keysWire omni_key = %q, want \"\" (posture-skipped omni leg must emit NO key material)", kw.OmniKey)
	}
	if kw.OmniVendor != "" {
		t.Errorf("keysWire omni_vendor = %q, want \"\" (empty vendor = cascade leg per C-O2)", kw.OmniVendor)
	}
	if kw.OmniModel != "" {
		t.Errorf("keysWire omni_model = %q, want \"\"", kw.OmniModel)
	}
	if kw.OmniBaseURL != "" {
		t.Errorf("keysWire omni_base_url = %q, want \"\"", kw.OmniBaseURL)
	}
	if kw.OmniVoice != "" {
		t.Errorf("keysWire omni_voice = %q, want \"\"", kw.OmniVoice)
	}
	if kw.OmniInjectMode != "" {
		t.Errorf("keysWire omni_inject_mode = %q, want \"\"", kw.OmniInjectMode)
	}
	if kw.OmniSystemInstruction != "" {
		t.Errorf("keysWire omni_system_instruction = %q, want \"\"", kw.OmniSystemInstruction)
	}
	if kw.OmniRecordAudio {
		t.Error("keysWire omni_record_audio = true, want false (A6/A8: retention flag rides the C-O2 omni field set; posture-skipped leg emits zero)")
	}
}

// assertCascadeSelectorsIntact pins the negative side of R4: skipping the
// omni leg must not touch the cascade leg's selectors — the sensitive
// turn still flows over the existing STT→loop→TTS path.
func assertCascadeSelectorsIntact(t *testing.T, kw keysWire) {
	t.Helper()
	if kw.STTVendor == "" {
		t.Error("cascade selector stt_vendor = \"\" on a posture-skipped omni line (cascade fallback must stay selected)")
	}
	if kw.TTSVendor == "" {
		t.Error("cascade selector tts_vendor = \"\" on a posture-skipped omni line (cascade fallback must stay selected)")
	}
	if kw.CallID == "" || kw.Event != keysEvent {
		t.Errorf("keys line identity broken on the posture-gated emit: call_id=%q event=%q", kw.CallID, kw.Event)
	}
}

// newOmniPostureFixture assembles the posture case: a wiring whose
// config selects the omni leg, whose omni model resolves through the
// text-lane registry lookup at the given posture, and whose sensitive
// turn rides the reused scanner double. It emits the keys line through
// the REAL C1 socket and returns the decoded wire.
func newOmniPostureFixture(t *testing.T, posture llm.Posture, turnText string) keysWire {
	t.Helper()
	cfg := omniPostureProvidersConfigForTest(t, posture)
	resolveOmniPostureModelForTest(t, posture) // pin: the registry lookup works before the emit path consults it

	f := newKeysEmitFixture(t)
	// Orchestrator delta (2026-11-29, leaf 01/02 review): the emit path's
	// omni MODEL config source is 04/02's deliverable, so the fixture arms
	// the injectable seams (VoiceWiring.omniModelRef / omniProvidersConfig
	// / omniSensitiveScanner) to exercise the full admission path — the
	// gate consults the SAME seams the production path will use, never a
	// test-only bypass.
	modelRef := omniPostureModelRef
	f.w.omniModelRef = func(ccid, employeeID string) string { return modelRef }
	f.w.omniProvidersConfig = func() *llm.ProvidersConfig { return cfg }
	f.w.omniSensitiveScanner = omniPostureScanner{}
	// omni_key rides the admitted leg through the broker (voiceSecret);
	// arm a file-secret broker under the <provider>_api_key convention
	// resolveOmniLeg consults (google row ⇒ google_api_key) plus the
	// telnyx entry the wiring's own keys path expects.
	if f.w.broker == nil {
		googleKeyFile := filepath.Join(t.TempDir(), "google-api-key")
		telnyxKeyFile := filepath.Join(t.TempDir(), "telnyx-token")
		if err := os.WriteFile(googleKeyFile, []byte("test-omni-key"), 0o600); err != nil {
			t.Fatalf("write google key file: %v", err)
		}
		if err := os.WriteFile(telnyxKeyFile, []byte("test-token"), 0o600); err != nil {
			t.Fatalf("write telnyx key file: %v", err)
		}
		broker, err := secrets.NewBroker(secrets.Config{
			"google_api_key": {Kind: "file", Name: googleKeyFile},
			"telnyx_api_key": {Kind: "file", Name: telnyxKeyFile},
		}, testLogger(t))
		if err != nil {
			t.Fatalf("NewBroker: %v", err)
		}
		f.w.broker = broker
	}
	const ccid = "cc-omni-posture"
	// The sensitive-turn signal is the SAME one the text lane's
	// postureFilter consults (llm postureSensitive: scanner rule names
	// over the turn text). The marker in turnText drives it; the emit
	// path must consult that signal, never a test-only bypass.
	_ = omniPostureScanner{}

	acquireFor(f.w, ccid)
	f.w.routeFrame(frameForOmniPosture(ccid, turnText))
	return readOmniKeysWire(t, f.lines)
}

// TestVoiceKeysOmniPostureSensitiveNonClearedZeroed: sensitive turn +
// public_only omni model ⇒ ALL omni_* fields zero AND the cascade
// selectors intact (leaf 01/02 T2 Given/When/Then: "omni_vendor empty,
// stt/tts selectors intact").
func TestVoiceKeysOmniPostureSensitiveNonClearedZeroed(t *testing.T) {
	kw := newOmniPostureFixture(t, llm.PosturePublicOnly, "what is my SECRET_MARKER api credential")
	assertOmniFieldsZero(t, kw)
	assertCascadeSelectorsIntact(t, kw)
}

// TestVoiceKeysOmniPostureSensitiveClearedPopulated: sensitive turn +
// PosturePrivate (cleared) omni model ⇒ omni fields POPULATED — the
// hosted leg is admitted at leg selection (A5; this emit IS that
// selection point).
func TestVoiceKeysOmniPostureSensitiveClearedPopulated(t *testing.T) {
	kw := newOmniPostureFixture(t, llm.PosturePrivate, "what is my SECRET_MARKER api credential")
	if kw.OmniVendor == "" {
		t.Fatal("keysWire omni_vendor = \"\" with a cleared (private) omni model on a sensitive turn — the hosted leg must be admitted at leg selection")
	}
	if kw.OmniModel == "" {
		t.Error("keysWire omni_model = \"\" with a cleared omni model")
	}
	if kw.OmniKey == "" {
		t.Error("keysWire omni_key = \"\" with a cleared omni model (key material rides the admitted leg)")
	}
	assertCascadeSelectorsIntact(t, kw)
}

// TestVoiceKeysOmniPostureSensitiveUnannotatedAdmitted (leaf 01/02 T3,
// legacy default): an omni model with NO data_posture annotation behaves
// per posture.go:47 — unannotated parses to PosturePrivate — so the
// sensitive turn is ADMITTED. The legacy default governs; a second,
// stricter default must not be invented.
func TestVoiceKeysOmniPostureSensitiveUnannotatedAdmitted(t *testing.T) {
	kw := newOmniPostureFixture(t, llm.ParsePosture(""), "what is my SECRET_MARKER api credential")
	if kw.OmniVendor == "" {
		t.Fatal("keysWire omni_vendor = \"\" for an UNANNOTATED omni model — posture.go:47 maps absent to Private (allowed); a second default was invented")
	}
	assertCascadeSelectorsIntact(t, kw)
}

// TestVoiceKeysOmniPostureNonSensitivePopulated: a NON-sensitive turn
// admits the hosted leg for EVERY posture (postureFilter :114:
// "non-sensitive turn -> ALLOW for every posture") — public_only must
// not swallow ordinary turns.
func TestVoiceKeysOmniPostureNonSensitivePopulated(t *testing.T) {
	kw := newOmniPostureFixture(t, llm.PosturePublicOnly, "what time is the meeting")
	if kw.OmniVendor == "" {
		t.Fatal("keysWire omni_vendor = \"\" for a NON-sensitive turn on a public_only model — posture.go only bars SENSITIVE turns")
	}
}
