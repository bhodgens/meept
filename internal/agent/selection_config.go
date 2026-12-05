package agent

import (
	"github.com/bhodgens/meept/internal/agent/blockscore"
	"github.com/bhodgens/meept/internal/config"
)

// SelectionConfig is the C8 selection configuration (plan
// 20261202-context-engineering, contract C8; owner leaf
// 05-selection/01-protected-set-idf.md). Field names and defaults are
// contractual (master C8 verbatim; e2e gate builds it with field names).
type SelectionConfig struct {
	Enabled             bool
	BudgetTokens        int     // default 24000
	IdentifierMinLen    int     // default 4
	JaccardStale        float64 // default 0.5
	DependencyExpansion float64 // delta, default 0.1
	Lambda              float64 // lexical channel weight, default 0.5

	// StalePenalty is kappa: the standardized-unit score penalty a
	// stale-marked block takes (leaf 02; default 2.0). Carried on the
	// same struct so SelectBlocks keeps the 4-arg canonical shape.
	StalePenalty float64

	// stalePenaltySet distinguishes "unset, use the default" from an
	// explicit 0 (config wiring sets it true; pure-function callers may
	// leave it false).
	stalePenaltySet bool

	// staleMarks is the freeze-time stale set (leaf 02). Carried
	// privately so the C8 signature stays 4-arg; the loop wires it via
	// SelectionConfigFromConversation before the call.
	staleMarks map[int]struct{}

	// edges is the dependency-edge table (leaf 03), in WINDOWED index
	// space. Carried privately (same pattern as staleMarks) via
	// WithSelectionEdges; nil/empty = no expansion pass.
	edges []blockscore.Edge
}

// SelectionDefaultStalePenaltyCfg mirrors SelectionDefaultStalePenalty for
// config-layer defaults documentation.
const SelectionDefaultStalePenaltyCfg = SelectionDefaultStalePenalty

// Normalized returns the config with zero-value numeric fields resolved
// to the C8 defaults (mirrors PromptMaskingAgentConfig.Normalized).
func (c SelectionConfig) Normalized() SelectionConfig {
	out := c
	if out.BudgetTokens <= 0 {
		out.BudgetTokens = SelectionBudgetTokensDefault
	}
	if out.IdentifierMinLen <= 0 {
		out.IdentifierMinLen = blockscore.IdentifierMinLen
	}
	if out.JaccardStale <= 0 {
		out.JaccardStale = blockscore.JaccardStaleDefault
	}
	if out.DependencyExpansion <= 0 {
		out.DependencyExpansion = SelectionDependencyExpansionDefault
	}
	if out.Lambda <= 0 {
		out.Lambda = SelectionLambdaDefault
	}
	if !out.stalePenaltySet && out.StalePenalty == 0 {
		out.StalePenalty = SelectionDefaultStalePenalty
		out.stalePenaltySet = true
	}
	return out
}

// SelectionAgentConfig is the loop-side mirror of config.SelectionConfig
// (contract C8) plus the loop-runtime seams the pure function needs:
// stale marks (leaf 02) and the anchor-protection pass. Wired from
// config.Agent.Selection via SetSelectionConfig / WithSelectionConfig.
type SelectionAgentConfig struct {
	Enabled             bool
	BudgetTokens        int
	IdentifierMinLen    int
	JaccardStale        float64
	DependencyExpansion float64
	Lambda              float64
	StalePenalty        float64
}

// C8 defaults (master contract verbatim).
const (
	SelectionBudgetTokensDefault        = 24000
	SelectionIdentifierMinLenDefault    = 4
	SelectionJaccardStaleDefault        = 0.5
	SelectionDependencyExpansionDefault = 0.1
	SelectionLambdaDefault              = 0.5
)

// SelectionConfigFromAgentConfig builds the SelectBlocks-facing
// SelectionConfig from the loop config + the conversation's stale marks,
// with defaults normalized. Anchor protection rides the importance map
// (the loop adds anchor indices at the sentinel value before calling).
func SelectionConfigFromAgentConfig(cfg SelectionAgentConfig, stale map[int]struct{}) SelectionConfig {
	out := SelectionConfig{
		Enabled:             cfg.Enabled,
		BudgetTokens:        cfg.BudgetTokens,
		IdentifierMinLen:    cfg.IdentifierMinLen,
		JaccardStale:        cfg.JaccardStale,
		DependencyExpansion: cfg.DependencyExpansion,
		Lambda:              cfg.Lambda,
		StalePenalty:        cfg.StalePenalty,
		stalePenaltySet:     true,
		staleMarks:          stale,
	}
	if out.BudgetTokens <= 0 {
		out.BudgetTokens = SelectionBudgetTokensDefault
	}
	if out.IdentifierMinLen <= 0 {
		out.IdentifierMinLen = SelectionIdentifierMinLenDefault
	}
	if out.JaccardStale <= 0 {
		out.JaccardStale = SelectionJaccardStaleDefault
	}
	if out.DependencyExpansion <= 0 {
		out.DependencyExpansion = SelectionDependencyExpansionDefault
	}
	if out.Lambda <= 0 {
		out.Lambda = SelectionLambdaDefault
	}
	if out.StalePenalty <= 0 {
		out.StalePenalty = SelectionDefaultStalePenalty
	}
	return out
}

// SetSelectionConfig wires the [agent.selection] settings into the loop
// config (contract C8, leaf 01). Mirrors SetAppendOnlyPromptConfig: plain
// config copy, read per turn; daemon calls it at construction (via the
// WithSelectionConfig option) AND on config reload.
func (l *AgentLoop) SetSelectionConfig(cfg config.SelectionConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.config.Selection = SelectionAgentConfig{
		Enabled:             cfg.Enabled,
		BudgetTokens:        cfg.BudgetTokens,
		IdentifierMinLen:    cfg.IdentifierMinLen,
		JaccardStale:        cfg.JaccardStale,
		DependencyExpansion: cfg.DependencyExpansion,
		Lambda:              cfg.Lambda,
		StalePenalty:        cfg.StalePenalty,
	}
}

// WithSelectionConfig wires the [agent.selection] config block into the
// loop's AgentConfig at construction (contract C8, leaf 01). Per-session
// clones inherit through WithAgentConfig in ConfigSnapshot.
func WithSelectionConfig(cfg config.SelectionConfig) LoopOption {
	return func(l *AgentLoop) {
		l.config.Selection = SelectionAgentConfig{
			Enabled:             cfg.Enabled,
			BudgetTokens:        cfg.BudgetTokens,
			IdentifierMinLen:    cfg.IdentifierMinLen,
			JaccardStale:        cfg.JaccardStale,
			DependencyExpansion: cfg.DependencyExpansion,
			Lambda:              cfg.Lambda,
			StalePenalty:        cfg.StalePenalty,
		}
	}
}
