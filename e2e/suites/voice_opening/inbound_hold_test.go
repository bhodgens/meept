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
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
	"github.com/bhodgens/meept/internal/contact"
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

// ---- leaf 08b: the tier-2 personalized line (CP8) ------------------------
//
// The pre-08b wiring prewarmed the personalized line but never SPOKE it (no
// talk-loop seam after the greeting) and never substituted {name} (the hold
// hook fired the raw template). This case pins the fixed behaviour:
//
//	hit  - a caller the contact store knows by name, personalized_greeting
//	       on, hold long enough for the keyed render: the line is set and
//	       spoken AFTER the greeting, carrying the C1 clip id of the
//	       SUBSTITUTED text (never the raw template).
//	miss - an unnamed caller: no tier-2 line is set at all, so nothing
//	       personalized (and nothing containing "{name}") reaches the wire.

const (
	tierTwoTemplate = "hey, is this {name}?"
	tierTwoName     = "ada"
	tierTwoGreeting = "hello there."
	// tierTwoHoldMs is comfortably longer than a fake-TTS render so the
	// keyed clip is in the store before the answer, without stretching the
	// suite: the hold is bounded by config, not by the render.
	tierTwoHoldMs = 2500
)

// tierTwoCallerE164 builds the seeded contact's number from parts rather
// than a literal digit run: agent tooling redacts long digit runs, which
// corrupts source copied from tool output (the same convention the
// callerid gate tests follow).
func tierTwoCallerE164() string { return fmt.Sprintf("+1555%07d", 42) }

// tierTwoLine is the normalized text the prewarm renders and the loop says.
func tierTwoLine() string { return "hey, is this " + tierTwoName + "?" }

// tierTwoExtras is the [voice] block this case needs: a known greeting (so
// the greeting/order assertion is exact), the opening lane on, and the
// inbound tier-2 template configured.
func tierTwoExtras() map[string]any {
	return map[string]any{
		"greeting": tierTwoGreeting,
		"opening":  map[string]any{"enabled": true},
		"inbound": map[string]any{
			"answer_hold_ms":        tierTwoHoldMs,
			"personalized_greeting": true,
			"known_caller_lines":    []string{tierTwoTemplate},
		},
	}
}

// seedTierTwoContact writes the named caller into the scratch MEEPT_HOME's
// contact store BEFORE boot: the same $MEEPT_HOME/contact/contacts.db the
// daemon's BuildContactChain opens, so the answer-time resolver finds it.
func seedTierTwoContact(st *harness.Stack) error {
	dir := filepath.Join(st.MeeptHome, "contact")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	store, err := contact.NewStore(filepath.Join(dir, "contacts.db"))
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }() //nolint:errcheck // test store teardown
	return store.Put(context.Background(), contact.Record{
		ID:            "c-e2e-tier-two",
		DisplayName:   tierTwoName,
		Phone:         tierTwoCallerE164(),
		VoiceApproved: true,
	})
}

// bootTierTwoStack is bootOpeningStack plus the two things this case needs
// that the shared helper does not take: a pre-boot store seed and the
// [contact] block that arms the caller resolver (BuildContactChain only
// runs when default_channels is set).
func bootTierTwoStack(t *testing.T, carrier *fakeCarrier, tts *fakeTTS, extras map[string]any) (*harness.Stack, string) {
	t.Helper()
	childBin := buildClipChild(t, t.TempDir())
	voiceExtras := map[string]any{
		"child_binary_path": childBin,
		"default_employee":  "voice-fixture-employee",
		"tts_provider":      "qwen3",
		"tts_model":         "Qwen/Qwen3-TTS-test",
		"tts_base_url":      tts.baseURL(),
		"tts_voice":         "vivian",
		"stt_provider":      "deepgram",
		"stt_model":         "nova-3",
	}
	for k, v := range extras {
		voiceExtras[k] = v
	}
	opts := []harness.StartOption{
		carrier.overlayOptions(voiceExtras),
		harness.WithExtraEnv(carrier.extraEnv()),
		harness.WithConfigOverlay(map[string]any{
			"contact": map[string]any{"default_channels": []string{string(contact.ChannelTelnyxVoice)}},
		}),
		harness.WithPreBootHook(seedTierTwoContact),
	}
	for k, v := range carrier.secretsOverlay() {
		opts = append(opts, harness.WithConfigOverlay(map[string]any{k: v}))
	}
	s := harness.Start(t, opts...)
	carrier.mu.Lock()
	carrier.stack = s
	carrier.mu.Unlock()
	awaitLogLine(t, s, "voice routes armed", 30*time.Second)
	return s, filepath.Join(s.MeeptHome, "voice", "ctrl.sock")
}

