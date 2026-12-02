package daemon

// Bughunt 2026-11-30 MED-1 / MED-3 / P1-2 pins (prewarm fix wave, batch 3).
//
//	MED-1: a prewarm request's clip keys resolve through the REQUEST's
//	       leg (ResolveProfile leg layer), never a hardcoded LegPhone —
//	       a local-leg employee's prewarm must produce LOCAL-identity
//	       keys or the say-time clip_id misses permanently.
//	MED-3: PrewarmAsync with a nil ctx binds the wiring lifetime
//	       (stopCtx), never context.Background — a canceled wiring
//	       starts no render lane.
//	P1-2:  after a real prewarm pass the status counters report
//	       cached/total matching the pass's hit/miss reality (never a
//	       permanent 0/0).
//	MED-4: the hold hook reads the LIVE answer_hold_ms — 0 on the live
//	       snapshot answers now even when the boot config held.

import (
	"context"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/voice"
	"github.com/bhodgens/meept/internal/voice/clipstore"
	"github.com/bhodgens/meept/internal/voice/telnyx"
	"github.com/bhodgens/meept/internal/voiceframe"
)

// TestPrewarmLegResolvesRequestIdentity pins MED-1: two passes with
// different request legs ship keys under DIFFERENT identities (the local
// leg's per-leg config, not the phone leg's), and the local leg's keys
// match what a local-leg say would stamp (ResolveProfile with LegLocal).
func TestPrewarmLegResolvesRequestIdentity(t *testing.T) {
	f := newPrewarmGateFixture(t, 0)
	// Distinct per-leg identities: phone = vivian (top level), local =
	// nova (voice.local override — the ResolveProfile leg layer).
	f.w.cfg.TTSVoice = "vivian"
	f.w.cfg.Local = config.LocalConfig{
		TTSProvider: "qwen3",
		TTSVoice:    "nova",
	}

	const line = "Hi, this is Ava."
	f.w.PrewarmAsync(context.Background(), PrewarmRequest{
		EmployeeID: "emp-leg",
		Leg:        voice.LegLocal,
		Lines:      []string{line},
	})
	localKeys := prewarmFixwaveKeys(f, t, line, voiceframe.EventClipRender)

	f.w.PrewarmAsync(context.Background(), PrewarmRequest{
		EmployeeID: "emp-leg",
		Leg:        voice.LegPhone,
		Lines:      []string{line},
	})
	phoneKeys := prewarmFixwaveKeys(f, t, line, voiceframe.EventClipRender)

	// The LOCAL prewarm must carry the LOCAL voice identity (nova), not
	// the phone one (vivian) — the hardcoded shape rendered everything
	// under vivian and local-leg says missed forever.
	wantLocal := clipstore.ClipKey(line, "qwen3", "", "nova", nil)
	found := false
	for _, k := range localKeys {
		if k == wantLocal {
			found = true
		}
	}
	if !found {
		t.Fatalf("local-leg prewarm shipped keys %v, want the LOCAL identity key %q (MED-1)", localKeys, wantLocal)
	}
	wantPhone := clipstore.ClipKey(line, "qwen3", "", "vivian", nil)
	for _, k := range phoneKeys {
		if k == wantPhone {
			return // both legs resolved distinctly: pin holds
		}
	}
	t.Fatalf("phone-leg prewarm shipped keys %v, want the PHONE identity key %q (MED-1)", phoneKeys, wantPhone)
}

// prewarmFixwaveKeys drains the fixture's fake-child lines until the wait
// expires and returns every key shipped for text on event frames.
func prewarmFixwaveKeys(f *prewarmGateFixture, t *testing.T, text, event string) []string {
	t.Helper()
	var keys []string
	for _, fr := range f.drain(t, 600*time.Millisecond) {
		if fr.Event != event {
			continue
		}
		for _, spec := range fr.Clips {
			if spec.Text == text {
				keys = append(keys, spec.Key)
			}
		}
	}
	return keys
}

