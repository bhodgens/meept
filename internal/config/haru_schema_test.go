package config

// Gate tests for the haru leg config surface (plan 20261129-haru-voice-leg,
// master.md CH1; gate owner 00T T1+T2, matrix row F1). TESTS ONLY, RED while
// VoiceHaruConfig/HaruCardConfig/EmployeeLegConfig.Haru are unimplemented
// (leaf 01 lands them). The implementation must match these pins — do NOT
// edit the gate.
//
// RED style (voice_fields_test.go / smartturn_config_test.go convention):
// every not-yet-existing symbol is probed through reflection (types that
// exist today) and named in the failure; no direct reference to a missing
// field or type, no t.Skip. This file compiles today and its tests FAIL RED
// with "missing symbol" errors; they turn GREEN the moment leaf 01 lands
// the contract, with zero edits.
//
// Defaults posture (CH1): the haru defaults (base_port 8100, max_instances
// 1, temperature 0.6, max_seconds 600, max_duck_frames 130, inject_mode
// "speaker_mix", card.language "en") apply ONLY when voice.haru.enabled is
// true (the normalization pass); a disabled or absent block stays zero-value
// so old configs stay byte-identical (zero-value = leg absent).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// haruFieldPins pins the CH1 VoiceHaruConfig schema: Go field name -> kind
// + exact dual tags (json + toml, the voice_fields_test.go convention).
var haruFieldPins = []struct {
	field   string
	kind    reflect.Kind
	jsonTag string
	tomlTag string
}{
	{"Enabled", reflect.Bool, "enabled", "enabled"},
	{"BinaryPath", reflect.String, "binary_path", "binary_path"},
	{"ModelPath", reflect.String, "model_path", "model_path"},
	{"VoiceRef", reflect.String, "voice_ref", "voice_ref"},
	{"BasePort", reflect.Int, "base_port", "base_port"},
	{"MaxInstances", reflect.Int, "max_instances", "max_instances"},
	{"Temperature", reflect.Float64, "temperature", "temperature"},
	{"MaxSeconds", reflect.Int, "max_seconds", "max_seconds"},
	{"MaxDuckFrames", reflect.Int, "max_duck_frames", "max_duck_frames"},
	{"InjectMode", reflect.String, "inject_mode", "inject_mode"},
	{"Card", reflect.Struct, "card", "card"},
}

// haruCardFieldPins pins the CH1 HaruCardConfig schema.
var haruCardFieldPins = []struct {
	field   string
	kind    reflect.Kind
	jsonTag string
	tomlTag string
}{
	{"Name", reflect.String, "name", "name"},
	{"Persona", reflect.String, "persona", "persona"},
	{"Language", reflect.String, "language", "language"},
	{"Backchannel", reflect.String, "backchannel", "backchannel"},
	{"EopBias", reflect.Float64, "eop_bias", "eop_bias"},
}

// requireHaruType checks that VoiceConfig carries the Haru block with the
// CH1 type shape (named VoiceHaruConfig, struct kind) and returns the block
// type for the field pins. ok=false means the symbol is missing.
func requireHaruType(t *testing.T) (reflect.Type, bool) {
	t.Helper()
	vt := reflect.TypeOf(VoiceConfig{})
	f, ok := vt.FieldByName("Haru")
	if !ok {
		t.Error("missing symbol VoiceConfig.Haru (CH1: voice.haru block, 00T T1)")
		return nil, false
	}
	if f.Type.Kind() != reflect.Struct {
		t.Errorf("VoiceConfig.Haru kind = %s, want struct (CH1 VoiceHaruConfig)", f.Type.Kind())
		return f.Type, false
	}
	if f.Type.Name() != "VoiceHaruConfig" {
		t.Errorf("VoiceConfig.Haru type = %s, want VoiceHaruConfig (CH1)", f.Type.Name())
	}
	if got := f.Tag.Get("json"); got != "haru" {
		t.Errorf("VoiceConfig.Haru json tag = %q, want %q (CH1)", got, "haru")
	}
	if got := f.Tag.Get("toml"); got != "haru" {
		t.Errorf("VoiceConfig.Haru toml tag = %q, want %q (CH1)", got, "haru")
	}
	return f.Type, true
}

