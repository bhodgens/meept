package voice

// talkloop_omni_said_test.go — F5 pins (bughunt 2026-12-11 omni-leg
// audit): (H24) a FINAL said frame on a turn whose route verdict was
// NATIVE appends ONE assistant transcript row with source
// TranscriptSourceOmniNative through the existing appendTurnRow path;
// the same frame on a DIRECTOR turn lands NO row (the binding's RunTurn
// owns that row — the H15 one-writer-per-row pin holds); every final
// stamps the A3/R9 AudioActive feed (lastHostedSaidAt). (M10) an
// omni_router=auto loop with a nil classifier logs the inert-router
// INFO ONCE PER CALL, never per turn.
//
// TURN-KEY LIMITATION (reported, pinned): the child's said frame shape
// is frozen {call_id,event:said,text,final} (voiceframe is F1-owned),
// so native-vs-director correlation rides the loop's current-turn
// latch. A final that arrives after a newer prompt re-routed the turn
// lands the audio stamp only — never a mis-attributed row.
// TestNativeSaidRowAfterDirectorFlip pins that boundary honestly.

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

// saidRowCalls captures every appended transcript row (mirrors
// omniRowCalls from talkloop_omni_rows_test.go, which lives in the same
// package; this variant is local to the said pins so it can run
// without the Binding stack).
type saidRowCalls struct {
	mu   sync.Mutex
	rows []TranscriptLine
}

func (r *saidRowCalls) AppendTranscript(_ context.Context, _ string, line TranscriptLine) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows = append(r.rows, line)
	return nil
}

func (r *saidRowCalls) snapshot() []TranscriptLine {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]TranscriptLine, len(r.rows))
	copy(out, r.rows)
	return out
}

func (r *saidRowCalls) bySource(source string) []TranscriptLine {
	var out []TranscriptLine
	for _, l := range r.snapshot() {
		if l.Source == source {
			out = append(out, l)
		}
	}
	return out
}

// newSaidTestLoop builds an omni-leg loop with a captured logger and a
// row sink registered for ccid. The router knob drives the verdict
// path; a nil Classify + auto is the M10 inert configuration.
func newSaidTestLoop(t *testing.T, ccid string, cfg TalkLoopConfig) (*TalkLoop, *saidRowCalls, *captureHandler) {
	t.Helper()
	rows := &saidRowCalls{}
	RegisterTurnTranscript(ccid, rows)
	t.Cleanup(func() { UnregisterTurnTranscript(ccid) })

	recs := &captureHandler{}
	logger := slog.New(recs)

	sink := &recordSink{}
	loop := NewTalkLoop(TalkDeps{
		Supervisor: &cannedSupervisor{},
		Turns:      &fakeTurns{reply: "canned reply"},
		SessionFor: constSession(SessionHandle{ID: "s", ConversationID: "c"}),
		Send:       sink.Send,
		OnEnd:      func(ccid, reason string) {},
		Logger:     logger,
		OmniLeg:    true,
	}, cfg)
	return loop, rows, recs
}

// inertLogCount counts the M10 inert-router INFO lines captured.
func inertLogCount(h *captureHandler) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, r := range h.records {
		if strings.Contains(r.Message, "omni router inert: no classifier (auto->native)") {
			n++
		}
	}
	return n
}

// H24: on a NATIVE-routed turn, NoteHostedSaidFinal appends exactly ONE
// assistant row with the omni-native source and stamps the audio feed.
func TestNativeSaidFinalAppendsOmniNativeRow(t *testing.T) {
	const ccid = "cc-said-native"
	loop, rows, _ := newSaidTestLoop(t, ccid, TalkLoopConfig{
		SuppressGreeting: true,
		OmniRouter:       OmniRouterNative,
	})
	// Run the loop so a real final prompt trips routeHostedTurn (the
	// NATIVE verdict path), THEN land the said final.
	cancel, done := runLoop(t, loop, ccid)
	defer func() { cancel(); <-done }()

	last := true
	loop.frames <- Frame{CallID: ccid, Event: EventPrompt, Text: "what is on my calendar today", Last: &last}
	waitFor(t, 2*time.Second, "native verdict latched", func() bool {
		loop.omniMu.Lock()
		defer loop.omniMu.Unlock()
		return loop.nativeTurnOn
	})
	// No user-row double-append check needed here; the said half:
	before := len(rows.snapshot())
	loop.NoteHostedSaidFinal(ccid, "You have two meetings today.")
	if len(rows.bySource(TranscriptSourceOmniNative)) != 1 {
		t.Fatalf("omni-native assistant rows != 1 (and %d rows total landed): %+v",
			len(rows.snapshot()), rows.snapshot())
	}
	row := rows.bySource(TranscriptSourceOmniNative)[0]
	if row.Role != "assistant" || row.Text != "You have two meetings today." {
		t.Fatalf("native row = %+v, want the assistant said text", row)
	}
	if before != 1 { // just the native user row from the dispatch path
		t.Logf("pre-said rows = %d (user row expected)", before)
	}
	// A3/R9: the audio-activity feed saw the hosted speech.
	loop.omniMu.Lock()
	stamped := !loop.lastHostedSaidAt.IsZero()
	loop.omniMu.Unlock()
	if !stamped {
		t.Fatal("lastHostedSaidAt not stamped by the final said frame (AudioActive feed inert)")
	}
	// Empty text is a no-op (no second row, no stamp churn).
	loop.NoteHostedSaidFinal(ccid, "   ")
	if len(rows.bySource(TranscriptSourceOmniNative)) != 1 {
		t.Fatal("blank said text appended a row")
	}
}

