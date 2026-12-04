package voicechild

// Bughunt 2026-12-04 C6 + C8 pins.
//
// C6: a FAILED flight owner's waiters must re-claim THROUGH the flight
// map, not render outside it — two concurrent waiters of the same failed
// key must still produce exactly one retry synthesis.
//
// C8: the greeting echo rescue must require the answer-class provenance
// marker — a 2-token GARBLED greeting echo ("hello live", "what help")
// fuzzy-matches the greeting at >= threshold and must still DROP, while
// every real answer ("yeah here", "im here") still rescues.

import (
	"context"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/voice/clipstore"
	"github.com/bhodgens/meept/internal/voiceframe"
)

// TestFailedOwnerWaitersSingleFlight is the C6 pin: TWO concurrent waiters
// join a flight whose owner FAILS before Put. Exactly ONE waiter becomes
// the retry owner and re-speaks; the other re-joins and serves the retry
// owner's Put. RED before C6: both waiters rendered outside the flight
// map and the text was synthesized twice (owner fail + 2 waiter renders
// = 2 speaks after the failure).
func TestFailedOwnerWaitersSingleFlight(t *testing.T) {
	f := newFlightFixture(t)

	const callID = PrewarmCallIDPrefix + "emp-c6"
	f.stashKeys(t, callID)

	const text = "Let me grab that detail for you."
	key := clipstore.ClipKey(text, "qwen3", "", "vivian", nil)
	spec := voiceframe.ClipSpec{Key: key, Text: text}
	// Gate FIRST (the owner's Speak holds it, so the flight stays live),
	// fail SECOND (armed while the Speak holds the gate — the fail check
	// runs after the gate opens, hitting THAT Speak). Deterministic
	// owner-failure while both waiters sit in the flight.
	f.tts.armGate(text)

	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); f.renderPrewarmClipFlightedFor(callID, spec) }()
	// Both waiters launch up front: they join the owner's live flight and
	// block. waitFlightJoined then proves the overlap in flight (waiters
	// >= 1) before the fail is armed against the gate-held Speak.
	for i := 0; i < 2; i++ {
		go func() { defer wg.Done(); f.renderPrewarmClipFlightedFor(callID, spec) }()
	}
	if !f.waitFlightJoined(key) {
		f.tts.openGate()
		wg.Wait()
		t.Fatalf("waiter never joined the flight (setup broken)")
	}
	f.tts.armFail(text)
	f.tts.openGate()
	wg.Wait()

	// Owner fail (1) + exactly ONE retry render = 2 speaks total. A third
	// speak is the C6 double-synth shape (two waiters both rendering
	// outside the flight map).
	speaks := f.tts.countFor(text)
	if speaks != 2 {
		t.Fatalf("text synthesized %d times after a failed owner with 2 concurrent waiters; want exactly 2 (owner fail + ONE retry) — C6 double-synth shape", speaks)
	}
	if !f.store.Has(key) {
		t.Fatalf("retry render did not Put the clip")
	}
	if left := f.leakedFlights(); left != 0 {
		t.Fatalf("flight map leaked %d keys after the failure cascade", left)
	}
}

// renderPrewarmClipFlightedFor drives the prewarm-lane render entry with
// a fresh TTS holder (the production per-pass shape).
func (f *flightFixture) renderPrewarmClipFlightedFor(callID string, spec voiceframe.ClipSpec) bool {
	tts := f.tts
	var provider TTSProvider = tts
	identity, ok := f.child.prewarmKeysFor(callID)
	if !ok {
		identity = KeysFrame{}
	}
	return f.child.renderPrewarmClipFlighted(context.Background(), f.store, identity, callID, "ref", &provider, spec)
}

// echoRescueDecisionFor drives echoDropLocked's rescue decision over a
// REAL fixture pipeline: arm the opening lane, speak the greeting into the
// echo window, then classify the final under playMu (the production
// predicate, not a re-implementation).
func echoRescueDecisionFor(t *testing.T, greeting, final string) bool {
	t.Helper()
	const ccid = "greet-c8"
	d, child, p, _, _, stt := newRMSChild(t, ccid, true, rmsThresh)
	_ = d
	_ = stt
	// The pipeline exists after setup; arm the opening lane through the
	// production keys-decode path BEFORE the greeting is spoken (the same
	// order the 215 fixture uses).
	armOpeningKeys(t, child, ccid, true)
	gate := newChunkedTTS(quietSample, 12)
	swapTTS(p, gate)
	defer close(gate.park)
	if err := child.handleSay(voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSay, Text: greeting}); err != nil {
		t.Fatalf("handleSay: %v", err)
	}
	waitFor(t, func() bool { return p.isSpeaking() })

	p.playMu.Lock()
	armed := p.openingArmed
	first := p.firstSayText
	defer p.playMu.Unlock()
	if !armed || first == "" {
		t.Fatalf("test setup: opening lane not armed (armed=%v firstSay=%q) — keys line did not reach the pipeline", armed, first)
	}
	// The rescue decision is the NOT-drop branch: echoDropLocked returning
	// false after the greeting-only match means "rescue" (dispatch).
	return !p.echoDropLocked(final)
}

// TestEchoRescueRequiresAnswerClassMarker is the C8 pin: with the opening
// lane armed and ONLY the greeting in the window, a 2-token garbled
// greeting echo ("hello live" — 0.625 >= 0.6 threshold) still DROPS
// (no answer-class token), while the real answer class ("yeah here",
// "im here") still RESCUES. The rescue band no longer sits exactly on the
// provenance floor.
func TestEchoRescueRequiresAnswerClassMarker(t *testing.T) {
	const greeting = greeting215 // "Hello, I'm here. What can I do for you?"

	// Pure predicate table over echoDropLocked's rescue decision: build a
	// fixture pipeline, arm the lane, speak the greeting, then classify.
	cases := []struct {
		final   string
		wantRes bool // true = rescue (dispatch), false = drop
	}{
		// Real answer class: rescued (the #215 pin must not break).
		{"Yeah, I'm here.", true},
		{"im here", true},
		{"speaking", true},
		{"yes", true},
		// Garbled 2-token greeting echoes: DROPPED (the C8 fix — these
		// fuzzy-match the greeting >= threshold with zero answer-class
		// tokens; pre-C8 they dispatched as user speech).
		{"hello live", false},
		{"what help", false},
		{"line here what", false},
		// Full verbatim greeting echo: still dropped (long-echo pin).
		{"hello I'm here what can I do", false},
	}
	for _, tc := range cases {
		got := echoRescueDecisionFor(t, greeting, tc.final)
		if got != tc.wantRes {
			t.Errorf("final %q: rescue = %v, want %v", tc.final, got, tc.wantRes)
		}
	}
}
