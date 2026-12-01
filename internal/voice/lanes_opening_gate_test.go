//go:build opening_pending

package voice

// Unit-test gate T3 for plan tree 20261130-voice-opening-prewarm
// (master.md Contract CP2 lane resolution, Test Gate row F5). TESTS ONLY:
// leaf 02-config-and-lanes.md lands the resolver. The build tag is lifted
// by that leaf; this file is never edited afterwards.
//
// Contract pins exercised here:
//
//	CP2  VoiceLanes() gains an "opening" lane whose resolution is the
//	     existing C5 ladder: row list > row scalar > global list > global
//	     scalar > default. The opening lane has no row scalar today, so
//	     the ladder's row-scalar rung is vacuous and the test covers the
//	     three rungs that exist: row list, global list, default.
//	CP2  The resolved shape is a CLASS-KEYED map[string][]string: one
//	     pool per answer class plus the "" key holding the class-agnostic
//	     fallback (voice.opening.lines or a row's opening_lines).
//	CP2  Zero config = disabled: an absent voice.opening block resolves to
//	     NO pools, so the talk loop keeps its legacy path byte-identically.
//
// Ambiguity reported in the completion report: CP2 does not name the
// resolver symbol (VoiceLanes is []LaneLine and cannot carry a
// map[string][]string). This gate pins VoiceOpeningLanes(cfg,
// employeeID) map[string][]string as the minimal reading of "the lane
// resolves to a CLASS-KEYED map".

import (
	"reflect"
	"testing"

	"github.com/bhodgens/meept/internal/config"
)

// openingLaneCfg builds a config carrier for the lane resolver (the
// lanes.go test convention: Config is only a carrier for Voice).
func openingLaneCfg() *config.Config {
	return &config.Config{}
}

// TestVoiceLanesOpeningLadder pins F5/CP2.
func TestVoiceLanesOpeningLadder(t *testing.T) {
	if string(LaneOpening) != "opening" {
		t.Fatalf("LaneOpening = %q, want \"opening\" (CP2)", string(LaneOpening))
	}

	// Rung 5 / zero config: nothing is configured, nothing resolves.
	if got := VoiceOpeningLanes(openingLaneCfg(), ""); len(got) != 0 {
		t.Errorf("empty config resolved %d opening pools, want 0 (CP2: empty = disabled, legacy path)", len(got))
	}

	// Rung 3: global list (voice.opening.lines) fills the "" fallback key.
	global := openingLaneCfg()
	global.Voice.Opening.Lines = []string{"Thanks for calling.", "Hi there."}
	got := VoiceOpeningLanes(global, "emp-1")
	if want := []string{"Thanks for calling.", "Hi there."}; !reflect.DeepEqual(got[""], want) {
		t.Errorf("global lines resolved to %v, want %v under the \"\" key (CP2)", got[""], want)
	}

	// Rung 1: a row list beats the global list.
	row := openingLaneCfg()
	row.Voice.Opening.Lines = []string{"Thanks for calling."}
	row.Voice.EmployeeLeg = []config.EmployeeLegConfig{{
		Employee:     "emp-1",
		OpeningLines: []string{"Ava here."},
	}}
	if got := VoiceOpeningLanes(row, "emp-1"); !reflect.DeepEqual(got[""], []string{"Ava here."}) {
		t.Errorf("row opening_lines did not win the ladder: %v (CP2: row list > global list)", got[""])
	}
	// A row that belongs to another employee never masks the global pool.
	if got := VoiceOpeningLanes(row, "emp-2"); !reflect.DeepEqual(got[""], []string{"Thanks for calling."}) {
		t.Errorf("another employee's row leaked into emp-2's pool: %v", got[""])
	}

	// Class pools: voice.opening.branches keys the map per answer class,
	// and an unknown class is absent so the consumer falls back to "".
	branch := openingLaneCfg()
	branch.Voice.Opening.Lines = []string{"Thanks for calling."}
	branch.Voice.Opening.Branches = map[string][]string{
		"yes":         {"Yes, speaking."},
		"no":          {"No problem, sorry to bother you."},
		"who_is_this": {"This is Ava from Acme."},
		"voicemail":   {"Please leave a message after the tone."},
	}
	pools := VoiceOpeningLanes(branch, "emp-1")
	for class, want := range branch.Voice.Opening.Branches {
		if !reflect.DeepEqual(pools[class], want) {
			t.Errorf("class pool %q = %v, want %v (CP2: one pool per answer class)", class, pools[class], want)
		}
	}
	if _, ok := pools["not-a-class"]; ok {
		t.Error("an unknown class must not resolve a pool; the consumer falls back to \"\" (CP2)")
	}
	if !reflect.DeepEqual(pools[""], []string{"Thanks for calling."}) {
		t.Errorf("the \"\" fallback pool was lost when branches resolved: %v", pools[""])
	}

	// A row's opening_lines fill the "" key; branch pools come from the
	// global block (there is no per-row branches key in CP2).
	mixed := openingLaneCfg()
	mixed.Voice.Opening.Branches = map[string][]string{"yes": {"Speaking."}}
	mixed.Voice.EmployeeLeg = []config.EmployeeLegConfig{{
		Employee:     "emp-1",
		OpeningLines: []string{"Ava."},
	}}
	mixedPools := VoiceOpeningLanes(mixed, "emp-1")
	if !reflect.DeepEqual(mixedPools[""], []string{"Ava."}) {
		t.Errorf("row opening_lines fallback = %v, want [Ava.]", mixedPools[""])
	}
	if !reflect.DeepEqual(mixedPools["yes"], []string{"Speaking."}) {
		t.Errorf("class pool lost when a row supplied the fallback: %v", mixedPools["yes"])
	}

	// Blank lines are never speakable (cleanPool contract, C5).
	blank := openingLaneCfg()
	blank.Voice.Opening.Lines = []string{"  ", "", "Thanks."}
	if got := VoiceOpeningLanes(blank, ""); !reflect.DeepEqual(got[""], []string{"Thanks."}) {
		t.Errorf("whitespace-only opening lines survived: %v (C5 cleanPool)", got[""])
	}
}
