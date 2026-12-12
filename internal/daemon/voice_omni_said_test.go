package daemon

// voice_omni_said_test.go — F5 daemon-consumer pins (bughunt
// 2026-12-11 omni-leg audit H24 + M25): routeFrame consumes the child's
// additive `said` frame (EventSaid — the hosted assistant transcript
// segment marker) onto the operator ring with its TEXT payload + the
// echo-roster feed (voice.RecordSpoken), and consumes the additive
// `omni_leg_closed` degrade frame (kind-only + Reason).
//
// RED-PROOF: removing the routeFrame EventSaid case leaves the ring
// empty and RecentOtherSpeech blind, so this fails; removing the
// omni_leg_closed case drops the degrade row.

import (
	"testing"

	"github.com/bhodgens/meept/internal/voice"
	"github.com/bhodgens/meept/internal/voiceframe"
)

// TestRouteFrameHostedSaidFinalReachesRingAndEcho: a FINAL said frame
// appends the name-bearing ring row (trimmed text, word count, the
// omni-hosted attribution source) AND feeds the cross-call echo roster,
// so another live call hearing the hosted speech over the speakers
// drops it as echo instead of answering itself (R9).
func TestRouteFrameHostedSaidFinalReachesRingAndEcho(t *testing.T) {
	w, _ := newVoiceWiringForTest(t)
	w.callEvents = voice.NewTelemetryRing(16, 4)
	const ccid = "cc-hosted-said"
	const other = "cc-hosted-said-other"
	t.Cleanup(func() { voice.ClearSpoken(ccid); voice.ClearSpoken(other) })

	// Pre-seed: the OTHER call speaks; this call's hosted said must not
	// match IT (self rules); then the hosted said rides in and the
	// OTHER call must see it as recent agent speech.
	w.routeFrame(voice.Frame{CallID: ccid, Event: voiceframe.EventSaid,
		Text: "  you have two meetings today  ", Final: true})

	evs, _, _, found := w.callEvents.Since(ccid, 0, 0)
	if !found {
		t.Fatal("ring never created — routeFrame did not classify the hosted said frame")
	}
	if len(evs) != 1 {
		t.Fatalf("ring holds %d events, want 1: %+v", len(evs), evs)
	}
	if evs[0].Kind != "said" {
		t.Errorf("ring[0].kind = %q, want said", evs[0].Kind)
	}
	if evs[0].Text != "you have two meetings today" {
		t.Errorf("ring[0].text = %q, want the trimmed hosted segment", evs[0].Text)
	}
	if evs[0].Words != 5 {
		t.Errorf("ring[0].words = %d, want 5", evs[0].Words)
	}
	if evs[0].Source != "omni-hosted" {
		t.Errorf("ring[0].source = %q, want the omni-hosted attribution", evs[0].Source)
	}
	// Echo roster: a prompt on ANOTHER live call replaying the hosted
	// line must fuzzy-match (RecentOtherSpeech true = echo -> dropped).
	if !voice.RecentOtherSpeech(other, "you have two meetings today") {
		t.Fatal("hosted said segment never reached the echo roster (R9 self-echo returns)")
	}
	// ccid's OWN replay never matches (roster rule 2).
	if voice.RecentOtherSpeech(ccid, "you have two meetings today") {
		t.Fatal("self speech matched own echo entry (roster rule 2 broken)")
	}
}

// TestRouteFrameHostedSaidNonFinalIgnored: mid-segment updates (final
// omitted/false) are visibility-only: NO ring row, NO roster feed, NO
// transcript row (A3: bookkeeping consumes final:true only).
func TestRouteFrameHostedSaidNonFinalIgnored(t *testing.T) {
	w, _ := newVoiceWiringForTest(t)
	w.callEvents = voice.NewTelemetryRing(16, 4)
	const ccid = "cc-hosted-said-part"
	const other = "cc-hosted-said-part-other"
	t.Cleanup(func() { voice.ClearSpoken(ccid); voice.ClearSpoken(other) })

	w.routeFrame(voice.Frame{CallID: ccid, Event: voiceframe.EventSaid, Text: "partial hosted segment here"})
	if evs, _, _, _ := w.callEvents.Since(ccid, 0, 0); len(evs) != 0 {
		t.Fatalf("non-final said row reached the ring: %+v", evs)
	}
	if voice.RecentOtherSpeech(other, "partial hosted segment here") {
		t.Fatal("non-final said segment reached the echo roster")
	}
}

// TestRouteFrameOmniLegClosedReachesRing: the M25 degrade frame appends
// the kind-only ring row (Reason verbatim when the emitter supplies
// one). RED-PROOF: removing the case leaves the ring empty.
func TestRouteFrameOmniLegClosedReachesRing(t *testing.T) {
	w, _ := newVoiceWiringForTest(t)
	w.callEvents = voice.NewTelemetryRing(16, 4)
	const ccid = "cc-omni-closed"

	w.routeFrame(voice.Frame{CallID: ccid, Event: "omni_leg_closed", Reason: "session closed by vendor"})
	w.routeFrame(voice.Frame{CallID: ccid, Event: "omni_leg_closed"})

	evs, _, _, found := w.callEvents.Since(ccid, 0, 0)
	if !found {
		t.Fatal("ring never created — routeFrame did not classify omni_leg_closed")
	}
	if len(evs) != 2 {
		t.Fatalf("ring holds %d events, want 2: %+v", len(evs), evs)
	}
	if evs[0].Kind != "omni_leg_closed" || evs[0].Reason != "session closed by vendor" {
		t.Errorf("ring[0] = %+v, want kind + verbatim reason", evs[0])
	}
	if evs[1].Reason != "" {
		t.Errorf("ring[1].reason = %q, want empty", evs[1].Reason)
	}
}

// TestRouteFrameHostedSaidLookalikeNotClassified: a lookalike event
// value must not classify (the negative pin the attribution kinds carry).
func TestRouteFrameHostedSaidLookalikeNotClassified(t *testing.T) {
	w, _ := newVoiceWiringForTest(t)
	w.callEvents = voice.NewTelemetryRing(16, 4)
	const ccid = "cc-said-lookalike-omni"

	w.routeFrame(voice.Frame{CallID: ccid, Event: "said_evil", Text: "x", Final: true})
	w.routeFrame(voice.Frame{CallID: ccid, Event: "omni_leg_closed_evil", Reason: "x"})

	if evs, _, _, _ := w.callEvents.Since(ccid, 0, 0); len(evs) != 0 {
		t.Fatalf("lookalike kinds classified: ring = %d events, want 0", len(evs))
	}
}
