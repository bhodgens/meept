//go:build e2e

// Suite haru-leg (bughunt 2026-11-30 H19): the local haru voice leg's
// KEYS EMISSION end to end, hermetic - a real daemon + the suite-local
// haruchild stand-in mirroring every daemon->child C1 line verbatim
// (key VALUES redacted, the six haru_* selectors untouched), so the RAW
// keys line the daemon's sendKeysFrame emitted is the assertion surface.
//
// Scenario 1 (haru-keys-01): a call admitted for haru (voice.haru enabled
// + both paths) produces a keys line CARRYING the six haru_* selectors
// with the resolved config values - through the REAL daemon wiring
// (routeFrame -> sendKeysFrame -> TextServer -> the child socket).
//
// Scenario 2 (haru-keys-02): a call NOT admitted for haru (the block
// absent) produces a keys line with NO haru_* keys at all - the CH2
// absent-selector byte-identity, proven by consequence on the live wire.
//
// Everything else the haru feature does (engine pool spawn, duck/inject
// choreography, telemetry kinds on the ring) is pinned by the gate tests
// in internal/... and the H7/H8 fix pins; this suite owns the two
// end-to-end wire scenarios the manifest registers.
package haruleg

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// haruFixtureBlock is the admitted-shape voice.haru block: enabled, both
// paths set, the spike-frozen knobs, a card. The paths never spawn here
// (the daemon only names the range-head addr on the keys line; this
// suite's child is haruchild, whose mirror never dials haru_addr) - the
// assertions ride the WIRE, not the engine.
func haruFixtureBlock() map[string]any {
	return map[string]any{
		"enabled":         true,
		"binary_path":     "speech",
		"model_path":      "/models/haru-e2e.gguf",
		"voice_ref":       "/voices/haru-e2e-clone.wav",
		"base_port":       8100,
		"temperature":     0.6,
		"max_duck_frames": 130,
		"inject_mode":     "speaker_mix",
		"card":            map[string]any{"name": "Reception", "language": "en"},
	}
}

// haruKeysLine returns the RAW keys line for ccid from the mirror
// (blocking, bounded): the exact bytes the daemon emitted.
func haruKeysLine(t *testing.T, fake *fakeTelnyx, ccid string) string {
	t.Helper()
	idx := fake.awaitMirrored(ccid, `"event":"keys"`, 30*time.Second)
	return fake.mirroredRawAt(idx)
}

// assertWireHasAllSixSelectors: the raw line carries every haru_* key
// with the resolved fixture value.
func assertWireHasAllSixSelectors(t *testing.T, line string) {
	t.Helper()
	var wire map[string]any
	if err := json.Unmarshal([]byte(line), &wire); err != nil {
		t.Fatalf("keys line not JSON: %v: %s", err, line)
	}
	wantStr := map[string]string{
		"haru_addr":        "ws://127.0.0.1:8100",
		"haru_voice_ref":   "/voices/haru-e2e-clone.wav",
		"haru_card":        `{"language":"en","name":"Reception"}`,
		"haru_inject_mode": "speaker_mix",
	}
	for key, want := range wantStr {
		if got, _ := wire[key].(string); got != want {
			t.Errorf("wire %s = %v, want %q (resolved config value must ride the admitted keys line)", key, wire[key], want)
		}
	}
	if got, _ := wire["haru_temperature"].(float64); got != 0.6 {
		t.Errorf("wire haru_temperature = %v, want 0.6 (spike-frozen serve value)", got)
	}
	if got, _ := wire["haru_max_duck_frames"].(float64); got != 130 {
		t.Errorf("wire haru_max_duck_frames = %v, want 130 (the frozen spike cap)", got)
	}
}

// assertWireHasNoHaruKeys: the raw line carries ZERO haru_* keys (the
// byte-identity check runs on the RAW bytes, never a re-encoded map).
func assertWireHasNoHaruKeys(t *testing.T, line string) {
	t.Helper()
	for _, k := range []string{
		"haru_addr", "haru_voice_ref", "haru_card",
		"haru_temperature", "haru_max_duck_frames", "haru_inject_mode",
	} {
		if strings.Contains(line, `"`+k+`"`) {
			t.Errorf("non-admitted keys line carries %q (CH2 byte-identity violation): %s", k, line)
		}
	}
}

// TestHaruKeysEmissionAdmitted is scenario 1: a call admitted for haru
// produces a keys line carrying the six haru_* selectors through the
// real daemon wiring. RED-proof: deleting the sendKeysFrame emission
// block (or the haruLegAdmitted guard) leaves the selectors off the wire
// and this fails.
func TestHaruKeysEmissionAdmitted(t *testing.T) {
	fake := newFakeTelnyx(t)
	tts := newFakeTTS(t)
	s, ctrlPath := bootHaruStack(t, fake, tts, map[string]any{"haru": haruFixtureBlock()})

	const warmCcid = "cc-haru-warm"
	const ccid = "cc-haru-admit"
	prewarmCall(t, s, fake, ctrlPath, warmCcid, ccid)

	line := haruKeysLine(t, fake, ccid)
	assertWireHasAllSixSelectors(t, line)
	// The cascade selectors stay intact beside the haru block (the leg
	// rides ON TOP of the cascade per CH5).
	var wire map[string]any
	if err := json.Unmarshal([]byte(line), &wire); err != nil {
		t.Fatalf("keys line not JSON: %v", err)
	}
	if got, _ := wire["stt_vendor"].(string); got != "deepgram" {
		t.Errorf("stt_vendor = %v, want deepgram (cascade intact)", got)
	}
	if got, _ := wire["tts_vendor"].(string); got != "qwen3" {
		t.Errorf("tts_vendor = %v, want qwen3 (cascade intact)", got)
	}
	fake.deliverHangup(s, ccid)
}

// TestHaruKeysEmissionNotAdmitted is scenario 2: a call NOT admitted for
// haru produces a keys line with NO haru_* keys - the absent-invariant
// proven by consequence on the live wire.
func TestHaruKeysEmissionNotAdmitted(t *testing.T) {
	fake := newFakeTelnyx(t)
	tts := newFakeTTS(t)
	// nil haru block: absent config = never admitted.
	s, ctrlPath := bootHaruStack(t, fake, tts, nil)

	const warmCcid = "cc-haru-warm2"
	const ccid = "cc-haru-absent"
	prewarmCall(t, s, fake, ctrlPath, warmCcid, ccid)

	line := haruKeysLine(t, fake, ccid)
	assertWireHasNoHaruKeys(t, line)
	// Non-vacuous: the line still exists and still carries the cascade
	// identity (an empty assertion surface would prove nothing).
	if !strings.Contains(line, `"event":"keys"`) || !strings.Contains(line, `"stt_vendor":"deepgram"`) {
		t.Fatalf("baseline keys line lost its cascade identity: %s", line)
	}
	fake.deliverHangup(s, ccid)
}
