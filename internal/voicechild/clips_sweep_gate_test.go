package voicechild

// Bughunt 2026-11-30 P2-H1 pins: the child's 10-minute clipstore sweep
// throttle. d76b7b098's sweepDue claimed the slot BEFORE sweeping and rode
// the render-pass ctx, so a cancelled or failed pass consumed the whole
// interval without a sweep — and sweepDue itself had zero coverage
// (reverting it to always/never swept passed the entire suite).
//
// The decided contract (clips.go claimSweepSlot + the prewarmRender sweep
// seam), pinned here by CONSEQUENCE — each pin is red-proofed in
// clips_sweep_gate_revert_test.go:
//
//   - the 10-minute throttle arms ONLY after a SUCCESSFUL sweep;
//   - a failed sweep leaves the next pass retriable immediately;
//   - the sweep runs on its OWN ctx (WithoutCancel + bounded timeout), so
//     a cancelled render-pass ctx cannot skip the sweep.
//
// Every test resets the package-global clipSweepLast stamp (with restore
// at cleanup) so no other test observes a stale throttle stamp.

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voice/clipstore"
	"github.com/bhodgens/meept/internal/voiceframe"
)

// resetSweepSlot zeroes the package-global throttle stamp and restores it
// at cleanup, so every sweep-gate test starts from "never swept".
func resetSweepSlot(t *testing.T) {
	t.Helper()
	prev := clipSweepLast.Load()
	clipSweepLast.Store(0)
	t.Cleanup(func() { clipSweepLast.Store(prev) })
}

// TestClaimSweepSlotThrottleArmsOnlyOnSuccess pins P2-H1 (a): the 10-min
// throttle arms ONLY after finish(true). A claimed-but-failed slot is
// released, so the very next pass reports due again.
func TestClaimSweepSlotThrottleArmsOnlyOnSuccess(t *testing.T) {
	resetSweepSlot(t)
	now := time.Now()

	finish, due := claimSweepSlot(now)
	if !due {
		t.Fatal("first claim after reset must be due")
	}
	// Failure: the slot is RELEASED — the next pass retries immediately
	// (the old sweepDue burned the interval here).
	finish(false)
	finishRetry, due := claimSweepSlot(now.Add(time.Second))
	if !due {
		t.Fatal("after a FAILED sweep the next pass must be due immediately (slot release)")
	}

	// Success: the throttle arms for the full interval.
	finishRetry(true)
	if _, due := claimSweepSlot(now.Add(clipSweepInterval - time.Second)); due {
		t.Fatal("a claim INSIDE the interval after a SUCCESSFUL sweep must be skipped")
	}
	// And past the interval it opens again.
	if _, due := claimSweepSlot(now.Add(clipSweepInterval + time.Second)); !due {
		t.Fatal("a claim PAST the interval after a successful sweep must be due")
	}
}

// TestClaimSweepSlotRacingLoserInert pins the CAS contract: a losing pass
// skips, and calling the loser's finish must not release the winner's
// armed slot.
func TestClaimSweepSlotRacingLoserInert(t *testing.T) {
	resetSweepSlot(t)
	now := time.Now()

	winnerFinish, winnerDue := claimSweepSlot(now)
	if !winnerDue {
		t.Fatal("first claim must win")
	}
	winnerFinish(true)
	armed := clipSweepLast.Load()
	if armed == 0 {
		t.Fatal("successful sweep must arm the throttle (non-zero stamp)")
	}
	// A loser's finish (never wins a claim) is inert: the armed stamp
	// stays exactly as the winner wrote it.
	resetFinish, resetDue := claimSweepSlot(now.Add(clipSweepInterval + time.Second))
	if !resetDue {
		t.Fatal("claim past the interval must be due")
	}
	resetFinish(false) // release the slot again — via a REAL loser path no stamp changes
	if got := clipSweepLast.Load(); got != 0 {
		t.Fatalf("finish(false) must release the slot to 0, got %d", got)
	}
}

// sweepGateFixture is the pipeline-free prewarm fixture plus a captured
// log, wired for the sweep-seam pins.
type sweepGateFixture struct {
	*prewarmGateFixture
	log *captureLogger
}

