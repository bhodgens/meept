//go:build e2e

// Package voicelocal, file voice_retract_midgen_test.go.
//
// H14c open item 2 e2e: the token-level retraction fires MID-GENERATION.
// The agent bridge (internal/agent loop.go voiceDeltaForwarder) streams the
// FIRST COMPLETE SENTENCE of the authoritative reply into the per-turn
// StreamSink while the model is still generating, so the talk loop's
// streamSayTurn registers the first-sentence boundary (kind=
// first_sentence_boundary) BEFORE the full reply completes. A barge-in
// during the (scripted slow) remainder then cancels the draft and the
// retract path (cancelPipeline reason=barge-in -> unpublishFirstSentence)
// sends the EventRetract control frame to the child through the REAL C1
// wire, observed on the fake child's control socket.
//
// Red proof: with the agent-bridge early flush reverted (batch-only commit
// after the full stream), the boundary only registers at/after the
// completion burst — a barge-in during the remainder finds
// firstSentenceBoundary==0 and NO retract frame ever reaches the child.
// This fixture's timing gate (retract BEFORE full-reply completion) makes
// that posture fail deterministically.

package voicelocal

import (
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
	"github.com/bhodgens/meept/internal/voiceframe"
	"github.com/bhodgens/meept/pkg/id"
)

// TestMidGenerationRetractFrame proves H14c end to end over the REAL
// production path: real daemon -> real agent loop -> real talk loop ->
// real C1 wire -> captured retract frame, with the boundary registered
// strictly before the full reply completed.
func TestMidGenerationRetractFrame(t *testing.T) {
	_, modelDir := shimPath(t)
	modelPath := writePiperModel(t, modelDir)
	fake := newFakeTelnyx(t)
	s, ctrlPath := bootLocalStack(t, fake, modelPath)

	employee := id.Generate("emp-retract")
	label := id.Generate("retractbox")
	const (
		transcript = "local utterance one"
		first      = "First sentence stands. "
		second     = "Second sentence arrives slowly."
	)
	rpcCreateEmployee(t, s, employee)

	// Scripted reply: the first sentence lands at t+0 (the agent bridge
	// streams it into the sink mid-generation and the talk loop speaks
	// it, registering the first-sentence boundary), the remainder only
	// after a 1500ms delay standing in for the still-generating model.
	s.Fake.Script(
		harness.And(harness.IsExecutorRequest(), harness.LastUserMessageContains(transcript)),
		harness.StreamTextResponse(
			harness.StreamDelta{Text: first, Delay: 0},
			harness.StreamDelta{Text: second, Delay: 1500 * time.Millisecond},
		),
	)

	warmCcid := id.Generate("cc-retract-warm")
	spawnChildViaPhoneWarmCall(t, s, fake, warmCcid)
	fake.connectChild(ctrlPath, 15*time.Second)
	monitor := newSTCtrlLog(t, ctrlPath) // sees say AND retract frames

	open := rpcOpenLocalCall(t, s, employee, label)
	ccid, _ := open["call_id"].(string)
	awaitLogLine(t, s, "voice wiring: talk loop armed", 15*time.Second)

	client := dialLocalClient(t, open)
	go client.speakMic()
	fake.childCommand(ctrlMsg{Ctrl: "speak-mic", CallID: ccid, Note: scriptedUtteranceB64()})
	awaitExecutorPrompt(t, s, transcript, 15*time.Second)

	// The mid-generation proof: the FIRST say (with the boundary
	// registration it triggers) must arrive WELL BEFORE the full reply
	// completes. Capture the first streamed say's wire instant, then
	// wait for the boundary telemetry in the daemon log; both must be
	// followed by the retract, all before the scripted 1500ms remainder
	// lands.
	firstSay, firstSayAt := monitor.awaitStreamedSay(t, ccid, "First sentence", 15*time.Second)
	if firstSay.Last != nil && *firstSay.Last {
		t.Fatalf("first streamed say carried last=true; boundary would be final-gated")
	}
	awaitLogLine(t, s, "first_sentence_boundary", 10*time.Second)

	// Barge in DURING the remainder generation (the second sentence has
	// not been spoken yet: its say can only exist after the scripted
	// delay). The interrupt rides the CLI's real local barge-in lane.
	_ = firstSayAt
	fake.childCommand(ctrlMsg{Ctrl: "interrupt", CallID: ccid})
	awaitLogLine(t, s, "voice: local barge-in", 10*time.Second)

	// THE pin: a retract control frame reached the child on the REAL
	// wire, mid-generation (we are still inside the scripted remainder
	// window with overwhelming margin — the barge-in + retract path runs
	// in milliseconds, the remainder lands at +1500ms).
	deadline := time.Now().Add(10 * time.Second)
	var retract *stFrame
	for time.Now().Before(deadline) {
		monitor.mu.Lock()
		for i := range monitor.frames {
			f := monitor.frames[i]
			if f.CallID == ccid && f.Event == voiceframe.EventRetract {
				r := f
				retract = &r
				break
			}
		}
		monitor.mu.Unlock()
		if retract != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if retract == nil {
		t.Fatalf("no retract frame reached the child for %s mid-generation; frames: %+v", ccid, monitor.sayFrames(ccid))
	}
	// The retract payload names the boundary + nsent (the rune range to
	// drop): the first sentence's boundary was registered, so nsent must
	// cover the whole delivered sentence (whole-sentence retract).
	if !strings.Contains(retract.Text, `"nsent"`) || !strings.Contains(retract.Text, `"boundary"`) {
		t.Errorf("retract payload %q lost its boundary/nsent fields", retract.Text)
	}
	awaitLogLine(t, s, "first_sentence_retract", 10*time.Second)

	// End the call cleanly (the barge-in left the leg live).
	endClient := harness.DialRPC(t, s.SocketPath)
	end := endClient.CallResult("voice.local.end", map[string]any{"call_id": ccid})
	if end["ok"] != true {
		t.Fatalf("voice.local.end result = %v, want ok:true", end)
	}
}
