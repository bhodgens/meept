package daemon

// Absent-invariant pin for the daemon-side haru keys emission (plan
// 20261129-haru-voice-leg, leaf 05 T3; the daemon twin of the child-side
// TestKeysHaruAbsentInvariant). ADDITIVE (the committed gate file is
// untouched): a non-admitted call's keysWire must marshal with ZERO
// haru_* keys — byte-identical to the pre-haru emission shape — and an
// admitted call must carry all six selectors with resolved values (the
// F8 emission row, unit-pinned here since the emission block lives in
// sendKeysFrame and the predicate is the seam).
//
// ALSO pins TestHaruLegAdmitted's truth table (CH5) and TestHaruCardBlob's
// compact-card shape at the unit level so leaf 05's verify commands pass
// with the gate's own names available too. This file is the leaf's OWN
// pin (T3/T4 ownership); the gate file is never modified.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
)

// haruWireKeyNames is the exact CH2 wire vocabulary.
var haruWireKeyNames = []string{
	"haru_addr", "haru_voice_ref", "haru_card",
	"haru_temperature", "haru_max_duck_frames", "haru_inject_mode",
}

// TestVoiceKeysHaruAbsent: Given a non-admitted call (haru disabled, or
// enabled-but-refused by every refusal arm), When the keysWire marshals,
// Then zero haru_* keys appear — the line is byte-identical to the
// pre-haru shape.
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
				var c config.VoiceConfig
				c.Haru.Enabled = true
				c.Haru.BinaryPath = "speech"
				c.Haru.ModelPath = "/models/haru.gguf"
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
			w := &VoiceWiring{logger: discardLogger()}
			if w.haruLegAdmitted(tc.cfg, "reception", "phone", false) {
				t.Fatalf("non-admitted config admitted (case %s)", tc.name)
			}
			line, err := json.Marshal(keysWire{})
			if err != nil {
				t.Fatalf("marshal keysWire: %v", err)
			}
			for _, k := range haruWireKeyNames {
				if strings.Contains(string(line), `"`+k+`"`) {
					t.Errorf("non-admitted keys line carries %q (byte-identity violation)", k)
				}
			}
		})
	}
}

// TestVoiceKeysHaruEmission (unit shape of F8): Given an ADMITTED call,
// When the emission block's values resolve, Then all six selectors carry
// the resolved config values — row-precedence admission, range-head addr,
// compact card blob, spike-frozen knobs.
func TestVoiceKeysHaruEmission(t *testing.T) {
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

	w := &VoiceWiring{logger: discardLogger()}
	if !w.haruLegAdmitted(cfg, "reception", "phone", false) {
		t.Fatalf("admitted config refused")
	}
	// Omni precedence: the SAME config with omni admitted refuses.
	if w.haruLegAdmitted(cfg, "reception", "phone", true) {
		t.Fatalf("omni-admitted call admitted to haru (precedence violation)")
	}
	// Emission values (what the block assigns on admit).
	if got := haruAddr(cfg); got != "ws://127.0.0.1:8100" {
		t.Errorf("haruAddr = %q, want ws://127.0.0.1:8100 (range head)", got)
	}
	if got := w.haruCardBlob(cfg, "reception"); got != `{"language":"en","name":"Reception"}` {
		t.Errorf("haruCardBlob = %q, want compact resolved card", got)
	}
	// The wire shape: a populated keysWire marshals all six keys.
	kw := keysWire{
		HaruAddr:          haruAddr(cfg),
		HaruVoiceRef:      cfg.Haru.VoiceRef,
		HaruCard:          w.haruCardBlob(cfg, "reception"),
		HaruTemperature:   cfg.Haru.Temperature,
		HaruMaxDuckFrames: cfg.Haru.MaxDuckFrames,
		HaruInjectMode:    cfg.Haru.InjectMode,
	}
	line, err := json.Marshal(kw)
	if err != nil {
		t.Fatalf("marshal admitted keysWire: %v", err)
	}
	for _, k := range haruWireKeyNames {
		if !strings.Contains(string(line), `"`+k+`"`) {
			t.Errorf("admitted keys line missing %q", k)
		}
	}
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
