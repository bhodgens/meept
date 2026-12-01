package agent

// Pins for the voice delta sink containment seam. The SINGLE containment
// point is invokeVoiceDeltaSink, invoked by voiceDeltaCommit (loop.go) on
// every sink call; RunVoiceSpokenRewriteRetry installs NO wrap of its own
// (bughunt 2026-11-30 H17: the retired wrap re-armed the one-flush latch via
// SetVoiceDeltaSink's reset side effect and clobbered concurrent writers).
// These pins install panicking sinks through the real SetVoiceDeltaSink
// seam, drive the REAL RunOnce and RunVoiceSpokenRewriteRetry ->
// reasoningCycle -> voiceDeltaCommit paths, and assert (a) no panic escapes,
// (b) a WARN with the panic value AND a stack attribute is logged (E3), and
// (c) the rewrite path leaves the loop's sink field and flush latch alone.

import (
	"context"
	"log/slog"
	"reflect"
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
	_, _, ok := h.voiceDeltaPanicAttrs()
	return ok
}

// voiceDeltaPanicAttrs returns the "panic" and "stack" attribute values of
// the first "voice delta sink panicked" WARN record, if any. The stack
// attribute must be non-empty: internal/daemon/AGENTS.md - a recover that
// logs no stack makes this class undiagnosable from the log.
func (h *panicWarnHandler) voiceDeltaPanicAttrs() (panicVal, stackVal string, ok bool) {
	for _, r := range h.records {
		if !strings.Contains(r.Message, "voice delta sink panicked") {
			continue
		}
		foundPanic, foundStack := false, false
		r.Attrs(func(a slog.Attr) bool {
			switch a.Key {
			case "panic":
				if strings.Contains(a.Value.String(), pinSinkPanic) {
					panicVal = a.Value.String()
					foundPanic = true
				}
			case "stack":
				if strings.TrimSpace(a.Value.String()) != "" {
					stackVal = a.Value.String()
					foundStack = true
				}
			}
			return true
		})
		if foundPanic && foundStack {
			return panicVal, stackVal, true
		}
	}
	return "", "", false
}

const pinSinkPanic = "pin: sink exploded"

// TestVoiceDeltaPanicContainment_RealCommitPath is the non-vacuous pin for
// the commit-site seam. A panicking sink is installed through the real
// SetVoiceDeltaSink seam (wrapped in the contained closure), RunOnce drives
// a one-iteration final-text reply through the real streaming callback and
// voiceDeltaCommit -> invokeVoiceDeltaSink. With the containment removed
// the panic escapes and the test fails (red-run proof).
func TestVoiceDeltaPanicContainment_RealCommitPath(t *testing.T) {
	h := &panicWarnHandler{}
	chatter := &voiceDeltaChatter{deltas: []string{"The answer ", "is fine."}}
	loop := NewAgentLoop("voice-delta-panic-pin", t.TempDir(),
		WithLLMChatter(chatter),
		WithLoopLogger(slog.New(h)),
	)

	var calls int
	loop.SetVoiceDeltaSink(func(string) {
		calls++
		panic(pinSinkPanic)
	})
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

// TestVoiceDeltaPanicContainment_RewriteProductionPath pins the rewrite turn
// (RunVoiceSpokenRewriteRetry) with the sink installed RAW - exactly as the
// daemon installs it. The rewrite path installs NO wrap of its own (H17):
// containment comes from the commit site (voiceDeltaCommit ->
// invokeVoiceDeltaSink), so a panicking sink still cannot fail a live voice
// turn, and the loop's sink field stays untouched.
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

// TestVoiceDeltaRewriteRetryLeavesSinkFieldAlone pins H17 (bughunt
// 2026-11-30): RunVoiceSpokenRewriteRetry must NOT swap the loop's sink.
// The retired wrap installed guardedVoiceDeltaSink via SetVoiceDeltaSink and
// restored it with a defer - (a) clobbering any writer that landed during
// the rewrite (the daemon installs/clears the sink per turn in
// internal/daemon/voice_employee.go), and (b) re-arming the one-flush latch
// TWICE (SetVoiceDeltaSink resets voiceDeltaBuf and voiceDeltaFlushed on
// both the install and the restore), leaving flushed=false with a sink
// still installed so a second voiceDeltaCommit would flush again. The pin
// drives the REAL rewrite path with a NON-panicking sink and asserts, after
// the call, that the sink field holds EXACTLY the installed function and
// voiceDeltaFlushed is still the consumed true (latch untouched).
func TestVoiceDeltaRewriteRetryLeavesSinkFieldAlone(t *testing.T) {
	// A first machine-shaped reply forces the spoken guard's rewrite seam;
	// the rewrite's second response is clean spoken prose.
	chatter := &voiceDeltaScriptedChatter{responses: []voiceDeltaScriptedResponse{
		{deltas: []string{"[unverified: no tools were executed this turn] bad first reply."}},
		{deltas: []string{"The corrected answer."}},
	}}
	loop := NewAgentLoop("voice-delta-rewrite-identity", t.TempDir(),
		WithLLMChatter(chatter))

	var got strings.Builder
	sink := func(delta string) { got.WriteString(delta) }
	loop.SetVoiceDeltaSink(sink)
	defer loop.SetVoiceDeltaSink(nil)

	if _, err := loop.RunOnce(context.Background(), "go", "conv-voice-delta-rewrite-identity"); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	got.Reset() // the first reply's deltas are already asserted elsewhere; only the rewrite matters here

	retry, err := loop.RunVoiceSpokenRewriteRetry(context.Background(), "conv-voice-delta-rewrite-identity")
	if err != nil {
		t.Fatalf("RunVoiceSpokenRewriteRetry: %v", err)
	}
	want := "The corrected answer."
	if retry != want {
		t.Fatalf("rewritten reply = %q, want %q", retry, want)
	}
	if fed := got.String(); fed != want {
		t.Fatalf("sink received %q, want exactly the rewritten reply %q (one flush, not two)", fed, want)
	}

	loop.mu.RLock()
	fieldSink := loop.voiceDeltaSink
	flushed := loop.voiceDeltaFlushed
	bufLen := loop.voiceDeltaBuf.Len()
	loop.mu.RUnlock()
	if !reflect.ValueOf(fieldSink).IsValid() || reflect.ValueOf(fieldSink).Pointer() != reflect.ValueOf(sink).Pointer() {
		t.Fatalf("sink field was swapped by the rewrite path: %p, want the installed %p (H17 last-mutation-wins)",
			fieldSink, sink)
	}
	if !flushed {
		t.Fatal("voiceDeltaFlushed is false after the rewrite; the retired wrap re-armed the one-flush latch (H17)")
	}
	if bufLen != 0 {
		t.Fatalf("voiceDeltaBuf holds %d bytes after the rewrite; the retired wrap left a dirty buffer (H17)", bufLen)
	}
}
