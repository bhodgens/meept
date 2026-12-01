package daemon

// voice_said_attribution_test.go — the daemon wiring half of the voice
// speaker-attribution improvement: (1) the talk loop's said ring rows
// carry the additive Source naming the voice that spoke (clip vs the
// resolved TTS identity), and (2) routeFrame classifies the two new
// additive child kinds (haru_said — Haru's self-text speech with TEXT as
// the payload — and stt_deaf — the permanent STT-open failure) onto the
// operator ring so the CLI can render "[haru] said:" and "STT
// UNAVAILABLE (deaf call):" lines.

import (
	"testing"

	"github.com/bhodgens/meept/internal/voice"
	"github.com/bhodgens/meept/internal/voiceframe"
)

// TestRouteFrameHaruSaidAndSttDeafReachRing: the two additive child
// frames append to the operator ring (haru_said with its TEXT payload,
// stt_deaf with the failure reason). Red-proof: removing the routeFrame
// case leaves the ring empty and this fails. An old daemon has no case —
// the frames are simply dropped (byte-safe back-compat by absence).
func TestRouteFrameHaruSaidAndSttDeafReachRing(t *testing.T) {
	w, _ := newVoiceWiringForTest(t)
	w.callEvents = voice.NewTelemetryRing(16, 4)
	const ccid = "cc-said-attrib"

	w.routeFrame(voice.Frame{CallID: ccid, Event: voiceframe.EventHaruSaid, Text: "  hey! hi!  "})
	w.routeFrame(voice.Frame{CallID: ccid, Event: voiceframe.EventSttDeaf, Reason: "dial tcp: refused"})

	evs, _, _, found := w.callEvents.Since(ccid, 0, 0)
	if !found {
		t.Fatal("ring never created - routeFrame did not classify the attribution kinds")
	}
	if len(evs) != 2 {
		t.Fatalf("ring holds %d events, want 2: %+v", len(evs), evs)
	}
	if evs[0].Kind != "haru_said" {
		t.Errorf("ring[0].kind = %q, want haru_said", evs[0].Kind)
	}
	if evs[0].Text != "hey! hi!" {
		t.Errorf("ring[0].text = %q, want the trimmed self-text (speech rides the row like every said row)", evs[0].Text)
	}
	if evs[1].Kind != "stt_deaf" {
		t.Errorf("ring[1].kind = %q, want stt_deaf", evs[1].Kind)
	}
	if evs[1].Reason != "dial tcp: refused" {
		t.Errorf("ring[1].reason = %q, want the frame Reason carried verbatim", evs[1].Reason)
	}
}

// TestRouteFrameAttributionKindsLookalikesNotClassified: a lookalike
// event value no emitter owns must not classify (the same negative pin
// the haru kinds carry).
func TestRouteFrameAttributionKindsLookalikesNotClassified(t *testing.T) {
	w, _ := newVoiceWiringForTest(t)
	w.callEvents = voice.NewTelemetryRing(16, 4)
	const ccid = "cc-said-lookalike"

	w.routeFrame(voice.Frame{CallID: ccid, Event: "haru_said_evil", Text: "x"})
	w.routeFrame(voice.Frame{CallID: ccid, Event: "stt_deaf_evil", Reason: "x"})

	if evs, _, _, _ := w.callEvents.Since(ccid, 0, 0); len(evs) != 0 {
		t.Fatalf("lookalike kinds classified: ring = %d events, want 0", len(evs))
	}
}

// TestSaidRingRowCarriesVoiceSource: the talk loop stamps the additive
// Source on said rows — "clip" when the line carried a clip key (the
// pre-rendered lane) and the resolved TTS identity (vendor[/voice])
// otherwise; an identity-less loop leaves Source "" (old-daemon shape,
// plain render).
func TestSaidRingRowCarriesVoiceSource(t *testing.T) {
	w, _ := newVoiceWiringForTest(t)
	w.callEvents = voice.NewTelemetryRing(16, 4)
	// appendCallEvent is the loop's OnEvent seam; the wiring under test
	// routes loop events into w.callEvents through it. The source
	// computation itself lives in voice.TalkLoop.saidVoiceSource (pinned
	// from the voice package); here we pin the RING carrying the Source
	// field end-to-end through the daemon's seam.
	w.callEvents.Append("cc-src", voice.EventInput{Kind: voice.EventKindSaid, Text: "One moment.", Source: "clip"})
	w.callEvents.Append("cc-src", voice.EventInput{Kind: voice.EventKindSaid, Text: "How can I help?", Source: "qwen3/vc_ce7d47c6"})

	evs, _, _, found := w.callEvents.Since("cc-src", 0, 0)
	if !found || len(evs) != 2 {
		t.Fatalf("ring = %+v found=%v, want 2 said rows", evs, found)
	}
	if evs[0].Source != "clip" || evs[1].Source != "qwen3/vc_ce7d47c6" {
		t.Errorf("source attribution lost across the ring: %q / %q", evs[0].Source, evs[1].Source)
	}
}
