package agent

// Issue #492: LastTurnUsage accessor pins — the per-field breakdown of the
// turn's provider responses accumulates across every response in the turn
// (like LastTurnTokens for TotalTokens) and resets at turn start.

import (
	"testing"

	"github.com/bhodgens/meept/internal/llm"
)

func TestLastTurnUsage_AccumulatesPerFieldBreakdown(t *testing.T) {
	loop := NewAgentLoop("sess-last-turn-usage", "/tmp")

	// No usage seen: the accessor returns the zero value.
	if got := loop.LastTurnUsage(); got != (llm.TokenUsage{}) {
		t.Fatalf("LastTurnUsage() before any report = %+v, want zero", got)
	}

	loop.recordTurnProviderUsage(llm.TokenUsage{
		PromptTokens:        10,
		CompletionTokens:    4,
		TotalTokens:         14,
		CachedTokens:        3,
		ReasoningTokens:     2,
		CacheCreationTokens: 1,
	})
	loop.recordTurnProviderUsage(llm.TokenUsage{
		PromptTokens:     20,
		CompletionTokens: 6,
		TotalTokens:      26,
		CachedTokens:     5,
		ReasoningTokens:  1,
	})

	want := llm.TokenUsage{
		PromptTokens:        30,
		CompletionTokens:    10,
		TotalTokens:         40,
		CachedTokens:        8,
		ReasoningTokens:     3,
		CacheCreationTokens: 1,
	}
	if got := loop.LastTurnUsage(); got != want {
		t.Errorf("LastTurnUsage() = %+v, want %+v (sum of both responses)", got, want)
	}
	if got := loop.LastTurnTokens(); got != 40 {
		t.Errorf("LastTurnTokens() = %d, want 40 (unchanged total accumulation)", got)
	}

	// A zero usage report is absent and leaves the accumulated breakdown
	// intact.
	loop.recordTurnProviderUsage(llm.TokenUsage{})
	if got := loop.LastTurnUsage(); got != want {
		t.Errorf("LastTurnUsage() after empty report = %+v, want %+v (unchanged)", got, want)
	}

	// Turn reset clears the breakdown alongside LastTurnTokens.
	loop.resetLastTurnTokens()
	if got := loop.LastTurnUsage(); got != (llm.TokenUsage{}) {
		t.Errorf("LastTurnUsage() after reset = %+v, want zero", got)
	}
}
