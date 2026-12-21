package agent

import (
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// MemoryRecallMode determines how memory context is retrieved for an agent.
type MemoryRecallMode string

const (
	RecallModeAuto     MemoryRecallMode = "auto"     // Always auto-inject context before LLM calls
	RecallModeOnQuery  MemoryRecallMode = "on-query" // Only fetch when agent calls memory_search tool
	RecallModeHybrid   MemoryRecallMode = "hybrid"   // Auto-inject + tools available
	RecallModeDisabled MemoryRecallMode = "disabled" // No memory injection, tools still available
)

// AgentMemoryConfig holds memory recall configuration for an agent.
type AgentMemoryConfig struct {
	RecallMode MemoryRecallMode `json:"recall_mode"`
	// SnapshotCachingEnabled controls whether memory snapshots are frozen for
	// LLM prefix caching (Hermes pattern). When false, FreezeMemorySnapshot is
	// skipped and the live context is used each turn.
	SnapshotCachingEnabled bool `json:"snapshot_caching_enabled"`
}

// AgentConfig holds configuration for the agent loop.
type AgentConfig struct {
	MaxIterations           int
	Timeout                 time.Duration
	Constitution            string
	Restrictions            string
	Purpose                 string
	Personality             string
	SystemPromptOveride     string
	GlobalRules             string  // Global rules injected into all agent prompts
	MaxConversationTokens   int     // >0 = enforced cap; 0 = unlimited (no implicit default)
	SkillDiscoveryThreshold float64 // Minimum confidence for skill discovery (default 0.5)
	Memory                  AgentMemoryConfig
	// ProactiveCompression enables multi-stage context compression inside the
	// ContextFirewall. When true, the compressor runs before the legacy
	// chunk/summarize/drop pipeline.
	ProactiveCompression bool
	// ModelContextLimit overrides the model's ContextLimit for the compressor.
	// When zero, model.ContextLimit is used.
	ModelContextLimit int
	// Guards configures the loop-safety guards (leaf 07): no-progress
	// ladder, duplicate-search rollback, reasoning watchdog. Zero values
	// normalize to ship-on defaults via GuardConfig.Normalized().
	Guards GuardConfig
	// HierarchicalSummarization enables recursive re-summarization where
	// summaries that exceed SummaryLevelThreshold tokens are themselves
	// summarized at the next level up to MaxSummaryLevel.
	HierarchicalSummarization bool
	// MaxSummaryLevel is the maximum recursion depth for hierarchical
	// summarization (default 3).
	MaxSummaryLevel int
	// SummaryLevelThreshold is the token count at which a summary is
	// re-summarized at the next level (default 500).
	SummaryLevelThreshold int
	// Compaction holds context compaction settings for the agent loop.
	Compaction CompactionAgentConfig
	// AppendOnlyPrompt gates the append-only turn prompt (plan
	// 20261202-context-engineering contract C3): iteration 1 renders once
	// and freezes (freezeTurnPrompt); iterations 2..N append only the new
	// assistant/tool messages and dispatch with llm.WithFrozenPrompt(true).
	// Zero value (Enabled false) keeps every turn on the legacy render path
	// — byte-identical. Wired from config.Agent.AppendOnlyPrompt via
	// SetAppendOnlyPromptConfig (daemon wiring + ConfigSnapshot clones).
	AppendOnlyPrompt AppendOnlyPromptAgentConfig
	// ToolDigest gates digest-at-entry for oversized tool outputs (plan
	// 20261202-context-engineering leaf 03-03). Zero value (Enabled false)
	// keeps the legacy ToolResultMaxTokens truncation path byte-identical.
	// Wired from config.Agent.ToolDigest via SetToolDigestConfig.
	ToolDigest ToolDigestAgentConfig
	// PromptMasking gates break-even observation masking (plan
	// 20261202-context-engineering contract C4, leaf 03-02). Zero value
	// (Enabled false) never calls Decide and keeps the resend view
	// byte-identical. Wired from config.Agent.PromptMasking via
	// SetPromptMaskingConfig.
	PromptMasking PromptMaskingAgentConfig
	// Selection gates scored membership selection (plan
	// 20261202-context-engineering contract C8, leaf 05-01/05-02). Zero
	// value (Enabled false) keeps the windowed path byte-identical.
	// Wired from config.Agent.Selection via SetSelectionConfig /
	// WithSelectionConfig.
	Selection SelectionAgentConfig
	// OverflowStrategy controls what happens when context hits the hard limit.
	// Valid values: "drop", "summarize", "restart". Default: "restart".
	// Threaded into ContextFirewallConfig at firewall construction time.
	OverflowStrategy string
	// StablePrefixDisabled opts out of stable-first system prompt assembly,
	// the [agent] cache_stable_prefix=false equivalent (loop-economics leaf
	// 01). The zero value keeps the feature ENABLED (default true): stable
	// sections are hoisted before volatile ones via AssembleOrdered and
	// LastStablePrefixHash() is updated on every build.
	StablePrefixDisabled bool
	// AgentsContextWholeTree restores the pre-#193 ambient AGENTS.md
	// behavior: a whole-tree LoadAllAgentsMD walk instead of the default
	// root -> workingDir chain scoping. Zero value (false) = chain-scoped.
	// Escape hatch for audits that genuinely need every package's
	// invariant doc in every turn's prompt.
	AgentsContextWholeTree bool
	// SkillContextIndexOnly flips the eager skill-injection default OFF
	// (bughunt H5/A-3, 2026-11-27): the DEFAULT posture loads up to 3
	// matched skills' FULL bodies into the system prompt (bounded by
	// MaxSkillContextTokens) — the pre-#193-increment-2 behavior. The
	// #193 index-only default shipped prompts instructing the model to
	// `file_read` each [load:] path, and every tier path lives OUTSIDE
	// the per-session jail the fence now enforces by default (fence.go
	// refuses out-of-root reads unconditionally) — the default prompt
	// pointed at an action the tool layer denies. Setting this flag
	// restores the index-only posture as an explicit opt-out: surfaced
	// skills ride the prompt as name/description entries with the
	// [load: file_read <SKILL.md path>] pointer. (Do not re-enable as a
	// default without also admitting skill paths through the jail — the
	// two defaults are coupled.)
	SkillContextIndexOnly bool
	// ArtifactContextWholeDoc restores the pre-#193-increment-2 verbatim
	// CLAUDE.md dump: the seam-off path calls BuildFullArtifactContext
	// with no bound. The zero value (false) routes every artifact-context
	// assembly through BuildFullArtifactContextBudgeted instead — the
	// allocator's SystemDynamicDocs share when the context-assembler seam
	// is enabled, else DefaultDocBudgetTokens — so a huge CLAUDE.md can
	// no longer eat the window on the default path.
	ArtifactContextWholeDoc bool
	// OmitEvidenceFormatTemplate slims the Validation & Escalation anchor:
	// the anchor's JSON evidence-format TEMPLATE is dropped (the prose
	// rules stay) for employees with no file/tool that produces evidence.
	// Root cause of defect A (2026-11-10 link recording, transcript b): a
	// tools-LESS voice employee (secretary: tools: []) still received the
	// template in its conversation anchor and echoed it into the SPOKEN
	// reply ("Verified evidence ... tool_call_id ... success=true ...
	// memory_id"), which TTS read to the caller. The voice turn adapter
	// sets this for zero-tool employees (internal/daemon
	// voice_employee.go applyEmployeeDefinition). The zero value keeps the
	// template (text-lane byte-identity).
	OmitEvidenceFormatTemplate bool
}

// CompactionAgentConfig holds per-agent compaction settings.
type CompactionAgentConfig struct {
	Enabled           bool
	ReserveTokens     int
	KeepRecentTokens  int
	MaxResponseTokens int
	SummaryFormat     string
	TrackFileOps      bool
	TimeoutSeconds    int
	TriggerRatio      float64
	// SpillEnabled turns on tool-output spilling in pruneToolOutputs
	// (compaction.spill_enabled; opt-in, default false).
	SpillEnabled bool
	// DecisionEnabled opts the decision-model compaction lane in
	// (compaction.decision_enabled; opt-in, default false — the legacy
	// summarizer stays the default when no decision model is defined).
	DecisionEnabled bool
	// DecisionKeepBar is the score (0-4) an entry must reach to survive
	// decision-model compaction (compaction.decision_keep_bar, default 2).
	DecisionKeepBar int
	// Progressive carries the [compaction.progressive] settings (C6,
	// context-engineering 04-03): the loop-side trigger/apply/epoch lane.
	// Zero value (Enabled false) = the lane is inert, byte-identical.
	Progressive llm.ProgressiveConfig
}

// AppendOnlyPromptAgentConfig is the loop-side mirror of
// config.AppendOnlyPromptConfig (contract C3). Kept as a distinct type so
// the loop does not import the config schema shape directly into its
// AgentConfig surface (mirrors CompactionAgentConfig).
type AppendOnlyPromptAgentConfig struct {
	// Enabled freezes the turn prompt at iteration 1 (loop_snapshot.go).
	Enabled bool
	// OverflowFallback is the would-be-overflow policy: "rerender" (the
	// only supported value) drops the frozen snapshot and re-renders via
	// the legacy path for the rest of the turn (sticky).
	OverflowFallback string
}

// ToolDigestAgentConfig holds the agent-loop copy of [agent.tool_digest]
// (plan 20261202-context-engineering leaf 03-03). Zero value (Enabled false)
// = the legacy ToolResultMaxTokens truncation path, byte-identical.
type ToolDigestAgentConfig struct {
	// Enabled turns on digest-at-entry + spill recall.
	Enabled bool
	// ThresholdTokens is the output size (3 chars/token) above which an
	// output is digested instead of truncated (default 3000).
	ThresholdTokens int
	// VerbatimMaxChars bounds the verbatim rule: outputs at or under this
	// many chars are kept verbatim (default 300).
	VerbatimMaxChars int
}

// Normalized resolves defaults for zero-valued numeric fields so an
// explicitly-enabled but unconfigured block still behaves sanely.
func (c ToolDigestAgentConfig) Normalized() ToolDigestAgentConfig {
	out := c
	if out.ThresholdTokens <= 0 {
		out.ThresholdTokens = 3000
	}
	if out.VerbatimMaxChars <= 0 {
		out.VerbatimMaxChars = 300
	}
	return out
}

// PromptMaskingAgentConfig is the loop-side mirror of the
// [agent.prompt_masking] config block (contract C4, leaf 03-02). It maps
// onto llm.MaskingPolicyConfig at the masking pass (plain struct mapping at
// the loop — the import-cycle rule, like AppendOnlyPromptAgentConfig);
// defaults live in Normalized, not in the policy struct (C4: the zero-value
// policy is inert-by-value).
type PromptMaskingAgentConfig struct {
	// Enabled turns the masking cadence on.
	Enabled bool
	// KeepRecent is K: the newest K tool observations are never masked.
	KeepRecent int
	// CadenceMultiplier defines K' = multiplier*K; the check fires at
	// steps where step mod K' == 0.
	CadenceMultiplier int
	// CachePriceRatio is c (default 0.1); a per-model override > 0 wins.
	CachePriceRatio float64
	// BreakEven gates on the break-even rule (default true).
	BreakEven bool
	// MinSavingsFloorTokens is the minimum B a mask must clear.
	MinSavingsFloorTokens int
	// StaticRemainingCalls is the R fallback estimate (calls, default 4).
	StaticRemainingCalls int
}

// Normalized resolves the C4 defaults for zero-valued numeric fields so an
// explicitly-enabled but unconfigured block still behaves sanely.
func (c PromptMaskingAgentConfig) Normalized() PromptMaskingAgentConfig {
	out := c
	if out.KeepRecent <= 0 {
		out.KeepRecent = 8
	}
	if out.CadenceMultiplier <= 0 {
		out.CadenceMultiplier = 2
	}
	if out.CachePriceRatio <= 0 {
		out.CachePriceRatio = 0.1
	}
	if out.MinSavingsFloorTokens <= 0 {
		out.MinSavingsFloorTokens = 20000
	}
	if out.StaticRemainingCalls <= 0 {
		out.StaticRemainingCalls = 4
	}
	return out
}

// DefaultAgentConfig returns a configuration with sensible defaults.
func DefaultAgentConfig() AgentConfig {
	return AgentConfig{
		MaxIterations: DefaultMaxIterations,
		Timeout:       DefaultTimeout,
		Constitution:  DefaultConstitution,
		Restrictions:  DefaultRestrictions,
		Purpose:       DefaultPurpose,
		Personality:   "",
		Memory: AgentMemoryConfig{
			RecallMode:             RecallModeAuto, // Default to auto for backwards compatibility
			SnapshotCachingEnabled: true,           // Default to enabled for backwards compatibility
		},
	}
}

// shouldAutoInject returns true if memory context should be auto-injected before LLM calls.
func (l *AgentLoop) shouldAutoInject() bool {
	mode := l.config.Memory.RecallMode
	return mode == RecallModeAuto || mode == RecallModeHybrid
}
