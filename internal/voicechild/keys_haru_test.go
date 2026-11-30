package voicechild

// Gate tests for the haru keys-line selectors (plan 20261129-haru-voice-leg,
// master.md CH2; gate owner 00T T3+T4+T5, matrix rows F2 + F6-unit). TESTS
// ONLY, RED while the six Haru* selector fields are unimplemented (leaf 01
// lands them). The implementation must match these pins — do NOT edit the
// gate.
//
// RED style (keys_smartturn_test.go / keys_rumble_selectors_test.go
// convention): every missing symbol is probed through reflection (types
// that exist today) and named in the failure; no direct reference to a
// not-yet-existing field, no t.Skip. This file compiles today and its tests
// FAIL RED with "missing symbol" errors; they turn GREEN the moment leaf 01
// lands the fields, with zero edits.
//
// Wire shape (CH2, additive + omitempty, mirrors keys.go:48-53 OmniVendor):
//   HaruAddr          string  json:"haru_addr,omitempty"
//   HaruVoiceRef      string  json:"haru_voice_ref,omitempty"
//   HaruCard          string  json:"haru_card,omitempty"
//   HaruTemperature   float64 json:"haru_temperature,omitempty"
//   HaruMaxDuckFrames int     json:"haru_max_duck_frames,omitempty"
//   HaruInjectMode    string  json:"haru_inject_mode,omitempty"
// All six ride BOTH keysWire (decode) and KeysFrame (carry-forward) with
// byte-exact tags. The selectors resolve child-side: haru_addr is a loopback
// ws:// URL, haru_voice_ref a file path, haru_card a card JSON blob — none
// of these may ever surface in String()/LogValue() (the OmniVendor display
// posture extended to path/blob material).

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// haruSelectors pins the CH2 selector contract: Go field name -> wire key +
// element kind. Both KeysFrame and keysWire must carry each field with the
// exact json tag including the omitempty suffix.
var haruSelectors = []struct {
	field   string
	wireKey string
	kind    reflect.Kind
}{
	{"HaruAddr", "haru_addr", reflect.String},
	{"HaruVoiceRef", "haru_voice_ref", reflect.String},
	{"HaruCard", "haru_card", reflect.String},
	{"HaruTemperature", "haru_temperature", reflect.Float64},
	{"HaruMaxDuckFrames", "haru_max_duck_frames", reflect.Int},
	{"HaruInjectMode", "haru_inject_mode", reflect.String},
}

// requireHaruSelector checks one struct type carries each haru selector
// with the pinned kind and exact json tag (omitempty suffix required).
// ok=false means at least one symbol is absent; each absence is named.
func requireHaruSelector(t *testing.T, rt reflect.Type, label string) bool {
	t.Helper()
	ok := true
	for _, s := range haruSelectors {
		f, present := rt.FieldByName(s.field)
		if !present {
			t.Errorf("missing symbol %s.%s (CH2 selector %s, 00T T3)", label, s.field, s.wireKey)
			ok = false
			continue
		}
		if f.Type.Kind() != s.kind {
			t.Errorf("%s.%s is %s, want %s (CH2)", label, s.field, f.Type.Kind(), s.kind)
		}
		got := f.Tag.Get("json")
		if got != s.wireKey+",omitempty" {
			t.Errorf("%s.%s json tag = %q, want %q (CH2 additive omitempty)", label, s.field, got, s.wireKey+",omitempty")
		}
	}
	return ok
}

// haruField reads one selector field off a reflect.Value (decoded struct),
// reporting absent symbols. Returns the value as any.
func haruField(t *testing.T, v reflect.Value, s struct {
	field, wireKey string
	kind           reflect.Kind
}) (any, bool) {
	t.Helper()
	f := v.FieldByName(s.field)
	if !f.IsValid() {
		t.Errorf("missing symbol %s.%s (CH2 selector %s)", v.Type().Name(), s.field, s.wireKey)
		return nil, false
	}
	switch s.kind {
	case reflect.String:
		return f.String(), true
	case reflect.Float64:
		return f.Float(), true
	case reflect.Int:
		return int(f.Int()), true
	}
	return nil, false
}

// TestKeysHaruSelectorContract pins the CH2 field set on BOTH decode
// surfaces: keysWire (the raw line decode) and KeysFrame (carry-forward),
// with exact omitempty tags.
func TestKeysHaruSelectorContract(t *testing.T) {
	requireHaruSelector(t, reflect.TypeFor[keysWire](), "keysWire")
	requireHaruSelector(t, reflect.TypeFor[KeysFrame](), "KeysFrame")
}

