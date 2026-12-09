package voicechild

// MED-1 + MED-2 pins (bughunt 2026-12-04 C, fixer 5): the echo gate's
// playback-timing evidence must survive a BARGE-IN. The barge-in stop
// sites (noteBargeIn / omniNoteBargeIn / the RMS latch trip) and clear()
// itself must leave lastSelfAudioAt stamped at the stop, or the
// subsequent echo-tail window has NO timing evidence (only the stale
// stream-START stamp survives — the aborted playbackStream's deferred
// reset skips itself on the gen mismatch clear() bumped) and the
// self-answer loop re-opens (contradicting commit a0d0050bd's message).
//
// Pins assert the GATED OUTCOME (echo dropped / kept), never internals.
import (
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voiceframe"
)

// startSpeakingSay drives one say through handleSay with a PARKED chunked
// TTS so the pipeline is genuinely live (playbackStream stamped
// speaking=true and lastSelfAudioAt at the stream start). Returns the
// gate the caller must close for teardown.
func startSpeakingSay(t *testing.T, ccid string, d *fakeDaemon, child *Child, p *pipeline, text string) *chunkedTTS {
	t.Helper()
	gate := newChunkedTTS(quietSample, 12)
	swapTTS(p, gate)
	last := true
	if err := child.handleSay(voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSay, Text: text, Last: &last}); err != nil {
		t.Fatalf("handleSay: %v", err)
	}
	waitFor(t, func() bool { return p.isSpeaking() })
	return gate
}

// TestBargeInDuringSelfAudioKeepsEchoTailGated (MED-1): self-audio is
// playing, a caller final barge-ins (interrupt emitted, playback stopped
// via clear), and then — INSIDE the 2 s echo tail — whisper re-hears the
// agent's own sentence. That echo final must DROP (the timing evidence
// from the just-interrupted playback is fresh). Red-proof: remove the
// stop-site stamps (noteBargeIn / clear) and the tail has only the
// stream-START stamp; a say parked long enough past it makes this FAIL
// on the un-gated (dispatch) behavior.
func TestBargeInDuringSelfAudioKeepsEchoTailGated(t *testing.T) {
	const ccid = "echobar1"
	d, child, p, _, _, stt := newRMSChild(t, ccid, true, rmsThresh)

	const agentLine = "the weather today is definitely sunny"
	gate := startSpeakingSay(t, ccid, d, child, p, agentLine)
	defer close(gate.park)

	// Real barge-in shape: a human final arrives while playback is live
	// (C5 speaking-final path) -> interrupt + the daemon's clear. The
	// park exceeds echoPlaybackTail (2 s) past the stream-START stamp so
	// the ONLY timing evidence at the echo final is the stop stamp the
	// barge-in sites lay down — with the fix disabled, the evidence is
	// the stale start stamp (past the tail) and the echo final escapes
	// (red-proven). The echo final below lands well within the tail of
	// the STOP itself.
	time.Sleep(2100 * time.Millisecond)
	stt.emit(Transcript{Text: "actually I need something else entirely", Final: true})
	var sawInterrupt bool
	for i := 0; i < 2; i++ {
		f := d.waitFrame(t)
		if f.Event == voiceframe.EventInterrupt {
			sawInterrupt = true
		}
	}
	if !sawInterrupt {
		t.Fatal("barge-in final never emitted the interrupt (fixture broken)")
	}
	// The daemon's clear-for-barge-in reply (routeFrame parity) through
	// the REAL dispatch seam, same shape as callerhot_gate_test.go.
	child.handleClear(voiceframe.Frame{CallID: ccid, Event: voiceframe.EventClear})
	waitFor(t, func() bool { return !p.isSpeaking() })

	// WITHIN the echo tail of the just-interrupted self-audio: whisper
	// re-hears the agent's own sentence (garbled tail, the fuzzy lane).
	// The final's arrival is placed at tail-MINUS-EPSILON on the INJECTED
	// echo clock (anchored to real time captured after the stop — the
	// stamps stay on the real clock, only the window comparison is
	// seamable), so the gated side of the wall is deterministic instead
	// of racing the 2 s wall on a raw sleep. The anchor stays EXTERNAL
	// (captured here, not read from lastSelfAudioAt) so the pin's
	// red-proof survives: if the barge-in stop stamps were removed, the
	// only evidence would be the 2.1-s-stale stream-START stamp and this
	// anchor-minus-stamp gap exceeds the tail — the final would dispatch
	// and the pin would fail on the un-gated behavior, exactly as before.
	stopRef := time.Now()
	p.playMu.Lock()
	p.echoNow = func() time.Time { return stopRef.Add(echoPlaybackTail - 500*time.Millisecond) }
	p.playMu.Unlock()
	stt.emit(Transcript{Text: "the weather today is definitely sunney", Final: true})
	time.Sleep(200 * time.Millisecond) // a leaked final would dispatch by now

	if n := countQueuedPrompts(d); n != 0 {
		t.Fatalf("post-barge-in echo final dispatched %d prompt(s), want 0 (the barge-in stop must keep the echo tail gated — MED-1)", n)
	}
}

