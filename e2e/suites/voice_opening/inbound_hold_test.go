//go:build e2e && opening_pending

// T7 - F12 (CP8): the inbound answer hold.
//
// Case 1 (hold taken, bounded, fail-open): with voice.inbound.answer_hold_ms
// positive and a tier-1 pickup line that CANNOT be ready inside the budget
// (the fake TTS is slowed to 2 s), the daemon must still answer - at the
// budget, not immediately and not later than the budget plus slack. The
// measurement is the fake carrier's answer-action timestamp, i.e. the moment
// the production AnswerCall reached the wire.
//
// Case 2 (tier-2 miss): personalized_greeting is on but the caller is
// unknown, so the tier-2 line can never be ready. The call must still answer
// on time and tier 1 (the persistent pickup line) must play as audio with a
// clip id - a tier-2 miss may never cost the caller their pickup.
package voiceopening

import (
	"strings"
	"testing"
	"time"
)

// holdBudget is the configured voice.inbound.answer_hold_ms for this suite.
const holdBudget = 400 * time.Millisecond

// holdSlack is the tolerated overshoot past the budget: fail-open must be
// immediate, so anything beyond a second and a half means the hold is not
// bounded.
const holdSlack = 1500 * time.Millisecond

const pickupLine = "pickup line, one moment please."

func openingHoldExtras() map[string]any {
	inbound := map[string]any{"answer_hold_ms": int(holdBudget / time.Millisecond)}
	return map[string]any{
		"opening": map[string]any{
			"enabled": true,
			"lines":   []string{pickupLine},
			"class":   "persistent",
		},
		"inbound": inbound,
	}
}

// TestOpeningInboundHold pins both CP8 cases.
func TestOpeningInboundHold(t *testing.T) {
	t.Run("hold_taken_and_bounded", func(t *testing.T) {
		carrier := newFakeCarrier(t)
		tts := newFakeTTS(t)
		// Make tier 1 un-ready inside the budget: a 2 s synthesis cannot
		// finish a 400 ms hold, so the hold MUST expire and the answer must
		// still go out.
		tts.setDelay(2 * time.Second)
		s, _ := bootOpeningStack(t, carrier, tts, openingHoldExtras())

		const ccid = "cc-hold-1"
		started := time.Now()
		carrier.deliverCallInitiated(s, ccid, "incoming")
		answeredAt := carrier.awaitAnswer(ccid, 15*time.Second)
		elapsed := answeredAt.Sub(started)

		if elapsed < holdBudget-50*time.Millisecond {
			t.Fatalf("inbound call answered after %s, want at least the %s hold (tier 1 could not be ready: synthesis is 2 s)",
				elapsed, holdBudget)
		}
		if elapsed > holdBudget+holdSlack {
			t.Fatalf("inbound call answered after %s, want at most %s (hold budget %s + %s fail-open slack)",
				elapsed, holdBudget+holdSlack, holdBudget, holdSlack)
		}

		// CP9 telemetry names the decision; the answer's reason here is the
		// budget (nothing became ready).
		awaitLogLine(t, s, "voice inbound hold", 10*time.Second)
	})

	t.Run("tier_two_miss_answers_on_time", func(t *testing.T) {
		carrier := newFakeCarrier(t)
		tts := newFakeTTS(t)
		extras := openingHoldExtras()
		inbound := extras["inbound"].(map[string]any)
		inbound["personalized_greeting"] = true
		inbound["known_caller_lines"] = []string{"hey, is this {name}?"}
		s, ctrlPath := bootOpeningStack(t, carrier, tts, extras)

		const ccid = "cc-hold-2"
		started := time.Now()
		carrier.deliverCallInitiated(s, ccid, "incoming")
		answeredAt := carrier.awaitAnswer(ccid, 15*time.Second)
		if elapsed := answeredAt.Sub(started); elapsed > holdBudget+holdSlack {
			t.Fatalf("inbound call with a tier-2 miss answered after %s, want at most %s (tier 2 must never block the answer)",
				elapsed, holdBudget+holdSlack)
		}

		// Arm the media + child so tier 1 can play.
		carrier.dialMedia(s, ccid)
		awaitLogLine(t, s, "voice media: start frame", 20*time.Second)
		carrier.connectChild(ctrlPath, 20*time.Second)
		carrier.armCall(ccid)

		// Tier 1 is a clip-bearing say: the pickup line plays from the store
		// without waiting for any caller final.
		sayIdx := carrier.awaitMirrored(ccid, `"clip_id":"`, 30*time.Second)
		sayLine := carrier.mirroredRawAt(sayIdx)
		key := openingKey(t, pickupLine)
		if !containsAll(sayLine, `"event":"say"`, pickupLine) {
			t.Fatalf("tier-1 pickup say is not a say of %q: %s", pickupLine, sayLine)
		}
		if !containsAll(sayLine, key) {
			t.Errorf("tier-1 pickup say does not carry the C1 clip id of %q (%s): %s", pickupLine, key[:12], sayLine)
		}

		// The tier-2 line was never ready (unknown caller); it must not have
		// been synthesized for this call and must not appear in a say.
		for _, line := range carrier.framesFor(ccid, `"event":"say"`) {
			if containsAll(line, "hey, is this") {
				t.Fatalf("tier-2 personalized line played despite the miss: %s", line)
			}
		}
		if got := tts.countFor(pickupLine); got > 1 {
			t.Errorf("pickup line synthesized %d times; tier 1 must come from the store (at most the one render)", got)
		}

		carrier.deliverHangup(s, ccid)
	})
}

// containsAll reports whether s contains every needle.
func containsAll(s string, needles ...string) bool {
	for _, n := range needles {
		if !strings.Contains(s, n) {
			return false
		}
	}
	return true
}
