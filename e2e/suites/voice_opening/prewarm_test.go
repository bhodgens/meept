//go:build e2e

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
	carrier.deliverHangup(s, warm)
	awaitLogLine(t, s, "voice call ended", 20*time.Second)
	carrier.connectChild(ctrlPath, 20*time.Second)
	// Cold opening line: the warm call's own prewarm already rendered it, and
	// this case measures the CP6 render lane doing the work with no pipeline.
	removeStoreClip(t, s, key)

	// ---- the real call's call.initiated IS the CP7 fire point ----
	// The render must land under the reserved prewarm call id, with the live
	// call still pre-answer: the answer hold (400 ms) is what the render
	// races, and the child exists (the idle child survives the warm call).
	const ccid = "cc-prewarm-1"
	carrier.deliverCallInitiated(s, ccid, "incoming")
	waitStoreKeys(t, s, map[string]bool{key: true}, 45*time.Second,
		"opening line rendered under the reserved prewarm call id, before the call is armed")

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

	carrier.dialMedia(s, ccid)
	awaitLogLine(t, s, "voice media: start frame", 20*time.Second)
	waitAudioPair(t, s, ccid)
	carrier.armCall(ccid)
	awaitLogLine(t, s, "voice wiring: talk loop armed", 20*time.Second)

	// The daemon's prewarm dispatch round-trips on the reserved id: the keys
	// line for that id is mirrored (class selector included) and the child's
	// CP6 render lane consumed the frame — either by rendering the miss or by
	// skipping an already-warm hit. Both prove the render ran with NO live
	// pipeline; clip_ready is child->daemon and never mirrored.
	keysIdx := carrier.awaitMirrored(prewarmID, `"event":"keys"`, 30*time.Second)
	keysLine := carrier.mirroredRawAt(keysIdx)
	if !strings.Contains(keysLine, `"clip_class":"ephemeral"`) {
		t.Errorf("prewarm keys line for %s does not carry clip_class=ephemeral: %s", prewarmID, keysLine)
	}
	carrier.awaitChildLogAny(prewarmID, 30*time.Second,
		"prewarm rendered key="+key, "render-skip key="+key)

	// ---- first final: the opening say is a store hit ----
	// CP3 only ever consults the opening pool for the FIRST dispatched final
	// of a call, so the branch cannot speak without one: the caller answers
	// the prewarmed line's question with the class it was authored for.
	//
	// The zero-Speak oracle is a DELTA across the final, not an absolute
	// count: the warm call's own CP7 pass rendered the line, the suite
	// deleted it to force the real call's cold render, so two renders of the
	// same text are legitimate BEFORE this point. What tier 1 promises is
	// that the branch say adds no synthesis of its own.
	synthBefore := tts.countFor(openingPrewarmLine)
	if synthBefore < 1 {
		t.Fatalf("the opening line was never rendered before the first final: %d synthesis requests", synthBefore)
	}
	carrier.childPrompt(ccid, "yes")
	// Selected by the C1 key: the lane filler say precedes the opening line
	// on the same final and carries its own clip_id.
	sayIdx := carrier.awaitMirrored(ccid, `"clip_id":"`+key+`"`, 30*time.Second)
	sayLine := carrier.mirroredRawAt(sayIdx)
	if !strings.Contains(sayLine, key) {
		t.Errorf("first say clip_id is not the prewarmed C1 key %s: %s", key[:12], sayLine)
	}
	playLog := carrier.awaitChildLog(ccid, `source=clip key="`+key+`"`, 30*time.Second)
	if strings.Contains(playLog, "source=live") {
		t.Errorf("child played the prewarmed line through live synthesis: %s", playLog)
	}
	// CP9 telemetry names the decision: the branch, not a turn, answered the
	// first final (names and counts only — never the line).
	awaitLogLine(t, s, "voice opening branch", 10*time.Second)
	// Zero Speak: the branch say adds NO synthesis of its own.
	if got := tts.countFor(openingPrewarmLine); got != synthBefore {
		t.Errorf("the opening branch synthesized the prewarmed line again: %d -> %d requests; a store hit must play from the cache", synthBefore, got)
	}

	carrier.deliverHangup(s, ccid)
}
