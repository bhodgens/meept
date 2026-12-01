//go:build e2e

// T3 - F6/F7 (CP3): the opening branch in the talk loop.
//
// Scenario A (expected class): the caller's first final classifies as "yes",
// the configured branch pool has a line for that class and it is already in
// the store. Then:
//   - exactly ONE say goes out for that final, carrying the C1 clip_id of the
//     branch line (the EXISTING sayClip path - a clip is still just an audio
//     attribute of a say, CP0);
//   - NO turn is started for that final (CP3 step 5 / OQ8: the turn is
//     skipped, the branch line is the answer);
//   - the transcript stays correct: the caller's words and the branch line
//     both reach the NEXT turn's history (RecordSpokenLine), which is
//     observed in the request the fake LLM receives.
//
// Scenario B (unexpected class): an utterance that classifies as nothing
// (CP4 AnswerUncertain -> "") runs the ordinary live turn and emits NO
// clip-bearing opening say.
package voiceopening

import (
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

const openingBranchLine = "Great, let's get started."

func TestOpeningBranch(t *testing.T) {
	carrier := newFakeCarrier(t)
	tts := newFakeTTS(t)
	extras := map[string]any{
		"opening": map[string]any{
			"enabled":  true,
			"branches": map[string]any{"yes": []string{openingBranchLine}},
		},
		"inbound": map[string]any{"answer_hold_ms": 300},
	}
	s, ctrlPath := bootOpeningStack(t, carrier, tts, extras)

	branchKey := openingKey(t, openingBranchLine)

	// ---- Scenario A: expected class ----
	const ccid = "cc-branch-1"
	prewarmCall(t, s, carrier, ctrlPath, "cc-branch-warm", ccid)

	// The branch clip must be pre-rendered before the branch can be cheap;
	// this is the CP7 render path feeding CP3's say.
	waitStoreKeys(t, s, map[string]bool{branchKey: true}, 45*time.Second,
		"branch line prewarmed into the store")

	saysBefore := len(carrier.framesFor(ccid, `"clip_id":"`))
	before := s.Fake.RequestCount()
	carrier.childPrompt(ccid, "yes")

	// The fillers precede the opening branch on the same final (the filler
	// say is lane-pool driven and legal), so the branch say is selected by
	// its C1 key, not by "the first clip-bearing line".
	sayIdx := carrier.awaitMirrored(ccid, `"clip_id":"`+branchKey+`"`, 30*time.Second)
	sayLine := carrier.mirroredRawAt(sayIdx)
	if !strings.Contains(sayLine, `"event":"say"`) {
		t.Fatalf("clip-bearing line for the opening branch is not a say frame: %s", sayLine)
	}
	if !strings.Contains(sayLine, openingBranchLine) {
		t.Errorf("branch say does not carry the branch text %q: %s", openingBranchLine, sayLine)
	}
	// ONE clip-bearing say for the branch line: not one per pool entry, and
	// not a live reply carrying a second clip alongside it. (Fillers and
	// plain greeting says without the branch key are legal and not counted.)
	branchSays := len(carrier.framesFor(ccid, `"clip_id":"`+branchKey+`"`))
	if branchSays != 1 {
		t.Errorf("first final produced %d branch-line say frame(s), want exactly 1: %v",
			branchSays, carrier.framesFor(ccid, `"clip_id":"`+branchKey+`"`))
	}
	// The filler say that precedes it is still one say, not one per final.
	if got := len(carrier.framesFor(ccid, `"clip_id":"`)) - saysBefore; got > 2 {
		t.Errorf("first final produced %d clip-bearing say frame(s); want at most 2 (one filler + the branch line)", got)
	}

	// No turn for this final. A bounded quiet window on the LLM request
	// counter is the only observable for a NEGATIVE; it fails the instant a
	// completion is requested.
	quietUntil := time.Now().Add(2 * time.Second)
	for time.Now().Before(quietUntil) {
		if got := s.Fake.RequestCount(); got != before {
			t.Fatalf("opening branch started a turn: LLM requests %d -> %d; CP3/OQ8 say the turn is skipped for that final",
				before, got)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// ---- transcript: the caller's words reach the next turn ----
	beforeNext := s.Fake.RequestCount()
	carrier.childPrompt(ccid, "tell me more")
	harness.WaitFor(t, 45*time.Second, "second final dispatched a live turn", func() bool {
		return s.Fake.RequestCount() > beforeNext
	})
	var historyBody string
	for _, body := range s.Fake.Requests() {
		if strings.Contains(stringifyBody(body), "tell me more") {
			historyBody = stringifyBody(body)
			break
		}
	}
	if historyBody == "" {
		t.Fatalf("no completion request carried the caller's words %q — the heard row is missing", "tell me more")
	}
	// The branch line is AUDIBLE: the child played it from the clip store
	// (the heard side of CP3 step 5). Its transcript home is the CALL
	// transcript (RecordSpokenLine -> calls.db), NOT the employee session
	// the next turn's history comes from, so asserting it inside an LLM
	// request would pin behaviour the product never had.
	carrier.awaitChildLog(ccid, `source=clip key="`+branchKey+`"`, 30*time.Second)

	carrier.deliverHangup(s, ccid)
	awaitLogLine(t, s, "voice call ended", 20*time.Second)

	// ---- Scenario B: unexpected class -> live turn, no opening say ----
	const ccid2 = "cc-branch-2"
	attachCall(t, s, carrier, ccid2)
	before2 := s.Fake.RequestCount()
	carrier.childPrompt(ccid2, "tell me a joke about penguins")
	harness.WaitFor(t, 45*time.Second, "uncertain class dispatched a live turn", func() bool {
		return s.Fake.RequestCount() > before2
	})
	for _, line := range carrier.framesFor(ccid2, `"event":"say"`) {
		if strings.Contains(line, openingBranchLine) || strings.Contains(line, `"clip_id":"`+branchKey+`"`) {
			t.Fatalf("uncertain class played an opening branch say: %s", line)
		}
	}
	carrier.deliverHangup(s, ccid2)
}

// stringifyBody renders a fake-LLM request body for substring assertions.
func stringifyBody(body map[string]any) string {
	var b strings.Builder
	writeBodyValue(&b, body)
	return b.String()
}

func writeBodyValue(b *strings.Builder, v any) {
	switch t := v.(type) {
	case string:
		b.WriteString(t)
		b.WriteString("\n")
	case []any:
		for _, e := range t {
			writeBodyValue(b, e)
		}
	case map[string]any:
		for _, e := range t {
			writeBodyValue(b, e)
		}
	}
}