// TestVoiceHaruSchemaPins pins the CH1 field set: every VoiceHaruConfig and
// HaruCardConfig field exists with the pinned kind and exact dual tags
// (json + toml).
func TestVoiceHaruSchemaPins(t *testing.T) {
	ht, ok := requireHaruType(t)
	if !ok {
		return // missing symbol reported above
	}
	for _, p := range haruFieldPins {
		f, ok := ht.FieldByName(p.field)
		if !ok {
			t.Errorf("missing symbol VoiceHaruConfig.%s (CH1)", p.field)
			continue
		}
		if f.Type.Kind() != p.kind {
			t.Errorf("VoiceHaruConfig.%s kind = %s, want %s (CH1)", p.field, f.Type.Kind(), p.kind)
		}
		if got := f.Tag.Get("json"); got != p.jsonTag {
			t.Errorf("VoiceHaruConfig.%s json tag = %q, want %q (CH1)", p.field, got, p.jsonTag)
		}
		if got := f.Tag.Get("toml"); got != p.tomlTag {
			t.Errorf("VoiceHaruConfig.%s toml tag = %q, want %q (CH1)", p.field, got, p.tomlTag)
		}
	}
	card, ok := ht.FieldByName("Card")
	if !ok {
		return // missing symbol reported above
	}
	ct := card.Type
	if ct.Name() != "HaruCardConfig" {
		t.Errorf("VoiceHaruConfig.Card type = %s, want HaruCardConfig (CH1)", ct.Name())
	}
	for _, p := range haruCardFieldPins {
		f, ok := ct.FieldByName(p.field)
		if !ok {
			t.Errorf("missing symbol HaruCardConfig.%s (CH1)", p.field)
			continue
		}
		if f.Type.Kind() != p.kind {
			t.Errorf("HaruCardConfig.%s kind = %s, want %s (CH1)", p.field, f.Type.Kind(), p.kind)
		}
		if got := f.Tag.Get("json"); got != p.jsonTag {
			t.Errorf("HaruCardConfig.%s json tag = %q, want %q (CH1)", p.field, got, p.jsonTag)
		}
		if got := f.Tag.Get("toml"); got != p.tomlTag {
			t.Errorf("HaruCardConfig.%s toml tag = %q, want %q (CH1)", p.field, got, p.tomlTag)
		}
	}
}

// haruValue reads cfg.Voice.Haru through reflection. ok=false means the
// block symbol is absent (the RED case).
func haruValue(t *testing.T, v *VoiceConfig) (reflect.Value, bool) {
	t.Helper()
	rv := reflect.ValueOf(v).Elem().FieldByName("Haru")
	if !rv.IsValid() {
		t.Error("missing symbol VoiceConfig.Haru: haru block decode impossible (CH1)")
		return rv, false
	}
	return rv, true
}

// haruString reads a string field off a decoded haru block, naming the
// symbol when absent.
func haruString(t *testing.T, h reflect.Value, field string) string {
	t.Helper()
	f := h.FieldByName(field)
	if !f.IsValid() || f.Kind() != reflect.String {
		t.Errorf("missing symbol VoiceHaruConfig.%s (CH1)", field)
		return "<missing>"
	}
	return f.String()
}

// haruInt reads an int field off a decoded haru block.
func haruInt(t *testing.T, h reflect.Value, field string) int {
	t.Helper()
	f := h.FieldByName(field)
	if !f.IsValid() || f.Kind() != reflect.Int {
		t.Errorf("missing symbol VoiceHaruConfig.%s (CH1)", field)
		return -1
	}
	return int(f.Int())
}

// haruFloat reads a float64 field off a decoded haru block.
func haruFloat(t *testing.T, h reflect.Value, field string) float64 {
	t.Helper()
	f := h.FieldByName(field)
	if !f.IsValid() || f.Kind() != reflect.Float64 {
		t.Errorf("missing symbol VoiceHaruConfig.%s (CH1)", field)
		return -1
	}
	return f.Float()
}

// haruCardString reads a string field off the decoded Card block.
func haruCardString(t *testing.T, h reflect.Value, field string) string {
	t.Helper()
	c := h.FieldByName("Card")
	if !c.IsValid() {
		t.Error("missing symbol VoiceHaruConfig.Card (CH1)")
		return "<missing>"
	}
	f := c.FieldByName(field)
	if !f.IsValid() || f.Kind() != reflect.String {
		t.Errorf("missing symbol HaruCardConfig.%s (CH1)", field)
		return "<missing>"
	}
	return f.String()
}

