package voice

// Unit-test gate T4 for plan tree 20261130-voice-opening-prewarm
// (master.md Contract CP3, Test Gate rows F6/F7). TESTS ONLY: leaf
// 03-talkloop-opening.md lands the branch. The build tag is lifted by
// that leaf; this file is never edited afterwards.
//
// Contract pins exercised here:
//
//	CP3  TalkLoopConfig gains OpeningLines map[string][]string (class ->
//	     pool, "" = fallback; empty = disabled) and ContentClipOK bool.
//	CP3  TalkDeps gains ClassifyAnswer func(transcript string) string
//	     (nil = legacy byte-identical).
//	CP3  FIRST final of a call only: class := ClassifyAnswer(transcript)
//	     ("\" -> live turn); pool := OpeningLines[class] else
//	     OpeningLines[""]; line := PickLine(pool, class, cursor).
//	CP3  The say carries clip_id through the EXISTING sayClip helper, and
//	     the text is the pool line, not the caller's words.
//	CP3  The SAME supervisor allowance a content sentence uses gates it;
//	     a denial falls through to the live turn.
//	CP3  The turn is NOT started for that final; the branch line is
//	     recorded by RecordSpokenLine (one assistant row) and the caller's
//	     words by the existing heard path (one user row).
//	CP3  A store miss changes nothing here: the same say ships, the child
//	     falls through to live synth (clips.go, no new fallback code).
//
// Fixtures reuse the package's own talk-loop harness (recordSink,
// cannedSupervisor, cannedTurns, constSession, runLoop, waitFor) from
// talkloop_test.go, and the ClipIdentity shape from
// talkloop_clips_lanes_test.go.

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voice/clipstore"
)

// openingGateRows records every scripted line the loop routed through the
// RecordSpokenLine transcript seam (CP3 step 5: the branch line's
// transcript home).
type openingGateRows struct {
	mu    sync.Mutex
	lines []string
}

func (r *openingGateRows) record(ccid, text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, text)
}

func (r *openingGateRows) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.lines...)
}

func (r *openingGateRows) count(text string) int {
	n := 0
	for _, got := range r.all() {
		if got == text {
			n++
		}
	}
	return n
}

// newOpeningGateLoop builds a talk loop with the CP3 seams wired: the
// classifier, the opening pools, the content-clip authorisation and the
// transcript recorder.
func newOpeningGateLoop(t *testing.T, sink *recordSink, sup Supervisor, turns TurnRunner,
	cfg TalkLoopConfig, classify func(string) string, rows *openingGateRows) *TalkLoop {
	t.Helper()
	return NewTalkLoop(TalkDeps{
		Supervisor:       sup,
		Turns:            turns,
		SessionFor:       constSession(SessionHandle{ID: "s-1", ConversationID: "c-1"}),
		Send:             sink.Send,
		OnEnd:            func(ccid, reason string) {},
		RecordSpokenLine: rows.record,
		ClassifyAnswer:   classify,
		Logger:           testLogger(),
	}, cfg)
}

// openingGateConfig is the CP3-enabled config: one branch pool, the
// class-agnostic fallback, and the content-clip authorisation.
func openingGateConfig() TalkLoopConfig {
	return TalkLoopConfig{
		GreetingLine:  "Hello.",
		FillerLines:   []string{"One moment."},
		OpeningLines:  map[string][]string{AnswerYes: {"Yes, this is Ava."}, "": {"Thanks for calling."}},
		ContentClipOK: true,
		Identity:      clipsTestIdentity(),
	}
}

// openingGateSayTexts snapshots the say frames' texts.
func openingGateSayTexts(sink *recordSink) []string {
	var out []string
	for _, f := range sink.says() {
		out = append(out, f.Text)
	}
	return out
}

