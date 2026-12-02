package daemon

// Byte-exact absent-invariant wire pin for the clip_* keys selectors
// (bughunt 2026-11-30 P2-H3 remediation surface; the auditor's "(f) who
// pins the clip_* selector absent-invariant" gap — the haru CH2-style
// twin). A NON-ADMITTED call — every live-call keys line, the production
// single-connection topology included — must carry ZERO clip_* keys: the
// daemon's sendKeysFrame struct literal never sets ClipClass /
// ClipSweepMaxKeyed / ClipSweepTTLMin (only the prewarm emitter,
// voice_prewarm.go prewarmSendKeys, ever stamps them), and all three
// carry omitempty on BOTH wire sides (voice_keys.go keysWire vs
// voicechild KeysFrame). If someone adds a clip_* selector to the
// live-call emission (or drops an omitempty), an old child would decode
// the prewarm lane selectors off a live call's line and the byte-
// identity of the legacy keys line breaks — this pin fails at the RAW
// bytes, driving the REAL sendKeysFrame over the REAL C1 text socket
// (the newKeysEmitFixture shape, the same production path the haru
// invariant pins drive). RED-proof: setting kw.ClipClass (or any clip_*
// field) unconditionally in sendKeysFrame puts the key on the wire and
// TestVoiceKeysClipAbsent fails byte-exactly.

import (
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/voice"
)

// clipWireKeyNames is the exact CP6 clip-selector wire vocabulary (the
// child-side KeysFrame tags, keys.go, mirrored byte-exact daemon-side).
var clipWireKeyNames = []string{
	"clip_class", "clip_sweep_max_keyed", "clip_sweep_ttl_min",
}

// assertClipSelectorsAbsent asserts a raw keys line carries ZERO clip_*
// keys (byte-identity: the pre-prewarm shape) — checked on the RAW line,
// not a decoded map, so the omitempty absence is pinned byte-exactly
// (assertHaruSelectorsAbsent's posture).
func assertClipSelectorsAbsent(t *testing.T, line, label string) {
	t.Helper()
	for _, k := range clipWireKeyNames {
		if strings.Contains(line, `"`+k+`"`) {
			t.Errorf("%s: non-admitted keys line carries %q (byte-identity violation): %s", label, k, line)
		}
	}
}

// TestVoiceKeysClipAbsent (the P2-H3 remediation wire pin): given a
// NON-prewarm live call admitted under a zero-opening config — with a
// clipstore block configured so the selectors are NON-VACUOUSLY absent
// (a config that COULD have populated them did not touch the live-call
// line) — when the REAL sendKeysFrame emits over the real C1 socket,
// then the raw keys line carries ZERO clip_* keys. RED-proof: emitting
// the CP6 selectors unconditionally in sendKeysFrame (or from
// vcfg.ClipStore) fails this byte-exactly.
func TestVoiceKeysClipAbsent(t *testing.T) {
	// The clipstore block is SET: if sendKeysFrame ever sourced the CP6
	// selectors from config (the bug shape this pin forbids), the values
	// would land on the wire and the pin would catch it — absence here is
	// a decision, not a default-shaped accident.
	cfg := config.VoiceConfig{}
	cfg.ClipStore.MaxKeyed = 500
	cfg.ClipStore.EphemeralTTLMin = 60

	f := newKeysEmitFixture(t)
	f.w.cfg = cfg
	const ccid = "cc-clip-absent"
	acquireFor(f.w, ccid)
	f.w.routeFrame(voice.Frame{CallID: ccid, Event: voice.EventSetup})
	line := readKeysLine(t, f.lines)
	assertClipSelectorsAbsent(t, line, "live call")
	// The line is still the real keys frame (non-vacuous fixture).
	if !strings.Contains(line, `"event":"keys"`) {
		t.Fatalf("fixture line is not a keys frame: %s", line)
	}
	t.Cleanup(func() { f.w.releaseCall(ccid, voice.OutcomeHangup) })
}
