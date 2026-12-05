package providers

// Issue #212 red-proof pin: a rumble WS dial whose handshake HANGS (the
// server accepts TCP but never completes the upgrade, or a black-holed
// route) used to block run() forever with zero diagnostics — the call
// stayed silently deaf: no dial-failure log, no retry, no transcript, and
// the operator saw NO established WS on the server. The in-call evidence
// (2026-12-02 00:19/00:20 child.log: "rumble stt stream armed" + mic
// flowing + zero STT activity + no established WS on socrates) is exactly
// this shape: websocket.Dial honors only the caller's ctx, and the
// pipeline ctx never expires mid-call, so an unbounded dial hangs the
// whole transcript lane past teardown.
//
// The contract this pin locks: EVERY dial attempt is bounded by its own
// timeout, so a hung handshake surfaces through the SAME bounded retry
// chain a refused dial takes — retry, permanent failure, close(out) —
// within a known bound. Downstream this rides the pipeline's existing
// deaf-call visibility (ERROR log + stt_deaf frame on the permanent
// failure path). Before the fix this pin times out (the run goroutine is
// wedged inside the dial; out never closes); after it, out closes within
// the bound no matter how long the dialer blocks.

import (
	"context"
	"sync"
	"testing"
	"time"
)

// blockingDialer is a dialer whose handshake never completes: it blocks
// until its own ctx is cancelled (the exact hang shape — TCP connected,
// upgrade response never arrives, caller ctx has no deadline).
type blockingDialer struct {
	mu       sync.Mutex
	attempts int
	release  chan struct{} // closed by the test to unblock a hung dial
}

func (b *blockingDialer) dial(ctx context.Context, _, _ string, _ wsHeader) (wsSession, error) {
	b.mu.Lock()
	b.attempts++
	n := b.attempts
	b.mu.Unlock()
	if n > 1 {
		// Post-fix retries must still be bounded: keep blocking; the
		// per-attempt timeout (not this dialer) has to move the chain.
		<-ctx.Done()
		return nil, ctx.Err()
	}
	// First attempt: block until released OR ctx cancel.
	select {
	case <-b.release:
		return rumbleStubSession{}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (b *blockingDialer) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.attempts
}

// TestRumbleHungDialCannotDeafenSilently: a dial that never completes must
// still end the transcript stream within the bounded-attempts window (the
// fail-soft permanent-failure posture), so consumeTranscripts sees EOF and
// the pipeline's deaf-call visibility fires — never a silent forever-wedge.
func TestRumbleHungDialCannotDeafenSilently(t *testing.T) {
	pushFastRumbleDialTimeout(t)
	b := &blockingDialer{release: make(chan struct{})}
	saved := rumbleDialer
	t.Cleanup(func() { rumbleDialer = saved })
	rumbleDialer = b.dial

	stt, err := NewSTT(ProviderConfig{
		Vendor: "rumble", Model: "Reson8/Rumble-2-Flash",
		BaseURL: "ws://stub.invalid", SampleRate: 16000,
	}, "")
	if err != nil {
		t.Fatalf("NewSTT(rumble): %v", err)
	}

	pcm := make(chan []byte)
	close(pcm) // pcm closed with zero chunks: the dial triggers immediately
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := stt.Stream(ctx, pcm)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}

	// The transcript stream MUST close within the bounded retry window
	// (attempts x per-attempt dial timeout + backoff), even though the
	// dialer itself never returns on its own. RED (pre-fix): run() is
	// wedged inside the first dial; out never closes; this fires.
	drainRumble(t, out, rumbleDialHangBound())

	if got := b.count(); got != rumbleDialAttempts {
		t.Fatalf("dial attempts = %d, want exactly %d (every attempt must be individually bounded)",
			got, rumbleDialAttempts)
	}
}

// pushFastRumbleDialTimeout shrinks the per-attempt dial timeout and the
// backoff for tests; restores both via t.Cleanup (the pre-fix shape
// returned the restore func and its only caller DISCARDED it, leaking the
// 150 ms budget into every later dial in the same package run — a
// deadline-exceeded-attempts=3 failure in any test ordered after this
// one).
func pushFastRumbleDialTimeout(t *testing.T) func() {
	t.Helper()
	oldTO, oldDelay := rumbleDialTimeout, rumbleDialRetryDelay
	rumbleDialTimeout = 150 * time.Millisecond
	rumbleDialRetryDelay = 20 * time.Millisecond
	restore := func() { rumbleDialTimeout, rumbleDialRetryDelay = oldTO, oldDelay }
	t.Cleanup(restore)
	return restore
}

// rumbleDialHangBound is the wall-clock ceiling the pin grants the whole
// bounded chain: attempts x (dial timeout + backoff) with headroom.
func rumbleDialHangBound() time.Duration {
	return time.Duration(rumbleDialAttempts)*(rumbleDialTimeout+rumbleDialRetryDelay) + 2*time.Second
}
