package daemon

// Absent-invariant + emission pins for the daemon-side haru keys emission
// (plan 20261129-haru-voice-leg, leaf 05 T3; the daemon twin of the
// child-side TestKeysHaruAbsentInvariant). REWRITTEN (bughunt 2026-11-30
// H8): the original pins marshaled HAND-BUILT keysWire values and never
// drove the production emission, so deleting sendKeysFrame's haru block
// kept every test green. Every wire-shape assertion below now rides the
// REAL emit path - sendKeysFrame over the REAL C1 text socket with a fake
// child recording raw lines (the newKeysEmitFixture shape, the same
// production path the other keys-emission pins drive). Red-proof: disable
// the haru emission block in voice_keys.go or the haruLegAdmitted guard
// and TestVoiceKeysHaruEmissionRealPath /
// TestVoiceKeysHaruOmniPrecedenceRealPath fail with missing haru_* keys.
//
// The predicate truth-table pins (TestHaruLegAdmitted, TestHaruCardBlob)
// stay: they pin voice_haru.go's resolution directly, complementing the
// wire-level pins.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/voice"
)

// haruWireKeyNames is the exact CH2 wire vocabulary.
var haruWireKeyNames = []string{
	"haru_addr", "haru_voice_ref", "haru_card",
	"haru_temperature", "haru_max_duck_frames", "haru_inject_mode",
}

// haruAdmittedFixtureConfig builds the admitted-shape VoiceConfig: haru
// on, both paths set, the spike-frozen knobs, a card, a clone ref. Values
// are asserted verbatim on the emitted keys line.
func haruAdmittedFixtureConfig() config.VoiceConfig {
	var cfg config.VoiceConfig
	cfg.Haru.Enabled = true
	cfg.Haru.BinaryPath = "speech"
	cfg.Haru.ModelPath = "/models/haru.gguf"
	cfg.Haru.VoiceRef = "/voices/clone.wav"
	cfg.Haru.BasePort = 8100
	cfg.Haru.Temperature = 0.6
	cfg.Haru.MaxDuckFrames = 130
	cfg.Haru.InjectMode = "speaker_mix"
	cfg.Haru.Card = config.HaruCardConfig{Name: "Reception", Language: "en"}
	return cfg
}

// assertHaruSelectorsPresent decodes a raw keys line and asserts every
// haru_* selector carries the resolved fixture value (the F8 emission
// row: range-head addr, compact card blob, spike-frozen knobs, clone ref
// path).
func assertHaruSelectorsPresent(t *testing.T, line, label string) {
	t.Helper()
	var wire map[string]any
	if err := json.Unmarshal([]byte(line), &wire); err != nil {
		t.Fatalf("%s: keys line not JSON: %v: %s", label, err, line)
	}
	if wire["event"] != "keys" {
		t.Fatalf("%s: event = %v, want \"keys\"", label, wire["event"])
	}
	wantStr := map[string]string{
		"haru_addr":        "ws://127.0.0.1:8100",                  // haruAddr range head (CH5)
		"haru_voice_ref":   "/voices/clone.wav",                    // the clone ref PATH rides the wire only
		"haru_card":        `{"language":"en","name":"Reception"}`, // the compact resolved card blob
		"haru_inject_mode": "speaker_mix",                          // the PROVEN default posture
	}
	for key, want := range wantStr {
		if got, _ := wire[key].(string); got != want {
			t.Errorf("%s: wire %s = %v, want %q (resolved config value must ride the admitted keys line)", label, key, wire[key], want)
		}
	}
	if got, _ := wire["haru_temperature"].(float64); got != 0.6 {
		t.Errorf("%s: wire haru_temperature = %v, want 0.6 (spike-frozen serve value)", label, got)
	}
	if got, _ := wire["haru_max_duck_frames"].(float64); got != 130 {
		t.Errorf("%s: wire haru_max_duck_frames = %v, want 130 (the frozen spike cap)", label, got)
	}
}

// assertHaruSelectorsAbsent asserts a raw keys line carries ZERO haru_*
// keys (byte-identity: the pre-haru shape) - checked on the RAW line, not
// a decoded map, so the omitempty absence is pinned byte-exactly.
func assertHaruSelectorsAbsent(t *testing.T, line, label string) {
	t.Helper()
	for _, k := range haruWireKeyNames {
		if strings.Contains(line, `"`+k+`"`) {
			t.Errorf("%s: non-admitted keys line carries %q (byte-identity violation): %s", label, k, line)
		}
	}
}

