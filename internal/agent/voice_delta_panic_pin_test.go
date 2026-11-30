package agent

// Pin for bughunt 2026-11-29 V3: commit 91585cde removed the defer/recover
// that used to wrap the voice delta sink. At HEAD the only invocation is
// voiceDeltaCommit's `l.voiceDeltaSink(text)` (loop.go:3124), outside the
// mutex and with no recovery, while loop.go:1095-1096 still promises a dead
// sink never fails the LLM call. These pins install a PANICKING sink through
// the real SetVoiceDeltaSink seam, drive the REAL RunOnce and
// RunVoiceSpokenRewriteRetry -> reasoningCycle -> voiceDeltaCommit paths,
// and assert (a) no panic escapes and (b) a WARN is logged. The containment
// helper lives in voice_spoken_guard.go (this leaf's owned file); the
// unguarded loop.go call site is reported as the blocked seam.

import (
	"context"
	"log/slog"
	"strings"
	"testing"
)

// panicWarnHandler records WARN records so the pins can assert the recovered
// sink failure stayed diagnosable rather than being silently swallowed.
type panicWarnHandler struct {
	records []slog.Record
}

func (h *panicWarnHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelWarn
}

func (h *panicWarnHandler) Handle(_ context.Context, r slog.Record) error {
	h.records = append(h.records, r.Clone())
	return nil
}

func (h *panicWarnHandler) WithAttrs(_ []slog.Attr) slog.Handler { return h }
func (h *panicWarnHandler) WithGroup(_ string) slog.Handler      { return h }

func (h *panicWarnHandler) hasVoiceDeltaPanic() bool {
	for _, r := range h.records {
		if !strings.Contains(r.Message, "voice delta sink panicked") {
			continue
		}
		found := false
		r.Attrs(func(a slog.Attr) bool {
			if a.Key == "panic" && strings.Contains(a.Value.String(), pinSinkPanic) {
				found = true
				return false
			}
			return true
		})
		if found {
			return true
		}
	}
	return false
}

const pinSinkPanic = "pin: sink exploded"

// TestVoiceDeltaPanicContainment_RealCommitPath is the non-vacuous pin for
// the loop.go:3124 seam. A panicking sink is installed directly through
// SetVoiceDeltaSink; RunOnce drives a one-iteration final-text reply through
// the real streaming callback and voiceDeltaCommit. The guarded wrapper is
// what makes the unmodified loop.go call site safe. With the guard removed
// the panic escapes and the test fails (red-run proof).
func TestVoiceDeltaPanicContainment_RealCommitPath(t *testing.T) {
	h := &panicWarnHandler{}
	chatter := &voiceDeltaChatter{deltas: []string{"The answer ", "is fine."}}
	loop := NewAgentLoop("voice-delta-panic-pin", t.TempDir(),
		WithLLMChatter(chatter),
		WithLoopLogger(slog.New(h)),
	)

	var calls int
	loop.SetVoiceDeltaSink(loop.guardedVoiceDeltaSink(func(string) {
		calls++
		panic(pinSinkPanic)
	}))
	defer loop.SetVoiceDeltaSink(nil)

	reply, err := loop.RunOnce(context.Background(), "go", "conv-voice-delta-panic-pin")
	if err != nil {
		t.Fatalf("RunOnce with panicking sink: %v", err)
	}
	if want := "The answer is fine."; reply != want {
		t.Fatalf("reply = %q, want %q (panic must not alter the turn)", reply, want)
	}
	if calls != 1 {
		t.Fatalf("panicking sink calls = %d, want 1 (final reply batch)", calls)
	}
	if !h.hasVoiceDeltaPanic() {
		t.Fatalf("no WARN logged for contained sink panic; records: %+v", h.records)
	}
}

