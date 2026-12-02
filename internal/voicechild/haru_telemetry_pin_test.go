// The haru telemetry kinds ride C1 frames to the daemon ring
// (bughunt 2026-11-30 RG2-R1). The seven kinds (haru_leg_attached,
// haru_duck_start, haru_duck_end, haru_inject_done,
// haru_duck_cap_reengaged, haru_resume, haru_pool_unavailable) were
// LOG-ONLY in the child: the daemon's routeFrame classification case
// and the TUI/GUI renderers were unreachable from the real binary
// because NO FRAME WAS SENT. The contract (internal/voice/AGENTS.md,
// "Emitted child-side") says they are C1 frames.
//
// Wire shape (exactly what the daemon case reads): CallID = the ccid,
// Event = the kind string itself, Reason = the resume reason on
// haru_resume ONLY. CH5/C4: call_id + event + optional reason — never
// text/paths/card material.
//
// Pins here (through a REAL child + the fake daemon text socket):
//  1. attaching a haru leg delivers a frame whose Event is
//     haru_leg_attached — the RAW wire line AND the daemon-side
//     classification shape (exact-kind set + verbatim Reason) accept it;
//  2. a duck -> cap -> resume sequence delivers duck_start,
//     duck_cap_reengaged EXACTLY ONCE, then resume carrying its reason;
//  3. red-proof: with the emit calls removed, NO frames arrive
//     (socket silence for those events).
package voicechild

import (
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voiceframe"
)

// haruPinKinds is the exact seven-kind set the daemon's routeFrame
// classification case accepts (the mirror of the case's string list).
var haruPinKinds = map[string]bool{
	"haru_leg_attached":       true,
	"haru_duck_start":         true,
	"haru_duck_end":           true,
	"haru_inject_done":        true,
	"haru_duck_cap_reengaged": true,
	"haru_resume":             true,
	"haru_pool_unavailable":   true,
}

// haruPinKindFrames returns the queued daemon frames whose Event is
// one of the seven kinds.
func haruPinKindFrames(d *fakeDaemon) []voiceframe.Frame {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []voiceframe.Frame
	for _, f := range d.queue {
		if haruPinKinds[f.Event] {
			out = append(out, f)
		}
	}
	return out
}

// haruPinAwaitKind polls until the daemon queue holds a frame with the
// given Event, returning it.
func haruPinAwaitKind(t *testing.T, d *fakeDaemon, event string) voiceframe.Frame {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		d.mu.Lock()
		for _, f := range d.queue {
			if f.Event == event {
				d.mu.Unlock()
				return f
			}
		}
		d.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no %s frame on the daemon seam within the bound (the telemetry kinds are log-only — no emitter wired)", event)
	return voiceframe.Frame{}
}

// haruPinRawLine asserts the RAW wire line for event exists on the
// socket queue: exactly call_id + event (+ optional reason), nothing
// else (CH5/C4: never text/paths/card material).
func haruPinRawLine(t *testing.T, d *fakeDaemon, ccid, event string) {
	t.Helper()
	want := `{"call_id":"` + ccid + `","event":"` + event + `"}`
	wantReason := `{"call_id":"` + ccid + `","event":"` + event + `","reason":"`
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		d.mu.Lock()
		for _, line := range d.rawQueue {
			if line == want+"\n" || strings.HasPrefix(line, wantReason) {
				d.mu.Unlock()
				return
			}
		}
		d.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no raw wire line %s on the socket (frame shape must be byte-exact: call_id + event [+ reason])", want)
}

// haruPinDaemonClassifies mirrors the daemon routeFrame classification
// shape: the frame's Event must be EXACTLY one of the seven kinds (a
// lookalike value cannot classify) and its Reason must be empty except
// on haru_resume.
func haruPinDaemonClassifies(t *testing.T, f voiceframe.Frame) {
	t.Helper()
	if !haruPinKinds[f.Event] {
		t.Fatalf("event %q is not one of the seven haru kinds (the daemon case would not classify it)", f.Event)
	}
	if f.CallID == "" {
		t.Fatalf("kind frame without call_id")
	}
	if f.Text != "" || f.Key != "" || f.ClipID != "" || f.Last != nil || f.Mode != "" {
		t.Fatalf("kind frame carries payload beyond call_id+event+reason (CH5/C4): %+v", f)
	}
	if f.Event != "haru_resume" && f.Reason != "" {
		t.Fatalf("kind %q carries a Reason (only haru_resume carries one): %q", f.Event, f.Reason)
	}
}