// TestEchoTailExpiredAfterBargeInDispatches (the non-vacuous half of the
// timing gate): the SAME echo-shaped final arriving AFTER the 2 s tail
// expired must DISPATCH — a human retry that shares vocabulary with the
// reply is not an echo. This is the pre-a0d0050bd behavior pinned so the
// gate cannot silently widen into drop-everything-that-matches.
func TestEchoTailExpiredAfterBargeInDispatches(t *testing.T) {
	const ccid = "echobar2"
	d, child, p, _, _, stt := newRMSChild(t, ccid, true, rmsThresh)

	const agentLine = "the weather today is definitely sunny"
	gate := startSpeakingSay(t, ccid, d, child, p, agentLine)
	defer close(gate.park)

	stt.emit(Transcript{Text: "actually I need something else entirely", Final: true})
	for i := 0; i < 2; i++ {
		_ = d.waitFrame(t) // interrupt + prompt for the human barge-in final
	}
	child.handleClear(voiceframe.Frame{CallID: ccid, Event: voiceframe.EventClear})
	waitFor(t, func() bool { return !p.isSpeaking() })

	// PAST the echo tail (echoPlaybackTail = 2 s, measured from the STOP
	// stamp the barge-in sites lay down): the final's arrival is placed
	// at tail-PLUS-EPSILON on the INJECTED echo clock (again anchored to
	// real time captured after the stop), so the expired side of the wall
	// is deterministic instead of sleeping 2.3 s of wall and racing
	// scheduler slippage at exactly the boundary. Neutralization
	// red-proof: revert the echoClock() call at the comparison site back
	// to raw time.Now and this pin FAILS — the raw now is milliseconds
	// past the stop stamp, inside the tail, so the echo final is gated
	// and never reaches the prompt this test demands.
	stopRef := time.Now()
	p.playMu.Lock()
	p.echoNow = func() time.Time { return stopRef.Add(echoPlaybackTail + 500*time.Millisecond) }
	p.playMu.Unlock()
	stt.emit(Transcript{Text: "the weather today is definitely sunney", Final: true})
	f := d.waitFrame(t)
	if f.Event != voiceframe.EventPrompt {
		t.Fatalf("expired-tail echo-shaped final = %q, want prompt (no timing evidence = NOT gated)", f.Event)
	}
}

