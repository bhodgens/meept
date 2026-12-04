//go:build e2e

// T4 - F9 (CP5 + CP6): the compose path, end to end.
//
// The fake LLM answers the composer's ONE non-streaming, tools-OFF
// completion with three lines. On a call with voice.opening.generate=true
// and no hand-authored pool, the daemon must:
//
//  1. render ALL THREE returned lines into the store through the child
//     (CP6 prewarm lane), under the configured CP1 class and with Meta.Ref
//     naming the employee;
//  2. leave the fake TTS endpoint with exactly ONE synthesis request per
//     line (the render) - not one per line per call;
//  3. on a SECOND call, hit the store again: the child's render pass skips
//     every key ("render-skip") and the TTS counter stays at one per line.
//     This is R8's whole point: a repeat opening costs zero synthesis.
//
// The three lines are already in NormalizeLine's fixed point (lowercase,
// single spaces, terminal period) so the assertion never depends on the
// normalizer's exact rewrite rules - CP5 normalizes ONCE, before both the
// render and the say, and that is what the key equality proves.
package voiceopening

import (
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
	"github.com/bhodgens/meept/internal/voice"
)

// composedLines are the lines the fake composer returns. Pre-normalized by
// construction (see the file comment).
var composedLines = []string{
	"hello, this is the assistant.",
	"i am calling about the invoice.",
	"do you have a minute?",
}

// noToolsPredicate matches the composer's request shape: a plain completion
// with NO tools array (CP5: "ONE non-streaming completion with tools OFF").
// Chat turns are the only other tools-less requests, and this scenario never
// dispatches a turn.
func noToolsPredicate(body map[string]any) bool {
	if _, hasTools := body["tools"]; hasTools {
		return false
	}
	_, hasMessages := body["messages"]
	return hasMessages
}

func TestOpeningComposeRender(t *testing.T) {
	carrier := newFakeCarrier(t)
	tts := newFakeTTS(t)
	extras := map[string]any{
		"opening": map[string]any{
			"enabled":   true,
			"generate":  true,
			"variants":  3,
			"budget_ms": 3000,
			"class":     "ephemeral",
		},
		"inbound": map[string]any{"answer_hold_ms": 600},
		// Explicit EMPTY greeting: without a greeting key the #215 shipped
		// default (DefaultVoiceGreeting) speaks + renders a clip outside
		// this test's scripted composedLines set. An explicit empty string
		// overrides the config default; greetingLine() falls through to
		// FillerLines (unset here) and then to "" - no greeting, which is
		// the premise this test was written under.
		"greeting": "",
	}
	s, ctrlPath := bootOpeningStack(t, carrier, tts, extras)

	// Script the composer (repeatable: a re-compose must produce the SAME
	// lines, which is what makes the second call a store hit).
	s.Fake.Script(noToolsPredicate, harness.TextResponse(strings.Join(composedLines, "\n")))

	const ccid = "cc-compose-1"
	prewarmCall(t, s, carrier, ctrlPath, "cc-compose-warm", ccid)

	want := map[string]bool{}
	for _, line := range composedLines {
		want[openingKey(t, line)] = true
	}
	waitStoreKeys(t, s, want, 60*time.Second, "composed opening lines rendered into the store")

	// 1. One clip per returned line, no extras among the OPENING renders.
	// The store legitimately also holds the pre-existing lane-pool filler
	// clips (plan 20261113); what must not appear is an opening render for
	// a line the composer never returned — measured by the CP1 class / CP6
	// ref the prewarm lane stamps, which the legacy pipeline never writes.
	have, _ := storedClipKeys(s)
	for key := range have {
		if want[key] {
			continue
		}
		meta, ok := readClipMeta(t, s, key)
		if !ok {
			continue // legacy entry without a sidecar: not an opening render
		}
		if meta.Class == "ephemeral" || meta.Class == "persistent" || meta.Ref != "" {
			t.Errorf("store carries an opening-rendered clip %s (%q/%q) the composer never returned; %v", key[:12], meta.Class, meta.Ref, want)
		}
	}
	// 2. Meta carries the CP1 class the config asked for and the employee id
	// as the telemetry ref (CP6: Meta.Ref = the employee id from the
	// prewarm call id suffix).
	for _, line := range composedLines {
		key := openingKey(t, line)
		meta, ok := readClipMeta(t, s, key)
		if !ok {
			t.Fatalf("no meta sidecar for composed line %q", line)
		}
		if meta.Text != line {
			t.Errorf("clip meta text = %q, want %q (the composer's normalized line, rendered verbatim)", meta.Text, line)
		}
		if meta.Class != "ephemeral" {
			t.Errorf("clip %s class = %q, want %q (voice.opening.class)", key[:12], meta.Class, "ephemeral")
		}
		if meta.Ref != "voice-fixture-employee" {
			t.Errorf("clip %s ref = %q, want the employee id %q", key[:12], meta.Ref, "voice-fixture-employee")
		}
		// 3. Exactly one synthesis per line so far - the render itself.
		if got := tts.countFor(line); got != 1 {
			t.Errorf("tts requests for %q = %d, want 1 (one render); a second request means a line was synthesized twice on one call", line, got)
		}
	}

	// ---- Second call: same opening, zero synthesis ----
	carrier.deliverHangup(s, ccid)
	awaitLogLine(t, s, "voice call ended", 20*time.Second)

	const ccid2 = "cc-compose-2"
	attachCall(t, s, carrier, ccid2)

	// Positive edge for "the prewarm pass ran on the second call": the
	// reserved-id keys line is shipped again (whether or not any clip needs
	// re-rendering), and the TTS counter below proves nothing re-synthesized.
	// Waiting on a literal "render-skip" log would make this depend on
	// whether the daemon diffed every key out before sending.
	prewarmID := voice.PrewarmCallIDPrefix + "voice-fixture-employee"
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if len(carrier.framesFor(prewarmID, `"event":"keys"`)) >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := len(carrier.framesFor(prewarmID, `"event":"keys"`)); got < 2 {
		t.Fatalf("second call shipped %d prewarm keys line(s) for %s, want at least 2 (the CP7 fire point must run on every inbound call.initiated)", got, prewarmID)
	}

	for _, line := range composedLines {
		if got := tts.countFor(line); got != 1 {
			t.Errorf("after the second call, tts requests for %q = %d, want 1 — the repeat opening must be served from the store (R8)", line, got)
		}
	}
	// A store hit must not write NEW opening-clip identities. The store also
	// holds the pre-existing lane-pool filler clips, so the comparison is over
	// opening renders (CP1 class / CP6 ref), not raw file count.
	have2, _ := storedClipKeys(s)
	opening := 0
	for key := range have2 {
		if want[key] {
			opening++
			continue
		}
		if meta, ok := readClipMeta(t, s, key); ok && (meta.Class == "ephemeral" || meta.Ref != "") {
			t.Errorf("second call wrote a new opening clip %s (%q/%q); a store hit must not create clip identities", key[:12], meta.Class, meta.Ref)
		}
	}
	if opening != len(want) {
		t.Errorf("store carries %d of the %d composed opening clips after the second call: %v", opening, len(want), have2)
	}

	carrier.deliverHangup(s, ccid2)
}