// TestTalkLoopOpeningClip pins F6/CP3 steps 1-4: the branch say carries
// the pool line and its C1 clip_id.
func TestTalkLoopOpeningClip(t *testing.T) {
	sink := &recordSink{}
	sup := &cannedSupervisor{}
	turns := &cannedTurns{reply: "The router is up since Tuesday."}
	rows := &openingGateRows{}
	loop := newOpeningGateLoop(t, sink, sup, turns, openingGateConfig(),
		func(string) string { return AnswerYes }, rows)

	cancel, done := runLoop(t, loop, "cc-opening-clip")
	defer func() { cancel(); <-done }()

	last := true
	loop.frames <- Frame{CallID: "cc-opening-clip", Event: EventPrompt, Text: "yes", Last: &last}

	waitFor(t, 3*time.Second, "branch say", func() bool {
		for _, text := range openingGateSayTexts(sink) {
			if text == "Yes, this is Ava." {
				return true
			}
		}
		return false
	})

	id := clipsTestIdentity()
	wantKey := clipstore.ClipKey("Yes, this is Ava.", id.Vendor, id.Model, id.Voice, id.RefHash)
	var branch *Frame
	for _, f := range sink.says() {
		if f.Text == "Yes, this is Ava." {
			cp := f
			branch = &cp
			break
		}
	}
	if branch == nil {
		t.Fatalf("branch say missing; says = %v (CP3 step 4)", openingGateSayTexts(sink))
	}
	if branch.ClipID != wantKey {
		t.Errorf("branch clip_id = %q, want the C1 key %q (CP3 step 4: stamped by sayClip)", branch.ClipID, wantKey)
	}
	if branch.CallID != "cc-opening-clip" {
		t.Errorf("branch say call_id = %q, want the call's ccid", branch.CallID)
	}
	// A store miss changes nothing: the TEXT still rides the frame, so the
	// child falls through to live synth byte-identically (CP3 step 6).
	if branch.Text != "Yes, this is Ava." {
		t.Errorf("branch say text = %q, want the pool line verbatim (CP3 step 6: text stays the transcript source)", branch.Text)
	}
}

// TestTalkLoopOpeningSupervisorDenied pins F6/CP3 step 4: a supervisor
// denial falls through to the live turn — no branch say, one turn.
func TestTalkLoopOpeningSupervisorDenied(t *testing.T) {
	sink := &recordSink{}
	sup := &cannedSupervisor{allowed: map[string]bool{"Yes, this is Ava.": false}}
	turns := &cannedTurns{reply: "The router is up since Tuesday."}
	rows := &openingGateRows{}
	loop := newOpeningGateLoop(t, sink, sup, turns, openingGateConfig(),
		func(string) string { return AnswerYes }, rows)

	cancel, done := runLoop(t, loop, "cc-opening-denied")
	defer func() { cancel(); <-done }()

	last := true
	loop.frames <- Frame{CallID: "cc-opening-denied", Event: EventPrompt, Text: "yes", Last: &last}

	waitFor(t, 3*time.Second, "live turn after denial", func() bool {
		turns.mu.Lock()
		defer turns.mu.Unlock()
		return turns.starts == 1
	})
	for _, text := range openingGateSayTexts(sink) {
		if text == "Yes, this is Ava." {
			t.Fatalf("denied branch line was spoken: %v (CP3 step 4: denial -> live turn)", openingGateSayTexts(sink))
		}
	}
	if !containsString(sup.startOrder(), "Yes, this is Ava.") {
		t.Errorf("the branch line was never submitted to the supervisor: %v (CP3 step 4: SAME allowance)",
			sup.startOrder())
	}
	if rows.count("Yes, this is Ava.") != 0 {
		t.Error("a denied branch line was recorded as spoken (CP3 step 5: only a sent line is recorded)")
	}
}

