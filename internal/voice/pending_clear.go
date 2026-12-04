package voice

import (
	"context"
	"sync"
)

// Adapter-guard retraction edge (C2, bughunt 2026-12-04).
//
// The voice delta sink lives on the DAEMON adapter
// (internal/daemon/voice_employee.go), which consumes the agent loop's
// retraction marker as a control edge. When the spoken guard trips at the
// ADAPTER — the labelled-guard kill paths of C1, or a multi-sentence
// shared-guard shape the talk loop's per-sentence CheckSpokenText scan
// misses — no wasGuarded handoff runs in the talk loop, so the aired
// prefix audio would stay live with no clear frame reaching the child,
// and the corrected (rewritten) reply would stream behind a stale prefix.
//
// The contract the fix implements (exactly-once, one clear per guard
// trip): the adapter's sink callback records a pending retraction edge on
// the turn context; the completion path — Binding.RunTurn, which runs
// AFTER Runs returns and therefore BEFORE the talk loop's remainder
// reconciliation streams the corrected reply — drains the edge exactly
// once and sends the clear frame the wasGuarded handoff would have sent.
//
// Per-call state only: one atomic swap per turn, no cross-turn leakage
// (the context is per-turn), no goroutines.

type clearFrameCtxKey struct{}

// WithPendingClearFrame attaches the pending-clear-frame edge slot to a
// turn context. The slot starts EMPTY (false): only a consumed retraction
// marker sets it, exactly once. Nil-clearFn-safe (no-op).
func WithPendingClearFrame(ctx context.Context, fn *PendingClearFrame) context.Context {
	if ctx == nil || fn == nil {
		return ctx
	}
	return context.WithValue(ctx, clearFrameCtxKey{}, fn)
}

// ClearFrameFrom returns the pending-clear-frame edge slot carried by ctx,
// or nil when none was set (pre-C2 lanes stay byte-identical: a nil slot
// is never drained).
func ClearFrameFrom(ctx context.Context) *PendingClearFrame {
	if ctx == nil {
		return nil
	}
	fn, _ := ctx.Value(clearFrameCtxKey{}).(*PendingClearFrame)
	return fn
}

// PendingClearFrame is one turn's pending adapter-guard retraction edge:
// a boolean slot the delta-sink callback sets when it consumes the loop's
// retraction marker, and the completion path drains (TestAndClear)
// exactly once before the corrected reply streams.
type PendingClearFrame struct {
	mu    sync.Mutex
	pends bool
}

// NewPendingClearFrame returns an empty edge slot.
func NewPendingClearFrame() *PendingClearFrame {
	return &PendingClearFrame{}
}

// Latch records that the adapter consumed a retraction marker this turn.
// Idempotent: a second marker in the same turn is the same single guard
// trip and never queues a second clear.
func (p *PendingClearFrame) Latch() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.pends = true
	p.mu.Unlock()
}

// TestAndClear drains the edge: true exactly once per guard trip (the
// first drain after a Latch), false on every subsequent drain and on a
// never-latched slot.
func (p *PendingClearFrame) TestAndClear() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.pends {
		return false
	}
	p.pends = false
	return true
}
