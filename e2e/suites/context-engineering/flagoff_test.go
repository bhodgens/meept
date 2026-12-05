//go:build e2e

// Gate leaf 00T — flag-off controls (row F20; guardrails M7; owner branch
// 07). GREEN FROM DAY ONE: this file asserts CURRENT behavior stays
// byte-identical — it is the baseline pin, not a RED row, and it must STAY
// GREEN through the whole tree (a flag-off divergence is a tree-wide
// regression, not a missing implementation).
//
// Pinned-hash method (stated per the leaf checklist): with every new
// context-engineering key false/absent, one golden turn's executor request
// bodies are serialized with json.Marshal (Go map ordering — deterministic
// key sort) and their SHA-256 is compared across an in-process
// double-run rig (ceStubChatter records message slices; identical input
// history => identical render bytes). This is NOT a checked-in golden
// fixture (no fixture regeneration needed at gate time); it pins the
// RENDER DETERMINISM property: the same conversation state and the same
// flags produce byte-identical provider-bound requests. Any tree feature
// that mutates bytes under flag-off breaks this test (sovereign-parity
// flagoff precedent, control-23).
//
// Memory budget tripwire (F20b): agent.MaxMemoryContextTokens == 2000
// (conversation.go:33-34) and EnforceMemoryItemBudget enforces it — the
// guardrails leaf's GREEN tripwire.
package contextengineering

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
	"os"
	"path/filepath"
)

// callIDRE matches pkg/id timestamp-embedded tool-call ids
// (call-<nanos>): scrubbed before hashing in F20a.
var callIDRE = regexp.MustCompile(`call-[0-9]+`)

// TestFlagOffByteIdentical (F20a): two identical scripted turns under a
// fully flag-off config produce byte-identical executor request bodies
// (SHA-256 over the marshaled message list, compared turn-pair-wise).
func TestFlagOffByteIdentical(t *testing.T) {
	// Every new key explicitly false/absent: the byte-identical posture.
	s := ceStack(t, map[string]any{
		"agent.append_only_prompt.enabled": false,
		"agent.prompt_masking.enabled":     false,
		"agent.tool_digest.enabled":        false,
		"agent.selection.enabled":          false,
		"compaction.progressive.enabled":   false,
		"llm.akv.enabled":                  false,
	})
	// F20a fixture fix (orchestrator review): each turn runs in its OWN
	// session. Two turns in one session legitimately differ (turn 2
	// carries turn 1's history), which is context divergence, not a
	// flag-off render divergence. Identical rig + identical input ->
	// byte-identical request bodies is the contract.
	sessionIDs := make([]string, 0, 2)
	for i := 0; i < 2; i++ {
		sessionIDs = append(sessionIDs, s.CreateSession(t, "ce-f20-"+twoDigits(i), s.ProjectDir))
	}
	pinChat(s, "flag-off control reply.")

	hashes := make([]string, 0, 4)
	lastBodies := make([]string, 0, 4)
	for i := 0; i < 2; i++ {
		// IDENTICAL scripted input per turn (same message text, same
		// tool arguments) - only the session id varies, and the hash
		// covers the messages array only.
		s.Fake.EnqueueToolCalls(harness.ToolCall{
			Name:      "file_read",
			Arguments: `{"path":"` + s.ProjectDir + `/ce-f20-probe.txt","limit":1}`,
		})
		// Deterministic file target: create the probe file with IDENTICAL
		// content before each turn, so file_read succeeds with the same
		// bytes every time (a missing-path error string can embed
		// timing/attempt detail that would diverge the hash).
		probePath := filepath.Join(s.ProjectDir, "ce-f20-probe.txt")
		if werr := os.WriteFile(probePath, []byte("flag-off probe content\n"), 0o644); werr != nil {
			t.Fatalf("write probe file: %v", werr)
		}
		before := len(executorRequests(s.Fake))
		s.ChatTurn(t, sessionIDs[i], "ce-f20-probe deterministic turn", 120*time.Second)
		reqs := executorRequests(s.Fake)
		if len(reqs) <= before {
			t.Fatalf("F20: turn %d produced no executor requests", i+1)
		}
		// Hash the turn's LAST executor body (the final iteration render).
		// Normalize per-turn-unique IDs before hashing: tool-call ids embed
		// a pkg/id timestamp (call-<nanos>), which is CORRECT uniqueness
		// behavior — two turns minutes apart can never share ids, so raw
		// bodies can never be byte-identical. The flag-off contract is that
		// the RENDER SHAPE is identical; scrub id payloads to a canonical
		// form before hashing.
		raw := mustJSON(requestMessages(reqs[len(reqs)-1]))
		raw = callIDRE.ReplaceAllString(raw, "call-N")
		lastBodies = append(lastBodies, raw)
		sum := sha256.Sum256([]byte(raw))
		hashes = append(hashes, hex.EncodeToString(sum[:]))
	}

	// The in-process determinism pin: two identically-rigged turns render
	// byte-identical request lists (same flags, same fixture shape).
	if hashes[0] != hashes[1] {
		// DEBUG: dump the first divergence point for the orchestrator.
		b0 := lastBodies[0]
		b1 := lastBodies[1]
		i := 0
		for i < len(b0) && i < len(b1) && b0[i] == b1[i] {
			i++
		}
		lo := i - 80
		if lo < 0 {
			lo = 0
		}
		hi0 := i + 80
		if hi0 > len(b0) {
			hi0 = len(b0)
		}
		hi1 := i + 80
		if hi1 > len(b1) {
			hi1 = len(b1)
		}
		t.Fatalf("F20 DEBUG: first divergence at byte %d of %d/%d; A[...%s...] B[...%s...]", i, len(b0), len(b1), b0[lo:hi0], b1[lo:hi1])
	}
	if hashes[0] != hashes[1] {
		t.Fatalf("F20 RED: flag-off turns diverged byte-wise (%s vs %s) — a tree feature mutates the flag-off render; guardrails violated", hashes[0], hashes[1])
	}

	// No new-feature bytes may leak into the flag-off posture.
	for _, body := range executorRequests(s.Fake) {
		raw := mustJSON(body)
		for _, marker := range []string{"<<<masked:", "drop_message", "reposition", "obsdrop", "omitted; workspace remains available"} {
			if strings.Contains(raw, marker) {
				t.Fatalf("F20 RED: flag-off request carries new-feature marker %q — the feature is not byte-identical when unconfigured", marker)
			}
		}
	}
}

