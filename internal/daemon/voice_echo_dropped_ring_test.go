package daemon

// MED-2 chain pin (bughunt 2026-12-04 C, fixer 5): the child's additive
// echo_dropped frame (one STT final dropped as a suspected agent echo)
// must be classified by routeFrame into the operator telemetry ring —
// the case at voice_wiring.go:1393 (EventHaruSaid / EventSttDeaf /
// EventEchoDropped). Emitter: the child's consumeTranscripts echo branch
// (internal/voicechild, pinned there through the real Child in
// TestEchoDroppedFrameReachesRingAndRender). Render: the CLI's pure
// voiceEventRender echo_dropped case (cmd/meept/voice.go:1665, pinned
// in-package there). This file pins the MISSING middle: ring
// classification. Red-proof: removing the echo_dropped case arm leaves
// the ring empty and this fails.
import (
	"testing"

	"github.com/bhodgens/meept/internal/voice"
	"github.com/bhodgens/meept/internal/voiceframe"
)

func TestRouteFrameEchoDroppedReachesRing(t *testing.T) {
	w, _ := newVoiceWiringForTest(t)
	w.callEvents = voice.NewTelemetryRing(8, 4)
	const ccid = "cc-echo-ring"
	w.routeFrame(voice.Frame{
		CallID: ccid,
		Event:  voiceframe.EventEchoDropped,
		Text:   "yeah here",
	})
	evs, _, _, found := w.callEvents.Since(ccid, 0, 0)
	if !found {
		t.Fatal("echo_dropped ring never created — routeFrame did not classify the frame (operator feed shows silence where the echo guard spoke)")
	}
	if len(evs) != 1 {
		t.Fatalf("ring holds %d events, want 1: %+v", len(evs), evs)
	}
	if evs[0].Kind != string(voiceframe.EventEchoDropped) {
		t.Errorf("ring kind = %q, want %q (verbatim event value: the render case matches this literal)", evs[0].Kind, voiceframe.EventEchoDropped)
	}
	if evs[0].Text != "yeah here" {
		t.Errorf("ring text = %q, want the dropped final's preview carried verbatim (false-rejection visibility)", evs[0].Text)
	}
}
