package providers

// qwen_events_latch_test.go — regression pin for voice-omni #569: the qwen
// adapter rotates a fresh turn-scoped event stream at every turn close
// (closeEventStream). The consumer (the child's omniPump) latches
// Events() only AFTER Connect returns, and Connect returns on DIAL while
// the handshake + a server-proactive turn complete asynchronously on the
// read pump. When a turn retired BEFORE the consumer's first latch, the
// retired stream's buffered events (Ready/TurnStart/TurnFinal) were lost
// with the old channel — the pump was handed the fresh empty one, so the
// hosted prompt never reached the daemon (the intermittent TestOmniDualParity
// qwen-leg failure: kinds seen [said]). Events() must hand back retired
// unlatched streams oldest-first; a stream a consumer already holds keeps
// its close-as-turn-close semantics and is never re-handed.

import (
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voice/omni"
)

func qwenDrainEvents(t *testing.T, ch <-chan omni.Event, want int) []omni.Event {
	t.Helper()
	var got []omni.Event
	deadline := time.After(2 * time.Second)
	for len(got) < want {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("stream closed after %d/%d events: %v", len(got), want, got)
			}
			got = append(got, ev)
		case <-deadline:
			t.Fatalf("only %d/%d events delivered before timeout: %v", len(got), want, got)
		}
	}
	return got
}

func qwenAwaitStreamClosed(t *testing.T, ch <-chan omni.Event) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return
			}
			t.Fatalf("unexpected extra event on a retired turn stream: %v", ev)
		case <-deadline:
			t.Fatal("retired turn stream did not close")
		}
	}
}

// TestQwenEventsLateLatchKeepsRetiredTurn is the #569 pin: a full turn
// (Ready → TurnStart → TurnFinal) is emitted and its stream retired BEFORE
// any consumer calls Events(). The late latch must still receive all three
// events in order on the retired stream, observe its close, and then
// re-latch the fresh live stream.
func TestQwenEventsLateLatchKeepsRetiredTurn(t *testing.T) {
	s := newQwenSession()
	t.Cleanup(func() { _ = s.Close() }) //nolint:errcheck // teardown

	s.emit(omni.Event{Kind: omni.EventReady})
	s.emit(omni.Event{Kind: omni.EventTurnStart})
	s.emit(omni.Event{Kind: omni.EventTurnFinal, Role: "user", Text: "hello", Final: true})
	s.closeEventStream()

	first := s.Events()
	got := qwenDrainEvents(t, first, 3)
	if got[0].Kind != omni.EventReady || got[1].Kind != omni.EventTurnStart ||
		got[2].Kind != omni.EventTurnFinal || got[2].Text != "hello" {
		t.Fatalf("late-latched retired stream events = %v, want [ready turn_start turn_final(hello)] in order (#569: rotating the stream before Events() must not drop buffered events)", got)
	}
	qwenAwaitStreamClosed(t, first)

	// The retired stream drained: Events() now hands out the live stream.
	second := s.Events()
	if second == first {
		t.Fatal("Events() returned the retired closed stream a second time after it drained")
	}
	s.emit(omni.Event{Kind: omni.EventTurnStart})
	if ev := qwenDrainEvents(t, second, 1)[0]; ev.Kind != omni.EventTurnStart {
		t.Fatalf("live stream event = %s, want turn_start", ev.Kind)
	}
}

// TestQwenEventsLatchedStreamClosesPerTurn pins the pre-existing
// turn-close proof for a consumer that latches BEFORE the turn closes: its
// channel closes at the turn close (close-as-proof), is not re-handed by a
// later Events(), and a turn that closes again before the consumer
// re-latches is still delivered (no loss across a slow re-latch).
func TestQwenEventsLatchedStreamClosesPerTurn(t *testing.T) {
	s := newQwenSession()
	t.Cleanup(func() { _ = s.Close() }) //nolint:errcheck // teardown

	first := s.Events() // latch before any turn closes
	s.emit(omni.Event{Kind: omni.EventReady})
	s.closeEventStream()
	if ev := qwenDrainEvents(t, first, 1)[0]; ev.Kind != omni.EventReady {
		t.Fatalf("first stream event = %s, want ready", ev.Kind)
	}
	qwenAwaitStreamClosed(t, first) // the held channel's close IS the turn-close proof

	// Turn 2 completes (emit + close) before the consumer re-latches.
	s.emit(omni.Event{Kind: omni.EventTurnFinal, Role: "user", Text: "second", Final: true})
	s.closeEventStream()
	second := s.Events()
	if second == first {
		t.Fatal("Events() re-handed the already-latched retired stream")
	}
	if ev := qwenDrainEvents(t, second, 1)[0]; ev.Kind != omni.EventTurnFinal || ev.Text != "second" {
		t.Fatalf("second stream event = %+v, want turn_final(second)", ev)
	}
	qwenAwaitStreamClosed(t, second)

	third := s.Events()
	if third == first || third == second {
		t.Fatal("Events() must hand out a fresh live stream after the previous ones closed")
	}
}
