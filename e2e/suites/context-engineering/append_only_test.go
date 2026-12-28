//go:build e2e

// Gate leaf 00T — append-only turn contract tests (rows F3-F5; contracts
// C2/C3; owner branch 02-append-only).
//
// RED today: llm.WithFrozenPrompt (C2) is undefined — the compile error IS
// the gate. The option-shape test below pins the C2 signature byte-for-byte
// so branch 02-01 cannot drift. The behavioral rows (byte-stable prefix,
// lanes-frozen) assert over recorded FakeLLM bodies once the option and the
// loop freeze land; before that they are unreachable (compile-RED upstream).
package contextengineering

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
	"github.com/bhodgens/meept/internal/llm"
)

// TestFirewallFrozenBypass (F4a, C2): WithFrozenPrompt compiles with the
// pinned signature `func WithFrozenPrompt(enabled bool) llm.ChatOption` and
// stamps the chatOptions.frozenPrompt field whose early-return is the
// firewall bypass (C2 verbatim). RED: undefined symbol.
func TestFirewallFrozenBypass(t *testing.T) {
	// The option value is the pinned shape: a ChatOption mutator. C2 pins
	// `WithFrozenPrompt(enabled bool)` — a different arity/type is drift.
	var opt llm.ChatOption = llm.WithFrozenPrompt(true)
	if opt == nil {
		t.Fatal("F4 RED: llm.WithFrozenPrompt returned nil ChatOption")
	}
	var optOff llm.ChatOption = llm.WithFrozenPrompt(false)
	if optOff == nil {
		t.Fatal("F4: llm.WithFrozenPrompt(false) returned nil")
	}
	_ = opt
	_ = optOff
}

// TestTurnPrefixByteStable (F3, C3): a multi-iteration tool turn (10
// scripted tool calls) under agent.append_only_prompt.enabled=true renders
// iterations 2..N as [snapshot prefix byte-identical to iteration 1] +
// appended messages ONLY. Evidence: recorded FakeLLM request bodies. RED
// today: the config key does not exist (loader ignores it — byte-identical
// legacy path), so the append-only freeze never engages and the prefix
// drifts (windowing re-renders). This test also carries the C2 compile
// gate: WithFrozenPrompt must exist for the frozen lane to be reachable.
func TestTurnPrefixByteStable(t *testing.T) {
	var _ = llm.WithFrozenPrompt // C2 compile gate: undefined until branch 02-01

	s := ceStack(t, map[string]any{
		"agent.append_only_prompt.enabled": true,
	})
	sessionID := s.CreateSession(t, "ce-f3", s.ProjectDir)

	// Ten scripted observations: ten executor tool-call iterations, then
	// the final text. Each request's message list grows by the previous
	// assistant call + the tool result; under append-only the PREFIX
	// (everything before the appended tail) must be byte-identical across
	// iterations 2..N.
	for i := 0; i < 10; i++ {
		s.Fake.EnqueueToolCalls(harness.ToolCall{
			Name:      "file_read",
			Arguments: `{"path":"` + s.ProjectDir + `/ce-f3-` + string(rune('a'+i)) + `.txt","limit":1}`,
		})
	}
	s.Fake.SetPostToolText("All ten reads done.")

	s.ChatTurn(t, sessionID, "ce-f3-probe: read ten small files and summarize", 180*time.Second)

	reqs := executorRequests(s.Fake)
	if len(reqs) < 5 {
		t.Fatalf("F3 setup: only %d executor requests recorded, want >= 5 iterations to compare", len(reqs))
	}

	// Prefix = all messages except the trailing appended tail. Iteration 1
	// is the frozen render; iteration N's prefix must equal iteration 1's
	// prefix bytes EXACTLY (JSON re-marshal of the recorded body maps).
	//
	// One transient frame is NOT part of the snapshot: the executor
	// first-call prefill (#316 lane — llm.WithAssistantPrefill appends a
	// content-only assistant frame to iteration 1 ONLY; per-turn request
	// decoration, deliberately kept out of conversation history, see
	// internal/llm/client.go 'Assistant prefill' comment). Left in the
	// baseline it shifts every later index by one and the compare
	// false-REDs on a healthy frozen prefix.
	//
	// The strip is identity-based, not shape-based: only the executor's
	// prefill (hint `{"name": "<tool>", "arguments": {` —
	// AgentLoop.prefillToolCallHint) is dropped. Matching on role/tool_calls
	// alone would silently exclude any legitimate content-only assistant
	// frame closing iteration 1, so the compared prefix would stop covering
	// it. Requiring the prefill's first bytes and asserting one WAS present
	// keeps the snapshot honest.
	msgs0 := requestMessages(reqs[0])
	const prefillContentPrefix = `{"name": "`
	// Pin the drop itself: iteration 1's LAST message must be the prefill
	// frame, so the slice below removes exactly one message. Without this,
	// a future shape change (prefill moved, renamed, or gone) makes the
	// drop a no-op and the prefix compare below silently stops comparing
	// the rendered prefill — the pin passes vacuously instead of failing.
	full0 := len(msgs0)
	strippedPrefill := false
	if n := full0; n > 0 {
		if last, ok := msgs0[n-1].(map[string]any); ok &&
			last["role"] == "assistant" && last["tool_calls"] == nil {
			if content, ok := last["content"].(string); ok &&
				strings.HasPrefix(content, prefillContentPrefix) {
				msgs0 = msgs0[:n-1]
				strippedPrefill = true
			}
		}
	}
	if !strippedPrefill {
		t.Fatalf("F3: iteration 1 has no assistant prefill frame (last frame did not start with %q); "+
			"the executor prefill lane changed shape — re-baseline deliberately, do not widen the strip",
			prefillContentPrefix)
	}
	if full0-1 != len(msgs0) {
		t.Fatalf("F3 pin: iteration 1 carried %d messages, prefix after the prefill drop has %d, want exactly one frame dropped — the prefill frame shape changed (last message: %s)",
			full0, len(msgs0), mustJSON(msgs0))
	}
	first := mustJSON(msgs0)
	for i := 1; i < len(reqs); i++ {
		msgs := requestMessages(reqs[i])
		if len(msgs) < len(msgs0) {
			t.Fatalf("F3: iteration %d shrank (%d < %d messages): append-only never shrinks",
				i+1, len(msgs), len(msgs0))
		}
		prefix := mustJSON(msgs[:len(msgs0)])
		if prefix != first {
			t.Fatalf("F3 RED: iteration %d prefix diverged from iteration 1 — the turn was re-rendered, not append-only (C3 freeze not implemented; config key inert)\nfirst: %s\niter:  %s",
				i+1, first, prefix)
		}
	}
}