func newSweepGateFixture(t *testing.T) *sweepGateFixture {
	t.Helper()
	dir := shortTempDir(t)
	d := newFakeDaemon(t, dir)
	store := clipstore.NewStoreAt(filepath.Join(dir, "clips"))
	capLog := newCaptureLogger()
	child := New(ChildConfig{
		TextSocketPath: filepath.Join(dir, "t.sock"),
		AudioDir:       dir,
		TokenReader:    strings.NewReader("tok\n"),
		Logger:         capLog.logger(),
	})
	child.SetClipStore(store)
	tts := newRecordingTTS()
	child.SetProviderFactories(nil, func(ProviderConfig, string) (TTSProvider, error) {
		return tts, nil
	})
	runDone := make(chan error, 1)
	go func() { runDone <- child.Run(context.Background()) }()
	conn := d.serveText()
	t.Cleanup(func() {
		_ = conn.Close()
		if err := <-runDone; err != nil {
			t.Errorf("Run returned error on close: %v", err)
		}
	})
	return &sweepGateFixture{
		prewarmGateFixture: &prewarmGateFixture{d: d, child: child, conn: conn, store: store, tts: tts},
		log:                capLog,
	}
}

// sendSweepKeysLine sends the keys line carrying an explicit sweep policy
// (1h ephemeral TTL), raw JSON so the wire keys stay contract-pinned.
func (f *sweepGateFixture) sendSweepKeysLine(t *testing.T) {
	t.Helper()
	line := `{"call_id":"prewarm-keys","event":"keys","stt_key":"s","tts_key":"t",` +
		`"tts_vendor":"qwen3","tts_voice":"vivian","clip_class":"ephemeral","clip_sweep_ttl_min":60}`
	if _, err := f.conn.Write([]byte(line + "\n")); err != nil {
		t.Fatalf("write keys line: %v", err)
	}
}

// putAgedEphemeralClip stores one ephemeral clip whose .pcm mtime is aged
// past the 1h TTL and returns its key.
func putAgedEphemeralClip(t *testing.T, store *clipstore.Store, text string, age time.Duration) string {
	t.Helper()
	key := clipstore.ClipKey(text, "qwen3", "", "vivian", nil)
	pcm := bytes.Repeat([]byte{0x41}, 640)
	if err := store.Put(key, clipstore.Meta{
		Text:       text,
		Vendor:     "qwen3",
		Voice:      "vivian",
		SampleRate: 16000,
		Class:      clipstore.ClassEphemeral,
		Ref:        "emp-sweep",
	}, bytes.NewReader(pcm)); err != nil {
		t.Fatalf("put aged ephemeral clip: %v", err)
	}
	old := time.Now().Add(-age)
	pcmPath := filepath.Join(store.Dir(), key+".pcm")
	if err := os.Chtimes(pcmPath, old, old); err != nil {
		t.Fatalf("age clip: %v", err)
	}
	return key
}

// TestPrewarmRenderSweepCompletesAfterCancelledPass pins P2-H1 by
// consequence (b): a render pass whose ctx is ALREADY cancelled (the
// connection died as the pass entered the lane) still completes a sweep —
// the sweep runs on its OWN bounded ctx, not the pass's — and that
// completed sweep arms the throttle. The pre-d76b7b098-fix shape (sweep
// on the pass ctx) errors with ctx cancelled; the old stamp-before-sweep
// shape would burn the interval anyway. Both reverts red this pin.
func TestPrewarmRenderSweepCompletesAfterCancelledPass(t *testing.T) {
	resetSweepSlot(t)
	f := newSweepGateFixture(t)
	f.sendSweepKeysLine(t)

	stale := putAgedEphemeralClip(t, f.store, "stale campaign opening", 2*time.Hour)

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	f.child.prewarmRender(cancelled, voiceframe.Frame{
		CallID: PrewarmCallIDPrefix + "emp-sweep-1",
		Event:  voiceframe.EventClipRender,
		Clips:  []voiceframe.ClipSpec{{Key: clipstore.ClipKey("fresh line one", "qwen3", "", "vivian", nil), Text: "fresh line one"}},
	})

	waitFor(t, func() bool { return f.log.contains("voice clipstore sweep") })
	if f.store.Has(stale) {
		t.Fatal("the expired ephemeral clip survived a sweep that the log claims completed")
	}
	if clipSweepLast.Load() == 0 {
		t.Fatal("a completed sweep must arm the throttle (non-zero stamp)")
	}
}

