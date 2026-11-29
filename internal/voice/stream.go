package voice

import (
	"context"
	"strings"
	"sync"
)

// StreamSink is the per-turn accumulator for streamed assistant TEXT deltas
// (branch 02, CT5). The daemon bridge attaches one to a turn's context via
// WithStreamSink and feeds it from the agent loop's delta callback; the talk
// loop drains it concurrently, speaking each sentence as soon as its
// terminator arrives instead of waiting for the whole reply.
//
// The terminator set matches voice.SplitSentences (supervisor.go): '.', '!',
// '?' and newline. A delta may split mid-word or mid-sentence — only the
// ACCUMULATED buffer is scanned, so no text is dropped or duplicated. An
// unterminated tail is flushed exactly once by Close().
//
// The wake channel carries EDGE signals only (cap 1, drain-on-send): no
// mutex is held while signalling or waiting, and a slow/absent consumer
// can never block OnDelta or the LLM callback goroutine.
type StreamSink struct {
	mu     sync.Mutex
	buf    strings.Builder
	closed bool
	wake   chan struct{} // cap 1, non-blocking send
}

// NewStreamSink returns an empty, open sink.
func NewStreamSink() *StreamSink {
	return &StreamSink{wake: make(chan struct{}, 1)}
}

// OnDelta appends one assistant text delta to the sink. Empty deltas are
// ignored. It never blocks and never fails — a dead sink must not fail the
// LLM call that produced the delta.
func (s *StreamSink) OnDelta(text string) {
	if s == nil || text == "" {
		return
	}
	s.mu.Lock()
	s.buf.WriteString(text)
	s.mu.Unlock()
	s.signal()
}

// signal posts a wake edge without ever blocking. A pending edge already in
// the channel covers any number of deltas, so the send is dropped on full.
func (s *StreamSink) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// NextSentence returns the next complete sentence (terminator included) or
// the final unterminated tail after Close. ok=false means: closed and
// drained, or ctx cancelled. A blocked call returns promptly on ctx cancel
// (barge-in / teardown) with ok=false and emits nothing.
func (s *StreamSink) NextSentence(ctx context.Context) (string, bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		// Cancelled contexts never park and never emit, even with a
		// complete sentence already buffered.
		if ctx.Err() != nil {
			return "", false
		}
		s.mu.Lock()
		text, ok := s.takeLocked()
		closed := s.closed
		s.mu.Unlock()
		if ok {
			return text, true
		}
		if closed {
			return "", false
		}
		select {
		case <-ctx.Done():
			return "", false
		case <-s.wake:
			// Re-scan the accumulated buffer under the mutex.
		}
	}
}

// takeLocked extracts the next unit from the buffer. Caller holds s.mu.
func (s *StreamSink) takeLocked() (string, bool) {
	text := s.buf.String()
	if i := sentenceTerminatorIndex(text); i >= 0 {
		// Terminators are ASCII single-byte runes, so i+1 lands right
		// after the terminator. Keep the remainder for the next call.
		s.buf.Reset()
		s.buf.WriteString(text[i+1:])
		return text[:i+1], true
	}
	// Close flushes the unterminated tail once, then the drain ends.
	if s.closed && strings.TrimSpace(text) != "" {
		s.buf.Reset()
		return text, true
	}
	return "", false
}

// sentenceTerminatorIndex returns the byte index of the first terminator
// matching SplitSentences, or -1 when the buffer has no complete sentence.
func sentenceTerminatorIndex(text string) int {
	for i, r := range text {
		if r == '.' || r == '!' || r == '?' || r == '\n' {
			return i
		}
	}
	return -1
}

// Remainder returns accumulated text not yet returned by NextSentence.
func (s *StreamSink) Remainder() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// Close marks the sink drained: the next NextSentence flushes the tail, and
// subsequent calls return ok=false. It never clears the buffer (a reader may
// still be inspecting Remainder) and never blocks.
func (s *StreamSink) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.signal()
}

type streamSinkCtxKey struct{}

// WithStreamSink attaches a per-turn sink to ctx. A nil sink is a no-op and
// returns ctx unchanged (no sink = legacy off row).
func WithStreamSink(ctx context.Context, s *StreamSink) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if s == nil {
		return ctx
	}
	return context.WithValue(ctx, streamSinkCtxKey{}, s)
}

// StreamSinkFrom returns the sink carried by ctx, or nil when none was set.
func StreamSinkFrom(ctx context.Context) *StreamSink {
	if ctx == nil {
		return nil
	}
	s, _ := ctx.Value(streamSinkCtxKey{}).(*StreamSink)
	return s
}
