package voicechild

// Issue #215 pins: the default greeting's wording ("...I'm here...")
// must not make the echo guard drop the affirmative the opening branch
// waits for ("Yeah, I'm here."). The rescue lives in echoDropLocked and
// is armed ONLY by the opening_armed keys selector: with the selector
// absent (every legacy line, every lane-off call) the window behaves
// byte-identically to pre-change. Fixture style per
// pipeline_echo_test.go (newRMSChild + chunkedTTS + recordingSTT).

import (
	"log/slog"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voiceframe"
)

// armOpeningKeys applies an opening-armed keys line to a fixture
// pipeline (the production decode path, not a struct poke).
func armOpeningKeys(t *testing.T, child *Child, ccid string, armed bool) {
	t.Helper()
	line := `{"call_id":"` + ccid + `","event":"keys","stt_key":"stt-secret","tts_key":"tts-secret","opening_armed":`
	if armed {
		line += "true"
	} else {
		line += "false"
	}
	line += "}"
	if err := child.handleKeysFrame(line); err != nil {
		t.Fatalf("handleKeysFrame: %v", err)
	}
}

const greeting215 = "Hello, I'm here. What can I do for you?"

// TestGreetingEchoRescueArmed: opening lane armed + the greeting spoken
// first -> the caller's "Yeah, I'm here." (2 provenance tokens, fuzzy-
// matched ONLY by the greeting entry) DISPATCHES instead of echoing-
// dropping (the live ccid local-bfb7c5fe0ab96da5 shape).
func TestGreetingEchoRescueArmed(t *testing.T) {
	const ccid = "greet215a"
	const chunks = 12
	d, child, p, _, _, stt := newRMSChild(t, ccid, true, rmsThresh)
	armOpeningKeys(t, child, ccid, true)
	capLog := newCaptureLogger()
	p.logger = slog.New(slog.NewTextHandler(&captureWriter{c: capLog}, nil))

	gate := newChunkedTTS(quietSample, chunks)
	swapTTS(p, gate)
	defer close(gate.park)
	if err := child.handleSay(voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSay, Text: greeting215}); err != nil {
		t.Fatalf("handleSay: %v", err)
	}
	waitFor(t, func() bool { return p.isSpeaking() })
	p.playMu.Lock()
	first := p.firstSayText
	armed := p.openingArmed
	p.playMu.Unlock()
	if !armed || first != "hello, i'm here. what can i do for you?" {
		t.Fatalf("greeting/lane bookkeeping wrong: armed=%v firstSay=%q", armed, first)
	}

	stt.emit(Transcript{Text: "Yeah, I'm here.", Final: true})
	f := d.waitFrame(t) // C5 interrupt for a speaking final
	if f.Event != voiceframe.EventInterrupt {
		t.Fatalf("frame = %q, want interrupt", f.Event)
	}
	f = d.waitFrame(t)
	if f.Event != voiceframe.EventPrompt {
		t.Fatalf("frame = %q, want the rescued affirmative to dispatch as a prompt", f.Event)
	}
	if capLog.contains("echo final dropped") {
		t.Fatalf("rescued affirmative still echo-dropped; log:\n%s", capLog.everything())
	}
}

