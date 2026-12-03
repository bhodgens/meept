package voicechild

// Regression pins for bughunt 2026-12-02 CI (run 237): the e2e warm
// call's LIVE render (pipeline clipRenderWorker -> renderClip) and the
// real call's PREWARM pass (startPrewarmRender -> prewarmRender)
// overlapped on the SAME clip key — both checked store.Has -> miss ->
// Speak before either Put, and the same text was synthesized twice
// ("personalized line synthesized 2 times; a store hit must play from
// the cache", e2e/suites/voice_opening/inbound_hold_test.go:383). The
// prewarm lane serializes two PREWARM passes (pins for that shape exist
// in clips_sweep_gate_test.go), so the unserialized pair is exactly
// live-render vs prewarm-render — the pair CI overlapped.
//
// Fix: a cross-render keyed single-flight on the Child (prewarmFlights)
// shared by BOTH render paths — renderClip (live pipeline) and
// renderPrewarmClipFlighted (prewarm lane): the first claimant owns the
// render and releases the flight on EVERY exit; a later claimant waits
// (ctx-cancellable), then re-checks the store — a landed Put answers the
// hit (touch + ok:true, zero synth); a failed owner releases the waiter
// to render itself.
//
// Pin map:
//   - TestLiveRenderPrewarmRenderSingleFlight: the double-synth pin — a
//     live render and a prewarm pass overlap on the SAME key (the
//     prewarm Speak held on a gate while the live render checks Has
//     mid-flight) => EXACTLY one synthesis, the store serves it. RED
//     under the flight-less code (count = 2).
//   - TestLiveRenderPrewarmFailureCascade: the OWNER's render fails (tts
//     error) while the other path waits => the waiter proceeds to its
//     own render, the store ends up with the clip — never a false hit.
//   - TestPrewarmFlightMapClean: N overlapping pairs leave the flight
//     map EMPTY (no leaked keys).

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voice/clipstore"
	"github.com/bhodgens/meept/internal/voiceframe"
)

// flightTTS is a test TTSProvider: Speak records every call (begins, not
// completions — a second Speak entry IS the double-synth bug), optionally
// blocks a matching text on a gate, and optionally fails the first call
// for a matching text.
type flightTTS struct {
	mu        sync.Mutex
	texts     []string
	gateText  string
	gate      chan struct{}
	failText  string
	failArmed bool
	failed    bool
	pcm       []byte
}

func newFlightTTS(pcmLen int) *flightTTS {
	pcm := make([]byte, pcmLen)
	for i := range pcm {
		pcm[i] = 0x51
	}
	return &flightTTS{gate: make(chan struct{}), pcm: pcm}
}