// TestTalkLoopOpeningNoTurn pins F7/CP3 step 5: the branch final starts
// NO turn, and a later final runs a normal turn.
func TestTalkLoopOpeningNoTurn(t *testing.T) {
	sink := &recordSink{}
	sup := &cannedSupervisor{}
	turns := &cannedTurns{reply: "The router is up since Tuesday."}
	rows := &openingGateRows{}
	loop := newOpeningGateLoop(t, sink, sup, turns, openingGateConfig(),
		func(string) string { return AnswerYes }, rows)

	cancel, done := runLoop(t, loop, "cc-opening-noturn")
	defer func() { cancel(); <-done }()

	last := true
	loop.frames <- Frame{CallID: "cc-opening-noturn", Event: EventPrompt, Text: "yes", Last: &last}
	waitFor(t, 3*time.Second, "branch say", func() bool {
		for _, text := range openingGateSayTexts(sink) {
			if text == "Yes, this is Ava." {
				return true
			}
		}
		return false
	})

	// Settle, then assert no turn was started for that final.
	time.Sleep(150 * time.Millisecond)
	turns.mu.Lock()
	starts := turns.starts
	turns.mu.Unlock()
	if starts != 0 {
		t.Fatalf("turn started for the branch final: starts = %d (CP3 step 5 / Q8)", starts)
	}
	for _, text := range openingGateSayTexts(sink) {
		if strings.Contains(text, "router is up") {
			t.Fatalf("a live reply was spoken for the branch final: %v", openingGateSayTexts(sink))
		}
	}

	// A SECOND final is a normal turn (the branch rule is first-final only).
	loop.frames <- Frame{CallID: "cc-opening-noturn", Event: EventPrompt, Text: "yes", Last: &last}
	waitFor(t, 3*time.Second, "second final runs a turn", func() bool {
		turns.mu.Lock()
		defer turns.mu.Unlock()
		return turns.starts == 1
	})
	if n := rows.count("Yes, this is Ava."); n != 1 {
		t.Errorf("branch line recorded %d times, want 1 (CP3: FIRST final of a call only)", n)
	}
}

// TestTalkLoopOpeningSpokenLine pins F7/CP3 step 5's transcript shape: the
// caller's words are one user row (the heard path) and the branch line one
// assistant row (RecordSpokenLine) — never the reply path.
func TestTalkLoopOpeningSpokenLine(t *testing.T) {
	sink := &recordSink{}
	sup := &cannedSupervisor{}
	turns := &cannedTurns{reply: "The router is up since Tuesday."}
	rows := &openingGateRows{}
	loop := newOpeningGateLoop(t, sink, sup, turns, openingGateConfig(),
		func(string) string { return AnswerYes }, rows)

	cancel, done := runLoop(t, loop, "cc-opening-rows")
	defer func() { cancel(); <-done }()

	last := true
	loop.frames <- Frame{CallID: "cc-opening-rows", Event: EventPrompt, Text: "yes", Last: &last}
	waitFor(t, 3*time.Second, "branch recorded", func() bool {
		return rows.count("Yes, this is Ava.") == 1
	})
	time.Sleep(100 * time.Millisecond)

	if n := rows.count("Yes, this is Ava."); n != 1 {
		t.Fatalf("assistant rows for the branch line = %d, want exactly 1 (CP3 step 5)", n)
	}
	for _, line := range rows.all() {
		if strings.Contains(line, "router is up") {
			t.Fatalf("a live reply row was recorded for the branch final: %v", rows.all())
		}
		if line == "yes" {
			t.Fatalf("the caller's words were recorded as an ASSISTANT row: %v", rows.all())
		}
	}
	turns.mu.Lock()
	starts := turns.starts
	turns.mu.Unlock()
	if starts != 0 {
		t.Errorf("turn count = %d, want 0 for the branch final (one user + one assistant row total)", starts)
	}
}

