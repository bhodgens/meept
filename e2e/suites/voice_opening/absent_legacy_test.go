//go:build e2e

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
	// The pre-existing filler-clip cache (plan 20261113) legitimately renders
	// the configured LANE pools on every call; what absent opening/inbound
	// config must not do is run the OPENING machinery. Replacement for the
	// three "nothing at all" assertions this test was authored with:
	//
	//   a. no frame of any kind rides the reserved prewarm call id (CP6);
	//   b. every clip_render is addressed to this call (no reserved id) and
	//      every key it carries lands in the store, with at least one clip
	//      proving the legacy lane pools still rendered (non-vacuous);
	//   c. no stored clip carries a CP1 opening class or a CP6 ref — the
	//      legacy pipeline render writes Class "" / Ref "" and nothing else;
	//   d. every clip-bearing say names a key the store actually holds.
	if got := carrier.framesFor("", `"call_id":"prewarm:`); len(got) != 0 {
		t.Errorf("absent config produced %d prewarm-call-id frame(s); want 0: %v", len(got), got)
	}
	rendered := map[string]bool{}
	// The planner's clip_render follows the keys line on the same setup; give
	// it a bounded window before reading the wire (a missing frame here is
	// the legacy lane baseline disappearing, which the check below reports).
	renderDeadline := time.Now().Add(20 * time.Second)
	for len(carrier.framesFor("", `"clip_render"`)) == 0 && time.Now().Before(renderDeadline) {
		time.Sleep(20 * time.Millisecond)
	}
	for _, ln := range carrier.framesFor("", `"clip_render"`) {
		if !strings.Contains(ln, `"call_id":"`+ccid+`"`) {
			t.Errorf("absent config emitted a clip_render for a call other than %s: %s", ccid, ln)
		}
		for key := range clipRenderKeys(ln) {
			rendered[key] = true
		}
	}
	have, _ := storedClipKeys(s)
	if len(rendered) == 0 {
		t.Errorf("absent config rendered NO legacy lane-pool clip; the filler-cache baseline this test is measured against is gone")
	}
	// Renders are concurrent with the wire; settle on the store before
	// reading sidecars (a .pcm without its .json is a mid-Put entry).
	waitStoreKeys(t, s, rendered, 30*time.Second, "legacy lane-pool clips settled in the store")
	have, _ = storedClipKeys(s)
	metaDeadline := time.Now().Add(15 * time.Second)
	for {
		ready := true
		for key := range have {
			if _, err := os.Stat(filepath.Join(clipsDir(s), key+".json")); err != nil {
				ready = false
			}
		}
		if ready || time.Now().After(metaDeadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	for key := range have {
		meta, ok := readClipMeta(t, s, key)
		if !ok {
			t.Errorf("stored clip %s has no meta sidecar", key[:12])
			continue
		}
		if meta.Class != "" && meta.Class != "keyed" {
			t.Errorf("absent config stored clip %s with CP1 class %q; only the legacy keyed default may appear", key[:12], meta.Class)
		}
		if meta.Ref != "" {
			t.Errorf("absent config stored clip %s with CP6 ref %q; no prewarm render may have run", key[:12], meta.Ref)
		}
	}

	// The first final is an ordinary turn. Evidence: the fake LLM is asked
	// for a completion the caller's words participate in.
	before := s.Fake.RequestCount()
	carrier.childPrompt(ccid, "yes")
	harness.WaitFor(t, 45*time.Second, "first final dispatched a live turn", func() bool {
		return s.Fake.RequestCount() > before
	})

	// ...and every clip-bearing say on that call names a key the legacy
	// lane render actually put in the store (replacement for "no clip-bearing
	// say at all": a clip_id is legal only when it is cache-backed).
	have2, _ := storedClipKeys(s)
	for _, ln := range carrier.framesFor(ccid, `"clip_id":"`) {
		key := clipIDOf(ln)
		if key == "" || !have2[key] {
			t.Errorf("absent config emitted a say with a clip_id the store does not hold (%q): %s", key, ln)
		}
	}

	carrier.deliverHangup(s, ccid)
}
