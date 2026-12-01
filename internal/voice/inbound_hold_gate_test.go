package voice

// Unit-test gate T9 for plan tree 20261130-voice-opening-prewarm
// (master.md Contract CP8, Test Gate rows F12). TESTS ONLY: leaf
// 08-inbound-hold.md lands the hold in manager.go. The build tag is
// lifted by that leaf; this file is never edited afterwards.
//
// Contract pins exercised here:
//
//	CP8  Before m.tel.AnswerCall in HandleCallEvent:
//	     hold = min(voice.inbound.answer_hold_ms, time until tier-1 ready).
//	     hold 0 answers immediately — today's ordering, byte-identical.
//	CP8  Fail-open, in this order: hold 0 -> answer now; no StreamURL ->
//	     the existing refusal path is unchanged (no AnswerCall, no wait);
//	     hold budget expires -> answer now; any error -> answer now.
//	CP8  Tier 1 = the persistent pickup line, always served from the
//	     store, never gated on the LLM. Tier 2 = the personalized line,
//	     best effort: it never blocks the answer, so a tier-2 miss cannot
//	     extend the hold.
//
// Ambiguity reported in the completion report: CP8 pins the BEHAVIOUR but
// not the seam. This gate assumes the budget enters through
// ManagerConfig{AnswerHoldMs, Personalized, KnownLines} — the same
// repository convention every other manager knob uses (StreamURL, Codec) —
// and observes only AnswerCall timing, so no new manager symbol is named
// beyond those three config fields.

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voice/telnyx"
)

// holdGateController records WHEN AnswerCall landed, not just how often.
type holdGateController struct {
	mu         sync.Mutex
	answers    int
	answeredAt []time.Time
	hangups    int
	answerErr  error
}

func (f *holdGateController) AnswerCall(_ context.Context, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers++
	f.answeredAt = append(f.answeredAt, time.Now())
	return f.answerErr
}

func (f *holdGateController) StartStreaming(_ context.Context, _, _ string, _ telnyx.Codec) error {
	return nil
}

func (f *holdGateController) HangupCall(_ context.Context, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hangups++
	return nil
}

func (f *holdGateController) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.answers
}

// holdGateManager builds a manager with the CP8 budget wired.
func holdGateManager(tel telnyx.CallController, cfg ManagerConfig) *Manager {
	return NewManager(cfg, tel, nil)
}

// TestInboundHoldBudget pins F12/CP8: hold 0 answers at once; a positive
// hold waits, and waits at most the budget.
func TestInboundHoldBudget(t *testing.T) {
	t.Run("hold zero answers immediately", func(t *testing.T) {
		tel := &holdGateController{}
		m := holdGateManager(tel, ManagerConfig{StreamURL: "wss://tunnel.example/media", AnswerHoldMs: 0})

		start := time.Now()
		if err := m.HandleCallEvent(context.Background(), inboundInitiated("cc-hold-zero")); err != nil {
			t.Fatalf("handle call.initiated: %v", err)
		}
		elapsed := time.Since(start)
		if got := tel.count(); got != 1 {
			t.Fatalf("AnswerCall count = %d, want 1", got)
		}
		if elapsed > 100*time.Millisecond {
			t.Errorf("hold 0 answered after %s; today's ordering answers immediately (CP8)", elapsed)
		}
	})

	t.Run("positive hold is bounded by the budget", func(t *testing.T) {
		const hold = 150 * time.Millisecond
		tel := &holdGateController{}
		m := holdGateManager(tel, ManagerConfig{
			StreamURL:    "wss://tunnel.example/media",
			AnswerHoldMs: int(hold / time.Millisecond),
		})

		start := time.Now()
		if err := m.HandleCallEvent(context.Background(), inboundInitiated("cc-hold-budget")); err != nil {
			t.Fatalf("handle call.initiated: %v", err)
		}
		elapsed := time.Since(start)
		if got := tel.count(); got != 1 {
			t.Fatalf("AnswerCall count = %d, want 1 (the hold must never swallow the answer)", got)
		}
		if elapsed < hold/2 {
			t.Errorf("answered after %s with a %s budget; the hold did not wait (CP8)", elapsed, hold)
		}
		if elapsed > 2*time.Second {
			t.Errorf("answered after %s with a %s budget; the hold is not bounded (CP8)", elapsed, hold)
		}
	})
}

// TestInboundHoldFailOpen pins F12/CP8: every refusal/error path answers
// (or refuses) immediately, never after the budget.
func TestInboundHoldFailOpen(t *testing.T) {
	t.Run("no stream url refuses without waiting", func(t *testing.T) {
		tel := &holdGateController{}
		m := holdGateManager(tel, ManagerConfig{AnswerHoldMs: 5000})

		start := time.Now()
		err := m.HandleCallEvent(context.Background(), inboundInitiated("cc-hold-nourn"))
		elapsed := time.Since(start)
		if err == nil {
			t.Fatal("an inbound call with no stream url must be refused (CP8: existing refusal path unchanged)")
		}
		if got := tel.count(); got != 0 {
			t.Errorf("AnswerCall count = %d, want 0 (the refusal happens BEFORE the answer)", got)
		}
		if elapsed > 200*time.Millisecond {
			t.Errorf("the refusal waited %s on a 5s budget; fail-open answers/refuses immediately (CP8)", elapsed)
		}
	})

	t.Run("answer error surfaces without waiting", func(t *testing.T) {
		tel := &holdGateController{answerErr: context.Canceled}
		m := holdGateManager(tel, ManagerConfig{
			StreamURL:    "wss://tunnel.example/media",
			AnswerHoldMs: 5000,
		})

		start := time.Now()
		err := m.HandleCallEvent(context.Background(), inboundInitiated("cc-hold-anserr"))
		elapsed := time.Since(start)
		if err == nil {
			t.Fatal("an AnswerCall error must surface from HandleCallEvent (CP8: any error -> answer now)")
		}
		// ORCHESTRATOR DELTA 2026-12-01: the manager ceiling is 3500 ms (the
		// design's ~3 s ring window needs a ceiling above 3000), so the clamp
		// shows up at 3.5 s, not 2 s. The pin still proves the budget is
		// clamped and the error does not sit out the full 5 s.
		if elapsed > 4*time.Second {
			t.Errorf("the error path took %s on a 5s budget; it must be clamped by the ceiling, not sit out the hold (CP8)", elapsed)
		}
	})
}

// TestInboundTierTwoDropped pins F12/CP8: tier 2 (personalized) is best
// effort — with nothing ready it is dropped and the answer still lands
// inside the budget.
func TestInboundTierTwoDropped(t *testing.T) {
	const hold = 100 * time.Millisecond
	tel := &holdGateController{}
	m := holdGateManager(tel, ManagerConfig{
		StreamURL:    "wss://tunnel.example/media",
		AnswerHoldMs: int(hold / time.Millisecond),
		Personalized: true,
		KnownLines:   []string{"Hey {name}, thanks for calling."},
	})

	start := time.Now()
	if err := m.HandleCallEvent(context.Background(), inboundInitiated("cc-hold-tier2")); err != nil {
		t.Fatalf("handle call.initiated: %v", err)
	}
	elapsed := time.Since(start)
	if got := tel.count(); got != 1 {
		t.Fatalf("AnswerCall count = %d, want exactly 1 (tier 2 must never answer twice or block)", got)
	}
	if elapsed > 1*time.Second {
		t.Errorf("tier 2 extended the answer to %s past a %s budget (CP8: tier 2 never blocks)", elapsed, hold)
	}
}