// TestKeysHaruRoundTrip: Given a keys line carrying all six haru selectors,
// When decoded into keysWire, Then every value lands unchanged (T3: the
// selectors ride the C1 line as opaque strings/numbers; resolution is
// child-side and out of scope here).
func TestKeysHaruRoundTrip(t *testing.T) {
	if !requireHaruSelector(t, reflect.TypeFor[keysWire](), "keysWire") {
		t.FailNow()
	}
	const line = `{"call_id":"h1","event":"keys","stt_key":"s","tts_key":"t",` +
		`"haru_addr":"ws://127.0.0.1:8100","haru_voice_ref":"/voices/clone.wav",` +
		`"haru_card":"{\"name\":\"Reception\"}","haru_temperature":0.6,` +
		`"haru_max_duck_frames":130,"haru_inject_mode":"speaker_mix"}`
	wv := reflect.New(reflect.TypeFor[keysWire]())
	if err := json.Unmarshal([]byte(line), wv.Interface()); err != nil {
		t.Fatalf("decode haru keys line: %v", err)
	}
	e := wv.Elem()
	want := []any{"ws://127.0.0.1:8100", "/voices/clone.wav", `{"name":"Reception"}`, 0.6, 130, "speaker_mix"}
	for i, s := range haruSelectors {
		got, ok := haruField(t, e, s)
		if !ok {
			continue
		}
		if got != want[i] {
			t.Errorf("decoded %s = %v, want %v (CH2 round-trip)", s.wireKey, got, want[i])
		}
	}
}

// TestKeysHaruCarryForward: Given a keysWire with haru selectors set, When
// converted to KeysFrame (the decode seam at providers_wiring.go), Then the
// values carry forward unchanged.
func TestKeysHaruCarryForward(t *testing.T) {
	if !requireHaruSelector(t, reflect.TypeFor[KeysFrame](), "KeysFrame") {
		t.FailNow()
	}
	k := reflect.New(reflect.TypeFor[KeysFrame]()).Elem()
	k.FieldByName("HaruAddr").SetString("ws://127.0.0.1:8100")
	k.FieldByName("HaruVoiceRef").SetString("/voices/clone.wav")
	k.FieldByName("HaruTemperature").SetFloat(0.6)
	if got := k.FieldByName("HaruAddr").String(); got != "ws://127.0.0.1:8100" {
		t.Errorf("KeysFrame.HaruAddr carry = %q, want loopback addr", got)
	}
	if got := k.FieldByName("HaruTemperature").Float(); got != 0.6 {
		t.Errorf("KeysFrame.HaruTemperature carry = %v, want 0.6", got)
	}
}

// TestKeysHaruRedaction: Given selectors including a voice-ref PATH and a
// card JSON BLOB, When rendered through String() and LogValue(), Then no
// path or card content appears anywhere in the output (T4: only the
// loopback addr may surface, mirroring how omni vendor/base_url print in
// the clear while secret/path material never does).
func TestKeysHaruRedaction(t *testing.T) {
	if !requireHaruSelector(t, reflect.TypeFor[KeysFrame](), "KeysFrame") {
		t.FailNow()
	}
	// Reflection-set (never a struct literal): the fields do not exist
	// until leaf 01 lands them, and this file must compile standalone.
	k := KeysFrame{CallID: "hr1"}
	kv := reflect.ValueOf(&k).Elem()
	kv.FieldByName("HaruAddr").SetString("ws://127.0.0.1:8100")
	kv.FieldByName("HaruVoiceRef").SetString("/voices/clone.wav")
	kv.FieldByName("HaruCard").SetString(`{"name":"Reception","persona":"front desk","backchannel":"mid","eop_bias":0.5}`)
	for _, label := range []string{"String", "LogValue"} {
		var out string
		if label == "String" {
			out = k.String()
		} else {
			out = k.LogValue().String()
		}
		if out == "" {
			t.Fatalf("%s rendered empty (redaction path broken)", label)
		}
		for _, forbidden := range []string{"/voices/clone.wav", "\"persona\"", "front desk", "eop_bias"} {
			if strings.Contains(out, forbidden) {
				t.Errorf("%s output contains %q (path/card material must NEVER render, CH2 redaction): %s", label, forbidden, out)
			}
		}
	}
}

// TestKeysHaruAbsentInvariant (T5, the F6-unit anti-regression pin): a
// zero-value keys frame marshals with NO haru_* keys at all, so a frame
// WITHOUT haru selectors produces a keys line byte-identical to the
// pre-haru shape — the old-child/old-config safety guarantee.
func TestKeysHaruAbsentInvariant(t *testing.T) {
	if !requireHaruSelector(t, reflect.TypeFor[keysWire](), "keysWire") {
		t.FailNow()
	}
	b, err := json.Marshal(keysWire{})
	if err != nil {
		t.Fatalf("marshal zero keysWire: %v", err)
	}
	s := string(b)
	for _, sel := range haruSelectors {
		if strings.Contains(s, `"`+sel.wireKey+`"`) {
			t.Errorf("zero-value keysWire JSON contains %q (T5 invariant: absent haru frame must emit NO haru_* keys): %s", sel.wireKey, s)
		}
	}
	// The legacy-prefix shape must be untouched: the pre-haru frame's
	// leading selectors still open the line byte-identically.
	const legacyPrefix = `{"call_id":"","event":"","stt_key":"","tts_key":"","stt_vendor":""`
	if !strings.HasPrefix(s, legacyPrefix) {
		t.Errorf("zero-value keysWire prefix = %q, want legacy shape %q (F6 byte-identity)", s[:min(len(s), 64)], legacyPrefix)
	}
}