// deliverCallInitiatedFrom posts a signed call.initiated whose from number
// is the seeded contact: the shared helper hardcodes the fixture number, and
// this case needs the number the resolver can actually resolve.
func (f *fakeCarrier) deliverCallInitiatedFrom(s *harness.Stack, ccid, from string) {
	f.t.Helper()
	body, err := json.Marshal(map[string]any{
		"data": map[string]any{
			"event_type": "call.initiated",
			"payload": map[string]any{
				"call_control_id": ccid,
				"call_session_id": "sess-" + ccid,
				"from":            from,
				"to":              "+155****0001",
				"direction":       "incoming",
			},
		},
	})
	if err != nil {
		f.t.Fatalf("call.initiated body: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, s.HTTPBaseURL()+webhookPath, strings.NewReader(string(body)))
	if err != nil {
		f.t.Fatalf("call.initiated request: %v", err)
	}
	for k, vs := range f.signHeaders(body) {
		for _, v := range vs {
			req.Header.Set(k, v)
		}
	}
	resp, err := insecureClient().Do(req)
	if err != nil {
		f.t.Fatalf("call.initiated post for %s: %v", ccid, err)
	}
	defer resp.Body.Close() //nolint:errcheck // bounded
	if resp.StatusCode != http.StatusOK {
		f.t.Fatalf("call.initiated for %s answered %d, want 200; daemon tail:\n%s",
			ccid, resp.StatusCode, s.Daemon.LogTail())
	}
}

// TestOpeningInboundTierTwo pins leaf 08b: a named caller hears the
// personalized line right after the greeting; an unnamed caller hears
// nothing personalized at all.
func TestOpeningInboundTierTwo(t *testing.T) {
	t.Run("named caller hears the personalized line after the greeting", func(t *testing.T) {
		carrier := newFakeCarrier(t)
		tts := newFakeTTS(t)
		s, ctrlPath := bootTierTwoStack(t, carrier, tts, tierTwoExtras())

		const ccid = "cc-tier2-hit"
		carrier.deliverCallInitiatedFrom(s, ccid, tierTwoCallerE164())
		carrier.awaitAnswer(ccid, 15*time.Second)
		carrier.dialMedia(s, ccid)
		awaitLogLine(t, s, "voice media: start frame", 20*time.Second)
		carrier.connectChild(ctrlPath, 20*time.Second)
		carrier.armCall(ccid)
		awaitLogLine(t, s, "voice wiring: talk loop armed", 20*time.Second)

		// The greeting still plays first (the tier-2 seam never replaces it),
		// and the personalized line is spoken strictly AFTER it.
		greetIdx := carrier.awaitMirrored(ccid, tierTwoGreeting, 30*time.Second)
		line := tierTwoLine()
		sayIdx := carrier.awaitMirrored(ccid, line, 30*time.Second)
		if sayIdx <= greetIdx {
			t.Fatalf("personalized line (mirror index %d) did not follow the greeting (index %d); frames:\n%s",
				sayIdx, greetIdx, carrier.dumpFrames(ccid))
		}
		say := carrier.mirroredRawAt(sayIdx)
		if !containsAll(say, `"event":"say"`) {
			t.Fatalf("post-greeting line is not a say frame: %s", say)
		}
		// It is the SUBSTITUTED text's clip: a raw-template clip would be a
		// permanent miss and would prove {name} was never resolved.
		if key := openingKey(t, line); !containsAll(say, key) {
			t.Errorf("personalized say does not carry the C1 clip id of %q (%s): %s", line, key[:12], say)
		}
		// The store serves it: the substituted line was rendered, not
		// synthesized for this call (at most the one prewarm render).
		if got := tts.countFor(line); got > 1 {
			t.Errorf("personalized line synthesized %d times; a store hit must play from the cache", got)
		}
		// The raw template never reaches the wire.
		for _, raw := range carrier.framesFor(ccid, "{name}") {
			t.Fatalf("un-substituted {name} template reached the child: %s", raw)
		}

		carrier.deliverHangup(s, ccid)
	})

	t.Run("unnamed caller leaves the post-greeting line empty", func(t *testing.T) {
		carrier := newFakeCarrier(t)
		tts := newFakeTTS(t)
		s, ctrlPath := bootTierTwoStack(t, carrier, tts, tierTwoExtras())

		const ccid = "cc-tier2-miss"
		// A DIFFERENT number: no contact record, so no name resolves and the
		// tier-2 template is skipped entirely (never prewarmed raw).
		carrier.deliverCallInitiatedFrom(s, ccid, fmt.Sprintf("+1555%07d", 43))
		carrier.awaitAnswer(ccid, 15*time.Second)
		carrier.dialMedia(s, ccid)
		awaitLogLine(t, s, "voice media: start frame", 20*time.Second)
		carrier.connectChild(ctrlPath, 20*time.Second)
		carrier.armCall(ccid)
		awaitLogLine(t, s, "voice wiring: talk loop armed", 20*time.Second)

		// The greeting is unaffected (tier 1 is never gated on identity).
		carrier.awaitMirrored(ccid, tierTwoGreeting, 30*time.Second)
		if idx := carrier.mirroredOr(ccid, "hey, is this", 2*time.Second); idx >= 0 {
			t.Fatalf("personalized line played for an unnamed caller: %s", carrier.mirroredRawAt(idx))
		}
		if frames := carrier.framesFor(ccid, "{name}"); len(frames) > 0 {
			t.Fatalf("raw tier-2 template was prewarmed without a caller name: %v", frames)
		}

		carrier.deliverHangup(s, ccid)
	})
}