func (t *flightTTS) Speak(ctx context.Context, text string) (io.ReadCloser, error) {
	t.mu.Lock()
	isGate := text == t.gateText
	g := t.gate
	t.texts = append(t.texts, text)
	t.mu.Unlock()
	if isGate {
		// Gate FIRST, fail SECOND: a poison armed while the Speak holds
		// the gate must hit THAT Speak (the deterministic owner-fail
		// shape the cascade pin needs).
		select {
		case <-g:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	t.mu.Lock()
	fail := false
	if text == t.failText && t.failArmed && !t.failed {
		t.failed = true
		fail = true
	}
	t.mu.Unlock()
	if fail {
		return nil, errors.New("bughunt 2026-12-02: injected owner failure")
	}
	return io.NopCloser(strings.NewReader(string(t.pcm))), nil
}

// armGate holds every Speak of gateText on the gate until openGate.
func (t *flightTTS) armGate(text string) {
	t.mu.Lock()
	t.gateText = text
	t.mu.Unlock()
}

// openGate releases the gated Speak (idempotent).
func (t *flightTTS) openGate() {
	t.mu.Lock()
	g := t.gate
	t.mu.Unlock()
	select {
	case <-g:
	default:
		close(g)
	}
}

// armFail fails the NEXT Speak of text (exactly once).
func (t *flightTTS) armFail(text string) {
	t.mu.Lock()
	t.failText = text
	t.failArmed = true
	t.mu.Unlock()
}

func (t *flightTTS) countFor(text string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := 0
	for _, got := range t.texts {
		if got == text {
			n++
		}
	}
	return n
}

// flightFixture is a hand-wired Child with a temp clip store and the
// flight TTS. Both render entry points are driven directly so the
// live-vs-prewarm overlap is deterministic (no sockets, no dispatch
// loop): the pins race p.renderClip (the pipeline render worker's body)
// against child.startPrewarmRender (the CP6 lane).
type flightFixture struct {
	child *Child
	p     *pipeline
	store *clipstore.Store
	tts   *flightTTS
}

func newFlightFixture(t *testing.T) *flightFixture {
	t.Helper()
	dir := shortTempDir(t)
	store := clipstore.NewStoreAt(filepath.Join(dir, "clips"))
	child := New(ChildConfig{
		TextSocketPath: filepath.Join(dir, "t.sock"),
		AudioDir:       dir,
		TokenReader:    strings.NewReader("tok\n"),
		Logger:         newCaptureLogger().logger(),
	})
	child.SetClipStore(store)
	tts := newFlightTTS(1280)
	child.SetProviderFactories(nil, func(ProviderConfig, string) (TTSProvider, error) {
		return tts, nil
	})
	// The live render path needs a pipeline whose renderProvider falls
	// back to p.tts (no ttsFactory -> the playMu-guarded field) and whose
	// clipStore field is set directly (newPipeline dials audio sockets,
	// which need a live daemon; a hand-built pipeline mirrors exactly the
	// fields renderClip reads). A live (never cancelled) ctx mirrors what
	// clipRenderWorker hands renderClip.
	p := &pipeline{
		ccid:      "cc-live",
		child:     child,
		logger:    child.logger,
		clipStore: store,
		ctx:       context.Background(),
	}
	swapTTS(p, tts)
	return &flightFixture{child: child, p: p, store: store, tts: tts}
}

func (f *flightFixture) stashKeys(t *testing.T, callID string) {
	t.Helper()
	line := `{"call_id":"` + callID + `","event":"keys","stt_key":"s","tts_key":"t",` +
		`"tts_vendor":"qwen3","tts_voice":"vivian","clip_class":"ephemeral"}`
	if err := f.child.handleKeysFrame(line); err != nil {
		t.Fatalf("stash keys line: %v", err)
	}
	if _, ok := f.child.prewarmKeysFor(callID); !ok {
		t.Fatalf("prewarm identity for %s not stashed", callID)
	}
}

func (f *flightFixture) renderPass(callID string, spec voiceframe.ClipSpec) {
	f.child.startPrewarmRender(context.Background(), voiceframe.Frame{
		CallID: callID, Event: voiceframe.EventClipRender, Clips: []voiceframe.ClipSpec{spec},
	})
}

// waitFlightJoined polls until the key's flight exists AND a waiter has
// joined (waiters >= 1). Load-tolerant, no sleep sequencing: the gate
// opens only after the overlap is PROVEN in flight.
func (f *flightFixture) waitFlightJoined(key string) bool {
	deadline := time.Now().Add(testPollDeadline)
	for time.Now().Before(deadline) {
		f.child.mu.Lock()
		fl := f.child.prewarmFlights[key]
		var waiters int
		if fl != nil {
			waiters = fl.waiters
		}
		f.child.mu.Unlock()
		if fl != nil && waiters > 0 {
			return true
		}
		time.Sleep(2 * time.Millisecond)
	}
	return false
}

// waitFlightExists polls until the key's flight exists (owner claimed).
func (f *flightFixture) waitFlightExists(key string) bool {
	deadline := time.Now().Add(testPollDeadline)
	for time.Now().Before(deadline) {
		f.child.mu.Lock()
		fl := f.child.prewarmFlights[key]
		f.child.mu.Unlock()
		if fl != nil {
			return true
		}
		time.Sleep(2 * time.Millisecond)
	}
	return false
}

func (f *flightFixture) leakedFlights() int {
	f.child.mu.Lock()
	defer f.child.mu.Unlock()
	return len(f.child.prewarmFlights)
}

// TestLiveRenderPrewarmRenderSingleFlight is the double-synth pin: a LIVE
// pipeline render (the warm call's clipRenderWorker body) and a PREWARM
// pass overlap on the SAME key. The owner's Speak is held on the gate
// until the other path has provably JOINED the flight (waiters >= 1),
// then both complete. After both: the TTS synth count for the text is
// EXACTLY 1 and the store serves the clip.
//
// RED proof: reverting renderClip's flight block and
// renderPrewarmClipFlighted to direct renderPrewarmClip/speak calls (the
// CI run 237 shape) lets the second path Speak while the owner holds the
// gate => count 2, this test fails.
func TestLiveRenderPrewarmRenderSingleFlight(t *testing.T) {
	f := newFlightFixture(t)

	const callID = PrewarmCallIDPrefix + "emp-sf"
	f.stashKeys(t, callID)

	const text = "Thanks for calling Acme."
	key := clipstore.ClipKey(text, "qwen3", "", "vivian", nil)
	spec := voiceframe.ClipSpec{Key: key, Text: text}
	f.tts.armGate(text)

	var wg sync.WaitGroup
	wg.Add(2)
	// Path 1: the LIVE render (what the warm call's worker runs).
	go func() {
		defer wg.Done()
		f.p.renderClip(spec)
	}()
	// Path 2: the PREWARM pass (what the real call's prewarm runs).
	go func() {
		defer wg.Done()
		f.renderPass(callID, spec)
	}()

	// Determinism core: wait until the flight exists AND has a waiter —
	// the overlap is proven mid-flight — THEN open the gate.
	if !f.waitFlightJoined(key) {
		f.tts.openGate()
		wg.Wait()
		t.Fatalf("second render never joined the key's flight (waiter count stayed 0); the single-flight did not engage")
	}
	f.tts.openGate()
	wg.Wait()

	// THE PIN: exactly ONE synthesis across both overlapping paths.
	if got := f.tts.countFor(text); got != 1 {
		t.Fatalf("text synthesized %d times across the live+prewarm overlap; the second path must serve the store hit, not re-speak", got)
	}
	if !f.store.Has(key) {
		t.Fatalf("clip did not persist (the render must Put the clip)")
	}
	if left := f.leakedFlights(); left != 0 {
		t.Fatalf("prewarmFlights leaked %d keys after both paths completed", left)
	}
}

// TestLiveRenderPrewarmFailureCascade is the failure-cascade pin: the
// OWNER's render fails (tts error) while the other path waits => the
// waiter proceeds to its own render, and the store ends up with the clip
// (never a false hit). Exactly TWO attempts (owner fail + waiter retry)
// and one landed Put.
//
// The fail is armed BEFORE the owner enters Speak (deterministic: the
// fail check is synchronous at Speak entry), the gate is NOT armed, and
// the join is awaited before any assertion — the waiter's retry then
// re-Speaks the same text through the UNPOISONED provider.
func TestLiveRenderPrewarmFailureCascade(t *testing.T) {
	f := newFlightFixture(t)

	const callID = PrewarmCallIDPrefix + "emp-fc"
	f.stashKeys(t, callID)

	const text = "Let me check that for you."
	key := clipstore.ClipKey(text, "qwen3", "", "vivian", nil)
	spec := voiceframe.ClipSpec{Key: key, Text: text}

	// Gate BOTH paths' Speak so nothing completes early, then arm the
	// fail against the OWNER before releasing the gate: the deterministic
	// order is (1) owner claims flight, (2) waiter joins, (3) fail armed
	// against the gate-blocked Speak, (4) gate opens, the owner's Speak
	// fails, its pass answers ok:false and releases the flight, (5) the
	// waiter re-checks the store (miss), re-Speaks (now unpoisoned), Puts
	// => ok:true. Exactly 2 attempts, 1 landed Put.
	f.tts.armGate(text)

	var wg sync.WaitGroup
	wg.Add(2)
	// Owner: the prewarm pass.
	go func() {
		defer wg.Done()
		f.renderPass(callID, spec)
	}()
	// Claim proof before the waiter starts.
	if !f.waitFlightExists(key) {
		f.tts.openGate()
		wg.Wait()
		t.Fatalf("owner never claimed the key's flight")
	}
	// Waiter: the live render.
	go func() {
		defer wg.Done()
		f.p.renderClip(spec)
	}()
	if !f.waitFlightJoined(key) {
		f.tts.openGate()
		wg.Wait()
		t.Fatalf("waiter never joined the owner's flight")
	}
	f.tts.armFail(text)
	f.tts.openGate()

	wg.Wait()

	// Cascade truth: exactly TWO attempts (the poisoned owner + the
	// waiter's retry) and the store serves the clip. A single attempt
	// with no store entry would be a stranded waiter (false-hit or
	// give-up); three would be a re-render loop.
	attempts := f.tts.countFor(text)
	if attempts != 2 {
		t.Fatalf("text attempted %d times (owner fail + waiter retry), want exactly 2", attempts)
	}
	if !f.store.Has(key) {
		t.Fatalf("waiter did not render after the owner failed (false-hit cascade)")
	}
	if left := f.leakedFlights(); left != 0 {
		t.Fatalf("prewarmFlights leaked %d keys after the failure cascade", left)
	}
}

// TestPrewarmFlightMapClean is the no-map-leak pin: N overlapping pairs
// (live + prewarm on the same key per pair) leave the in-flight map
// EMPTY and every pair synthesizes at most once.
func TestPrewarmFlightMapClean(t *testing.T) {
	f := newFlightFixture(t)

	const callID = PrewarmCallIDPrefix + "emp-leak"
	f.stashKeys(t, callID)

	for i := 0; i < 4; i++ {
		text := "Leak probe number " + string(rune('a'+i)) + "."
		key := clipstore.ClipKey(text, "qwen3", "", "vivian", nil)
		spec := voiceframe.ClipSpec{Key: key, Text: text}

		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); f.p.renderClip(spec) }()
		go func() { defer wg.Done(); f.renderPass(callID, spec) }()
		wg.Wait()

		if !f.store.Has(key) {
			t.Fatalf("pair %d: clip did not persist", i)
		}
		if left := f.leakedFlights(); left != 0 {
			t.Fatalf("pair %d: prewarmFlights leaked %d keys", i, left)
		}
		if got := f.tts.countFor(text); got > 1 {
			t.Fatalf("pair %d: text synthesized %d times; the flight must dedupe the overlap", i, got)
		}
	}
}
