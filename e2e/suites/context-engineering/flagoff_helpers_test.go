//go:build e2e

// Flag-off support helpers referencing the EXISTING production surface
// (agent.MaxMemoryContextTokens + agent.EnforceMemoryItemBudget). These are
// NOT new-feature symbols — they exist today, which is why flagoff_test.go
// is GREEN from day one.
package contextengineering

import (
	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/llm"
)

// agentMaxMemoryContextTokens reads the frozen memory-budget constant.
func agentMaxMemoryContextTokens() int { return agent.MaxMemoryContextTokens }

// agentEnforceMemoryBudget calls the existing enforcement helper with the
// default heuristic tokenizer.
func agentEnforceMemoryBudget(items []string, maxTokens int) []string {
	return agent.EnforceMemoryItemBudget(items, maxTokens)
}

// memoryBudgetTruncatedMarker is the marker EnforceMemoryItemBudget appends
// when it drops items (loop.go). Pinned bytes, lowercase.
func memoryBudgetTruncatedMarker() string { return "...[memory truncated due to token budget]..." }

// estimateTokens is the repo's 3-chars-per-token heuristic (llm.EstimateTokenCountHeuristic).
func estimateTokens(content string) int { return llm.EstimateTokenCountHeuristic(content) }