// TestVoiceKeysHaruAbsent (H8 rewrite): Given three non-admitted configs,
// When the REAL sendKeysFrame emits over the real C1 socket, Then the raw
// keys line carries ZERO haru_* keys - byte-identical to the pre-haru
// shape. RED-proof: forcing haruLegAdmitted true (or emitting the block
// unconditionally) puts the selectors on the wire and this fails.
func TestVoiceKeysHaruAbsent(t *testing.T) {
	cases := []struct {
		name string
		cfg  config.VoiceConfig
	}{
		{
			name: "haru block absent (zero-value config)",
			cfg:  config.VoiceConfig{},
		},
		{
			name: "enabled but no paths configured",
			cfg: func() config.VoiceConfig {
				var c config.VoiceConfig
				c.Haru.Enabled = true
				return c
			}(),
		},
		{
			name: "enabled+paths but employee row refuses",
			cfg: func() config.VoiceConfig {
				c := haruAdmittedFixtureConfig()
				c.DefaultEmployee = "reception"
				no := false
				c.EmployeeLeg = append(c.EmployeeLeg, config.EmployeeLegConfig{
					Employee: "reception", Haru: &no,
				})
				return c
			}(),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The predicate itself still refuses this config (the
			// resolution pin, kept from the original shape).
			w := &VoiceWiring{logger: discardLogger()}
			if w.haruLegAdmitted(tc.cfg, "reception", "phone", false) {
				t.Fatalf("non-admitted config admitted (case %s)", tc.name)
			}
			// AND the real emission agrees: a call admitted under this
			// config's [voice] block emits a line with no haru_* keys.
			f := newKeysEmitFixture(t)
			f.w.cfg = tc.cfg
			const ccid = "cc-haru-absent"
			acquireFor(f.w, ccid)
			f.w.routeFrame(voice.Frame{CallID: ccid, Event: voice.EventSetup})
			line := readKeysLine(t, f.lines)
			assertHaruSelectorsAbsent(t, line, tc.name)
			t.Cleanup(func() { f.w.releaseCall(ccid, voice.OutcomeHangup) })
		})
	}
}

// TestVoiceKeysHaruEmissionRealPath (H8, the F8 emission row through the
// REAL path): Given a call admitted for haru, When sendKeysFrame emits
// over the real C1 socket, Then the raw keys line marshals WITH all six
// haru_* selectors carrying the resolved config values. RED-proof:
// deleting the emission block (or breaking the haruLegAdmitted guard)
// leaves every selector absent and this fails.
func TestVoiceKeysHaruEmissionRealPath(t *testing.T) {
	cfg := haruAdmittedFixtureConfig()
	f := newKeysEmitFixture(t)
	f.w.cfg = cfg
	const ccid = "cc-haru-emit"
	acquireFor(f.w, ccid)
	f.w.routeFrame(voice.Frame{CallID: ccid, Event: voice.EventSetup})
	line := readKeysLine(t, f.lines)
	assertHaruSelectorsPresent(t, line, "admitted call")
	// The cascade selectors stay intact beside the haru block (the haru
	// leg rides ON TOP of the cascade per CH5).
	var wire map[string]any
	if err := json.Unmarshal([]byte(line), &wire); err != nil {
		t.Fatalf("keys line not JSON: %v: %s", err, line)
	}
	if got, _ := wire["stt_vendor"].(string); got != "deepgram" {
		t.Errorf("stt_vendor = %v, want deepgram (cascade selectors intact)", got)
	}
	if got, _ := wire["tts_vendor"].(string); got != "openai" {
		t.Errorf("tts_vendor = %v, want openai (cascade selectors intact)", got)
	}
	t.Cleanup(func() { f.w.releaseCall(ccid, voice.OutcomeHangup) })
}

// TestVoiceKeysHaruOmniPrecedenceRealPath (H8, omni precedence through the
// REAL path): Given the SAME haru-admitted config with the omni leg ALSO
// admitted for the call, When sendKeysFrame emits, Then the keys line
// carries the omni_* selectors and NO haru_* selectors (omni wins ties,
// the CH5 precedence). RED-proof: removing the omniAdmitted tiebreak
// input from the emission guard admits haru too and this fails.
func TestVoiceKeysHaruOmniPrecedenceRealPath(t *testing.T) {
	cfg := haruAdmittedFixtureConfig()
	// Omni selectors resolve through the SAME injectable seams the
	// posture gate tests arm (omniModelRef + omniProvidersConfig): a
	// cleared (private-posture) model admits every call.
	f := newKeysEmitFixture(t)
	f.w.cfg = cfg
	f.w.omniModelRef = func(ccid, employeeID string) string { return omniPostureModelRef }
	f.w.omniProvidersConfig = func() *llm.ProvidersConfig {
		return omniPostureProvidersConfigForTest(t, llm.PosturePrivate)
	}
	const ccid = "cc-haru-omni"
	acquireFor(f.w, ccid)
	f.w.routeFrame(voice.Frame{CallID: ccid, Event: voice.EventSetup})
	line := readKeysLine(t, f.lines)
	assertHaruSelectorsAbsent(t, line, "omni-admitted call")
	// And the omni selectors DID land (non-vacuous precedence: omni won,
	// it did not merely fail to resolve).
	var wire map[string]any
	if err := json.Unmarshal([]byte(line), &wire); err != nil {
		t.Fatalf("keys line not JSON: %v: %s", err, line)
	}
	if got, _ := wire["omni_vendor"].(string); got == "" {
		t.Fatalf("omni_vendor = %q on the precedence line - the omni leg did not admit, the haru-absence assertion would be vacuous", got)
	}
	t.Cleanup(func() { f.w.releaseCall(ccid, voice.OutcomeHangup) })
}