// TestMemoryBudgetRespected (F20b, GREEN tripwire): the memory-context
// budget constant is 2000 tokens and the enforcement helper exists and
// drops whole lowest-ranked items to fit. Keep GREEN; branch 07 runs this
// as its recorded tripwire.
func TestMemoryBudgetRespected(t *testing.T) {
	if agentMaxMemoryContextTokens() != 2000 {
		t.Fatalf("F20b RED: MaxMemoryContextTokens = %d, want 2000 (the frozen memory-budget guardrail drifted)", agentMaxMemoryContextTokens())
	}

	// Enforcement path: over-budget item lists lose whole items, never
	// halves, and the truncation marker renders.
	items := []string{
		strings.Repeat("ranked memory item one. ", 100), // ~2400 tokens alone
		strings.Repeat("ranked memory item two. ", 100),
		strings.Repeat("ranked memory item three. ", 100),
	}
	got := agentEnforceMemoryBudget(items, 2000)
	joined := ""
	for _, g := range got {
		joined += g + "\n"
	}
	if estimateTokens(joined) > 2000+len(strings.Repeat("x", 0))+estimateTokens(memoryBudgetTruncatedMarker()) {
		t.Fatalf("F20b: enforced list estimated at %d tokens, exceeds the 2000 budget beyond the marker allowance", estimateTokens(joined))
	}
	// Count CONTENT entries (the marker element is not an item): the
	// bughunt-M6 contract keeps the top item whole when it alone exceeds
	// the budget, then drops the rest WHOLE and appends the marker.
	contentKept := 0
	for _, g := range got {
		if !strings.Contains(g, "memory truncated due to token budget") {
			contentKept++
		}
	}
	if contentKept >= len(items) {
		t.Fatalf("F20b RED: EnforceMemoryItemBudget kept all %d items over a 2000-token budget — the enforcement path regressed", len(items))
	}
	if !strings.Contains(joined, "memory truncated due to token budget") {
		t.Fatalf("F20b: dropped items must render the truncation marker for observability; got %q", joined)
	}
}
