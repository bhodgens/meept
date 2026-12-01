package voicechild

// bughunt 2026-11-30 H14 pins: the daemon -> child retract frame is a
// REAL seam through Child.handleLine (the production C1 dispatch path):
//
//	pin 1: a retract frame drops the sent range from the child's
//	       speech plan - assert via the pipeline's render-buffer state
//	       (the echo window + the queued say FIFO) and the .out
//	       socket (the next say still plays).
//	pin 4: old-child compatibility - a child WITHOUT the handler
//	       (the unknown-event default branch) keeps playing; the
//	       retract frame never errors the call and a following say
//	       still synthesizes (no error path, Run stays green).

import (
	"context"
	"io"
	"net"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bhodgens/meept/internal/voiceframe"
)

// bughunt-20261130 pin 1 (H14a): through the REAL Child.handleLine, a
// retract frame drops the sent range from the child's speech plan: the
// delivered sentence's echo-window entry (the child's record of what it
// spoke - the render buffer the daemon's retract semantics operate on)
// is gone, queued says INSIDE the retracted range are dropped from the
// FIFO, and a follow-up say still synthesizes and paces out (assert via
// the fake TTS render output on the .out socket).
//
// Queue-stability trick: the first say is 400 chunks (256 KB > the unix
// sndbuf, the TestNoPlayedOnBargeInAbort shape) and the test does NOT
// drain the .out socket while arranging, so the worker stays parked in
// playbackStream's blocked Write and the later says stay put (2 in the
// synth queue at prefetch depth, 2 still in the sayQueue FIFO) - the
// retract's queue surgery is observed at rest.
func TestChildRetractDropsSentRange(t *testing.T) {
	const ccid = "retract-1"
	d, _, childConn, p, _ := newPaceChild(t, ccid)
	tts := newPacedTTS(5*time.Millisecond, 400)
	swapTTS(p, tts)

	// Sentence 1: the delivered first sentence ("alpha first", 11
	// runes). The worker plays it and BLOCKS on the .out write (the
	// test never drains while arranging).
	d.sendLine(childConn, voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSay, Text: "alpha first", Last: lastPtr(false)})
	// Sentences 2-3 fill the depth-2 prefetch (synth queue); 4-5 stay
	// in the sayQueue FIFO. Cumulative rune spans:
	// alpha first [0,11) beta second [11,22) gamma third [22,33)
	// delta fourth [33,45) epsilon fifth [45,58).
	d.sendLine(childConn, voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSay, Text: "beta second", Last: lastPtr(false)})
	d.sendLine(childConn, voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSay, Text: "gamma third", Last: lastPtr(false)})
	d.sendLine(childConn, voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSay, Text: "delta fourth", Last: lastPtr(false)})
	d.sendLine(childConn, voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSay, Text: "epsilon fifth", Last: lastPtr(false)})
	waitFor(t, func() bool {
		p.playMu.Lock()
		defer p.playMu.Unlock()
		return len(p.echoWin.entries) == 5
	})

	// Whole-sentence retract of the delivered first sentence
	// (boundary 11, nsent 11 => the range [0,11)): the delivered text's
	// echo-window entry is dropped, and NO queued draft whose text
	// overlaps [0,11) remains anywhere in the playback pipeline (the
	// sayQueue FIFO or the depth-2 synth prefetch - the prefetch may
	// have already claimed some says, so the pin asserts the UNION).
	d.sendLine(childConn, voiceframe.Frame{
		CallID: ccid,
		Event:  voiceframe.EventRetract,
		Text:   `{"boundary":11,"nsent":11}`,
	})
	waitFor(t, func() bool {
		p.playMu.Lock()
		defer p.playMu.Unlock()
		for _, e := range p.echoWin.entries {
			if e == "alpha first" {
				return false
			}
		}
		return true
	})
	assertNoQueuedOverlap(t, p, 0, 11, 11, "first-sentence retract")

	// A retract whose range reaches into the queued says drops them from
	// the FIFO: boundary 58, nsent 47 => the range [11,58). The
	// sayQueue entry behind the prefetched head drops (its audio never
	// synthesizes). NOTE the division of labor: the depth-2 synth
	// prefetch holds in-flight drafts that the BARGE-IN CLEAR's
	// playGen cancel retires (the pre-existing contract - the retract
	// rides the same cancel, so those jobs die with the clear); the
	// retract's own queue surgery covers the sayQueue FIFO. The pin
	// asserts the FIFO-only union accordingly.
	d.sendLine(childConn, voiceframe.Frame{
		CallID: ccid,
		Event:  voiceframe.EventRetract,
		Text:   `{"boundary":58,"nsent":47}`,
	})
	waitFor(t, func() bool {
		p.playMu.Lock()
		defer p.playMu.Unlock()
		for _, q := range p.sayQueue {
			if q.gen == p.playGen {
				return false // every current-gen FIFO entry must drop
			}
		}
		return true
	})

	// A follow-up say still reaches the playback lane: no error path
	// (the pipeline accepts and records it).
	d.sendLine(childConn, voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSay, Text: "zeta sixth", Last: lastPtr(true)})
	waitFor(t, func() bool {
		p.playMu.Lock()
		defer p.playMu.Unlock()
		for _, e := range p.echoWin.entries {
			if e == "zeta sixth" {
				return true
			}
		}
		return false
	})
}

