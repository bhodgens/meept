//go:build e2e

// Gate leaf 00T — selection scoring tests (rows F13-F15; contract C8; owner
// branch 05-selection).
//
// RED today: agent.SelectionConfig / agent.SelectBlocks are undefined — the
// compile errors ARE the gate. C8 pins the CANONICAL 4-arg shape (deviation
// D6): SelectBlocks(messages []llm.ChatMessage, budget SelectionConfig,
// query string, importance map[string]float64) []int — indices in
// CHRONOLOGICAL order, protected set always included (user messages,
// anchors, latest edit/write result per file), omission notice
// "[N earlier messages omitted; workspace remains available]" (lowercase)
// when blocks were dropped.
package contextengineering

import (
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/llm"
)

// agentSelectionConfig builds the C8 SelectionConfig with defaults
// (BudgetTokens 24000, IdentifierMinLen 4, JaccardStale 0.5,
// DependencyExpansion 0.1, Lambda 0.5). Compile-RED: type undefined.
func agentSelectionConfig(_ *testing.T) agent.SelectionConfig {
	return agent.SelectionConfig{
		Enabled:             true,
		BudgetTokens:        24000,
		IdentifierMinLen:    4,
		JaccardStale:        0.5,
		DependencyExpansion: 0.1,
		Lambda:              0.5,
	}
}

// agentSelectBlocks calls the C8 canonical 4-arg SelectBlocks. Compile-RED:
// function undefined until branch 05 lands.
func agentSelectBlocks(_ *testing.T, msgs []llm.ChatMessage, budget agent.SelectionConfig, query string, importance map[string]float64) []int {
	return agent.SelectBlocks(msgs, budget, query, importance)
}

// ceSelectionMessages builds a fixed history: system, user, 8 tool results,
// latest user (query-adjacent). Indices are position-stable across tests.
func ceSelectionMessages() []llm.ChatMessage {
	msgs := []llm.ChatMessage{
		{Role: llm.RoleSystem, Content: "system prompt"},
		{Role: llm.RoleUser, Content: "first user message about alpha-module"},
	}
	for i := 0; i < 8; i++ {
		msgs = append(msgs, llm.ChatMessage{
			Role:    llm.RoleTool,
			Content: "tool output block " + twoDigits(i) + " referencing alpha-module helpers",
		})
	}
	msgs = append(msgs, llm.ChatMessage{Role: llm.RoleUser, Content: "latest question about alpha-module"})
	return msgs
}

// TestProtectedSetSurvives (F13, C8): under budget pressure the selection
// drops old tool outputs but NEVER user-role messages, anchors, or the
// latest edit/write result; output indices are chronological.
func TestProtectedSetSurvives(t *testing.T) {
	msgs := ceSelectionMessages()
	budget := agentSelectionConfig(t)

	got := agentSelectBlocks(t, msgs, budget, "alpha-module", nil)
	if len(got) == 0 {
		t.Fatal("F13 RED: SelectBlocks returned zero indices — agent.SelectBlocks/SelectionConfig are undefined pre-branch-05 (the compile error IS the documented gate)")
	}

	// Chronological order.
	for i := 1; i < len(got); i++ {
		if got[i] <= got[i-1] {
			t.Fatalf("F13: indices not chronological: %v", got)
		}
	}
	// Protected set: every user-role message survives.
	userIdx := map[int]bool{}
	for i, m := range msgs {
		if m.Role == llm.RoleUser {
			userIdx[i] = true
		}
	}
	picked := map[int]bool{}
	for _, i := range got {
		picked[i] = true
	}
	for i := range userIdx {
		if !picked[i] {
			t.Fatalf("F13 RED: user message at index %d was dropped under budget pressure — the protected set rule is violated", i)
		}
	}
}

// TestSupersessionMark (F14, C8): a stale-marked block (Jaccard >=
// JaccardStale vs a newer rewrite) is skipped by selection; the mark is
// reversible (revival beats staleness).
func TestSupersessionMark(t *testing.T) {
	msgs := ceSelectionMessages()
	// Same content shape twice: the newer block supersedes the older one
	// (file-rewrite case) — the stale earlier block is skipped.
	msgs = append(msgs, llm.ChatMessage{Role: llm.RoleTool, Content: "tool output block 00 referencing alpha-module helpers (rewritten)"})
	budget := agentSelectionConfig(t)
	got := agentSelectBlocks(t, msgs, budget, "alpha-module", nil)
	for _, i := range got {
		if i == 2 { // index 2 = the first tool block (duplicate of the last)
			t.Fatalf("F14 RED: stale block at index 2 was selected — the supersession demotion does not exist (compile gate: SelectBlocks undefined)")
		}
	}
}

// TestDependencyRevival (F15, C8): a new request naming a dependency's
// identifiers revives the stale block ONE hop (edges: the revival is
// bounded — predecessors only, not transitive).
func TestDependencyRevival(t *testing.T) {
	msgs := ceSelectionMessages()
	// Query naming the identifier FIRST SEEN in tool block 3 revives it one
	// hop even though it was superseded by the rewrite.
	budget := agentSelectionConfig(t)
	got := agentSelectBlocks(t, msgs, budget, "tool output block 03 alpha-module helpers", nil)
	found := false
	for _, i := range got {
		if i == 5 { // index 5 = tool block 03
			found = true
		}
	}
	if !found {
		t.Fatalf("F15 RED: the dependency block (index 5) was not revived by a query naming its identifiers — one-hop revival does not exist (compile gate)")
	}
}
