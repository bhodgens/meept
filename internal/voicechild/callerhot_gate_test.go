package voicechild

// Phase-0 gate tests for the caller-hot evidence gate (branch
// 20261128-voice-turn-streaming / 01-turn-boundary). TEST-ONLY: these freeze
// the intended behavior BEFORE the implementation leaves land. They are
// expected to be RED for missing-symbol reasons (KeysFrame.CallerHotMs /
// pipeline.callerHotMs / pipeline.callerHotLocked) until leaves 02 (wire)
// and 01 (behavior) merge, then GREEN without edits.
//
// Contract pinned here (F1-F5 of the branch Test Gate matrix):
//   F1: a barge-in/live-playback FINAL whose mic evidence shows the caller
//       was hot within the hold window is NOT dispatched on arrival - the
//       fragment merges into the SAME pending buffer and rides the confirm
//       timer / quiet edge.
//   F2: a cold-mic FINAL dispatches immediately, reason "barge-in-final"
//       byte-identical to today (zero added latency).
//   F3: caller_hot_ms == 0 disables the gate entirely (today's bytes).
//   F4: a whole-residue exempt phrase and the consecutive-hold cap keep the
//       fast path; the 8 s age cap stays the backstop.
//   F5: a hold logs one INFO "voice child: caller_hot_hold" line carrying
//       the ccid, a <=80-rune fragment preview, and the mic age in ms.
//   OQ1: a daemon clear frame after a hold must NOT lose the caller's held
//       text - the merged buffer survives and dispatches on the timer.
//
// Fixtures reuse the bargein_rms_test.go / pipeline_turnaggregate_test.go
// fake-daemon + recordingSTT harness (no parallel universe): finals are
// injected through the recording STT lane and prompts are captured off the
// fake daemon's decoded frame FIFO. Confirm-timer closures are fired by
// hand (no real-time sleeps >100 ms). Caller-hot evidence is stamped via
// noteMicEnergy with a real loud PCM chunk, exactly as pumpAudioIn does.

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voiceframe"
)

// newCallerHotHarness starts a child + recordingSTT pipeline over the real
// fake-daemon transport (bargein_rms_test.go style) and returns the pipeline,
// the fake daemon, the scripted STT lane, and an INFO-log capture sink.
// The confirm window is deliberately long so dispatch is driven by the
// explicit fireConfirm() helper, never by wall-clock timer expiry.
func newCallerHotHarness(t *testing.T) (*pipeline, *fakeDaemon, *recordingSTT, *captureLogger) {
	t.Helper()
	const ccid = "callerhot"
	const confirmMs = 2000 // long: the tests fire the timer closure by hand

	dir := shortTempDir(t)
	d := newFakeDaemon(t, dir)
	d.listenPair(ccid)
	child := newTestChild(t, d, "tok-callerhot")
	stt := newRecordingSTT()
	child.SetProviderFactories(
		func(cfg ProviderConfig, key string) (STTProvider, error) { return stt, nil },
		func(cfg ProviderConfig, key string) (TTSProvider, error) { return stubTTS{}, nil },
	)
	runDone := make(chan error, 1)
	go func() { runDone <- child.Run(context.Background()) }()
	childConn := d.serveText()
	d.sendLine(childConn, voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSetup, Codec: "L16", SampleRate: 16000})
	in, out := d.acceptAll(ccid)
	t.Cleanup(func() {
		_ = in.Close()
		_ = out.Close()
	})
	waitFor(t, func() bool { return child.pipelineCount() == 1 })
	p, ok := child.getPipeline(ccid)
	if !ok {
		t.Fatalf("pipeline %s missing after setup", ccid)
	}

	capLog := newCaptureLogger()
	p.logger = slog.New(slog.NewTextHandler(&captureWriter{c: capLog}, &slog.HandlerOptions{Level: slog.LevelInfo}))
	sendRaw(t, childConn, `{"call_id":"`+ccid+`","event":"keys","stt_key":"stt-secret","tts_key":"tts-secret","turn_confirm_ms":`+itoaTest(confirmMs)+`}`)
	t.Cleanup(func() {
		if err := childConn.Close(); err != nil {
			t.Errorf("close child conn: %v", err)
		}
		if runErr := <-runDone; runErr != nil {
			t.Errorf("Run returned error on close: %v", runErr)
		}
	})
	waitFor(t, func() bool { return stt.streamCalls() == 1 })

	// Local-leg RMS floor: noteMicEnergy stamps only above bargeInRms/4.
	p.local = true
	p.bargeInRms = 3000
	return p, d, stt, capLog
}

