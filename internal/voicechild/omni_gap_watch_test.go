package voicechild

// Regression pins for the omni segment-stream gap watcher (bughunt
// 2026-11-30 H16). The watcher used to be a ONE-SHOT timer armed at
// stream open and never reset: any hosted answer whose streamed output
// ran longer than omniStreamGap was force-closed mid-answer, the armed
// played edge fired ~500 ms into the answer (arming the daemon's
// drain/prewarm EARLY), and the watcher's liveness check
// (`p.omniStream != nil`) let a stale watcher from stream A close
// stream B. The contract under pin: the watcher is a REAL gap watcher -
// it re-arms omniStreamGap on EVERY chunk arrival for the stream it
// owns by IDENTITY, closes only after a true silence gap, and never
// touches a stream it does not own.
//
// Harness: the real production lane - omniDispatch(EventAudioChunk) on
// a live pipeline (the same entry the omniPump goroutine services) -
// never a hand-built stream double. Timing slack is generous against
// host load: every assertion samples well inside a 200+ ms margin.

import (
	"runtime"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voice/omni"
	"github.com/bhodgens/meept/internal/voiceframe"
)

// omniGapLive reports whether the pipeline currently has an open
// hosted output segment stream.
func omniGapLive(p *pipeline) bool {
	p.playMu.Lock()
	live := p.omniStream != nil
	p.playMu.Unlock()
	return live
}

// omniGapWaitClose waits until the open stream closes (true silence
// gap) or fails after a generous deadline.
func omniGapWaitClose(t *testing.T, p *pipeline) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !omniGapLive(p) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("hosted segment stream never closed after %v of silence", omniStreamGap)
}

// omniGapPlayedCount counts EventPlayed frames recorded by the fake
// daemon so far (non-destructive snapshot).
func omniGapPlayedCount(h *childOmniHarness) int {
	h.d.mu.Lock()
	defer h.d.mu.Unlock()
	n := 0
	for _, f := range h.d.queueSnapshotLocked() {
		if f.Event == voiceframe.EventPlayed {
			n++
		}
	}
	return n
}

// omniGapWaitPlayed waits for at least one EventPlayed frame and
// returns the total count seen.
func omniGapWaitPlayed(t *testing.T, h *childOmniHarness) int {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if n := omniGapPlayedCount(h); n > 0 {
			return n
		}
		time.Sleep(10 * time.Millisecond)
	}
	return omniGapPlayedCount(h)
}

// ---------------------------------------------------------------------------
// Pin 1 - multi-burst turn: chunks every 200 ms for 1.2 s+ keep the
// stream open the whole time (no close at 500 ms); after the last chunk
// plus omniStreamGap of silence there is exactly ONE close and exactly
// ONE played edge, strictly after the last byte. RED at HEAD: the
// one-shot deadline closed the stream ~500 ms after open, mid-answer.
// ---------------------------------------------------------------------------
func TestOmniGapWatcherStaysOpenAcrossChunks(t *testing.T) {
	const ccid = "omnigapburst"
	fake := newFakeChildLive(t, fakeChildLiveScenarioSetupOK)
	h := newOmniHarnessRaw(t, ccid, fake.baseURL(), 40)
	p := h.p

	// Arm the played edge the way a dispatched hosted turn does
	// (omniFinal sets omniPlayedArmed; the next stream open consumes
	// it as the pending stamp).
	p.omniFinal("please summarize the quarterly plumbing fixtures report")

	pcm := fakeChildLiveTone(640)
	const chunks = 7 // ~0,200,...,1200 ms - far past the old one-shot 500 ms
	for i := range chunks {
		p.omniDispatch(omni.Event{Kind: omni.EventAudioChunk, Audio: append([]byte(nil), pcm...)})
		if i > 0 {
			// While chunks keep arriving, NO played edge may fire and
			// the stream must stay open (RED at HEAD: closed + played
			// at ~500 ms, mid-burst).
			if n := omniGapPlayedCount(h); n > 0 {
				t.Fatalf("played edge #%d fired while chunks were still arriving (chunk %d of %d) - the one-shot gap deadline closed the stream mid-answer", n, i+1, chunks)
			}
			if !omniGapLive(p) {
				t.Fatalf("segment stream closed while chunks were still arriving every 200ms (chunk %d of %d) - gap deadline is not re-armed on chunk arrival", i+1, chunks)
			}
		}
		if i == 3 {
			// Land ~700 ms in: 200 ms past the old one-shot expiry,
			// with the next reset still 300+ ms away - a stable sample
			// point even under load.
			time.Sleep(100 * time.Millisecond)
			if !omniGapLive(p) {
				t.Fatalf("segment stream closed at ~700ms into a 200ms-cadence burst (one-shot 500ms deadline, never reset)")
			}
		}
		time.Sleep(200 * time.Millisecond)
	}

	// Last chunk written; the stream must close after ONE true silence
	// gap and emit EXACTLY one played edge (the armed end-of-turn
	// marker for the drained burst).
	omniGapWaitClose(t, p)
	if n := omniGapPlayedCount(h); n > 1 {
		t.Fatalf("played edges after the burst = %d, want at most 1 before the wait", n)
	}
	if n := omniGapWaitPlayed(t, h); n != 1 {
		t.Fatalf("played edges after the burst drained = %d, want exactly 1 (one stream, one natural close, one end-of-turn edge)", n)
	}
}