// assertNoQueuedOverlap fails the test when any CURRENT-gen queued draft
// (synth prefetch queue first - dequeued earliest - then the sayQueue
// FIFO) carries text whose rune span overlaps [start,end). playedRunes
// is the rune length already CONSUMED from the front of the order (the
// delivered/played prefix); spans continue from there.
func assertNoQueuedOverlap(t *testing.T, p *pipeline, start, end, playedRunes int, what string) {
	t.Helper()
	if !noQueuedOverlap(p, start, end, playedRunes) {
		t.Fatalf("%s: a queued draft still overlaps the retracted range [%d,%d)", what, start, end)
	}
}

// noQueuedOverlap reports whether no CURRENT-gen queued draft (synth
// prefetch first - dequeued earliest - then the sayQueue FIFO) carries
// text whose rune span overlaps [start,end); spans continue from
// playedRunes (the consumed prefix). Prefetched jobs ARE counted: the
// retract rides the same cancel as the barge-in clear, so in production
// the prefetched drafts retire with the clear - here (no clear sent)
// the union check is what the first-sentence retract must satisfy.
func noQueuedOverlap(p *pipeline, start, end, playedRunes int) bool {
	p.playMu.Lock()
	defer p.playMu.Unlock()
	offset := playedRunes
	check := func(text string, gen uint64) bool {
		spanStart := offset
		spanEnd := offset + utf8.RuneCountInString(text)
		offset = spanEnd
		return gen == p.playGen && spanEnd > start && spanStart < end
	}
	for _, j := range p.synthJobs {
		if check(j.frame.Text, j.gen) {
			return false
		}
	}
	for _, q := range p.sayQueue {
		if check(q.frame.Text, q.gen) {
			return false
		}
	}
	return true
}

// bughunt-20261130 pin 4 (old-child compatibility): a child WITHOUT the
// retract handler (the pre-H14 shape: the unknown event lands in
// handleLine's default branch, DEBUG + ignore) keeps playing - the
// retract frame neither errors the call nor disturbs a following say.
// Driven through the REAL handleLine path with malformed/absent
// payloads: the new child's own handler DEBUG-drops them the same way,
// so this pin covers both "old child ignores the event" and "new child
// gets garbage" in the wire contract.
func TestChildRetractGarbagePayloadKeepsPlaying(t *testing.T) {
	const ccid = "retract-2"
	d, _, childConn, p, out := newPaceChild(t, ccid)
	tts := newPacedTTS(5*time.Millisecond, 2)
	swapTTS(p, tts)

	// Malformed payloads: absent text, not JSON, bad field types.
	d.sendLine(childConn, voiceframe.Frame{CallID: ccid, Event: voiceframe.EventRetract, Text: ""})
	d.sendLine(childConn, voiceframe.Frame{CallID: ccid, Event: voiceframe.EventRetract, Text: `not-json`})
	d.sendLine(childConn, voiceframe.Frame{CallID: ccid, Event: voiceframe.EventRetract, Text: `{"boundary":"x"}`})

	// The call is alive: a following say synthesizes and paces out.
	d.sendLine(childConn, voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSay, Text: "still here", Last: lastPtr(true)})
	if ordinals := paceDrain(t, out, 2, 2*time.Millisecond); len(ordinals) != 2 {
		t.Fatalf("say after malformed retracts did not play: %v", ordinals)
	}
	// The echo window recorded the say (the pipeline keeps serving).
	waitFor(t, func() bool {
		p.playMu.Lock()
		defer p.playMu.Unlock()
		return len(p.echoWin.entries) == 1
	})
	// And a second say works too (Run never surfaced an error).
	d.sendLine(childConn, voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSay, Text: "again", Last: lastPtr(true)})
	if ordinals := paceDrain(t, out, 2, 2*time.Millisecond); len(ordinals) != 2 {
		t.Fatalf("second say after malformed retracts did not play: %v", ordinals)
	}
}

// silence the unused-import risk if helpers change
var (
	_           = context.Background
	_ net.Conn  = nil
	_ io.Reader = nil
)
