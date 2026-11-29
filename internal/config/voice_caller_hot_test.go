package config

// Branch 01 (20261128-voice-turn-streaming) CT4 config half: the
// voice.caller_hot_hold_ms field is carried in VoiceConfig with exact
// json+toml tags, defaults to 300, keeps an explicit 0 (gate off), and
// clamps negatives to 0 at the load boundary — globally and on every
// employee_leg row pointer (the NormalizeVoiceAcousticDefaults shape).

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCallerHotHoldConfig(t *testing.T) {
	// Exact field tags on both VoiceConfig and EmployeeLegConfig.
	vcType := reflect.TypeFor[VoiceConfig]()
	f, ok := vcType.FieldByName("CallerHotHoldMs")
	if !ok {
		t.Fatal("missing symbol VoiceConfig.CallerHotHoldMs (branch 01 CT4)")
	}
	if got := f.Tag.Get("json"); got != "caller_hot_hold_ms" {
		t.Errorf("VoiceConfig.CallerHotHoldMs json tag = %q, want caller_hot_hold_ms", got)
	}
	if got := f.Tag.Get("toml"); got != "caller_hot_hold_ms" {
		t.Errorf("VoiceConfig.CallerHotHoldMs toml tag = %q, want caller_hot_hold_ms", got)
	}

	// Default is 300.
	if got := DefaultConfig().Voice.CallerHotHoldMs; got != 300 {
		t.Errorf("DefaultConfig voice.caller_hot_hold_ms = %d, want 300", got)
	}

	dir := t.TempDir()
	load := func(name, body string) VoiceConfig {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := LoadJSON5Config(path)
		if err != nil {
			t.Fatalf("load %s: %v", name, err)
		}
		return c.Voice
	}

	// Explicit 0 stays 0 (the off switch must survive the load boundary).
	zero := load("zero.json5", `{"voice":{"caller_hot_hold_ms":0}}`)
	if zero.CallerHotHoldMs != 0 {
		t.Errorf("explicit caller_hot_hold_ms = %d, want 0", zero.CallerHotHoldMs)
	}

	// Negatives clamp to 0, globally and on a row pointer.
	neg := load("neg.json5", `{"voice":{
		"caller_hot_hold_ms": -1,
		"employee_leg": [{"employee":"e","caller_hot_hold_ms":-2}]
	}}`)
	if neg.CallerHotHoldMs != 0 {
		t.Errorf("negative caller_hot_hold_ms = %d, want clamped 0", neg.CallerHotHoldMs)
	}
	if len(neg.EmployeeLeg) != 1 {
		t.Fatalf("employee_leg rows = %d, want 1", len(neg.EmployeeLeg))
	}
	row := neg.EmployeeLeg[0]
	if row.CallerHotHoldMs == nil || *row.CallerHotHoldMs != 0 {
		t.Errorf("row caller_hot_hold_ms = %v, want pointer-to-0", row.CallerHotHoldMs)
	}

	// A positive row override loads verbatim (tri-state pointer).
	pos := load("pos.json5", `{"voice":{
		"caller_hot_hold_ms": 300,
		"employee_leg": [{"employee":"e","caller_hot_hold_ms":500}]
	}}`)
	if pos.CallerHotHoldMs != 300 {
		t.Errorf("global caller_hot_hold_ms = %d, want 300", pos.CallerHotHoldMs)
	}
	if len(pos.EmployeeLeg) != 1 || pos.EmployeeLeg[0].CallerHotHoldMs == nil ||
		*pos.EmployeeLeg[0].CallerHotHoldMs != 500 {
		t.Errorf("row caller_hot_hold_ms = %v, want pointer-to-500", pos.EmployeeLeg)
	}

	// Normalizer is idempotent on valid values.
	v := DefaultConfig().Voice
	NormalizeVoiceAcousticDefaults(&v)
	before := v
	NormalizeVoiceAcousticDefaults(&v)
	if v.CallerHotHoldMs != before.CallerHotHoldMs {
		t.Error("NormalizeVoiceAcousticDefaults must be idempotent for caller_hot_hold_ms")
	}
}