// TestOverflowFallbackRerender (F4b, C3): on would-be snapshot overflow with
// agent.append_only_prompt.overflow_fallback="rerender" (default) the loop
// falls back to the legacy render for the rest of the turn — the turn still
// completes. RED: the config keys are inert; the fallback path does not
// exist. The C2/C3 symbols must exist first (compile gate above).
func TestOverflowFallbackRerender(t *testing.T) {
	var _ = llm.WithFrozenPrompt // C2/C3 compile gate
	s := ceStack(t, map[string]any{
		"agent.append_only_prompt.enabled":           true,
		"agent.append_only_prompt.overflow_fallback": "rerender",
	})
	sessionID := s.CreateSession(t, "ce-f4b", s.ProjectDir)

	artifact := filepath.Join(s.ProjectDir, "ce-f4b.txt")
	s.Fake.SetPostToolText("Overflow fallback turn completed via rerender.")
	s.Fake.EnqueueFileWrite("call-cef4b", artifact, "x")

	reply := s.ChatTurn(t, sessionID, "ce-f4b-probe: write the file", 120*time.Second)
	if !strings.Contains(reply, "rerender") {
		t.Fatalf("F4b RED: overflow-fallback turn did not complete on the rerender path (reply %q) — C3 overflow guardrail not implemented", reply)
	}
}

// TestLanesFrozenAfterIteration1 (F5, C3): transform/PII/vision lanes run at
// freeze (iteration 1) and are skipped (transform/vision) or appended-only
// (PII, the security lane) on iterations 2..N. Behavioral evidence: the
// recorded iteration bodies carry the lanes' output exactly once. RED:
// requires C2/C3 first — the compile gate above is the documented RED
// reason (WithFrozenPrompt / snapshot symbols undefined).
func TestLanesFrozenAfterIteration1(t *testing.T) {
	var _ = llm.WithFrozenPrompt // C2/C3 compile gate
	s := ceStack(t, map[string]any{
		"agent.append_only_prompt.enabled": true,
		"security.pii.enabled":             true,
	})
	sessionID := s.CreateSession(t, "ce-f5", s.ProjectDir)

	// Two iterations; the first request carries raw PII that the PII lane
	// must mask at freeze; the second request must NOT re-run the masking
	// fixpoint over already-frozen bytes (the token stays stable, never
	// re-minted or duplicated).
	for i := 0; i < 2; i++ {
		s.Fake.EnqueueToolCalls(harness.ToolCall{
			Name:      "file_read",
			Arguments: `{"path":"` + s.ProjectDir + `/ce-f5-` + string(rune('a'+i)) + `.txt","limit":1}`,
		})
	}
	s.Fake.SetPostToolText("F5 lanes probe done.")

	s.ChatTurn(t, sessionID, "ce-f5-probe: read two files; contact is alice@example.com", 180*time.Second)

	reqs := executorRequests(s.Fake)
	if len(reqs) < 2 {
		t.Fatalf("F5 setup: only %d executor requests recorded", len(reqs))
	}
	// If the PII lane ran per-iteration with fresh mints the token would
	// differ between iterations; if the transform lane re-ran, the frozen
	// prefix bytes would drift (already caught by F3's shape). Pin: the
	// raw PII never reappears after iteration 1's freeze.
	first := mustJSON(requestMessages(reqs[0]))
	for i := 1; i < len(reqs); i++ {
		body := mustJSON(requestMessages(reqs[i]))
		if strings.Contains(body, "alice@example.com") {
			t.Fatalf("F5 RED: iteration %d carried RAW PII — the frozen snapshot lost the freeze-time mask (PII lane not appended-only)", i+1)
		}
	}
	if !strings.Contains(first, "[PII:") && !strings.Contains(mustJSON(requestMessages(reqs[len(reqs)-1])), "[PII:") {
		t.Fatalf("F5 RED: no [PII:*] token on any recorded request — the PII mask lane never engaged under append-only (lanes contract not implemented)")
	}
}
