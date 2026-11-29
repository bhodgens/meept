package voicechild

// Branch 01 (20261128-voice-turn-streaming) CT3 keys-wire child half:
// the additive `caller_hot_ms` selector decodes to 0 when absent (legacy
// bytes) and lands on pipeline.callerHotMs. The gate is behavior-inert
// at this stage — leaf 01 binds the field on the dispatch path.

import (
	"reflect"
	"strings"
	"testing"
)

func TestCallerHotKeysDecode(t *testing.T) {
	// Both wire types carry the field with the exact frozen snake_case
	// key on the decode side (the daemon emit side pins omitempty).
	for _, side := range []struct {
		rt      reflect.Type
		label   string
		wantTag bool
	}{
		{reflect.TypeFor[keysWire](), "keysWire", true},
		{reflect.TypeFor[KeysFrame](), "KeysFrame", false},
	} {
		f, ok := side.rt.FieldByName("CallerHotMs")
		if !ok {
			t.Fatalf("missing symbol %s.CallerHotMs (branch 01 CT3)", side.label)
		}
		if f.Type.Kind() != reflect.Int {
			t.Errorf("%s.CallerHotMs is %s, want int", side.label, f.Type)
		}
		if side.wantTag {
			got := strings.Split(f.Tag.Get("json"), ",")[0]
			if got != "caller_hot_ms" {
				t.Errorf("keysWire.CallerHotMs json tag = %q, want caller_hot_ms", got)
			}
		}
	}

	// The live decode path applies the selector to p.callerHotMs.
	_, child, _, p := newKeysTestPipeline(t, "callerhot-wire")
	legacy := `{"call_id":"callerhot-wire","event":"keys","stt_key":"s","tts_key":"t","turn_confirm_ms":900}`
	if err := child.handleKeysFrame(legacy); err != nil {
		t.Fatalf("legacy keys frame: %v", err)
	}
	p.playMu.Lock()
	got := p.callerHotMs
	p.playMu.Unlock()
	if got != 0 {
		t.Errorf("absent caller_hot_ms applied = %d, want 0 (legacy/off)", got)
	}

	explicit := `{"call_id":"callerhot-wire","event":"keys","stt_key":"s","tts_key":"t","caller_hot_ms":300}`
	if err := child.handleKeysFrame(explicit); err != nil {
		t.Fatalf("explicit keys frame: %v", err)
	}
	p.playMu.Lock()
	got = p.callerHotMs
	p.playMu.Unlock()
	if got != 300 {
		t.Errorf("caller_hot_ms=300 applied = %d, want 300", got)
	}

	// Negative wire values clamp to 0 (belt and braces).
	negative := `{"call_id":"callerhot-wire","event":"keys","stt_key":"s","tts_key":"t","caller_hot_ms":-5}`
	if err := child.handleKeysFrame(negative); err != nil {
		t.Fatalf("negative keys frame: %v", err)
	}
	p.playMu.Lock()
	got = p.callerHotMs
	p.playMu.Unlock()
	if got != 0 {
		t.Errorf("negative caller_hot_ms applied = %d, want clamped 0", got)
	}
}