// haruCardFloat reads a float64 field off the decoded Card block (CH1:
// EopBias lives in HaruCardConfig, not the top-level haru block).
func haruCardFloat(t *testing.T, h reflect.Value, field string) float64 {
	t.Helper()
	c := h.FieldByName("Card")
	if !c.IsValid() {
		t.Error("missing symbol VoiceHaruConfig.Card (CH1)")
		return -1
	}
	f := c.FieldByName(field)
	if !f.IsValid() || f.Kind() != reflect.Float64 {
		t.Errorf("missing symbol HaruCardConfig.%s (CH1)", field)
		return -1
	}
	return f.Float()
}

// TestVoiceHaruZeroValueAbsent: Given a config with no haru block, When
// decoded, Then Haru.Enabled=false and every selector is zero-value (the
// leg is absent; old configs byte-identical, CH1 additive posture).
func TestVoiceHaruZeroValueAbsent(t *testing.T) {
	var cfg Config
	if err := LoadJSON5Bytes([]byte(`{}`), &cfg); err != nil {
		t.Fatalf("LoadJSON5Bytes: %v", err)
	}
	h, ok := haruValue(t, &cfg.Voice)
	if !ok {
		t.FailNow()
	}
	if f := h.FieldByName("Enabled"); !f.IsValid() || f.Kind() != reflect.Bool {
		t.Error("missing symbol VoiceHaruConfig.Enabled (CH1)")
	} else if f.Bool() {
		t.Error("zero-value haru.Enabled = true, want false (leg absent, CH1)")
	}
}

