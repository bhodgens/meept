//go:build e2e

// Issue #237 pin (c) — NOISE-COUNT form (grep can't see cleaned worlds:
// harness worlds are os.RemoveAll'd by t.Cleanup, so post-run tmp dirs
// can't witness the run's noise count). This pin reads the daemon log
// DURING the run (before cleanup) from inside the test: a full scripted
// turn in a live sandbox daemon must produce ZERO 'ambient extract failed'
// lines and ZERO 'step not found' lines in the daemon log. Red-proof:
// revert the fake's ambient arm (serve the plain chat text instead of
// ambientCandidatesText) and the pre-fix pipeline logged
// "ambient extract failed ... no JSON array in ambient classifier response"
// + a memory.l1_extract job retry + "Failed to handle job failure ...
// step not found" per turn — with the extractor hardened (its half of this
// fix), the same revert degrades to a silent DEBUG skip; either way the
// fake-side parser pins (TestFakeServesParseableAmbientArray here and
// TestFakeAmbientReplyParses in package harness) fail red, and the
// extractor unit pins (internal/memory/distill_noarray_pin_test.go) fail
// with it.
package contextengineering

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
	"github.com/bhodgens/meept/internal/memory"
)

// TestAmbientExtractionEndToEnd runs one scripted chat turn against the
// sandbox daemon and pins a clean turn: no 'ambient extract failed', no
// 'step not found' anywhere in the daemon log at read time.
func TestAmbientExtractionEndToEnd(t *testing.T) {
	s := ceStack(t, nil)
	pinChat(s, "ambient e2e pin reply.")
	sessionID := s.CreateSession(t, "ce-237-ambient", s.ProjectDir)
	s.ChatTurn(t, sessionID, "ambient extraction pin turn", 120*time.Second)
	raw, err := os.ReadFile(s.Daemon.LogPath())
	if err != nil {
		t.Fatalf("read daemon log: %v", err)
	}
	log := string(raw)
	for _, needle := range []string{"ambient extract failed", "step not found", "Failed to handle job failure"} {
		if strings.Contains(log, needle) {
			t.Fatalf("issue #237: %q found in daemon log (pre-fix noise):\n%s", needle, log)
		}
	}
}

// TestFakeServesParseableAmbientArray pins the fake-side half: the harness
// constant the ambient arm serves must parse as a JSON array through the
// REAL production parser (memory.ParseAmbientCandidates).
func TestFakeServesParseableAmbientArray(t *testing.T) {
	candidates, err := memory.ParseAmbientCandidates([]byte(harness.AmbientCandidatesText()))
	if err != nil {
		t.Fatalf("fake ambient reply %q must parse as a JSON array (issue #237): %v",
			harness.AmbientCandidatesText(), err)
	}
	if len(candidates) != 0 {
		t.Fatalf("fake ambient reply must carry zero candidates, got %d", len(candidates))
	}
}