// ---------------------------------------------------------------------------
// Pin 2 - stale watcher identity: stream A opens, a barge-in closes A,
// stream B opens BEFORE A's gap deadline fires. A's watcher must exit
// without closing B; B closes only on its OWN gap. RED at HEAD: the
// watcher's `p.omniStream != nil` liveness check saw B and closed it
// at A's deadline.
// ---------------------------------------------------------------------------
func TestOmniGapWatcherOwnsItsStream(t *testing.T) {
	const ccid = "omnigapstale"
	fake := newFakeChildLive(t, fakeChildLiveScenarioSetupOK)
	h := newOmniHarnessRaw(t, ccid, fake.baseURL(), 40)
	p := h.p

	pcm := fakeChildLiveTone(640)
	// Stream A opens at ~0 ms.
	p.omniDispatch(omni.Event{Kind: omni.EventAudioChunk, Audio: append([]byte(nil), pcm...)})
	time.Sleep(100 * time.Millisecond)
	// Barge-in closes A (played suppressed, phantom guard).
	p.omniDispatch(omni.Event{Kind: omni.EventInterrupted})
	if omniGapLive(p) {
		t.Fatalf("stream A survived EventInterrupted (barge-in close broken)")
	}
	time.Sleep(100 * time.Millisecond) // ~200 ms: stream B opens
	// Production pairing on a barge-in is interrupt -> daemon clear ->
	// next answer. The clear is the authority that the interrupted turn
	// is cancelled; without it the child now holds (drops) vendor audio
	// (N1, bughunt 2026-12-19). Send it, then open B.
	p.clear()
	p.omniDispatch(omni.Event{Kind: omni.EventAudioChunk, Audio: append([]byte(nil), pcm...)})
	if !omniGapLive(p) {
		t.Fatalf("stream B failed to open after the barge-in clear")
	}
	// Past A's one-shot deadline (~500 ms from A's open) but inside
	// B's own window (opens ~200 ms, closes ~700 ms): B must STILL be
	// open. Sample at ~600 ms - 100 ms past A's deadline, 100+ ms
	// before B's.
	time.Sleep(400 * time.Millisecond)
	if !omniGapLive(p) {
		t.Fatalf("stream B was closed by stream A's stale watcher - the gap watcher must own its stream by IDENTITY, not by a non-nil liveness check")
	}
	// B closes on its own gap...
	omniGapWaitClose(t, p)
	// ...and the barge-in-supplied played suppression still holds: the
	// aborted stream A and the turn-less stream B emit NO played edge.
	if n := omniGapWaitPlayed(t, h); n != 0 {
		t.Fatalf("played edges after barge-in + turn-less stream = %d, want 0 (phantom-edge guard)", n)
	}
}

// ---------------------------------------------------------------------------
// Pin 3 - no busy-loop: the reset mechanism re-arms ONE timer for ONE
// stream. A continuous 2 s burst must open exactly ONE stream, expire
// ZERO gap deadlines while chunks flow, and leave the goroutine count
// bounded (no per-chunk watcher or reset worker spawns).
// ---------------------------------------------------------------------------
func TestOmniGapWatcherNoBusyLoop(t *testing.T) {
	const ccid = "omnigapspin"
	fake := newFakeChildLive(t, fakeChildLiveScenarioSetupOK)
	h := newOmniHarnessRaw(t, ccid, fake.baseURL(), 40)
	p := h.p

	before := runtime.NumGoroutine()
	pcm := fakeChildLiveTone(640)
	for range 10 { // 10 chunks x 200 ms = 2 s of continuous activity
		p.omniDispatch(omni.Event{Kind: omni.EventAudioChunk, Audio: append([]byte(nil), pcm...)})
		time.Sleep(200 * time.Millisecond)
	}
	p.playMu.Lock()
	liveStream := p.omniStream
	fires := 0
	if liveStream != nil {
		fires = liveStream.fires
	}
	p.playMu.Unlock()
	if liveStream == nil {
		t.Fatalf("no segment stream open after 2s of continuous chunks")
	}
	if fires != 0 {
		t.Fatalf("gap deadline expired %d time(s) while chunks arrived every 200ms; want 0 expiries during activity (deadline re-arms, never fires mid-burst)", fires)
	}
	if !omniGapLive(p) {
		t.Fatalf("stream not open after 2s of continuous chunks")
	}
	// Let the true-silence close land and both stream goroutines exit;
	// the reset mechanism may not have spawned per-chunk workers.
	omniGapWaitClose(t, p)
	time.Sleep(300 * time.Millisecond)
	after := runtime.NumGoroutine()
	if after > before+6 {
		t.Fatalf("goroutines grew %d -> %d across a 10-chunk burst (per-chunk watcher/reset spawn is a busy-loop shape)", before, after)
	}
}
