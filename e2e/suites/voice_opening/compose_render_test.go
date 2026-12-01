//go:build e2e && opening_pending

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

	// 1. One clip per returned line, no extras, class + ref as configured.
	have, _ := storedClipKeys(s)
	for key := range have {
		if !want[key] {
			t.Errorf("store carries an unexpected clip %s; the composer returned three lines and nothing else should render", key[:12])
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

	// Positive edge for "the render pass ran": the child answers a prewarm
	// clip_render with render-skip for keys already in the store.
	prewarmID := voice.PrewarmCallIDPrefix + "voice-fixture-employee"
	carrier.awaitChildLog(prewarmID, "render-skip", 30*time.Second)

	for _, line := range composedLines {
		if got := tts.countFor(line); got != 1 {
			t.Errorf("after the second call, tts requests for %q = %d, want 1 — the repeat opening must be served from the store (R8)", line, got)
		}
	}
	have2, _ := storedClipKeys(s)
	if len(have2) != len(want) {
		t.Errorf("store grew to %d clips from %d composed lines after the second call; a store hit must not write new clip identities: %v",
			len(have2), len(want), have2)
	}

	carrier.deliverHangup(s, ccid2)
}