// TestGreetingEchoRescueLaneOff: the SAME shapes with opening_armed
// absent (legacy keys line) keep today's bytes — "Yeah, I'm here."
// fuzzy-matches the greeting (0.625 >= threshold) and still DROPS.
// Proves the rescue cannot fire on a non-opening call.
func TestGreetingEchoRescueLaneOff(t *testing.T) {
	const ccid = "greet215b"
	const chunks = 12
	d, child, p, _, _, stt := newRMSChild(t, ccid, true, rmsThresh)
	capLog := newCaptureLogger()
	p.logger = slog.New(slog.NewTextHandler(&captureWriter{c: capLog}, nil))

	gate := newChunkedTTS(quietSample, chunks)
	swapTTS(p, gate)
	defer close(gate.park)
	if err := child.handleSay(voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSay, Text: greeting215}); err != nil {
		t.Fatalf("handleSay: %v", err)
	}
	waitFor(t, func() bool { return p.isSpeaking() })

	stt.emit(Transcript{Text: "Yeah, I'm here.", Final: true})
	time.Sleep(1200 * time.Millisecond) // past the confirm window: a dispatch would have emitted by now
	if n := countQueuedPrompts(d); n != 0 {
		t.Fatalf("lane-off greeting echo dispatched %d prompt frame(s), want 0 (byte-identity)", n)
	}
	if !capLog.contains("echo final dropped") {
		t.Fatalf("lane-off drop INFO missing; got:\n%s", capLog.everything())
	}
}

// TestGreetingRescueLongEchoStillDrops: with the lane armed, a final
// that echoes the greeting VERBATIM (>= 3 provenance tokens) is still
// self-speech and drops — the rescue band is the short answer class
// only, the self-answer loop stays closed.
func TestGreetingRescueLongEchoStillDrops(t *testing.T) {
	const ccid = "greet215c"
	const chunks = 12
	d, child, p, _, _, stt := newRMSChild(t, ccid, true, rmsThresh)
	armOpeningKeys(t, child, ccid, true)
	capLog := newCaptureLogger()
	p.logger = slog.New(slog.NewTextHandler(&captureWriter{c: capLog}, nil))

	gate := newChunkedTTS(quietSample, chunks)
	swapTTS(p, gate)
	defer close(gate.park)
	if err := child.handleSay(voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSay, Text: greeting215}); err != nil {
		t.Fatalf("handleSay: %v", err)
	}
	waitFor(t, func() bool { return p.isSpeaking() })

	stt.emit(Transcript{Text: "hello I'm here what can I do", Final: true})
	time.Sleep(1200 * time.Millisecond)
	if n := countQueuedPrompts(d); n != 0 {
		t.Fatalf("full-greeting echo dispatched %d prompt frame(s), want 0 (rescue band = short answers only)", n)
	}
	if !capLog.contains("echo final dropped") {
		t.Fatalf("full-greeting echo drop INFO missing; got:\n%s", capLog.everything())
	}
}

// TestGreetingRescueNonGreetingEchoStillDrops: with the lane armed, a
// match supported by a NON-greeting entry (a mid-call answer echo)
// still drops — attribution, not blanket greeting amnesty.
func TestGreetingRescueNonGreetingEchoStillDrops(t *testing.T) {
	const ccid = "greet215d"
	const chunks = 12
	d, child, p, _, _, stt := newRMSChild(t, ccid, true, rmsThresh)
	armOpeningKeys(t, child, ccid, true)
	capLog := newCaptureLogger()
	p.logger = slog.New(slog.NewTextHandler(&captureWriter{c: capLog}, nil))

	gate := newChunkedTTS(quietSample, chunks)
	swapTTS(p, gate)
	defer close(gate.park)
	if err := child.handleSay(voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSay, Text: greeting215}); err != nil {
		t.Fatalf("handleSay (greeting): %v", err)
	}
	// A second sentence enters the window and echoes the affirmative
	// wording itself: the match is NOT greeting-only.
	if err := child.handleSay(voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSay, Text: "yeah here you go right away"}); err != nil {
		t.Fatalf("handleSay (answer): %v", err)
	}
	waitFor(t, func() bool { return p.isSpeaking() })

	stt.emit(Transcript{Text: "yeah here you go right", Final: true})
	time.Sleep(1200 * time.Millisecond)
	if n := countQueuedPrompts(d); n != 0 {
		t.Fatalf("non-greeting echo dispatched %d prompt frame(s), want 0", n)
	}
	if !capLog.contains("echo final dropped") {
		t.Fatalf("non-greeting echo drop INFO missing; got:\n%s", capLog.everything())
	}
}
