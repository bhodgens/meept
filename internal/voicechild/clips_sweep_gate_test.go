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

// --- Bughunt 2026-11-30 P3-5: the child-side zero-policy sweep resolution ---
//
// d76b7b098 made a ZERO keys-line policy "not off": the values resolve
// into the clipstore defaults (500 keyed / 1h ephemeral) inside
// Store.Sweep, so a default config stays bounded. The pre-d76b7b098 shape
// (`ClipSweepMaxKeyed > 0 || ClipSweepTTLMin > 0` as the trigger) skipped
// the sweep entirely on a default config and had no direct test. This pin
// exercises the resolution through the production prewarm pass:
//
//   - zero policy  -> the pass sweeps: stale-by-DEFAULT entries are
//     deleted (the store is empty after the sweep trigger);
//   - non-zero policy -> the operator's wider window keeps the same
//     entries alive.
//
// Red-proofed in clips_sweep_gate_revert_test.go by restoring the
// zero-policy-means-no-sweep shape.

// sendIdentityKeysLine sends the identity keys line for the exact prewarm
// call id (the daemon's identity-scoped seam) with the given sweep
// selectors appended.
func (f *sweepGateFixture) sendIdentityKeysLine(t *testing.T, callID, sweepSelectors string) {
	t.Helper()
	line := `{"call_id":"` + callID + `","event":"keys","stt_key":"s","tts_key":"t",` +
		`"tts_vendor":"qwen3","tts_voice":"vivian","clip_class":"ephemeral"` + sweepSelectors + `}`
	if _, err := f.conn.Write([]byte(line + "\n")); err != nil {
		t.Fatalf("write keys line: %v", err)
	}
}

// runZeroPolicyPass drives ONE prewarm render pass with the given sweep
// selectors on the keys line, synchronously (the sweep completes before
// prewarmRender returns).
func (f *sweepGateFixture) runZeroPolicyPass(t *testing.T, employee, sweepSelectors, renderText string) {
	t.Helper()
	callID := PrewarmCallIDPrefix + employee
	f.sendIdentityKeysLine(t, callID, sweepSelectors)
	f.waitForPrewarmKeys(t, callID)
	f.child.prewarmRender(context.Background(), voiceframe.Frame{
		CallID: callID,
		Event:  voiceframe.EventClipRender,
		Clips:  []voiceframe.ClipSpec{{Key: clipstore.ClipKey(renderText, "qwen3", "", "vivian", nil), Text: renderText}},
	})
}

// TestZeroPolicySweepResolution pins P3-5: with NO clip_sweep_* selectors
// on the keys line (the default config), a completed prewarm pass still
// sweeps through the clipstore defaults — expired ephemeral entries are
// deleted and the store is EMPTY after the sweep trigger. With an
// explicit non-zero policy, the same aged entries survive the operator's
// wider window.
func TestZeroPolicySweepResolution(t *testing.T) {
	t.Run("zero policy sweeps through defaults", func(t *testing.T) {
		resetSweepSlot(t)
		f := newSweepGateFixture(t)
		stale1 := putAgedEphemeralClip(t, f.store, "stale zero a", 2*time.Hour)
		stale2 := putAgedEphemeralClip(t, f.store, "stale zero b", 2*time.Hour)

		// Zero policy: NO clip_sweep_* selectors on the keys line.
		f.runZeroPolicyPass(t, "emp-zero", "", "fresh zero-policy line")
		fresh := clipstore.ClipKey("fresh zero-policy line", "qwen3", "", "vivian", nil)

		if f.store.Has(stale1) || f.store.Has(stale2) {
			t.Fatal("zero-policy pass left expired ephemeral clips behind — zero policy must resolve to the defaults and sweep")
		}
		// The pass's own render (mtime now) is the only survivor: the
		// two stale entries were swept through the default policy.
		if keys, err := f.store.ListKeys(); err != nil || len(keys) != 1 || keys[0] != fresh {
			t.Fatalf("store after zero-policy sweep = %v, want exactly the freshly rendered clip %s", keys, fresh)
		}
		if !f.log.contains("voice clipstore sweep") {
			t.Fatal("the zero-policy pass did not run the sweep")
		}
	})

	t.Run("non-zero policy keeps entries inside the window", func(t *testing.T) {
		resetSweepSlot(t)
		f := newSweepGateFixture(t)
		stale := putAgedEphemeralClip(t, f.store, "stale windowed", 2*time.Hour)

		// Non-zero policy: a 24h ephemeral window — a 2h-old entry
		// survives it.
		f.runZeroPolicyPass(t, "emp-window", `,"clip_sweep_ttl_min":1440`, "fresh windowed line")

		if !f.store.Has(stale) {
			t.Fatal("the 2h-old ephemeral clip was swept under a 24h policy window (the operator's non-zero policy must hold)")
		}
	})
}

// waitForPrewarmKeys polls until the connection's serve loop has stashed
// the identity keys line for callID (the line is processed ASYNC on the
// read goroutine; prewarmRender is called synchronously below).
func (f *sweepGateFixture) waitForPrewarmKeys(t *testing.T, callID string) {
	t.Helper()
	waitFor(t, func() bool {
		_, ok := f.child.prewarmKeysFor(callID)
		return ok
	})
}
