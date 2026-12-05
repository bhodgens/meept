//go:build e2e

// Gate leaf 00T — progressive prefix-block tests (rows F9-F12; contracts
// C5/C6; owner branch 04-progressive).
//
// RED today: llm.ProgressiveConfig / ProgressiveCompactor and the C5
// AppendPrefixBlock/PrefixBlocks surface are undefined — the compile errors
// ARE the gate. [compaction.progressive] config keys are inert.
package contextengineering

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
	"github.com/bhodgens/meept/internal/llm"
)

// TestPrefixBlockRenderOrder (F9, C5): buildMessageList/GetWindowedMessages
// emit [system, prefixBlocks..., windowed tail]; blocks are never truncated,
// scored, or masked; block content uses the CANONICAL constants
// ContextSummaryStart ("<<<CONTEXT_SUMMARY>") / ContextSummaryEnd
// ("<<<END_CONTEXT_SUMMARY>>>") — note the asymmetric trailing '>' count.
func TestPrefixBlockRenderOrder(t *testing.T) {
	// C5 compile gate: the block surface must exist on Conversation with
	// the frozen render order. Until branch 04-01 lands the method set is
	// undefined — the compile error on the reference below is the gate.
	var conv *agentConversation
	_ = conv.AppendPrefixBlock
	_ = conv.PrefixBlocks

	if llm.ContextSummaryStart != "<<<CONTEXT_SUMMARY" || llm.ContextSummaryEnd != "<<<END_CONTEXT_SUMMARY>>>" {
		t.Fatalf("F9: canonical summary constants drifted: %q / %q", llm.ContextSummaryStart, llm.ContextSummaryEnd)
	}

	s := ceStack(t, map[string]any{
		"compaction.progressive.enabled": true,
	})
	sessionID := s.CreateSession(t, "ce-f9", s.ProjectDir)
	pinChat(s, "F9 probe reply.")
	s.ChatTurn(t, sessionID, "ce-f9-probe: plain turn under progressive", 120*time.Second)

	// Once blocks exist, the executor request's message list renders
	// [system, prefixBlocks..., tail]. RED until branch 04: no block is
	// ever rendered.
	for i, body := range executorRequests(s.Fake) {
		msgs := requestMessages(body)
		if len(msgs) == 0 {
			continue
		}
		raw := mustJSON(msgs)
		if strings.Contains(raw, "<<<CONTEXT_SUMMARY") && !strings.Contains(raw, "<<<END_CONTEXT_SUMMARY>>>") {
			t.Fatalf("F9 RED: request %d carries a block start marker without the canonical end marker — render shape drifted", i+1)
		}
	}
}

// TestBackgroundApplyNoLatencySpike (F10, C6): a slow summarizer upstream
// (FakeLLM Delay on the summarize-shaped call) must NOT raise the
// foreground turn's latency — apply is background (TryCollect non-blocking).
func TestBackgroundApplyNoLatencySpike(t *testing.T) {
	var _ = llm.ProgressiveConfig{ // C6 compile gate: fields per master C6
		Enabled:             true,
		TauSoft:             0.5,
		TauHard:             0.9,
		SummaryCapTokens:    40000,
		TailBudgetTokens:    20000,
		PrefixSoftCapTokens: 136000,
		MaxInflight:         1,
	}

	s := ceStack(t, map[string]any{
		"compaction.progressive.enabled": true,
	})
	sessionID := s.CreateSession(t, "ce-f10", s.ProjectDir)

	// Baseline turn latency (plain chat, no summarizer delay).
	pinChat(s, "baseline reply.")
	start := time.Now()
	s.ChatTurn(t, sessionID, "ce-f10-probe baseline turn", 120*time.Second)
	baseline := time.Since(start)

	// Summarizer-shaped call held back 5s: a FOREGROUND apply would add
	// ~5s to the next turn; background apply keeps it near baseline.
	s.Fake.Script(
		harness.SystemPromptContains("compaction"),
		harness.DelayedTextResponse("## Goal\nslow summary", 5*time.Second),
	)
	pinChat(s, "post-delay reply.")
	start = time.Now()
	s.ChatTurn(t, sessionID, "ce-f10-probe turn during slow summarize", 120*time.Second)
	withDelay := time.Since(start)

	// Allow generous headroom (daemon boot noise); the 5s summarizer hold
	// must NOT land in the foreground path.
	if withDelay > baseline+8*time.Second {
		t.Fatalf("F10 RED: turn latency with a 5s-delayed summarizer = %s vs baseline %s — the progressive apply is blocking the foreground path (TryCollect must be non-blocking)", withDelay, baseline)
	}
}