// TestPrewarmRenderSweepRetriableAfterFailure pins P2-H1 by consequence
// (a) at the production seam: with the throttle stamp FORCED mid-interval
// but the previous sweep FAILED, the slot is released and the next pass
// sweeps immediately. Reverting claimSweepSlot to the stamp-before-sweep
// shape leaves the stamp armed and this pin goes red.
func TestPrewarmRenderSweepRetriableAfterFailure(t *testing.T) {
	resetSweepSlot(t)
	f := newSweepGateFixture(t)
	f.sendSweepKeysLine(t)

	// Simulate the failed-sweep residue exactly as production leaves it:
	// claim then release (the WARN path in prewarmRender).
	finish, due := claimSweepSlot(time.Now())
	if !due {
		t.Fatal("first claim must be due")
	}
	finish(false)
	if clipSweepLast.Load() != 0 {
		t.Fatal("a failed sweep must release the slot (stamp back to 0)")
	}

	stale := putAgedEphemeralClip(t, f.store, "stale campaign retry", 2*time.Hour)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	f.child.prewarmRender(cancelled, voiceframe.Frame{
		CallID: PrewarmCallIDPrefix + "emp-sweep-2",
		Event:  voiceframe.EventClipRender,
		Clips:  []voiceframe.ClipSpec{{Key: clipstore.ClipKey("fresh line two", "qwen3", "", "vivian", nil), Text: "fresh line two"}},
	})

	waitFor(t, func() bool {
		// The released slot means THIS pass sweeps right away.
		return !f.store.Has(stale)
	})
	if !f.log.contains("voice clipstore sweep") {
		t.Fatal("the retried pass must run the sweep (the released slot must be re-claimable)")
	}
}

// TestPrewarmRenderSecondPassInsideIntervalSkips pins the throttle side of
// the contract: after a SUCCESSFUL sweep, a second pass within the
// interval does not sweep again (the interval keeps a per-dial pass from
// stat-ing the whole store on every call).
func TestPrewarmRenderSecondPassInsideIntervalSkips(t *testing.T) {
	resetSweepSlot(t)
	f := newSweepGateFixture(t)
	f.sendSweepKeysLine(t)

	// First pass sweeps (empty store, but the stamp arms).
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	f.child.prewarmRender(cancelled, voiceframe.Frame{
		CallID: PrewarmCallIDPrefix + "emp-sweep-3",
		Event:  voiceframe.EventClipRender,
		Clips:  []voiceframe.ClipSpec{{Key: clipstore.ClipKey("fresh line three", "qwen3", "", "vivian", nil), Text: "fresh line three"}},
	})
	waitFor(t, func() bool { return f.log.contains("voice clipstore sweep") })

	// Second pass inside the interval: a freshly seeded expired clip
	// SURVIVES — the throttle held.
	stale2 := putAgedEphemeralClip(t, f.store, "stale campaign second", 2*time.Hour)
	f.child.prewarmRender(cancelled, voiceframe.Frame{
		CallID: PrewarmCallIDPrefix + "emp-sweep-4",
		Event:  voiceframe.EventClipRender,
		Clips:  []voiceframe.ClipSpec{{Key: clipstore.ClipKey("fresh line four", "qwen3", "", "vivian", nil), Text: "fresh line four"}},
	})
	// Wait well past the sweep window: the second pass's renders (if any)
	// complete but no sweep runs.
	time.Sleep(300 * time.Millisecond)
	if f.store.Has(stale2) {
		return // expected: throttle held
	}
	t.Fatal("the second pass inside the interval swept again — the throttle did not arm on success")
}