// H24 (DIRECTOR side of the one-writer pin): with the turn routed to
// DIRECTOR, a final said frame lands NO native row — the binding's
// RunTurn owns the assistant row (H15).
func TestDirectorTurnSaidFinalLandsNoNativeRow(t *testing.T) {
	const ccid = "cc-said-director"
	loop, rows, _ := newSaidTestLoop(t, ccid, TalkLoopConfig{
		SuppressGreeting: true,
		OmniRouter:       OmniRouterDirector,
	})
	loop.NoteHostedSaidFinal(ccid, "echo of the director reply")
	if got := rows.bySource(TranscriptSourceOmniNative); len(got) != 0 {
		t.Fatalf("DIRECTOR-turn said final appended %d native rows (H15 one-writer pin): %+v", len(got), got)
	}
	// The audio stamp still lands — hosted speech was audible
	// regardless of the router outcome (R9).
	loop.omniMu.Lock()
	stamped := !loop.lastHostedSaidAt.IsZero()
	loop.omniMu.Unlock()
	if !stamped {
		t.Fatal("DIRECTOR-turn said final skipped the AudioActive stamp")
	}
}

// H24 limitation pin: after a DIRECTOR re-route of the CURRENT turn, a
// late final said frame lands NO row (never a mis-attributed row).
func TestNativeSaidRowAfterDirectorFlip(t *testing.T) {
	const ccid = "cc-said-flip"
	loop, rows, _ := newSaidTestLoop(t, ccid, TalkLoopConfig{
		SuppressGreeting: true,
		OmniRouter:       OmniRouterNative,
	})
	loop.setNativeTurnVerdict(true)
	loop.NoteHostedSaidFinal(ccid, "native answer")
	if len(rows.bySource(TranscriptSourceOmniNative)) != 1 {
		t.Fatal("baseline native row missing")
	}
	// A newer prompt routes DIRECTOR (supersedes the turn), then the OLD
	// turn's hosted final arrives late: latch says not-native -> dropped.
	loop.setNativeTurnVerdict(false)
	loop.NoteHostedSaidFinal(ccid, "late native answer")
	if len(rows.bySource(TranscriptSourceOmniNative)) != 1 {
		t.Fatalf("late said final row was (mis-)appended to the DIRECTOR turn: %+v", rows.snapshot())
	}
}

// M10: omni_router=auto with a nil classifier logs the inert-router
// INFO ONCE PER CALL (two turns = one line), still answers NATIVE.
func TestOmniRouterInertLogsOncePerCall(t *testing.T) {
	const ccid = "cc-inert-log"
	loop, _, recs := newSaidTestLoop(t, ccid, TalkLoopConfig{
		SuppressGreeting: true,
		OmniRouter:       OmniRouterAuto,
		// Classify deliberately nil: the inert configuration.
	})
	if v := loop.routeHostedTurn("first prompt"); v != omniRouteNative {
		t.Fatalf("inert auto verdict = %v, want native", v)
	}
	if v := loop.routeHostedTurn("second prompt"); v != omniRouteNative {
		t.Fatalf("inert auto verdict (2) = %v, want native", v)
	}
	if n := inertLogCount(recs); n != 1 {
		t.Fatalf("inert-router INFO lines = %d, want exactly 1 per call", n)
	}
	// RED-PROOF shape: the message text is pinned, not just counted.
	found := false
	recs.mu.Lock()
	for _, r := range recs.records {
		if r.Message == "voice talk loop: omni router inert: no classifier (auto->native)" {
			found = true
		}
	}
	recs.mu.Unlock()
	if !found {
		t.Fatal("inert-router INFO message drift (M10 pinned string)")
	}
}

// The cascade (non-omni) shape stays byte-identical: routeHostedTurn is
// never reached on a cascade leg (the dispatch site gates on
// deps.OmniLeg), so a cascade loop logs NOTHING about an inert router
// and the said latch never arms.
func TestCascadeLoopNeverTouchesOmniRouterState(t *testing.T) {
	const ccid = "cc-cascade-inert"
	rows := &saidRowCalls{}
	var buf strings.Builder
	logger := slog.New(slog.NewTextHandler(io.MultiWriter(&buf), nil))
	sink := &recordSink{}
	loop := NewTalkLoop(TalkDeps{
		Supervisor: &cannedSupervisor{},
		Turns:      &fakeTurns{reply: "cascade canned reply"},
		SessionFor: constSession(SessionHandle{ID: "s", ConversationID: "c"}),
		Send:       sink.Send,
		OnEnd:      func(ccid, reason string) {},
		Logger:     logger,
		OmniLeg:    false, // cascade
	}, TalkLoopConfig{
		SuppressGreeting: true,
		OmniRouter:       OmniRouterAuto,
	})
	cancel, done := runLoop(t, loop, ccid)
	defer func() { cancel(); <-done }()
	// Drive one final through the normal path; the router is not even
	// consulted (the OmniLeg gate), so no inert line, no native latch.
	last := true
	loop.frames <- Frame{CallID: ccid, Event: EventPrompt, Text: "hello there friend", Last: &last}
	time.Sleep(150 * time.Millisecond)
	if strings.Contains(buf.String(), "omni router inert") {
		t.Fatal("cascade leg logged the omni inert-router line")
	}
	loop.omniMu.Lock()
	native := loop.nativeTurnOn
	loop.omniMu.Unlock()
	if native {
		t.Fatal("cascade leg armed the native-turn latch")
	}
	_ = rows
	_ = sink
}
