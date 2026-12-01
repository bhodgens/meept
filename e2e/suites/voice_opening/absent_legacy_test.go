//go:build e2e && opening_pending

// T2 - F4 (CP2): absent config is legacy, byte for byte.
//
// The daemon boots with NO voice.opening and NO voice.inbound block at all -
// the shape every existing deployment has. Two things must then be true:
//
//  1. The C1 keys line is byte-identical to the PRE-TREE golden captured in
//     testdata/legacy_keys_golden.json (recorded from the tree's base
//     commit, before any opening key existed). Only two fields are
//     normalized, both volatile by construction: call_id (the scenario's
//     ccid) and tts_base_url (the fake endpoint's random port).
//  2. The first caller final starts an ordinary live turn - no opening say,
//     no clip-bearing say, no clip_render anywhere, nothing in the store.
//
// A new config field that materializes a default, or that leaks one selector
// onto the wire, fails (1); a talk loop that takes the opening branch when
// the lane is unconfigured fails (2).
package voiceopening

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

func TestOpeningAbsentLegacy(t *testing.T) {
	carrier := newFakeCarrier(t)
	tts := newFakeTTS(t)
	// nil extras: no voice.opening, no voice.inbound, no lane pools.
	s, ctrlPath := bootOpeningStack(t, carrier, tts, nil)

	const ccid = "cc-legacy-1"
	prewarmCall(t, s, carrier, ctrlPath, "cc-legacy-warm", ccid)

	// ---- 1. keys line vs the frozen pre-tree golden ----
	goldenRaw, err := os.ReadFile(filepath.Join("testdata", "legacy_keys_golden.json"))
	if err != nil {
		t.Fatalf("read keys golden: %v", err)
	}
	golden := strings.TrimSpace(string(goldenRaw))
	if golden == "" {
		t.Fatal("keys golden is empty — the F4 comparison would be vacuous")
	}

	keysIdx := carrier.awaitMirrored(ccid, `"event":"keys"`, 30*time.Second)
	actual := canonicalizeKeysLine(carrier.mirroredRawAt(keysIdx), tts.baseURL())
	actual = strings.ReplaceAll(actual, `"call_id":"`+ccid+`"`, `"call_id":"<CCID>"`)
	actual = strings.TrimSpace(actual)

	if actual != golden {
		t.Fatalf("absent-config keys line is NOT byte-identical to the pre-tree golden.\n got: %s\nwant: %s", actual, golden)
	}

	// ---- 2. no opening machinery ran at all ----
	if got := carrier.framesFor(ccid, `"clip_render"`); len(got) != 0 {
		t.Errorf("absent config produced %d clip_render frame(s); want 0 (no lane pools, no opening prewarm): %v", len(got), got)
	}
	if got := carrier.framesFor("", `"call_id":"prewarm:`); len(got) != 0 {
		t.Errorf("absent config produced %d prewarm-call-id frame(s); want 0: %v", len(got), got)
	}

	// The first final is an ordinary turn. Evidence: the fake LLM is asked
	// for a completion the caller's words participate in.
	before := s.Fake.RequestCount()
	carrier.childPrompt(ccid, "yes")
	harness.WaitFor(t, 45*time.Second, "first final dispatched a live turn", func() bool {
		return s.Fake.RequestCount() > before
	})

	// ...and no say on that call carries a clip_id (legacy filler clips are
	// lane-pool driven and no pools are configured here).
	if got := carrier.framesFor(ccid, `"clip_id":"`); len(got) != 0 {
		t.Errorf("absent config emitted %d clip-bearing say frame(s); want 0: %v", len(got), got)
	}

	// Nothing may have been rendered into the store.
	if have, _ := storedClipKeys(s); len(have) != 0 {
		t.Errorf("absent config wrote %d clip(s) into the store; want 0: %v", len(have), have)
	}
	if _, err := os.Stat(clipsDir(s)); err == nil {
		entries, _ := os.ReadDir(clipsDir(s))
		if len(entries) != 0 {
			t.Errorf("voice_clips dir is non-empty with opening/inbound absent: %d entries", len(entries))
		}
	}

	carrier.deliverHangup(s, ccid)
}