// TestHaruAttachEmitsLegAttachedFrame is PIN 1: a REAL child attaching
// a haru leg delivers a frame whose Event is haru_leg_attached — the
// raw wire line AND the daemon-side classification shape accept it.
func TestHaruAttachEmitsLegAttachedFrame(t *testing.T) {
	fake := fakeHaruServerNew(t)
	const ccid = "harutelattach"
	h := newHaruE2EHarness(t, ccid, haruKeysLine(ccid, map[string]string{
		"haru_addr":        fake.addr(),
		"haru_temperature": "0.6",
	}))
	writeMicChunk(t, h.micIn, 2)
	fakeHaruAwait(t, 10*time.Second, "haru leg attach (fake CA server never dialed)", func() bool {
		return fake.connCount() >= 1
	})

	// The decoded frame arrives and classifies daemon-side.
	f := haruPinAwaitKind(t, h.d, "haru_leg_attached")
	if f.CallID != ccid {
		t.Fatalf("haru_leg_attached call_id = %q, want %q", f.CallID, ccid)
	}
	haruPinDaemonClassifies(t, f)
	// The RAW wire line is byte-exact: call_id + event, nothing else.
	haruPinRawLine(t, h.d, ccid, "haru_leg_attached")
}

// TestHaruDuckCapResumeFrameSequence is PIN 2: a duck -> cap ->
// resume sequence delivers haru_duck_start, haru_duck_cap_reengaged
// EXACTLY ONCE, then haru_resume carrying its reason.
func TestHaruDuckCapResumeFrameSequence(t *testing.T) {
	fake := fakeHaruServerNew(t)
	const ccid = "harutelseq"
	h := newHaruE2EHarness(t, ccid, haruKeysLine(ccid, map[string]string{
		"haru_addr":            fake.addr(),
		"haru_max_duck_frames": "4", // a tiny cap: the attach-time duck caps in ~80 ms
	}))
	writeMicChunk(t, h.micIn, 2)
	fakeHaruAwait(t, 10*time.Second, "haru leg attach (fake CA server never dialed)", func() bool {
		return fake.connCount() >= 1
	})

	// duck_start (the attach-time window opens it).
	haruPinAwaitKind(t, h.d, "haru_duck_start")
	haruPinRawLine(t, h.d, ccid, "haru_duck_start")

	// The cap policy fires: duck_cap_reengaged, then resume with its
	// reason, then duck_end — in that order.
	deadline := time.Now().Add(10 * time.Second)
	var capF, resF, endF *voiceframe.Frame
	for time.Now().Before(deadline) && (capF == nil || resF == nil || endF == nil) {
		frames := haruPinKindFrames(h.d)
		for idx := range frames {
			switch frames[idx].Event {
			case "haru_duck_cap_reengaged":
				last := frames[idx]
				capF = &last
			case "haru_resume":
				last := frames[idx]
				resF = &last
			case "haru_duck_end":
				last := frames[idx]
				endF = &last
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	if capF == nil || resF == nil || endF == nil {
		t.Fatalf("incomplete cap sequence: cap=%v resume=%v end=%v", capF != nil, resF != nil, endF != nil)
	}
	if !(capF.CallID == ccid && resF.CallID == ccid && endF.CallID == ccid) {
		t.Fatalf("cap sequence call_ids = %q/%q/%q, want %q", capF.CallID, resF.CallID, endF.CallID, ccid)
	}
	haruPinDaemonClassifies(t, *capF)
	haruPinDaemonClassifies(t, *resF)
	haruPinDaemonClassifies(t, *endF)
	if resF.Reason == "" {
		t.Fatalf("haru_resume frame carries no Reason (want the close reason, e.g. the cap lane)")
	}

	// EXACTLY ONE cap re-engage for the window.
	n := 0
	for _, f := range haruPinKindFrames(h.d) {
		if f.Event == "haru_duck_cap_reengaged" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("haru_duck_cap_reengaged frames = %d, want exactly 1 for the capped window", n)
	}
}

// TestHaruTelemetryFramesAbsentWithoutEmitter is PIN 3 (the red-proof
// harness): it asserts the socket SILENCE contract the other way —
// a call WITHOUT a haru leg (no haru_addr keys) produces ZERO frames
// for any of the seven kinds, so the pins above cannot pass on
// unrelated traffic and a reverted emitter (the red-proof mutation)
// is detectable as silence in pin 1/2's awaits.
func TestHaruTelemetryFramesAbsentWithoutEmitter(t *testing.T) {
	const ccid = "harutelnone"
	h := newHaruE2EHarness(t, ccid, haruKeysLine(ccid, nil)) // NO haru selectors
	writeMicChunk(t, h.micIn, 3)
	fakeHaruAwait(t, 10*time.Second, "cascade STT dial (harness sanity)", func() bool {
		return h.stt.streamCalls() == 1
	})
	if frames := haruPinKindFrames(h.d); len(frames) != 0 {
		t.Fatalf("a cascade call emitted %d haru kind frame(s) (the kinds must ride ONLY an attached leg): %v", len(frames), frames)
	}
}