// TestTalkLoopOpeningLegacy pins CP3's zero-value rule: with no pools and
// no classifier the loop is byte-identical to today (one turn, no branch).
func TestTalkLoopOpeningLegacy(t *testing.T) {
	sink := &recordSink{}
	sup := &cannedSupervisor{}
	turns := &cannedTurns{reply: "The router is up since Tuesday."}
	rows := &openingGateRows{}
	cfg := TalkLoopConfig{GreetingLine: "Hello.", FillerLines: []string{"One moment."}}
	loop := newOpeningGateLoop(t, sink, sup, turns, cfg, nil, rows)

	cancel, done := runLoop(t, loop, "cc-opening-legacy")
	defer func() { cancel(); <-done }()

	last := true
	loop.frames <- Frame{CallID: "cc-opening-legacy", Event: EventPrompt, Text: "yes", Last: &last}
	waitFor(t, 3*time.Second, "legacy turn", func() bool {
		turns.mu.Lock()
		defer turns.mu.Unlock()
		return turns.starts == 1
	})
	for _, text := range openingGateSayTexts(sink) {
		if text == "Yes, this is Ava." || text == "Thanks for calling." {
			t.Fatalf("an opening line was spoken with no pools configured: %v", openingGateSayTexts(sink))
		}
	}
}

// containsString is a local helper (the package has no shared one for
// this shape).
func containsString(hay []string, needle string) bool {
	for _, s := range hay {
		if s == needle {
			return true
		}
	}
	return false
}

// TestTalkLoopOpeningUncertainKeepsLatch pins the 2026-12-02 widening of
// CP3: an UNCLASSIFIABLE first final (greeting/noise -> AnswerUncertain)
// must NOT spend the branch opportunity - it runs the live turn and a
// LATER classifiable final may still branch. A classified attempt (a
// supervisor denial here) DOES spend the latch, so the branch never
// retries behind a live turn (no double-speak).
func TestTalkLoopOpeningUncertainKeepsLatch(t *testing.T) {
	sink := &recordSink{}
	sup := &cannedSupervisor{}
	turns := &cannedTurns{reply: "Sure, what can I help with?"}
	rows := &openingGateRows{}
	// "hello there" -> uncertain, "yes" -> AnswerYes.
	classify := func(text string) string {
		if text == "hello there" {
			return AnswerUncertain
		}
		return AnswerYes
	}
	loop := newOpeningGateLoop(t, sink, sup, turns, openingGateConfig(), classify, rows)
	cancel, done := runLoop(t, loop, "cc-opening-latch")
	defer func() { cancel(); <-done }()

	last := true
	loop.frames <- Frame{CallID: "cc-opening-latch", Event: EventPrompt, Text: "hello there", Last: &last}

	// Uncertain first final: the live turn ran (its reply arrived) and NO
	// fallback-pool line was spoken.
	waitFor(t, 3*time.Second, "live turn for uncertain final", func() bool {
		for _, text := range openingGateSayTexts(sink) {
			if text == "Sure, what can I help with?" {
				return true
			}
		}
		return false
	})
	for _, text := range openingGateSayTexts(sink) {
		if text == "Thanks for calling." || text == "Yes, this is Ava." {
			t.Fatalf("uncertain first final spoke an opening line: %q", text)
		}
	}

	// Second, classifiable final: the branch is STILL open and speaks the
	// yes-pool line instead of another turn.
	loop.frames <- Frame{CallID: "cc-opening-latch", Event: EventPrompt, Text: "yes", Last: &last}
	waitFor(t, 3*time.Second, "branch say on the second final", func() bool {
		for _, text := range openingGateSayTexts(sink) {
			if text == "Yes, this is Ava." {
				return true
			}
		}
		return false
	})

	// Third final: latch now spent - a fresh live turn, never a second
	// branch line.
	turns.reply = "Second answer."
	loop.frames <- Frame{CallID: "cc-opening-latch", Event: EventPrompt, Text: "yes again", Last: &last}
	waitFor(t, 3*time.Second, "live turn after latch spent", func() bool {
		for _, text := range openingGateSayTexts(sink) {
			if text == "Second answer." {
				return true
			}
		}
		return false
	})
	branchSays := 0
	for _, text := range openingGateSayTexts(sink) {
		if text == "Yes, this is Ava." {
			branchSays++
		}
	}
	if branchSays != 1 {
		t.Fatalf("branch line spoken %d times, want exactly 1 (latch must stay spent)", branchSays)
	}
}