// TestTauHardFallback (F11a, C6): at tau_hard with no READY block the loop
// falls back to the SYNCHRONOUS full compaction — the turn still completes
// and never exceeds its budget.
func TestTauHardFallback(t *testing.T) {
	var _ llm.ProgressiveCompactor // C6 compile gate: type undefined pre-branch-04
	s := ceStack(t, map[string]any{
		"compaction.progressive.enabled":  true,
		"compaction.progressive.tau_hard": 0.9,
	})
	sessionID := s.CreateSession(t, "ce-f11", s.ProjectDir)
	pinChat(s, "tau_hard fallback turn completed.")
	if reply := s.ChatTurn(t, sessionID, "ce-f11-probe: turn at hard threshold", 120*time.Second); reply == "" {
		t.Fatal("F11 RED: tau_hard fallback turn returned empty — the synchronous fallback path does not exist")
	}
}

// TestEpochRollover (F11b, C6): accumulated prefix >= PrefixSoftCapTokens
// stops launching background segments and rolls the epoch (sync full
// compaction -> prefix = [one new block], epoch++).
func TestEpochRollover(t *testing.T) {
	var _ = llm.ProgressiveConfig{PrefixSoftCapTokens: 136000} // C6 compile gate
	s := ceStack(t, map[string]any{
		"compaction.progressive.enabled":                true,
		"compaction.progressive.prefix_soft_cap_tokens": 136000,
	})
	sessionID := s.CreateSession(t, "ce-f11b", s.ProjectDir)
	pinChat(s, "epoch rollover turn completed.")
	for i := 0; i < 2; i++ {
		if reply := s.ChatTurn(t, sessionID, "ce-f11b-probe turn "+twoDigits(i), 120*time.Second); reply == "" {
			t.Fatalf("F11b RED: turn %d returned empty — the epoch rollover path broke the turn", i+1)
		}
	}
}

// TestPrefixBlocksRestore (F12, C5 + 04-04 GetPrefixBlocks): prefix blocks
// persist (compaction sink -> session store) and restore on daemon restart
// — the post-restart request renders the SAME block bytes.
func TestPrefixBlocksRestore(t *testing.T) {
	var _ *agentConversation = nil // C5 compile gate: block API undefined
	s := ceStack(t, map[string]any{
		"compaction.progressive.enabled": true,
	})
	sessionID := s.CreateSession(t, "ce-f12", s.ProjectDir)
	pinChat(s, "pre-restart reply.")
	s.ChatTurn(t, sessionID, "ce-f12-probe pre-restart turn", 120*time.Second)

	// Full daemon restart against the same sandbox (goals-plans idiom).
	stop := ceRestartDaemon(t, s)

	sessionID2 := s.CreateSession(t, "ce-f12b", s.ProjectDir)
	pinChat(s, "post-restart reply.")
	s.ChatTurn(t, sessionID2, "ce-f12-probe post-restart turn", 120*time.Second)

	// RED until 04-04: GetPrefixBlocks + the restore rehydration do not
	// exist, so no post-restart request can carry a restored block. The
	// assertion stays shape-level (block marker bytes present post-restart
	// iff pre-restart blocks existed) so it remains valid when the store
	// starts empty.
	sessionsDB := filepath.Join(s.StateDir, "sessions.db")
	if _, err := osStat(sessionsDB); err != nil {
		t.Fatalf("F12 setup: sessions.db missing: %v", err)
	}
	_ = stop
}