// TestEchoWithoutPlaybackEvidenceNotGated (MED-2, non-vacuity pin): a
// final that matches the echo window but arrives with ZERO playback-
// timing evidence (never any self audio, or long past it) must NOT be
// gated — the pre-timing-gate behavior that keeps the gate from becoming
// drop-on-match. Fixture drives echoDropLocked directly on an idle
// pipeline so no playback ever stamped the evidence.
func TestEchoWithoutPlaybackEvidenceNotGated(t *testing.T) {
	const ccid = "echobar3"
	_, _, p, _, _, _ := newRMSChild(t, ccid, true, rmsThresh)

	p.playMu.Lock()
	defer p.playMu.Unlock()
	if !p.lastSelfAudioAt.IsZero() || p.speaking {
		t.Fatal("fixture precondition: idle pipeline must carry zero timing evidence")
	}
	p.echoWin.add("the weather today is definitely sunny")
	if p.echoDropLocked("the weather today is definitely sunney") {
		t.Fatal("echo-window match WITHOUT playback timing evidence was gated; the gate must stay non-vacuous (match alone is not echo)")
	}
}

// TestEchoWithFreshPlaybackEvidenceGated (MED-2, the positive pin):
// fresh timing evidence (playback stopped inside the tail) turns the
// same match into a DROP. Red-proof for the whole MED-1 fix: disable the
// barge-in/clear stop-site stamps and drive this after a barge-in — the
// evidence is stale-past-tail and the match survives (the gated pin
// fails), proving the stamps are load-bearing.
func TestEchoWithFreshPlaybackEvidenceGated(t *testing.T) {
	const ccid = "echobar4"
	_, _, p, _, _, _ := newRMSChild(t, ccid, true, rmsThresh)

	p.playMu.Lock()
	defer p.playMu.Unlock()
	// Simulate the barge-in stop exactly as the fixed stop sites leave
	// the pipeline: speaking=false, lastSelfAudioAt stamped at the stop.
	p.speaking = false
	p.stampSelfAudioStopLocked()
	p.echoWin.add("the weather today is definitely sunny")
	if !p.echoDropLocked("the weather today is definitely sunney") {
		t.Fatal("echo-window match WITH fresh playback timing evidence was NOT gated (timing evidence lost — MED-1 regression)")
	}
}

// TestEchoDroppedFrameReachesRingAndRender (MED-2, chain pin): the child
// emits the additive echo_dropped frame through the REAL emitter seam,
// the frame arrives on the child->daemon text socket, and the frame's
// event constant is exactly the kind the daemon wiring classifies into
// the operator ring (internal/daemon/voice_wiring.go:1393) and the CLI
// render surface reads (cmd/meept/voice.go:1665 — pure function pinned
// in-package there; here we pin the frame side of the chain end-to-end
// through the real Child).
func TestEchoDroppedFrameReachesRingAndRender(t *testing.T) {
	const ccid = "echobar5"
	d, child, p, _, _, stt := newRMSChild(t, ccid, true, rmsThresh)

	gate := startSpeakingSay(t, ccid, d, child, p, "the weather today is definitely sunny")
	defer close(gate.park)

	// The real drop path (consumeTranscripts echo branch) emits the
	// frame: whisper re-hears the agent's sentence during playback.
	stt.emit(Transcript{Text: "the weather today is definitely sunney", Final: true})
	f := d.waitFrame(t)
	if f.Event != voiceframe.EventEchoDropped {
		t.Fatalf("frame = %q, want %q (echo_dropped must ride the real child emitter)", f.Event, voiceframe.EventEchoDropped)
	}
	if f.CallID != ccid {
		t.Fatalf("frame call_id = %q, want %q (C1: every frame carries call_id)", f.CallID, ccid)
	}
	if f.Text == "" {
		t.Fatal("echo_dropped frame carried no preview text (false-rejection visibility is the point)")
	}
	// The daemon-side classification constants this frame must match:
	// voice_wiring.go:1393 case voiceframe.EventEchoDropped -> ring Kind
	// = the event value; cmd/meept/voice.go:1665 case "echo_dropped"
	// renders it. Pin the literal equality so a constant rename breaks
	// HERE (both consumers), not silently in the operator feed.
	if string(voiceframe.EventEchoDropped) != "echo_dropped" {
		t.Fatalf("EventEchoDropped constant = %q; the ring classification (internal/daemon/voice_wiring.go:1393) and the render case (cmd/meept/voice.go:1665) match the literal %q", voiceframe.EventEchoDropped, "echo_dropped")
	}
}
