//go:build e2e && opening_pending

// T5 - F10 (CP6 + CP7 inbound fire point): prewarm render before the call.
//
// The point of the reserved call id is that a render can happen with NO live
// call pipeline. The suite drives the real inbound fire point (CP7: with
// voice.inbound.answer_hold_ms > 0 the daemon calls PrewarmAsync on
// call.initiated), so the sequence is:
//
//	warm call (spawns the shared child) -> hangup
//	  -> the opening line is already in the store, rendered under the
//	     reserved call id and NOT under any real ccid
//	real call -> arm -> first final "yes"
//	  -> the opening say carries that clip_id and the child plays it with
//	     source=clip (zero Speak: the fake TTS counter stays at the single
//	     render request)
//
// The assertions are contract quantities: the reserved prefix constant, the
// C1 key of the line, the store entry with its CP1 class + ref, and the TTS
// counter. Nothing here waits on a race between goroutines.
package voiceopening

import (
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voice"
)

const openingPrewarmLine = "pick up the line, this is the assistant."

func TestOpeningPrewarm(t *testing.T) {
	carrier := newFakeCarrier(t)
	tts := newFakeTTS(t)
	extras := map[string]any{
		"opening": map[string]any{
			"enabled":  true,
			"branches": map[string]any{"yes": []string{openingPrewarmLine}},
			"class":    "ephemeral",
		},
		"inbound": map[string]any{"answer_hold_ms": 400},
	}
	s, ctrlPath := bootOpeningStack(t, carrier, tts, extras)

	// CP6: the reserved call id prefix is a frozen wire value.
	if voice.PrewarmCallIDPrefix != "prewarm:" {
		t.Fatalf("voice.PrewarmCallIDPrefix = %q, want %q", voice.PrewarmCallIDPrefix, "prewarm:")
	}
	prewarmID := voice.PrewarmCallIDPrefix + "voice-fixture-employee"
	key := openingKey(t, openingPrewarmLine)

	// ---- warm call: spawn the shared child, then hang up ----
	const warm = "cc-prewarm-warm"
	carrier.deliverCallInitiated(s, warm, "incoming")
	carrier.dialMedia(s, warm)
	awaitLogLine(t, s, "voice media: start frame", 20*time.Second)

	// The render must land with NO live call left: the warm call is torn
	// down before the assertion runs.
	carrier.deliverHangup(s, warm)
	awaitLogLine(t, s, "voice call ended", 20*time.Second)
	waitStoreKeys(t, s, map[string]bool{key: true}, 45*time.Second,
		"opening line rendered under the reserved prewarm call id, after the call ended")

	meta, ok := readClipMeta(t, s, key)
	if !ok {
		t.Fatalf("no meta sidecar for prewarmed clip %s", key[:12])
	}
	if meta.Class != "ephemeral" {
		t.Errorf("prewarmed clip class = %q, want %q (voice.opening.class)", meta.Class, "ephemeral")
	}
	if meta.Ref != "voice-fixture-employee" {
		t.Errorf("prewarmed clip ref = %q, want the employee id %q (CP6: ref = call-id suffix)", meta.Ref, "voice-fixture-employee")
	}

	// ---- attach the mirror, then the real call ----
	carrier.connectChild(ctrlPath, 20*time.Second)
	const ccid = "cc-prewarm-1"
	carrier.deliverCallInitiated(s, ccid, "incoming")
	carrier.dialMedia(s, ccid)
	awaitLogLine(t, s, "voice media: start frame", 20*time.Second)
	carrier.armCall(ccid)
	awaitLogLine(t, s, "voice wiring: talk loop armed", 20*time.Second)

	// The daemon's prewarm dispatch round-trips on the reserved id: the
	// child sees clip_render for keys it already holds and answers
	// render-skip (its clip_ready path still fires; clip_ready is
	// child->daemon, so the child log is its observable).
	renderIdx := carrier.awaitMirrored(prewarmID, `"clip_render"`, 30*time.Second)
	renderLine := carrier.mirroredRawAt(renderIdx)
	if !strings.Contains(renderLine, key) {
		t.Fatalf("prewarm clip_render for %s does not carry the C1 key of %q (%s): %s",
			prewarmID, openingPrewarmLine, key[:12], renderLine)
	}
	if strings.Contains(renderLine, `"call_id":"`+ccid+`"`) {
		t.Fatalf("prewarm clip_render was addressed to the live call id %q; it must ride the reserved id %q", ccid, prewarmID)
	}
	carrier.awaitChildLog(prewarmID, "render-skip", 30*time.Second)

	// ---- first final: the opening say is a store hit ----
	sayIdx := carrier.awaitMirrored(ccid, `"clip_id":"`, 30*time.Second)
	sayLine := carrier.mirroredRawAt(sayIdx)
	if !strings.Contains(sayLine, key) {
		t.Errorf("first say clip_id is not the prewarmed C1 key %s: %s", key[:12], sayLine)
	}
	playLog := carrier.awaitChildLog(ccid, `source=clip key="`+key+`"`, 30*time.Second)
	if strings.Contains(playLog, "source=live") {
		t.Errorf("child played the prewarmed line through live synthesis: %s", playLog)
	}
	// Zero Speak: the only synthesis request for this text is the render.
	if got := tts.countFor(openingPrewarmLine); got != 1 {
		t.Errorf("tts requests for the prewarmed line = %d, want 1 (the prewarm render only); the call synthesized it again", got)
	}

	carrier.deliverHangup(s, ccid)
}
