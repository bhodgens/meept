package daemon

// Issue #215 keys-wire pin: opening_armed is ADDITIVE + OMITEMPTY on the
// live-call keys line. A lane-off call (the default everywhere; every
// old-daemon shape) must emit ZERO opening_armed keys — byte-identical
// to the pre-change live line (the clip_*/haru_* absent-invariant
// posture) — while an opening-enabled call rides "opening_armed":true so
// the child can arm its greeting echo rescue. Both cases drive the REAL
// sendKeysFrame over the REAL C1 text socket (newKeysEmitFixture), the
// H8-rewrite shape.

import (
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/voice"
)

func TestVoiceKeysOpeningArmedAbsent(t *testing.T) {
	f := newKeysEmitFixture(t)
	f.w.cfg = config.VoiceConfig{} // opening block absent = lane off
	const ccid = "cc-oarm-off"
	acquireFor(f.w, ccid)
	f.w.routeFrame(voice.Frame{CallID: ccid, Event: voice.EventSetup})
	line := readKeysLine(t, f.lines)
	if strings.Contains(line, `"opening_armed"`) {
		t.Errorf("lane-off keys line carries opening_armed (byte-identity violation): %s", line)
	}
	if !strings.Contains(line, `"event":"keys"`) {
		t.Fatalf("fixture line is not a keys frame: %s", line)
	}
	t.Cleanup(func() { f.w.releaseCall(ccid, voice.OutcomeHangup) })
}

func TestVoiceKeysOpeningArmedEmitted(t *testing.T) {
	cfg := config.VoiceConfig{}
	cfg.Opening.Enabled = true
	// The talk loop's branch gate needs NON-EMPTY pools too (leaf 08):
	// enabled + branches = the armed shape the rescue must match.
	cfg.Opening.Branches = map[string][]string{"yes": {"Great, let's get started."}}

	f := newKeysEmitFixture(t)
	f.w.cfg = cfg
	const ccid = "cc-oarm-on"
	acquireFor(f.w, ccid)
	f.w.routeFrame(voice.Frame{CallID: ccid, Event: voice.EventSetup})
	line := readKeysLine(t, f.lines)
	if !strings.Contains(line, `"opening_armed":true`) {
		t.Errorf("lane-on keys line missing opening_armed:true: %s", line)
	}
	t.Cleanup(func() { f.w.releaseCall(ccid, voice.OutcomeHangup) })
}

// TestVoiceKeysOpeningArmedEnabledButNoPools: enabled with empty lanes
// never fires the branch talk-loop-side, so the selector stays off —
// the child's rescue must bind exactly where the branch can fire.
func TestVoiceKeysOpeningArmedEnabledButNoPools(t *testing.T) {
	cfg := config.VoiceConfig{}
	cfg.Opening.Enabled = true // no Lines, no Branches -> VoiceOpeningLanes = nil

	f := newKeysEmitFixture(t)
	f.w.cfg = cfg
	const ccid = "cc-oarm-empty"
	acquireFor(f.w, ccid)
	f.w.routeFrame(voice.Frame{CallID: ccid, Event: voice.EventSetup})
	line := readKeysLine(t, f.lines)
	if strings.Contains(line, `"opening_armed"`) {
		t.Errorf("pools-less keys line carries opening_armed (must mirror the branch gate): %s", line)
	}
	t.Cleanup(func() { f.w.releaseCall(ccid, voice.OutcomeHangup) })
}