// setCallerHotMs installs the resolved caller-hot window exactly where leaf
// 02's KeysFrame.CallerHotMs lands on the pipeline (p.callerHotMs). It also
// pins the interface contract: a zero/absent selector leaves the gate off.
func setCallerHotMs(p *pipeline, ms int) {
	p.playMu.Lock()
	p.callerHotMs = ms
	p.playMu.Unlock()
}

// pinCallerHotReader compiles only when leaf 01 lands the documented reader
// signature. It is a compile-time interface pin, never called at runtime,
// so it carries no lock-semantics assumption (the contract comment says
// "playMu held"; the implementation may or may not take the lock itself).
func pinCallerHotReader(p *pipeline, now time.Time) bool {
	return p.callerHotLocked(now)
}

// Reference the pin so package-level unused checks stay quiet; it is never
// invoked at runtime.
var _ = pinCallerHotReader

// feedHotMic stamps caller-hot evidence through the REAL signal path:
// noteMicEnergy with a full-size, above-floor PCM chunk (pumpAudioIn's
// helper), backdated to `age` before now via a direct lastMicLoudAt write
// under playMu, so the hold-window math is deterministic.
func feedHotMic(t *testing.T, p *pipeline, age time.Duration) {
	t.Helper()
	chunk := make([]byte, 640)
	for i := 0; i+1 < len(chunk); i += 2 {
		chunk[i] = 0x00
		chunk[i+1] = 0x30 // 0x3000 = 12288, far above the 750 floor
	}
	p.noteMicEnergy(chunk)
	p.playMu.Lock()
	stamped := !p.lastMicLoudAt.IsZero()
	p.lastMicLoudAt = time.Now().Add(-age)
	p.playMu.Unlock()
	if !stamped {
		t.Fatalf("fixture invariant: loud chunk did not stamp lastMicLoudAt")
	}
}

// setLivePlayback makes the barge-in-final branch (speaking || latched)
// govern the next final, exactly as a live say does in production.
func setLivePlayback(p *pipeline) {
	p.playMu.Lock()
	p.speaking = true
	p.interrupted = false
	p.playMu.Unlock()
}

// setColdMic clears the caller-hot evidence stamp (never spoke recently).
func setColdMic(p *pipeline) {
	p.playMu.Lock()
	p.lastMicLoudAt = time.Time{}
	p.playMu.Unlock()
}

// fireConfirm fires the live confirm-timer closure by hand under playMu
// capture of its seq (the mic-hold bound test's "fire" helper). The window
// itself stays armed so no wall-clock wait is needed.
func fireConfirm(p *pipeline) {
	p.playMu.Lock()
	seq := p.pendingFinalSeq
	p.playMu.Unlock()
	p.finalConfirmFired(seq)
}

// assertNoImmediatePrompt pins that no final prompt fired yet.
func assertNoImmediatePrompt(t *testing.T, d *fakeDaemon, msg string) {
	t.Helper()
	time.Sleep(40 * time.Millisecond) // dispatch is inline on the arrival goroutine
	if n := countQueuedPrompts(d); n != 0 {
		t.Fatalf("%s: %d prompt frame(s) dispatched immediately", msg, n)
	}
}