// TestVoiceDeltaPanicContainment_RawSinkFirstTurn pins the PRODUCTION first
// turn shape: the daemon installs the raw sink (voice.StreamSink.OnDelta), not
// a test-wrapped guarded closure. A panicking sink must be contained by the
// commit site itself (loop.go voiceDeltaCommit -> invokeVoiceDeltaSink), with
// no panic escaping RunOnce. This pin FAILS if the commit site calls the raw
// sink function directly.
func TestVoiceDeltaPanicContainment_RawSinkFirstTurn(t *testing.T) {
	h := &panicWarnHandler{}
	chatter := &voiceDeltaChatter{deltas: []string{"The answer ", "is raw."}}
	loop := NewAgentLoop("voice-delta-panic-raw", t.TempDir(),
		WithLLMChatter(chatter),
		WithLoopLogger(slog.New(h)),
	)

	var calls int
	loop.SetVoiceDeltaSink(func(string) {
		calls++
		panic(pinSinkPanic)
	})
	defer loop.SetVoiceDeltaSink(nil)

	reply, err := func() (r string, err error) {
		defer func() {
			if rec := recover(); rec != nil {
				t.Fatalf("raw sink panic escaped RunOnce: %v", rec)
			}
		}()
		r, err = loop.RunOnce(context.Background(), "go", "conv-voice-delta-panic-raw")
		return
	}()
	if err != nil {
		t.Fatalf("RunOnce with raw panicking sink: %v", err)
	}
	if want := "The answer is raw."; reply != want {
		t.Fatalf("reply = %q, want %q (panic must not alter the turn)", reply, want)
	}
	if calls != 1 {
		t.Fatalf("raw panicking sink calls = %d, want 1 (final reply batch)", calls)
	}
	if !h.hasVoiceDeltaPanic() {
		t.Fatalf("no WARN logged for contained raw sink panic; records: %+v", h.records)
	}
}

// TestVoiceDeltaPanicContainment_RewriteProductionPath pins the production
// wiring added in RunVoiceSpokenRewriteRetry (owned file). The sink is
// installed RAW — exactly as the daemon installs it — and the rewrite method
// must wrap it before re-entering reasoningCycle so a panicking sink cannot
// fail a live voice turn. This also proves the helper is reachable from a
// production binary, not just from this test.
func TestVoiceDeltaPanicContainment_RewriteProductionPath(t *testing.T) {
	h := &panicWarnHandler{}
	// A first machine-shaped reply forces the spoken guard's rewrite seam.
	chatter := &voiceDeltaScriptedChatter{responses: []voiceDeltaScriptedResponse{
		{deltas: []string{"[unverified: no tools were executed this turn] bad first reply."}},
		{deltas: []string{"The corrected answer."}},
	}}
	loop := NewAgentLoop("voice-delta-rewrite-panic", t.TempDir(),
		WithLLMChatter(chatter), WithLoopLogger(slog.New(h)))

	var calls int
	loop.SetVoiceDeltaSink(func(string) {
		calls++
		panic(pinSinkPanic)
	})
	defer loop.SetVoiceDeltaSink(nil)

	if _, err := loop.RunOnce(context.Background(), "go", "conv-voice-delta-rewrite-panic"); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	got, err := func() (reply string, err error) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("RunVoiceSpokenRewriteRetry let sink panic escape: %v", r)
			}
		}()
		reply, err = loop.RunVoiceSpokenRewriteRetry(context.Background(), "conv-voice-delta-rewrite-panic")
		return
	}()
	if err != nil {
		t.Fatalf("RunVoiceSpokenRewriteRetry: %v", err)
	}
	if want := "The corrected answer."; got != want {
		t.Fatalf("rewritten reply = %q, want %q", got, want)
	}
	if calls == 0 {
		t.Fatal("panicking sink was never invoked on the rewrite path")
	}
	if !h.hasVoiceDeltaPanic() {
		t.Fatal("rewrite path did not log the contained sink panic")
	}
}

// TestVoiceDeltaPanicContainment_HelperDirect pins the containment helper
// itself: nil sink / nil receiver stay inert, a panicking sink is contained
// and logged.
func TestVoiceDeltaPanicContainment_HelperDirect(t *testing.T) {
	h := &panicWarnHandler{}
	loop := NewAgentLoop("voice-delta-direct", t.TempDir(), WithLoopLogger(slog.New(h)))

	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("invokeVoiceDeltaSink let panic escape: %v", r)
			}
		}()
		loop.invokeVoiceDeltaSink(func(string) { panic(pinSinkPanic) }, "delta")
	}()
	if !h.hasVoiceDeltaPanic() {
		t.Fatal("invokeVoiceDeltaSink did not log the recovered panic")
	}

	// Nil sink and nil receiver are inert.
	var nilLoop *AgentLoop
	nilLoop.invokeVoiceDeltaSink(nil, "x")
	loop.invokeVoiceDeltaSink(nil, "x")
}
