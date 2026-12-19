package agent

import (
	"strings"

	"github.com/bhodgens/meept/internal/agents"
)

// VerificationConfig configures post-completion verification for an agent.
//
//nolint:revive // stutter with package name is intentional for API clarity
type VerificationConfig struct {
	// Enabled controls whether verification runs after this agent completes.
	Enabled bool `json:"enabled" yaml:"enabled"`
	// Model overrides the model used for verification. Empty = use agent's model.
	Model string `json:"model" yaml:"model"`
	// AutoTrigger controls whether verification triggers automatically on completion.
	AutoTrigger bool `json:"auto_trigger" yaml:"auto_trigger"`
	// MaxFixLoops is the maximum number of fix-reverify cycles.
	MaxFixLoops int `json:"max_fix_loops" yaml:"max_fix_loops"`
}

// DefaultVerificationConfig returns sensible verification defaults.
func DefaultVerificationConfig() VerificationConfig {
	return VerificationConfig{
		Enabled:     true,
		Model:       "",
		AutoTrigger: true,
		MaxFixLoops: 3,
	}
}

// EffectiveModel returns the verification model to use: the explicit override
// if set, otherwise the agent's own model. Delegates through the tier-aware
// form with an empty supervisor tier so existing callers keep the old
// two-step resolution verbatim (mission-control-foundation leaf 07: the
// supervisor-tier fallback is strictly opt-in — only callers that KNOW a
// supervisor/judge tier is configured reach it, via
// EffectiveModelWithTier).
func (v VerificationConfig) EffectiveModel(agentModel string) string {
	return v.EffectiveModelWithTier(agentModel, "")
}

// EffectiveModelWithTier returns the verification model with the leaf-07
// resolution order:
//
//	v.Model (explicit override) -> supervisorModel tier -> agentModel.
//
// supervisorModel is the caller-resolved supervisor/judge tier alias —
// AgentSpec.SupervisorModel (spec.go) when configured. An empty supervisor
// collapses to the plain EffectiveModel behavior, so agents without a
// supervisor tier keep verifying on their own model (opt-in fallback, per
// the leaf review checklist).
func (v VerificationConfig) EffectiveModelWithTier(agentModel, supervisorModel string) string {
	if v.Model != "" {
		return v.Model
	}
	return EffectiveModelWithTier(agentModel, supervisorModel)
}

// EffectiveModelWithTier is the package-level tier resolver: with no
// explicit VerificationConfig override in play, resolution is
// supervisorModel (the supervisor/judge tier alias, when configured) ->
// agentModel. Empty supervisorModel = agentModel (opt-in fallback). This
// is the frozen leaf-07 helper shape; the method form above layers the
// v.Model override in front of it.
func EffectiveModelWithTier(agentModel, supervisorModel string) string {
	if strings.TrimSpace(supervisorModel) != "" {
		return supervisorModel
	}
	return agentModel
}

// verificationFromMetadata converts AGENT.md frontmatter verification metadata
// to a runtime VerificationConfig, applying defaults for absent fields.
func verificationFromMetadata(meta *agents.VerificationMetadata) VerificationConfig {
	if meta == nil {
		return DefaultVerificationConfig()
	}
	vc := DefaultVerificationConfig()
	if meta.Enabled != nil {
		vc.Enabled = *meta.Enabled
	}
	if meta.Model != "" {
		vc.Model = meta.Model
	}
	if meta.AutoTrigger != nil {
		vc.AutoTrigger = *meta.AutoTrigger
	}
	if meta.MaxFixLoops != 0 {
		vc.MaxFixLoops = meta.MaxFixLoops
	}
	return vc
}