// waitPrompt waits for one final prompt with `want` text; returns the
// dispatch reason captured from the aggregated-dispatch INFO telemetry.
func waitPrompt(t *testing.T, d *fakeDaemon, capLog *captureLogger, want string) string {
	t.Helper()
	waitFor(t, func() bool { return countQueuedPrompts(d) >= 1 })
	frames := popPrompts(d)
	for _, f := range frames {
		if f.Last != nil && *f.Last && f.Text == want {
			return lastLogReason(capLog)
		}
	}
	t.Fatalf("no final prompt %q in captured frames: %+v", want, frames)
	return ""
}

// finalPromptTexts drains the FIFO and returns every final prompt text.
func finalPromptTexts(t *testing.T, d *fakeDaemon) []string {
	t.Helper()
	waitFor(t, func() bool { return countQueuedPrompts(d) >= 1 })
	var out []string
	for _, f := range popPrompts(d) {
		if f.Last != nil && *f.Last {
			out = append(out, f.Text)
		}
	}
	return out
}

// lastLogReason returns the reason= value on the last telemetry line that
// carries one (barge-in-final / confirm-window / aggregation-cap).
func lastLogReason(capLog *captureLogger) string {
	best := ""
	for _, line := range strings.Split(capLog.everything(), "\n") {
		if i := strings.Index(line, "reason="); i >= 0 {
			rest := line[i+len("reason="):]
			if end := strings.IndexAny(rest, " \t"); end >= 0 {
				rest = rest[:end]
			}
			best = rest
		}
	}
	return best
}

// --- F1: hot final held and merged ---

// TestCallerHotHoldsFinal (F1): a live-playback final arriving while the
// caller was hot 150 ms ago (inside the 300 ms hold) must NOT dispatch on
// arrival. It sits in the pending buffer and the confirm timer dispatches it.
func TestCallerHotHoldsFinal(t *testing.T) {
	p, d, stt, capLog := newCallerHotHarness(t)
	setCallerHotMs(p, 300)
	setLivePlayback(p)
	feedHotMic(t, p, 150*time.Millisecond)

	stt.emit(Transcript{Text: "Hey, I", Final: true})
	waitFor(t, func() bool {
		txt, parts, _ := pendingState(p)
		return txt == "Hey, I" && parts == 1
	})
	assertNoImmediatePrompt(t, d, "hot barge-in-final dispatched immediately")

	// Quiet edge: the caller stopped, so the confirm timer dispatches.
	setColdMic(p)
	fireConfirm(p)
	if reason := waitPrompt(t, d, capLog, "Hey, I"); reason != "" && reason != "confirm-window" {
		t.Fatalf("held final dispatched with reason %q, want confirm-window/timer reason", reason)
	}
}

// TestCallerHotMergesIntoPending (F1): a hot fragment must merge into a
// buffer that already holds an earlier part, producing ONE aggregated
// prompt with both texts single-space joined - not two prompts, not lost.
func TestCallerHotMergesIntoPending(t *testing.T) {
	p, d, stt, capLog := newCallerHotHarness(t)
	setCallerHotMs(p, 300)
	// Seed the pending buffer with a cold final (idle playback): it lands
	// in the aggregation buffer without dispatching.
	stt.emit(Transcript{Text: "first part", Final: true})
	waitFor(t, func() bool {
		txt, parts, _ := pendingState(p)
		return txt == "first part" && parts == 1
	})

	setLivePlayback(p)
	feedHotMic(t, p, 120*time.Millisecond)
	stt.emit(Transcript{Text: "second part", Final: true})
	waitFor(t, func() bool {
		txt, parts, _ := pendingState(p)
		return txt == "first part second part" && parts == 2
	})
	assertNoImmediatePrompt(t, d, "hot fragment dispatched instead of merging")

	setColdMic(p) // quiet edge
	fireConfirm(p)
	waitPrompt(t, d, capLog, "first part second part")
}

// --- F2 / F3-off: cold path + off-switch keep today's bytes ---