// TestPrewarmNilCtxBindsWiringLifetime pins MED-3: PrewarmAsync with a nil
// ctx on a wiring whose stopCtx is already canceled starts NO live lane —
// the render cannot outlive the wiring. (The pre-fix shape bound
// context.Background, which rendered anyway.)
func TestPrewarmNilCtxBindsWiringLifetime(t *testing.T) {
	f := newPrewarmGateFixture(t, 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the wiring lifetime is already over
	f.w.stopCtx = ctx

	//lint:ignore SA1012 the nil ctx IS the test: it pins MED-3 (nil binds
	// the wiring lifetime, not Background).
	f.w.PrewarmAsync(nil, PrewarmRequest{
		EmployeeID: "emp-dead",
		Leg:        voice.LegPhone,
		Lines:      []string{"Hi, this is Ava."},
	})
	if frames := clipRenderFrames(f.drain(t, 300*time.Millisecond)); len(frames) != 0 {
		t.Fatalf("a nil-ctx dispatch on a canceled wiring rendered %d frames (MED-3: lanes bind stopCtx, not Background)", len(frames))
	}
}

// TestPrewarmNilCtxOnLiveWiringDrains pins the flip side: with a LIVE
// stopCtx a nil-ctx dispatch still renders (the nil fallback must not
// strand the inbound fire points).
func TestPrewarmNilCtxOnLiveWiringDrains(t *testing.T) {
	f := newPrewarmGateFixture(t, 0)
	//lint:ignore SA1012 nil is the tested input: MED-3 maps it to the
	// LIVE wiring lifetime.
	f.w.PrewarmAsync(nil, PrewarmRequest{
		EmployeeID: "emp-live",
		Leg:        voice.LegPhone,
		Lines:      []string{"Hi, this is Ava."},
	})
	if frames := clipRenderFrames(f.drain(t, 2*time.Second)); len(frames) == 0 {
		t.Fatal("a nil-ctx dispatch on a live wiring rendered nothing (MED-3: nil falls back to the LIVE stopCtx)")
	}
}

// TestPrewarmStatusCountsProduce pins P1-2's daemon half: after a real
// pass the status counters report cached/total matching the pass's hit /
// miss reality — never a permanent 0/0.
func TestPrewarmStatusCountsProduce(t *testing.T) {
	f := newPrewarmGateFixture(t, 0)
	f.w.clipPlanner = NewClipPlanner(clipstore.NewStore(), nil, testLogger(t))

	before := prewarmStatusTotal.Load()
	f.w.PrewarmAsync(context.Background(), PrewarmRequest{
		EmployeeID: "emp-status",
		Leg:        voice.LegPhone,
		Lines:      []string{"Status line one.", "Status line two."},
	})
	deadline := time.After(2 * time.Second)
	for prewarmStatusTotal.Load() == before {
		select {
		case <-deadline:
			t.Fatal("a prewarm pass never bumped the status counters (P1-2: no producer)")
		case <-time.After(2 * time.Millisecond):
		}
	}
	total := prewarmStatusTotal.Load() - before
	cached := prewarmStatusCached.Load()
	if total < 2 || cached < 0 {
		t.Fatalf("counters after pass = cached %d / total +%d, want total >= 2 (one per distinct line)", cached, total)
	}
	if cached > total {
		t.Fatalf("cached %d exceeds total %d — fabricated hit rate", cached, total)
	}
}

// TestAnswerHoldLiveBudgetOff pins MED-4's daemon half: the hold hook
// reads the LIVE snapshot, so answer_hold_ms 0 on the live config answers
// now regardless of what the manager was constructed with.
func TestAnswerHoldLiveBudgetOff(t *testing.T) {
	w, _ := newVoiceWiringForTest(t)
	vcfg := w.currentVoiceCfg()
	vcfg.Inbound.AnswerHoldMs = 0
	vcfg.DefaultEmployee = "phone-employee"
	frozen := vcfg
	frozen.Inbound.AnswerHoldMs = 3500 // the stale boot shape, for contrast
	_ = frozen

	// Swap in a hook-observable live value: cfgLive is the reload seam
	// currentVoiceCfg reads.
	w.cfgMu.Lock()
	w.cfgLive = &vcfg
	w.cfgMu.Unlock()

	if got := w.answerHold(context.Background(), telnyx.CallEvent{
		EventType:     "call.initiated",
		Direction:     "incoming",
		CallControlID: "cc-live-budget",
	}); got != 0 {
		t.Fatalf("live answer_hold_ms=0 held for %s (MED-4: 0 is off on the LIVE config)", got)
	}
}
