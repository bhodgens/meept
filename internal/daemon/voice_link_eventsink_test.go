package daemon

// Operator-telemetry sink wiring pin (bughunt 2026-12-27 scope F, F-2),
// daemon half: the link state the RPC adapter builds must hand the
// coordinator's C-14 seam a sink that appends to the SAME shared per-call
// ring the talk loop writes, so the operator feed (CLI `meept voice
// events`, TUI) renders the link floor/park decisions instead of only the
// log. Drives the production construction (newVoiceLinkState ->
// linkDeps), never a hand-built LinkDeps.

import (
	"testing"

	"github.com/bhodgens/meept/internal/voice"
)

func TestVoiceLinkStateWiresEventSink(t *testing.T) {
	w, _ := newVoiceWiringForTest(t)
	leg, err := voice.NewLocalLeg(voice.LocalLegConfig{Enabled: true}, voice.LocalDeps{
		Registry:   w.Registry,
		TextServer: w.TextServer,
		Manager:    w.Manager,
		Logger:     testLogger(t),
	})
	if err != nil {
		t.Fatalf("NewLocalLeg: %v", err)
	}
	w.Local = leg
	w.callEvents = voice.NewTelemetryRing(8, 4)

	state := newVoiceLinkState(w, nil, testLogger(t))
	deps := state.linkDeps()
	if deps.EventSink == nil {
		t.Fatal("production link state carries NO EventSink: the coordinator's ring hook stays nil and every emitLocked is a no-op")
	}

	// The sink must write the shared ring under the ccid the coordinator
	// resolves (the bound loop's ccid, or the link id while unbound).
	deps.EventSink("link-sink-pin", "floor_released", "drained")
	events, _, _, found := w.callEvents.Since("link-sink-pin", 0, 8)
	if !found || len(events) != 1 {
		t.Fatalf("ring rows = %d (found=%v), want exactly 1 appended through the link sink", len(events), found)
	}
	if events[0].Kind != "floor_released" || events[0].Reason != "drained" {
		t.Errorf("ring row = kind %q reason %q, want floor_released/drained", events[0].Kind, events[0].Reason)
	}
}
