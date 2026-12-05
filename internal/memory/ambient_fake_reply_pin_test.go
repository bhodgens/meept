// Red-proof for issue #237 (fake half): the e2e FakeLLM's ambient
// epistemic-extraction arm serves ambientCandidatesText — a bare JSON
// array — which memory.ParseAmbientCandidates must accept. This test
// re-parses that exact wire text through the production parser: revert the
// fake's ambient arm (serve the plain chat text instead) and the suite's
// end-to-end ambient extraction reverts to the no-array degraded shape,
// which this parser contract catches directly.
//
// The mirrored literal is asserted equal to the harness constant by the
// harness self-test (harness_fakellm_ambient_test.go in package harness);
// here the parser side is pinned against the literal's VALUE so a drift in
// either direction fails one of the two files.
package memory

import (
	"errors"
	"testing"
)

// TestParseAmbientCandidates_FakeAmbientReplyAccepts is the #237 red-proof:
// the fake's ambient-classifier reply text must parse as a JSON array with
// no error (and trivially no ErrNoAmbientArray).
func TestParseAmbientCandidates_FakeAmbientReplyAccepts(t *testing.T) {
	// Byte-identical mirror of e2e/harness/fakellm.go ambientCandidatesText.
	const fakeAmbientReply = `[]`
	candidates, err := ParseAmbientCandidates([]byte(fakeAmbientReply))
	if err != nil {
		if errors.Is(err, ErrNoAmbientArray) {
			t.Fatalf("fake ambient reply %q rejected as no-array (revert the fake fix? the suite's ambient extraction regresses to the degraded shape): %v", fakeAmbientReply, err)
		}
		t.Fatalf("fake ambient reply %q must parse: %v", fakeAmbientReply, err)
	}
	if len(candidates) != 0 {
		t.Fatalf("fake ambient reply must carry zero candidates, got %d", len(candidates))
	}
}
