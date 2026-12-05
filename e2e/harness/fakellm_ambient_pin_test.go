//go:build e2e

// Red-proof glue for issue #237 (fake half): byte-identically mirrors the
// harness constant through the real production parser. If the fake's
// ambient arm is reverted (no JSON array served), parsing that reply
// fails — the same failure the live suite showed as "ambient extract
// failed ... no JSON array in ambient classifier response".
package harness_test

import (
	"testing"

	"github.com/bhodgens/meept/e2e/harness"
	"github.com/bhodgens/meept/internal/memory"
)

// TestFakeAmbientReplyParses pins that the fake's ambient epistemic-extract
// reply is a parseable JSON array per memory.ParseAmbientCandidates.
func TestFakeAmbientReplyParses(t *testing.T) {
	if _, err := memory.ParseAmbientCandidates([]byte(harness.AmbientCandidatesText())); err != nil {
		t.Fatalf("fake ambient reply %q must parse as a JSON array (issue #237 red-proof): %v",
			harness.AmbientCandidatesText(), err)
	}
}
