package daemon

// Branch 01 (20261128-voice-turn-streaming) CT3 keys-wire daemon half:
// keysWire.caller_hot_ms is ADDITIVE + omitempty. The resolved per-agent
// window (employee_leg row > global) rides the wire; 0/absent leaves the
// line byte-identical to today's legacy shape.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/voice"
)

func TestKeysCallerHotWire(t *testing.T) {
	// The keysWire field carries the exact frozen snake_case key and
	// omitempty (0 must vanish from the marshaled line).
	kw := keysWire{CallID: "cc", Event: keysEvent, CallerHotMs: 300}
	b, err := json.Marshal(kw)
	if err != nil {
		t.Fatalf("marshal keysWire: %v", err)
	}
	if !strings.Contains(string(b), `"caller_hot_ms":300`) {
		t.Errorf("keysWire with 300 = %s, want caller_hot_ms:300", b)
	}
	zero, err := json.Marshal(keysWire{CallID: "cc", Event: keysEvent})
	if err != nil {
		t.Fatalf("marshal zero keysWire: %v", err)
	}
	if strings.Contains(string(zero), "caller_hot_ms") {
		t.Errorf("zero keysWire = %s, want caller_hot_ms omitted (omitempty)", zero)
	}

	// The resolver mirrors turn_confirm_ms: a row pointer wins over the
	// global, an explicit row 0 disables for that employee, nil inherits.
	cfg := config.DefaultConfig().Voice
	cfg.CallerHotHoldMs = 300
	if a := voice.ResolveAcoustics(cfg, "nobody"); a.CallerHotMs != 300 {
		t.Errorf("ResolveAcoustics global = %d, want 300", a.CallerHotMs)
	}
	cfg.EmployeeLeg = []config.EmployeeLegConfig{{
		Employee:        "e",
		CallerHotHoldMs: intPtr(500),
	}, {
		Employee:        "off",
		CallerHotHoldMs: intPtr(0),
	}}
	if a := voice.ResolveAcoustics(cfg, "e"); a.CallerHotMs != 500 {
		t.Errorf("ResolveAcoustics row = %d, want 500 (row > global)", a.CallerHotMs)
	}
	if a := voice.ResolveAcoustics(cfg, "off"); a.CallerHotMs != 0 {
		t.Errorf("ResolveAcoustics explicit-row-0 = %d, want 0", a.CallerHotMs)
	}
}

func intPtr(v int) *int { return &v }
