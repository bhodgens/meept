package voice

// Per-call turn-transcript registry (plan 20261128-voice-omni-leg,
// C-O9 + A8). The omni leg's turn rows — the user row from the hosted
// final and the assistant row for the DIRECTOR reply — must ride the
// SAME AppendTranscript path the cascade say path uses (R2/C-O9), and
// the A8 stale-inject guard must append the assistant row even when the
// inject frame itself is dropped (the caller did not HEAR it; the
// transcript must reflect what was generated).
//
// The TalkLoop is deliberately store-free (it holds only the narrow
// seams), so the wiring registers the call's transcript sink here at
// OnCallStart and the loop resolves it per ccid — the LocalSpliceFor
// package-registry precedent, not a new TalkDeps field on every
// construction site. Callers that never register (every legacy loop,
// the unit-test doubles) resolve to nil and the registry is a no-op.
//
// In production the daemon wiring adapts Binding.RunTurn as the
// TurnRunner, and Binding.RunTurn already appends both rows through
// CallStoreT.AppendTranscript (defect-B ordering: the user row BEFORE
// the LLM step). This registry exists for the turn-layer bookkeeping
// the LOOP owns on omni legs: stamping the user row at dispatch and the
// assistant row at reply time even when the say/inject send is guarded
// stale. A nil sink never blocks or errors the loop.

import (
	"context"
	"sync"
	"time"
)

// TurnTranscriptSink is the narrow append seam the loop writes omni
// turn rows through. *CallStore and the binding's store adapter satisfy
// it structurally; tests provide fakes.
type TurnTranscriptSink interface {
	AppendTranscript(ctx context.Context, callID string, line TranscriptLine) error
}

// C-O9 transcript provenance stamps (plan 20261128-voice-omni-leg).
// TranscriptSourceCascade is the legacy cascade leg's row stamp; the
// omni stamps distinguish the two router outcomes. The empty string
// stays valid during rollout (pre-omni rows, byte-identical).
const (
	TranscriptSourceCascade      = "cascade"
	TranscriptSourceOmniNative   = "omni-native"
	TranscriptSourceOmniInjected = "omni-injected"
)

// turnTranscriptRegistry is the keyed set of per-call sinks. All methods
// are nil-safe on lookup (an unregistered ccid resolves to nil).
var turnTranscriptRegistry = struct {
	mu    sync.Mutex
	sinks map[string]TurnTranscriptSink
}{
	sinks: make(map[string]TurnTranscriptSink),
}

// RegisterTurnTranscript binds one call's transcript sink for the loop's
// omni turn rows (wiring calls it at OnCallStart; teardown calls
// UnregisterTurnTranscript from the release fan-out). Re-registration
// for the same ccid replaces the sink (idempotent setup, the talk-loop
// map's F-6 posture).
func RegisterTurnTranscript(ccid string, sink TurnTranscriptSink) {
	if ccid == "" || sink == nil {
		return
	}
	turnTranscriptRegistry.mu.Lock()
	defer turnTranscriptRegistry.mu.Unlock()
	turnTranscriptRegistry.sinks[ccid] = sink
}

// UnregisterTurnTranscript drops the call's sink (release fan-out). A
// missing ccid is a no-op.
func UnregisterTurnTranscript(ccid string) {
	turnTranscriptRegistry.mu.Lock()
	defer turnTranscriptRegistry.mu.Unlock()
	delete(turnTranscriptRegistry.sinks, ccid)
}

// TurnTranscriptFor resolves the call's registered sink, or nil.
func TurnTranscriptFor(ccid string) TurnTranscriptSink {
	turnTranscriptRegistry.mu.Lock()
	defer turnTranscriptRegistry.mu.Unlock()
	return turnTranscriptRegistry.sinks[ccid]
}

// runTurnSourceRegistry is the per-call Run-turn assistant-row stamp
// override (leaf 06/01 e2e finding, 04/03 handoff ii completed): the
// shared Binding.RunTurn stamps TranscriptSourceOmniInjected
// unconditionally, which is right ONLY on omni legs — a cascade call's
// reply row must carry "" (legacy) or TranscriptSourceCascade. The
// wiring registers the stamp per call next to the sink (omni legs:
// omni-injected is suppressed anyway via the dedupe sink; cascade
// legs: the wiring stamps cascade). Unregistered = "" = legacy.
var runTurnSourceRegistry = struct {
	mu     sync.Mutex
	stamps map[string]string
}{stamps: make(map[string]string)}

// RegisterRunTurnSource binds one call's Run-turn row stamp override.
// Wiring calls it at OnCallStart (cascade legs: TranscriptSourceCascade;
// omni legs need no registration — the dedupe sink suppresses the
// binding row and the loop's registry rows are the record). Teardown
// drops it in the release fan-out.
func RegisterRunTurnSource(ccid, source string) {
	if ccid == "" {
		return
	}
	runTurnSourceRegistry.mu.Lock()
	defer runTurnSourceRegistry.mu.Unlock()
	if source == "" {
		delete(runTurnSourceRegistry.stamps, ccid)
		return
	}
	runTurnSourceRegistry.stamps[ccid] = source
}

// UnregisterRunTurnSource drops the call's stamp override (release).
func UnregisterRunTurnSource(ccid string) {
	runTurnSourceRegistry.mu.Lock()
	defer runTurnSourceRegistry.mu.Unlock()
	delete(runTurnSourceRegistry.stamps, ccid)
}

// RunTurnSourceFor resolves the call's Run-turn row stamp, or "".
func RunTurnSourceFor(ccid string) string {
	runTurnSourceRegistry.mu.Lock()
	defer runTurnSourceRegistry.mu.Unlock()
	return runTurnSourceRegistry.stamps[ccid]
}

// appendTurnRow appends one transcript row through the call's registered
// sink. A nil sink (never registered — cascade legs, plain test loops)
// is a silent no-op: the cascade path's rows ride Binding.RunTurn's own
// appends, and a lost bookkeeping row must never cut the caller's
// audio. The write is cancellation-resilient like the binding's
// (WithoutCancel under the hood would be the store's business; here the
// loop passes a live ctx and the store bounds the write itself).
// source is the C-O9 provenance stamp ("" for user rows; the assistant
// rows the loop owns carry TranscriptSourceOmniInjected).
func appendTurnRow(ctx context.Context, ccid, role, text, source string) {
	sink := TurnTranscriptFor(ccid)
	if sink == nil || text == "" {
		return
	}
	// The A8 stale path relies on the assistant row landing even after a
	// barge-in cancelled the turn context, so the append intentionally
	// uses a cancellation-derived-safe context — the same posture as the
	// binding's cancellation-resilient AppendTranscript.
	_ = sink.AppendTranscript(context.WithoutCancel(ctx), ccid, TranscriptLine{
		Role:   role,
		Text:   text,
		At:     time.Now().UTC(),
		Source: source,
	})
}