// TestHaruLegAdmitted: the CH5 truth table, every arm.
func TestHaruLegAdmitted(t *testing.T) {
	yes := true
	no := false
	base := func() config.VoiceConfig {
		var c config.VoiceConfig
		c.Haru.Enabled = true
		c.Haru.BinaryPath = "speech"
		c.Haru.ModelPath = "/models/haru.gguf"
		return c
	}
	cases := []struct {
		name         string
		cfg          config.VoiceConfig
		employeeID   string
		omniAdmitted bool
		want         bool
	}{
		{"disabled block refuses", config.VoiceConfig{}, "e", false, false},
		{"enabled+paths+no row admits", base(), "e", false, true},
		{"omni precedence refuses", base(), "e", true, false},
		{"missing binary refuses", func() config.VoiceConfig {
			c := base()
			c.Haru.BinaryPath = ""
			return c
		}(), "e", false, false},
		{"missing model refuses", func() config.VoiceConfig {
			c := base()
			c.Haru.ModelPath = ""
			return c
		}(), "e", false, false},
		{"row explicit true overrides global off", func() config.VoiceConfig {
			c := config.VoiceConfig{}
			c.Haru.BinaryPath = "speech"
			c.Haru.ModelPath = "/models/haru.gguf"
			c.EmployeeLeg = append(c.EmployeeLeg, config.EmployeeLegConfig{
				Employee: "e", Haru: &yes,
			})
			return c
		}(), "e", false, true},
		{"row explicit false overrides global on", func() config.VoiceConfig {
			c := base()
			c.EmployeeLeg = append(c.EmployeeLeg, config.EmployeeLegConfig{
				Employee: "e", Haru: &no,
			})
			return c
		}(), "e", false, false},
		{"row nil pointer inherits global on", func() config.VoiceConfig {
			c := base()
			c.EmployeeLeg = append(c.EmployeeLeg, config.EmployeeLegConfig{
				Employee: "e", Haru: nil,
			})
			return c
		}(), "e", false, true},
		{"row nil pointer inherits global off", func() config.VoiceConfig {
			c := config.VoiceConfig{}
			c.Haru.BinaryPath = "speech"
			c.Haru.ModelPath = "/models/haru.gguf"
			c.EmployeeLeg = append(c.EmployeeLeg, config.EmployeeLegConfig{
				Employee: "e", Haru: nil,
			})
			return c
		}(), "e", false, false},
		{"other employee's row does not leak", func() config.VoiceConfig {
			c := base()
			c.EmployeeLeg = append(c.EmployeeLeg, config.EmployeeLegConfig{
				Employee: "other", Haru: &no,
			})
			return c
		}(), "e", false, true},
		{"omni precedence beats row explicit true", func() config.VoiceConfig {
			c := base()
			c.EmployeeLeg = append(c.EmployeeLeg, config.EmployeeLegConfig{
				Employee: "e", Haru: &yes,
			})
			return c
		}(), "e", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := &VoiceWiring{logger: discardLogger()}
			if got := w.haruLegAdmitted(tc.cfg, tc.employeeID, "phone", tc.omniAdmitted); got != tc.want {
				t.Errorf("haruLegAdmitted = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestHaruCardBlob: compact JSON keys exactly match the HaruCardConfig
// tags; empty values omitted (MarshalJSON); language default "en" applied
// for hand-built configs; EopBias stays 0 unless config set it.
func TestHaruCardBlob(t *testing.T) {
	w := &VoiceWiring{logger: discardLogger()}
	t.Run("empty card renders empty object", func(t *testing.T) {
		var c config.VoiceConfig
		c.Haru.Card.Language = "en"
		if got := w.haruCardBlob(c, "e"); got != `{"language":"en"}` {
			t.Errorf("haruCardBlob(language-only) = %q, want language-only card", got)
		}
	})
	t.Run("fully zero card normalizes language only", func(t *testing.T) {
		var c config.VoiceConfig
		got := w.haruCardBlob(c, "e")
		if got != `{"language":"en"}` {
			t.Errorf("haruCardBlob(zero) = %q, want language-default-only card", got)
		}
	})
	t.Run("partial card emits only set fields", func(t *testing.T) {
		var c config.VoiceConfig
		c.Haru.Card = config.HaruCardConfig{Name: "Reception"}
		if got := w.haruCardBlob(c, "e"); got != `{"language":"en","name":"Reception"}` {
			t.Errorf("haruCardBlob = %q", got)
		}
	})
	t.Run("language defaults to en", func(t *testing.T) {
		var c config.VoiceConfig
		c.Haru.Card = config.HaruCardConfig{Name: "R"}
		got := w.haruCardBlob(c, "e")
		if !strings.Contains(got, `"language":"en"`) {
			t.Errorf("haruCardBlob = %q, want language en default", got)
		}
	})
	t.Run("full card matches tags", func(t *testing.T) {
		var c config.VoiceConfig
		c.Haru.Card = config.HaruCardConfig{
			Name: "R", Persona: "front desk", Language: "en",
			Backchannel: "mid", EopBias: 0.5,
		}
		got := w.haruCardBlob(c, "e")
		for _, k := range []string{`"name":"R"`, `"persona":"front desk"`, `"language":"en"`, `"backchannel":"mid"`, `"eop_bias":0.5`} {
			if !strings.Contains(got, k) {
				t.Errorf("haruCardBlob = %q, missing %s", got, k)
			}
		}
	})
	t.Run("eop bias stays zero unless configured", func(t *testing.T) {
		var c config.VoiceConfig
		c.Haru.Card = config.HaruCardConfig{Name: "R"}
		if strings.Contains(w.haruCardBlob(c, "e"), "eop_bias") {
			t.Errorf("unconfigured eop_bias must be omitted (default 0.0, spike +0.5 is tuning-only)")
		}
	})
}

// TestRouteFrameHaruKindsReachRing (H7, the daemon wiring half): a C1
// frame whose event value is one of the seven name-only haru telemetry
// kinds appends to the operator ring VERBATIM (kind = event value,
// reason = the frame's Reason) - the classification routeFrame performs
// so the TUI/GUI/CLI renderer family has a haru row to render. Red-proof:
// removing the routeFrame haru case leaves the ring empty and this fails.
// The emitters are child-side (haru_leg.go, another owner); this pins the
// daemon-side classification only.
func TestRouteFrameHaruKindsReachRing(t *testing.T) {
	w, _ := newVoiceWiringForTest(t)
	w.callEvents = voice.NewTelemetryRing(16, 4)
	const ccid = "cc-haru-ring"
	for _, kind := range []string{
		"haru_leg_attached", "haru_duck_start", "haru_duck_end",
		"haru_inject_done", "haru_duck_cap_reengaged",
		"haru_resume", "haru_pool_unavailable",
	} {
		w.routeFrame(voice.Frame{CallID: ccid, Event: kind, Reason: "barge-in clear"})
	}
	evs, _, _, found := w.callEvents.Since(ccid, 0, 0)
	if !found {
		t.Fatal("haru ring never created - routeFrame did not classify any haru kind")
	}
	if len(evs) != 7 {
		t.Fatalf("ring holds %d events, want 7 (one per haru kind): %+v", len(evs), evs)
	}
	for i, want := range []string{
		"haru_leg_attached", "haru_duck_start", "haru_duck_end",
		"haru_inject_done", "haru_duck_cap_reengaged",
		"haru_resume", "haru_pool_unavailable",
	} {
		if evs[i].Kind != want {
			t.Errorf("ring[%d].kind = %q, want %q (verbatim kind, never renamed)", i, evs[i].Kind, want)
		}
		if evs[i].Reason != "barge-in clear" {
			t.Errorf("ring[%d].reason = %q, want the frame Reason carried verbatim (C4: names only)", i, evs[i].Reason)
		}
	}
	// Negative: a lookalike kind that no emitter owns must NOT classify.
	w.routeFrame(voice.Frame{CallID: ccid, Event: "haru_leg_attached_evil"})
	if evs, _, _, _ = w.callEvents.Since(ccid, 0, 0); len(evs) != 7 {
		t.Fatalf("lookalike kind classified: ring = %d events, want 7", len(evs))
	}
}
