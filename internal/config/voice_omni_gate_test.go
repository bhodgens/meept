package config

// Gate tests for the omni config fields + resolution (plan
// 20261128-voice-omni-leg, master.md C-O2 selectors + C-O7 router fields;
// gate owner 04-director-lane/00T, T2 config half). UNTAGGED since the
// omni wave-2 lift (audit H26): the omni_director_pending tag ran in no
// make/CI target, so these pins never compiled anywhere. They run in
// every go-test sweep now; all pins were verified GREEN against the
// landed fields/defaults/normalizer at lift time.
//
// Precedence chain under test (mirrors internal/voice/profile.go:90,
// ResolveProfile / ResolveAcoustics row>global shape):
//   employee_leg row override > global voice.* > default
//   (per-turn override is a NAMED parameter on the exported router fn —
//   pinned in internal/voice/talkloop_omni_gate_test.go, T2 loop half).

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// TestVoiceOmniFieldsExistPins pins the additive VoiceConfig fields, their
// kinds, and their exact C-O2 dual tags (json + toml, the
// voice_fields_test.go convention).
func TestVoiceOmniFieldsExistPins(t *testing.T) {
	type fieldPin struct {
		field   string
		kind    reflect.Kind
		jsonTag string
		tomlTag string
		hasRow  bool // EmployeeLegConfig carries the override
		rowPtr  bool // row override is a pointer (tri-state)
	}
	pins := []fieldPin{
		{"OmniProvider", reflect.String, "omni_provider", "omni_provider", true, false},
		{"OmniModel", reflect.String, "omni_model", "omni_model", true, false},
		{"OmniInjectMode", reflect.String, "omni_inject_mode", "omni_inject_mode", true, false},
		{"OmniVoice", reflect.String, "omni_voice", "omni_voice", true, false},
		// C-O7 router fields (A3).
		{"OmniRouter", reflect.String, "omni_router", "omni_router", true, false},
		{"OmniRouterTimeoutMs", reflect.Int, "omni_router_timeout_ms", "omni_router_timeout_ms", true, false},
	}
	vt := reflect.TypeOf(VoiceConfig{})
	rt := reflect.TypeOf(EmployeeLegConfig{})
	for _, p := range pins {
		vf, ok := vt.FieldByName(p.field)
		if !ok {
			t.Errorf("missing symbol VoiceConfig.%s (C-O2/C-O7)", p.field)
			continue
		}
		if vf.Type.Kind() != p.kind {
			t.Errorf("VoiceConfig.%s kind = %s, want %s", p.field, vf.Type.Kind(), p.kind)
		}
		if got := vf.Tag.Get("json"); got != p.jsonTag {
			t.Errorf("VoiceConfig.%s json tag = %q, want %q", p.field, got, p.jsonTag)
		}
		if got := vf.Tag.Get("toml"); got != p.tomlTag {
			t.Errorf("VoiceConfig.%s toml tag = %q, want %q", p.field, got, p.tomlTag)
		}
		if !p.hasRow {
			continue
		}
		if _, ok := rt.FieldByName(p.field); !ok {
			t.Errorf("missing symbol EmployeeLegConfig.%s (row override)", p.field)
		}
	}
}

// TestVoiceOmniDefaults pins the defaults-block values: inject mode
// "paraphrase", router "auto", timeout 400 (C-O3 default; C-O7). Legacy
// posture: OmniProvider ships "" so the zero-config daemon stays cascade
// (byte-identical).
func TestVoiceOmniDefaults(t *testing.T) {
	cfg := DefaultConfig()
	v := cfg.Voice
	if v.OmniProvider != "" {
		t.Errorf("voice.omni_provider default = %q, want empty (cascade)", v.OmniProvider)
	}
	if v.OmniInjectMode != "paraphrase" {
		t.Errorf("voice.omni_inject_mode default = %q, want %q", v.OmniInjectMode, "paraphrase")
	}
	if v.OmniRouter != "auto" {
		t.Errorf("voice.omni_router default = %q, want %q (C-O7)", v.OmniRouter, "auto")
	}
	if v.OmniRouterTimeoutMs != 400 {
		t.Errorf("voice.omni_router_timeout_ms default = %d, want 400 (C-O7)", v.OmniRouterTimeoutMs)
	}
}

// TestVoiceOmniLoadSurvival round-trips an explicit omni block through
// LoadJSON5Config, including the employee_leg row override (the
// TestVoiceAcousticLoadSurvival shape).
func TestVoiceOmniLoadSurvival(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "meept.json5")
	body := `{
  "voice": {
    "omni_provider": "gemini",
    "omni_model": "gemini-2.5-flash-native-audio",
    "omni_inject_mode": "verbatim",
    "omni_voice": "charon",
    "omni_router": "director",
    "omni_router_timeout_ms": 250,
    "employee_leg": [
      { "employee": "sec", "omni_inject_mode": "paraphrase", "omni_router": "native" },
    ],
  },
}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadJSON5Config(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	v := c.Voice
	if v.OmniProvider != "gemini" || v.OmniModel != "gemini-2.5-flash-native-audio" ||
		v.OmniInjectMode != "verbatim" || v.OmniVoice != "charon" ||
		v.OmniRouter != "director" || v.OmniRouterTimeoutMs != 250 {
		t.Fatalf("explicit omni values lost on load: %+v", v)
	}
	row := v.EmployeeLeg[0]
	if row.OmniInjectMode != "paraphrase" {
		t.Errorf("row omni_inject_mode = %q, want paraphrase", row.OmniInjectMode)
	}
	if row.OmniRouter != "native" {
		t.Errorf("row omni_router = %q, want native", row.OmniRouter)
	}
}

// TestVoiceOmniRouterEnumValidation pins the C-O7 enum posture at the load
// boundary (mirror the :6367 validation style): an unknown router value
// errors the load; the three documented values load clean.
func TestVoiceOmniRouterEnumValidation(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) string {
		path := filepath.Join(dir, "v.json5")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, ok := range []string{"native", "director", "auto"} {
		path := write(`{"voice":{"omni_router":"` + ok + `"}}`)
		if _, err := LoadJSON5Config(path); err != nil {
			t.Errorf("omni_router %q must load: %v", ok, err)
		}
	}
	bad := write(`{"voice":{"omni_router":"yolo"}}`)
	if _, err := LoadJSON5Config(bad); err == nil {
		t.Fatal("unknown omni_router value must error at load (C-O7 enum)")
	}
	// Same posture for the inject mode enum (C-O1 wire values).
	badMode := write(`{"voice":{"omni_provider":"gemini","omni_inject_mode":"shout"}}`)
	if _, err := LoadJSON5Config(badMode); err == nil {
		t.Fatal("unknown omni_inject_mode value must error at load (C-O1 enum)")
	}
}

// TestVoiceOmniTimeoutValidation: a non-positive omni_router_timeout_ms
// clamps to the 400 default at the load boundary (mirror
// NormalizeVoiceAcousticDefaults' clamp style; zero/absent = default, the
// additive-knob convention).
func TestVoiceOmniTimeoutValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.json5")
	if err := os.WriteFile(path, []byte(`{"voice":{"omni_router_timeout_ms":-5}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadJSON5Config(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.Voice.OmniRouterTimeoutMs != 400 {
		t.Fatalf("negative omni_router_timeout_ms must clamp to 400, got %d", c.Voice.OmniRouterTimeoutMs)
	}
}
