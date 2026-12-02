package voicechild

// Bughunt 2026-11-30 P3-5 pin: the child-side zero-policy sweep
// resolution. d76b7b098 made a ZERO keys-line policy "not off": the values
// resolve into the clipstore defaults (500 keyed / 1h ephemeral) inside
// Store.Sweep, so a default config stays bounded. The pre-d76b7b098 shape
// (a positive ClipSweepMaxKeyed/ClipSweepTTLMin as the sweep trigger)
// skipped the sweep entirely on a default config and had no direct test.
//
// This pin exercises the resolution through the production prewarm pass
// (identity keys line -> prewarmRender -> Sweep):
//
//   - zero policy  -> the pass sweeps: stale-by-DEFAULT entries are
//     deleted and only the pass's own fresh render survives;
//   - non-zero policy -> the operator's wider window keeps the same
//     entries alive.
//
// Red-proofed (both halves): restoring the zero-policy-means-no-sweep
// trigger reds the first subtest; ignoring the policy values (defaults
// always) reds the second.

import (
	"context"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voice/clipstore"
	"github.com/bhodgens/meept/internal/voiceframe"
)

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
