package voice

// Phase-0 gate tests for branch 02 (LLM -> TTS sentence streaming), F5/F6
// and the frozen TurnRunner interface shape. These are TEST-ONLY: the
// StreamSink seam they exercise lands in 02/01 (internal/voice/stream.go).
//
// Do NOT rewrite these tests to match an implementation. When the seam lands
// they must go GREEN unchanged; until then the missing symbols are the RED
// reason.

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

// streamSinkCtx bounds every sink drain so a broken (blocking) NextSentence
// fails RED promptly instead of hanging the gate run.
func streamSinkCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// TestStreamSinkSplitsSentences pins F5: deltas may split mid-word, but a
// sentence is released only at a SplitSentences terminator over the
// ACCUMULATED buffer. The tail without a terminator stays in Remainder()
// until Close() flushes it.
func TestStreamSinkSplitsSentences(t *testing.T) {
	ctx := streamSinkCtx(t)
	sink := NewStreamSink()

	sink.OnDelta("The quick brown")
	sink.OnDelta(" fox jumps. Over the")

	first, ok := sink.NextSentence(ctx)
	if !ok {
		t.Fatal("NextSentence ok=false with a complete sentence buffered (want 'The quick brown fox jumps.')")
	}
	if got, want := strings.TrimSpace(first), "The quick brown fox jumps."; got != want {
		t.Errorf("first sentence = %q, want %q", got, want)
	}
	if got, want := strings.TrimSpace(sink.Remainder()), "Over the"; got != want {
		t.Errorf("Remainder = %q, want the unterminated tail %q", got, want)
	}

	// Close flushes the unterminated tail; the drain ends with ok=false.
	sink.Close()
	var tail []string
	for {
		s, ok := sink.NextSentence(ctx)
		if !ok {
			break
		}
		if strings.TrimSpace(s) != "" {
			tail = append(tail, strings.TrimSpace(s))
		}
	}
	if got, want := strings.Join(tail, " "), "Over the"; got != want {
		t.Errorf("closed-sink tail = %q, want %q (no text may be dropped)", got, want)
	}
}

// TestStreamSinkCancel pins CT7 P3 at the sink: a drain blocked on an
// unterminated buffer returns promptly with ok=false when the turn ctx is
// cancelled (barge-in / teardown). No sentence is emitted after cancel.
func TestStreamSinkCancel(t *testing.T) {
	sink := NewStreamSink()
	sink.OnDelta("partial without a terminator")

	ctx, cancel := context.WithCancel(context.Background())
	type result struct {
		text string
		ok   bool
	}
	res := make(chan result, 1)
	go func() {
		text, ok := sink.NextSentence(ctx)
		res <- result{text: text, ok: ok}
	}()
	cancel()

	select {
	case got := <-res:
		if got.ok {
			t.Errorf("NextSentence ok=true after ctx cancel (text %q); cancel must stop emission", got.text)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("NextSentence did not return within 2s of ctx cancel")
	}

	// An already-cancelled ctx must also fail fast, never park.
	ctx2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	done := make(chan result, 1)
	go func() {
		text, ok := sink.NextSentence(ctx2)
		done <- result{text: text, ok: ok}
	}()
	select {
	case got := <-done:
		if got.ok {
			t.Errorf("NextSentence ok=true on an already-cancelled ctx (text %q)", got.text)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("NextSentence parked on an already-cancelled ctx")
	}
}

// TestStreamSinkRemainder pins the mid-word delta case: the sink splits on
// the accumulated string, not on individual deltas, and never duplicates a
// sentence that was already returned.
func TestStreamSinkRemainder(t *testing.T) {
	ctx := streamSinkCtx(t)
	sink := NewStreamSink()

	sink.OnDelta("Hel")
	sink.OnDelta("lo wor")
	sink.OnDelta("ld. Next com")

	first, ok := sink.NextSentence(ctx)
	if !ok {
		t.Fatal("NextSentence ok=false with a completed first sentence")
	}
	if got, want := strings.TrimSpace(first), "Hello world."; got != want {
		t.Errorf("first sentence = %q, want %q", got, want)
	}
	if got, want := strings.TrimSpace(sink.Remainder()), "Next com"; got != want {
		t.Errorf("Remainder = %q, want %q", got, want)
	}

	sink.OnDelta("plete.")
	second, ok := sink.NextSentence(ctx)
	if !ok {
		t.Fatal("NextSentence ok=false after the tail received its terminator")
	}
	if got, want := strings.TrimSpace(second), "Next complete."; got != want {
		t.Errorf("second sentence = %q, want %q", got, want)
	}
	if got := strings.TrimSpace(sink.Remainder()); got != "" {
		t.Errorf("Remainder = %q after draining both sentences, want empty (no duplicate)", got)
	}
}

// TestTurnRunnerInterfaceUnchanged is a compile-shape pin: streaming rides
// the context (CT5), never a widened TurnRunner interface. It also checks
// the live interface's exact method set through reflection so an added
// method is caught even if every call site is updated.
func TestTurnRunnerInterfaceUnchanged(t *testing.T) {
	typ := reflect.TypeOf((*TurnRunner)(nil)).Elem()
	if typ.NumMethod() != 1 {
		t.Fatalf("TurnRunner has %d methods, want exactly 1 (Run)", typ.NumMethod())
	}
	m, ok := typ.MethodByName("Run")
	if !ok {
		t.Fatal("TurnRunner has no Run method")
	}
	// Method.Type on an INTERFACE method has NO receiver: Go reports only
	// the declared params (context.Context, SessionHandle, string) at
	// indices 0..2. (A concrete type's method set includes the receiver;
	// an interface's does not.) Orchestrator adjudication 2026-11-28:
	// the original pin expected 4 params / receiver at In(0), which is
	// wrong for interface method types and failed regardless of the
	// implementation. The frozen contract (binding.go) is unchanged.
	mt := m.Type
	if mt.NumIn() != 3 {
		t.Errorf("Run has %d params, want 3 (context.Context, SessionHandle, string)", mt.NumIn())
	}
	if mt.NumOut() != 2 {
		t.Errorf("Run has %d results, want 2", mt.NumOut())
	}
	ctxType := reflect.TypeOf((*context.Context)(nil)).Elem()
	errType := reflect.TypeOf((*error)(nil)).Elem()
	if mt.NumIn() == 3 {
		if mt.In(0) != ctxType || mt.In(1) != reflect.TypeOf(SessionHandle{}) || mt.In(2) != reflect.TypeOf("") {
			t.Errorf("Run signature = (%v, %v, %v), want (context.Context, SessionHandle, string)", mt.In(0), mt.In(1), mt.In(2))
		}
	}
	if mt.NumOut() == 2 && (mt.Out(0) != reflect.TypeOf("") || mt.Out(1) != errType) {
		t.Errorf("Run results = (%v, %v), want (string, error)", mt.Out(0), mt.Out(1))
	}
	// The existing fake must still satisfy the unmodified interface.
	var _ TurnRunner = (*fakeTurns)(nil)
}