// TestCallerColdDispatchUnchanged (F2): no caller-hot evidence means the
// barge-in-final dispatches IMMEDIATELY (zero added latency) with the exact
// reason string "barge-in-final" - byte-identical to today.
func TestCallerColdDispatchUnchanged(t *testing.T) {
	p, d, stt, capLog := newCallerHotHarness(t)
	setCallerHotMs(p, 300)
	setColdMic(p)
	setLivePlayback(p)

	stt.emit(Transcript{Text: "stop now", Final: true})
	if texts := finalPromptTexts(t, d); len(texts) != 1 || texts[0] != "stop now" {
		t.Fatalf("cold final did not dispatch immediately, want one prompt [stop now]: %v", texts)
	}
	if reason := lastLogReason(capLog); reason != "barge-in-final" {
		t.Fatalf("cold dispatch reason = %q, want byte-identical %q", reason, "barge-in-final")
	}
	if txt, parts, _ := pendingState(p); txt != "" || parts != 0 {
		t.Fatalf("cold dispatch left pending buffer text=%q parts=%d, want empty", txt, parts)
	}
}

// TestCallerHotHoldOffByteIdentical (F3-off): callerHotMs == 0 disables the
// gate entirely. Even with a just-fired hot mic stamp and live playback,
// the final dispatches immediately with reason "barge-in-final".
func TestCallerHotHoldOffByteIdentical(t *testing.T) {
	p, d, stt, capLog := newCallerHotHarness(t)
	setCallerHotMs(p, 0) // gate off
	setLivePlayback(p)
	p.noteMicEnergy(hotChunk()) // a genuinely loud mic - must be ignored at ms=0

	stt.emit(Transcript{Text: "answer me", Final: true})
	if texts := finalPromptTexts(t, d); len(texts) != 1 || texts[0] != "answer me" {
		t.Fatalf("gate-off final did not dispatch immediately: %v", texts)
	}
	if reason := lastLogReason(capLog); reason != "barge-in-final" {
		t.Fatalf("gate-off dispatch reason = %q, want legacy %q", reason, "barge-in-final")
	}
}

// hotChunk returns a full-size L16 chunk well above the harness RMS floor.
func hotChunk() []byte {
	chunk := make([]byte, 640)
	for i := 0; i+1 < len(chunk); i += 2 {
		chunk[i] = 0x00
		chunk[i+1] = 0x30 // 0x3000 = 12288 > 750 floor
	}
	return chunk
}

// --- F4: exempt phrase + hold cap fast paths ---

// TestCallerHotExemptPhrase (F4): a hot mic must NOT hold a final whose
// whole residue is an exempt phrase - operator commands stay on the fast
// path (the existing short-gate exemption is upstream of the hold).
func TestCallerHotExemptPhrase(t *testing.T) {
	p, d, stt, capLog := newCallerHotHarness(t)
	setCallerHotMs(p, 300)
	p.playMu.Lock()
	p.exemptPhrases = []string{"stop"}
	p.playMu.Unlock()
	setLivePlayback(p)
	feedHotMic(t, p, 50*time.Millisecond)

	stt.emit(Transcript{Text: "Stop!", Final: true})
	if texts := finalPromptTexts(t, d); len(texts) != 1 {
		t.Fatalf("exempt phrase was held (want one immediate prompt): %v", texts)
	}
	if reason := lastLogReason(capLog); reason != "barge-in-final" {
		t.Fatalf("exempt dispatch reason = %q, want %q", reason, "barge-in-final")
	}
}

// TestCallerHotCapForcesDispatch (F4): the hold is BOUNDED - a run of
// consecutive hot finals cannot be deferred forever. After a small number
// of holds a final forces an immediate dispatch (reason "barge-in-final").
// The exact cap (2 vs 3 consecutive holds) is an open question in the plan,
// so this pins the PROPERTY (boundedness + fast-path reason), not a count.
func TestCallerHotCapForcesDispatch(t *testing.T) {
	p, d, stt, capLog := newCallerHotHarness(t)
	setCallerHotMs(p, 300)

	phrases := []string{
		"first fragment", "second fragment", "third fragment",
		"fourth fragment", "fifth fragment",
	}
	dispatched := false
	for _, phrase := range phrases {
		setLivePlayback(p)
		feedHotMic(t, p, 100*time.Millisecond)
		stt.emit(Transcript{Text: phrase, Final: true})
		// Dispatch, when the cap trips, is inline on the consumer
		// goroutine; a short bounded wait lets it land.
		time.Sleep(30 * time.Millisecond)
		if n := countQueuedPrompts(d); n > 0 {
			dispatched = true
			break
		}
	}
	if !dispatched {
		t.Fatalf("hold cap never forced a dispatch after %d consecutive hot finals", len(phrases))
	}
	if reason := lastLogReason(capLog); reason != "barge-in-final" {
		t.Fatalf("cap dispatch reason = %q, want %q", reason, "barge-in-final")
	}
}