// TestVoiceHaruExplicitBlockDecodes: Given JSON5 with a fully populated
// voice.haru block (including card), When decoded through the load
// boundary, Then every CH1 field lands with its configured value.
func TestVoiceHaruExplicitBlockDecodes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "meept.json5")
	body := `{
  "voice": {
    "haru": {
      "enabled": true,
      "binary_path": "/usr/local/bin/speech",
      "model_path": "/models/qwen3-gguf",
      "voice_ref": "/voices/clone.wav",
      "base_port": 8200,
      "max_instances": 2,
      "temperature": 0.4,
      "max_seconds": 300,
      "max_duck_frames": 90,
      "inject_mode": "user_stream",
      "card": {
        "name": "Reception",
        "persona": "front desk",
        "language": "de",
        "backchannel": "mid",
        "eop_bias": 0.5
      }
    }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadJSON5Config(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	h, ok := haruValue(t, &cfg.Voice)
	if !ok {
		t.FailNow()
	}
	if haruString(t, h, "BinaryPath") != "/usr/local/bin/speech" {
		t.Errorf("haru.binary_path = %q, want /usr/local/bin/speech", haruString(t, h, "BinaryPath"))
	}
	if haruString(t, h, "ModelPath") != "/models/qwen3-gguf" {
		t.Errorf("haru.model_path = %q, want /models/qwen3-gguf", haruString(t, h, "ModelPath"))
	}
	if haruString(t, h, "VoiceRef") != "/voices/clone.wav" {
		t.Errorf("haru.voice_ref = %q, want /voices/clone.wav", haruString(t, h, "VoiceRef"))
	}
	if haruInt(t, h, "BasePort") != 8200 {
		t.Errorf("haru.base_port = %d, want 8200", haruInt(t, h, "BasePort"))
	}
	if haruInt(t, h, "MaxInstances") != 2 {
		t.Errorf("haru.max_instances = %d, want 2", haruInt(t, h, "MaxInstances"))
	}
	if haruFloat(t, h, "Temperature") != 0.4 {
		t.Errorf("haru.temperature = %v, want 0.4", haruFloat(t, h, "Temperature"))
	}
	if haruInt(t, h, "MaxSeconds") != 300 {
		t.Errorf("haru.max_seconds = %d, want 300", haruInt(t, h, "MaxSeconds"))
	}
	if haruInt(t, h, "MaxDuckFrames") != 90 {
		t.Errorf("haru.max_duck_frames = %d, want 90", haruInt(t, h, "MaxDuckFrames"))
	}
	if haruString(t, h, "InjectMode") != "user_stream" {
		t.Errorf("haru.inject_mode = %q, want user_stream", haruString(t, h, "InjectMode"))
	}
	if haruCardString(t, h, "Name") != "Reception" {
		t.Errorf("haru.card.name = %q, want Reception", haruCardString(t, h, "Name"))
	}
	if haruCardString(t, h, "Persona") != "front desk" {
		t.Errorf("haru.card.persona = %q, want front desk", haruCardString(t, h, "Persona"))
	}
	if haruCardString(t, h, "Language") != "de" {
		t.Errorf("haru.card.language = %q, want de", haruCardString(t, h, "Language"))
	}
	if haruCardString(t, h, "Backchannel") != "mid" {
		t.Errorf("haru.card.backchannel = %q, want mid", haruCardString(t, h, "Backchannel"))
	}
	if got := haruCardFloat(t, h, "EopBias"); got != 0.5 {
		t.Errorf("haru.card.eop_bias = %v, want 0.5", got)
	}
}

// TestVoiceHaruDefaultsAtNormalization: Given an enabled haru block with
// only the required paths, When loaded, Then the CH1 defaults apply at the
// normalization pass: base_port 8100 (AVOIDS 8091 = RumbleLoopbackAddr),
// max_instances 1, temperature 0.6, max_seconds 600, max_duck_frames 130,
// inject_mode "speaker_mix", card.language "en".
func TestVoiceHaruDefaultsAtNormalization(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "meept.json5")
	body := `{
  "voice": {
    "haru": {
      "enabled": true,
      "model_path": "/models/qwen3-gguf"
    }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadJSON5Config(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	h, ok := haruValue(t, &cfg.Voice)
	if !ok {
		t.FailNow()
	}
	if haruInt(t, h, "BasePort") != 8100 {
		t.Errorf("haru.base_port default = %d, want 8100 (CH1; avoids 8091 RumbleLoopbackAddr)", haruInt(t, h, "BasePort"))
	}
	if haruInt(t, h, "MaxInstances") != 1 {
		t.Errorf("haru.max_instances default = %d, want 1 (CH1)", haruInt(t, h, "MaxInstances"))
	}
	if haruFloat(t, h, "Temperature") != 0.6 {
		t.Errorf("haru.temperature default = %v, want 0.6 (spike cold default = 100%% silence)", haruFloat(t, h, "Temperature"))
	}
	if haruInt(t, h, "MaxSeconds") != 600 {
		t.Errorf("haru.max_seconds default = %d, want 600 (CH1 KV growth cap)", haruInt(t, h, "MaxSeconds"))
	}
	if haruInt(t, h, "MaxDuckFrames") != 130 {
		t.Errorf("haru.max_duck_frames default = %d, want 130 (spike repetition-loop cap)", haruInt(t, h, "MaxDuckFrames"))
	}
	if haruString(t, h, "InjectMode") != "speaker_mix" {
		t.Errorf("haru.inject_mode default = %q, want speaker_mix (PROVEN, CH1)", haruString(t, h, "InjectMode"))
	}
	if haruCardString(t, h, "Language") != "en" {
		t.Errorf("haru.card.language default = %q, want en (speech.cpp requirement)", haruCardString(t, h, "Language"))
	}
}

// TestVoiceHaruDefaultsOnlyWhenEnabled: Given a DISABLED haru block with
// zero selectors, When loaded, Then NO defaults are injected (defaults
// apply ONLY when haru.enabled — a disabled leg stays zero-value so the
// daemon wiring never sees a phantom port).
func TestVoiceHaruDefaultsOnlyWhenEnabled(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "meept.json5")
	if err := os.WriteFile(path, []byte(`{"voice":{"haru":{"enabled":false}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadJSON5Config(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	h, ok := haruValue(t, &cfg.Voice)
	if !ok {
		t.FailNow()
	}
	if haruInt(t, h, "BasePort") != 0 {
		t.Errorf("disabled haru.base_port = %d, want 0 (defaults ONLY when enabled, CH1)", haruInt(t, h, "BasePort"))
	}
	if haruInt(t, h, "MaxInstances") != 0 {
		t.Errorf("disabled haru.max_instances = %d, want 0", haruInt(t, h, "MaxInstances"))
	}
	if haruString(t, h, "InjectMode") != "" {
		t.Errorf("disabled haru.inject_mode = %q, want empty", haruString(t, h, "InjectMode"))
	}
}

// requireEmployeeHaru checks the EmployeeLegConfig.Haru tri-state shape:
// *bool with the exact dual tags (FreshSession precedent, schema.go CH1).
func requireEmployeeHaru(t *testing.T) {
	t.Helper()
	rt := reflect.TypeOf(EmployeeLegConfig{})
	f, ok := rt.FieldByName("Haru")
	if !ok {
		t.Error("missing symbol EmployeeLegConfig.Haru (CH1 tri-state row override)")
		return
	}
	if f.Type.Kind() != reflect.Ptr || f.Type.Elem().Kind() != reflect.Bool {
		t.Errorf("EmployeeLegConfig.Haru type = %s, want *bool (tri-state, FreshSession precedent)", f.Type)
	}
	if got := f.Tag.Get("json"); got != "haru" {
		t.Errorf("EmployeeLegConfig.Haru json tag = %q, want %q (CH1)", got, "haru")
	}
	if got := f.Tag.Get("toml"); got != "haru" {
		t.Errorf("EmployeeLegConfig.Haru toml tag = %q, want %q (CH1)", got, "haru")
	}
}

// TestEmployeeHaruTriStateDecode: Given employee_leg rows with haru
// absent / true / false, When decoded, Then nil / true / false are
// preserved distinctly (JSON5 cannot distinguish absent from false on a
// plain bool — the pointer is the point, FreshSession precedent).
func TestEmployeeHaruTriStateDecode(t *testing.T) {
	requireEmployeeHaru(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "meept.json5")
	body := `{
  "voice": {
    "employee_leg": [
      { "employee": "absent_row" },
      { "employee": "true_row", "haru": true },
      { "employee": "false_row", "haru": false }
    ]
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadJSON5Config(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	rows := reflect.ValueOf(&cfg.Voice).Elem().FieldByName("EmployeeLeg")
	if !rows.IsValid() || rows.Kind() != reflect.Slice {
		t.Fatal("missing symbol VoiceConfig.EmployeeLeg: tri-state decode impossible")
	}
	if rows.Len() != 3 {
		t.Fatalf("decoded %d employee_leg rows, want 3", rows.Len())
	}
	wantNil := []bool{true, false, false}
	wantVal := []bool{false, true, false}
	labels := []string{"absent", "true", "false"}
	for i := 0; i < 3; i++ {
		h := rows.Index(i).FieldByName("Haru")
		if !h.IsValid() {
			t.Errorf("missing symbol EmployeeLegConfig.Haru on row %d (%s)", i, labels[i])
			continue
		}
		if h.Kind() != reflect.Ptr {
			t.Errorf("row %d Haru kind = %s, want ptr", i, h.Kind())
			continue
		}
		if wantNil[i] {
			if !h.IsNil() {
				t.Errorf("row %d (%s) haru = %v, want nil (inherit voice.haru.enabled)", i, labels[i], h.Elem().Bool())
			}
			continue
		}
		if h.IsNil() {
			t.Errorf("row %d (%s) haru = nil, want %v", i, labels[i], wantVal[i])
			continue
		}
		if got := h.Elem().Bool(); got != wantVal[i] {
			t.Errorf("row %d (%s) haru = %v, want %v", i, labels[i], got, wantVal[i])
		}
	}
}

// TestVoiceHaruZeroValueJSONShape pins the additive zero-value JSON shape
// of the decoded block: marshaling a zero haru block must emit NO haru
// internals that would leak into the defaults block write-out beyond the
// enabled flag itself (zero-value = leg absent posture, CH1 comment).
// Shape guard: the marshaled zero block carries no card content.
func TestVoiceHaruZeroValueJSONShape(t *testing.T) {
	var cfg Config
	if err := LoadJSON5Bytes([]byte(`{}`), &cfg); err != nil {
		t.Fatalf("LoadJSON5Bytes: %v", err)
	}
	h, ok := haruValue(t, &cfg.Voice)
	if !ok {
		t.FailNow()
	}
	b, err := json.Marshal(h.Interface())
	if err != nil {
		t.Fatalf("marshal zero haru block: %v", err)
	}
	s := string(b)
	for _, forbidden := range []string{"\"persona\"", "\"backchannel\"", "\"eop_bias\""} {
		if strings.Contains(s, forbidden) {
			t.Errorf("zero-value haru block JSON contains %s: %s (card content must be absent at zero, CH1)", forbidden, s)
		}
	}
}