// --- OQ1: clear race keeps the held buffer ---

// TestCallerHotClearRaceKeepsBuffer (root master OQ1): the original reason
// for immediate barge-in-final dispatch was the daemon's clear-for-barge-in
// dropping the caller's utterance. A held hot fragment must live in the
// SAME buffer that survives a clear: after the clear frame arrives the held
// text is still pending and the timer dispatches it.
func TestCallerHotClearRaceKeepsBuffer(t *testing.T) {
	p, d, stt, capLog := newCallerHotHarness(t)
	setCallerHotMs(p, 300)
	child := p.child

	setLivePlayback(p)
	feedHotMic(t, p, 150*time.Millisecond)
	stt.emit(Transcript{Text: "Hey, I am still here", Final: true})
	waitFor(t, func() bool {
		txt, parts, _ := pendingState(p)
		return txt == "Hey, I am still here" && parts == 1
	})
	assertNoImmediatePrompt(t, d, "hot final dispatched before the clear race")

	// The daemon's clear frame (the answer to the arrival interrupt)
	// arrives through the real C1 handler.
	child.handleClear(voiceframe.Frame{CallID: p.ccid, Event: voiceframe.EventClear})

	if txt, _, _ := pendingState(p); txt != "Hey, I am still here" {
		t.Fatalf("clear dropped the held fragment: pending=%q, want %q", txt, "Hey, I am still here")
	}

	setColdMic(p) // quiet edge
	fireConfirm(p)
	waitPrompt(t, d, capLog, "Hey, I am still here")
}

// --- F5: INFO telemetry on a hold ---

// TestCallerHotInfoLog (F5): every hold emits INFO
// "voice child: caller_hot_hold" with the call id, a fragment preview of at
// most 80 runes, and the mic age in milliseconds.
func TestCallerHotInfoLog(t *testing.T) {
	p, d, stt, capLog := newCallerHotHarness(t)
	setCallerHotMs(p, 300)
	setLivePlayback(p)
	feedHotMic(t, p, 175*time.Millisecond)

	// >80 runes: the preview must be truncated, never the whole text.
	// TrimSpace mirrors consumeTranscripts (it trims before buffering).
	longFragment := strings.TrimSpace(strings.Repeat("word ", 25)) // 124 runes
	stt.emit(Transcript{Text: longFragment, Final: true})
	waitFor(t, func() bool {
		txt, _, _ := pendingState(p)
		return txt == longFragment
	})
	assertNoImmediatePrompt(t, d, "hot final dispatched before the INFO line")

	lines := capLog.everything()
	if !strings.Contains(lines, "voice child: caller_hot_hold") {
		t.Fatalf("hold did not log the caller_hot_hold INFO line; log:\n%s", lines)
	}
	if !strings.Contains(lines, p.ccid) {
		t.Fatalf("caller_hot_hold INFO line missing call_id %q; log:\n%s", p.ccid, lines)
	}
	if !strings.Contains(lines, "age_ms=") {
		t.Fatalf("caller_hot_hold INFO line missing age_ms; log:\n%s", lines)
	}
	if !strings.Contains(lines, "fragment=") {
		t.Fatalf("caller_hot_hold INFO line missing fragment preview; log:\n%s", lines)
	}
	if strings.Contains(lines, longFragment) {
		t.Fatalf("caller_hot_hold fragment preview exceeded 80 runes; log:\n%s", lines)
	}
	_ = d
}
