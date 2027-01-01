package config

import (
	"time"
)

// LLMConfig holds LLM configuration including budget, broker, and metrics.
//
//gendoc:section llm
//gendoc:desc LLM subsystem configuration including token budget, model broker, adaptive timeout, context firewall, and metrics.
//gendoc:example [llm] budget.hourly_token_limit = 200000
type LLMConfig struct {
	Budget          BudgetConfig             `json:"budget"           toml:"budget"`
	ModelsDir       string                   `json:"models_dir"       toml:"models_dir"` // default ~/.meept/models
	Broker          LLMBrokerConfig          `json:"broker"           toml:"broker"`
	AdaptiveTimeout LLMAdaptiveTimeoutConfig `json:"adaptive_timeout" toml:"adaptive_timeout"`
	ContextFirewall LLMContextFirewallConfig `json:"context_firewall" toml:"context_firewall"`
	QuotaRetry      QuotaRetryConfig         `json:"quota_retry"      toml:"quota_retry"`
	// FailurePolicy configures the long-horizon retry schedule for
	// provider failures (llm-resilience-forest tree 02 leaf 02, D8).
	FailurePolicy FailurePolicyConfig `json:"failure_policy"    toml:"failure_policy"`
	// ContextDiscovery configures provider context-length discovery
	// (llm-resilience-forest tree 05 leaf 01). Default ON since issue
	// #604 (2027-01-01): detected metadata works out of the box; network
	// failures remain tolerated and logged per the Sync contract.
	ContextDiscovery ContextDiscoveryConfig `json:"context_discovery" toml:"context_discovery"`
	// SessionAffinity configures session affinity headers sent to
	// inference providers (session-affinity tree, Contract 1). Default
	// ON: unknown headers are ignored by gateways that do not support
	// them, so sending is safe by default.
	SessionAffinity SessionAffinityConfig `json:"session_affinity" toml:"session_affinity"`
	// Tiers configures the serving-tier policy (llm-serving-tiers tree
	// leaf 01, Contract C1): a per-request degradation-depth limit plus
	// per-capability per-turn ceilings on alias rotation, and the
	// degraded-tier signaling keys. Default OFF (opt-in per
	// docs/agents/opt-in-defaults.md): zero behavior change and no
	// metadata keys when disabled.
	Tiers   TierPolicyConfig       `json:"tiers"             toml:"tiers"`
	Metrics LLMMetricsConfig       `json:"metrics"           toml:"metrics"`
	Cache   LLMSimpleFeatureConfig `json:"cache"             toml:"cache"`
	// KVRewind configures llama.cpp KV slot rewind (context-engineering
	// branch 06, C9). Default OFF: the disabled path makes zero HTTP calls.
	KVRewind LLMKVRewindConfig `json:"kv_rewind" toml:"kv_rewind"`
	// AKV configures the AKV drop_message/reposition payload client
	// (context-engineering branch 06, C10). Default OFF: the fields are
	// never constructed; capability is probed per (host, session) when on.
	AKV LLMAKVConfig `json:"akv" toml:"akv"`
	// UnratedPolicy governs models whose quality block is entirely zero
	// ("unrated") on quality-critical turns (llm.unrated_policy, review-
	// hardening leaf 11, finding K): "warn" (default — serve and log once
	// per model, today's outcome pinned) | "floor" (treated as the lowest
	// quality tier: cannot satisfy a difficulty-derived floor above zero)
	// | "exclude" (dropped from candidates unless every candidate would
	// drop — then serve with a warn; selection is never hard-failed).
	// Empty = "warn".
	UnratedPolicy string `json:"unrated_policy" toml:"unrated_policy"`
}

// SessionAffinityConfig configures per-session affinity headers sent on
// every LLM request so affinity-aware backends can pin a session to one
// GPU/replica (session-affinity tree leaf 02, Contract 1 — frozen shape;
// siblings compile against it).
//
// JSON5 key: llm.session_affinity (quoted keys). Default ON with header
// name "session_id". An empty Header after a user override disables the
// OpenAI-compatible affinity header; an empty AnthropicHeader disables
// the Anthropic one (leaf 03 consumes AnthropicHeader; leaf 06 consumes
// IdleRelease + TeardownTimeout).
type SessionAffinityConfig struct {
	// Enabled sends session headers on all clients. Default true.
	Enabled bool `json:"enabled"          toml:"enabled"`
	// Header is the OpenAI-compatible affinity header name. Default
	// "session_id".
	Header string `json:"header"           toml:"header"`
	// AnthropicHeader is the Anthropic affinity header name. Default
	// "session_id".
	AnthropicHeader string `json:"anthropic_header" toml:"anthropic_header"`
	// IdleRelease is how long a session may go without an LLM call
	// before upstream teardown fires (leaf 06). Default 30m.
	IdleRelease time.Duration `json:"idle_release"     toml:"idle_release"`
	// TeardownTimeout is the per-teardown-call HTTP timeout (leaf 06).
	// Default 5s.
	TeardownTimeout time.Duration `json:"teardown_timeout" toml:"teardown_timeout"`
}

// ContextDiscoveryConfig configures provider context-length discovery
// (DECISIONS.md D13): a background syncer fills model context lengths
// from the provider endpoints that expose them (Ollama /api/show,
// OpenRouter models, llama.cpp /props). OpenAI and Anthropic expose no
// context length, so they are never queried.
type ContextDiscoveryConfig struct {
	// Enabled turns discovery on. Default TRUE since issue #604
	// (2027-01-01). Load/LoadJSON5Config unmarshal user config ONTO
	// DefaultConfig(), so an absent key means on and an explicit
	// enabled=false still wins (opt-out; no syncer constructed, no
	// network traffic). A zero-value ContextDiscoveryConfig constructed
	// directly in code stays off — zero-value semantics are unchanged.
	Enabled bool `json:"enabled" toml:"enabled"`
	// Interval is the re-sync cadence. Zero/negative means the 6h default
	// (deliberately slow: the OpenRouter fetch shares the pricing sync's
	// politeness budget).
	Interval time.Duration `json:"interval" toml:"interval"`
	// AllowContextOverride controls whether discovered metadata may replace
	// a NON-BLANK, NON-EXPLICIT built-in/bundled default context value
	// (bundled config/models.json5 defaults). Default TRUE since issue
	// #604 (2027-01-01) so detected values beat built-in defaults out of
	// the box. An EXPLICIT models.json5 context_limit ALWAYS wins
	// regardless of this flag (master Contract 3 precedence), so the
	// effective precedence is: explicit user value > discovered metadata >
	// bundled/built-in/catalog defaults. Set false to pin bundled
	// defaults over discovered values while still letting discovery fill
	// blanks. Like Enabled, an absent key resolves true via DefaultConfig()
	// while a zero-value struct constructed directly stays false.
	AllowContextOverride bool `json:"allow_context_override" toml:"allow_context_override"`
}

// Defaults for llm.context_discovery (tree 05 leaf 01).
const (
	DefaultContextDiscoveryInterval = 6 * time.Hour
)

// NormalizeContextDiscoveryDefaults clamps invalid context_discovery
// values to defaults: negative durations become the field default; zero
// means unset and takes the default. Enabled and AllowContextOverride are
// left as-is: their default-true values are applied by DefaultConfig()
// (which every Load path unmarshals user config onto), so a missing key
// resolves true and an explicit false survives every load. Idempotent on
// valid values.
func NormalizeContextDiscoveryDefaults(c *ContextDiscoveryConfig) {
	if c.Interval <= 0 {
		c.Interval = DefaultContextDiscoveryInterval
	}
}

// LLMSimpleFeatureConfig configures a simple feature with enabled flag and optional settings.
type LLMSimpleFeatureConfig struct {
	Enabled       bool   `json:"enabled"         toml:"enabled"`
	L1MaxEntries  int    `json:"l1_max_entries"  toml:"l1_max_entries"`
	L2Enabled     bool   `json:"l2_enabled"      toml:"l2_enabled"`
	L2DBPath      string `json:"l2_db_path"      toml:"l2_db_path"`
	DefaultTTLMin int    `json:"default_ttl_min" toml:"default_ttl_min"`
	// Semantic configures the semantic cache tier (llm-serving-tiers
	// leaf 02, Contract C4; json5 key llm.cache.semantic). Default ON
	// since the audit-P4 owner ruling (2026-11-27; opt-out documented
	// in docs/agents/opt-in-defaults.md) -- but behaviorally inert on
	// default installs: with no embedder resolving, buildSemanticCacheTier
	// degrades to exact-only, and an explicit enabled=false keeps the
	// tier's code path structurally unreachable (byte-identical client
	// behavior).
	Semantic SemanticCacheConfig `json:"semantic"        toml:"semantic"`
}

// SemanticCacheConfig configures the opt-in semantic cache tier
// (llm-serving-tiers leaf 02, Contract C4; json5 key llm.cache.semantic).
// An embedding-similarity second-chance lookup that sits strictly BEHIND
// the exact-key response cache: exact miss first, embed, serve the cached
// response when cosine similarity clears the threshold.
//
// Threshold default is 0.95 cosine per the R0 research addendum
// (docs/research/20261031-llm-serving-tiers-findings.md Section 1.2),
// which supersedes master.md C4's 0.92: AWS Well-Architected, Redis
// LangCache, and Vercel converge on 0.95+ for false-positive-sensitive
// workloads, and agent traffic (tool calls, code, one-operand differences)
// is exactly where loose thresholds produce wrong answers.
type SemanticCacheConfig struct {
	// Enabled turns the tier on. Default TRUE since the audit-P4 owner
	// ruling (2026-11-27; opt-out per docs/agents/opt-in-defaults.md):
	// Load unmarshals user config onto DefaultConfig, so an absent key
	// means on and an explicit false still wins. When false the client's
	// code path is structurally unreachable -- no embedder call, no
	// vector math, byte-identical responses. With true but no resolvable
	// embedder the tier degrades to exact-only (never an error).
	Enabled bool `json:"enabled"        toml:"enabled"`
	// Threshold is the cosine similarity floor for serving a cached
	// response. Default 0.95 (research addendum; supersedes C4's 0.92).
	Threshold float64 `json:"threshold"      toml:"threshold"`
	// MaxEntries bounds the in-memory vector store with LRU eviction.
	// Default 1024.
	MaxEntries int `json:"max_entries"    toml:"max_entries"`
	// TTLMin is the entry lifetime in minutes; zero mirrors
	// llm.cache.default_ttl_min at the daemon wiring site. A negative
	// value clamps to that mirror at the load boundary.
	TTLMin int `json:"ttl_min"        toml:"ttl_min"`
	// EmbedderAlias resolves the embedder model via the alias/capability
	// machinery. Empty means reuse the memory-stack embedding provider
	// (memory/vector) when configured; if neither resolves, the tier
	// degrades to exact-only (structurally dead cache, never an error).
	EmbedderAlias string `json:"embedder_alias" toml:"embedder_alias"`
	// VerifyFloor is the lower bound of the two-stage verifier band
	// (wiring-followups-final leaf 03): a candidate scoring in
	// [verify_floor, threshold) is re-embedded and direct-cosine verified
	// against its stored embedding before serving; verify failure degrades
	// to a miss. Default 0.85 when the tier normalizes an unset band;
	// 0 disables the band entirely (pre-band behavior). Values at/above
	// threshold are useless and clamp to 0 at the load boundary.
	VerifyFloor float64 `json:"verify_floor"   toml:"verify_floor"`
}

// Defaults for llm.cache.semantic (Contract C4 + R0 addendum).
const (
	// DefaultSemanticCacheThreshold is the 0.95 cosine floor.
	DefaultSemanticCacheThreshold = 0.95
	// DefaultSemanticCacheMaxEntries bounds the vector store.
	DefaultSemanticCacheMaxEntries = 1024
)

// NormalizeSemanticCacheDefaults clamps invalid semantic-cache values to
// defaults at the load boundary (llm-serving-tiers leaf 02): non-positive
// or >= 1 threshold -> 0.95, non-positive max_entries -> 1024, negative
// ttl_min -> 0 (the wiring-site mirror of llm.cache.default_ttl_min).
// Leaf 03 (wiring-followups-final) adds the verify-band clamp: verify_floor
// at/above the (post-clamp) threshold, or negative, is no band at all ->
// 0 (disabled). Idempotent on valid values; the tier stays disabled unless
// Enabled is true.
func NormalizeSemanticCacheDefaults(sc *SemanticCacheConfig) {
	if sc.Threshold <= 0 || sc.Threshold >= 1 {
		sc.Threshold = DefaultSemanticCacheThreshold
	}
	if sc.MaxEntries <= 0 {
		sc.MaxEntries = DefaultSemanticCacheMaxEntries
	}
	if sc.TTLMin < 0 {
		sc.TTLMin = 0
	}
	// Verify-band clamp (leaf 03) runs AFTER the threshold clamp so the
	// comparison uses the effective threshold. A negative floor, and a
	// floor at/above the threshold (an empty band), both disable.
	if sc.VerifyFloor < 0 || sc.VerifyFloor >= sc.Threshold {
		sc.VerifyFloor = 0
	}
}

// LLMBrokerConfig configures the model broker.
type LLMBrokerConfig struct {
	MaxErrorRate    float64 `json:"max_error_rate"     toml:"max_error_rate"`     // default 0.10
	MaxP95LatencyMS float64 `json:"max_p95_latency_ms" toml:"max_p95_latency_ms"` // default 30000
	FallbackEnabled bool    `json:"fallback_enabled"   toml:"fallback_enabled"`   // default true
}

// LLMAdaptiveTimeoutConfig configures adaptive timeout calculation.
type LLMAdaptiveTimeoutConfig struct {
	Enabled                bool    `json:"enabled"                   toml:"enabled"`                   // default true
	StddevMultiplier       float64 `json:"stddev_multiplier"         toml:"stddev_multiplier"`         // default 3.0
	StddevTokenRateTimeout bool    `json:"stddev_token_rate_timeout" toml:"stddev_token_rate_timeout"` // default true
	MinTimeoutSeconds      int     `json:"min_timeout_seconds"       toml:"min_timeout_seconds"`       // default 10
	MaxTimeoutSeconds      int     `json:"max_timeout_seconds"       toml:"max_timeout_seconds"`       // default 300
	WarmupRequests         int     `json:"warmup_requests"           toml:"warmup_requests"`           // default 20
	WindowHours            int     `json:"window_hours"              toml:"window_hours"`              // default 24
}

// LLMContextFirewallConfig configures context budget management.
type LLMContextFirewallConfig struct {
	Enabled                    bool    `json:"enabled"                       toml:"enabled"`                       // default true
	SummarizeHistory           bool    `json:"summarize_history"             toml:"summarize_history"`             // default true
	SmallModelContextThreshold int     `json:"small_model_context_threshold" toml:"small_model_context_threshold"` // default 32768
	IterationBudgetRatio       float64 `json:"iteration_budget_ratio"        toml:"iteration_budget_ratio"`        // default 0.30
	ConversationBudgetRatio    float64 `json:"conversation_budget_ratio"     toml:"conversation_budget_ratio"`     // default 0.50
	ChunkLargeInputs           bool    `json:"chunk_large_inputs"            toml:"chunk_large_inputs"`            // default true
	ChunkThresholdRatio        float64 `json:"chunk_threshold_ratio"         toml:"chunk_threshold_ratio"`         // default 0.25
	// WrapUpThreshold is the "soft" limit (0.0-1.0) where wrap-up suggestions are injected
	WrapUpThreshold float64 `json:"wrap_up_threshold" toml:"wrap_up_threshold"` // default 0.50
	// HardLimit is the "hard" limit (0.0-1.0) where context is dropped and reattempted
	HardLimit float64 `json:"hard_limit" toml:"hard_limit"` // default 0.80
	// DropContextOnHardLimit enables context dropping when hard limit is hit
	DropContextOnHardLimit bool `json:"drop_context_on_hard_limit" toml:"drop_context_on_hard_limit"` // default true
	// ProactiveCompression enables the multi-stage ContextCompressor inside the
	// firewall. When true, the compressor runs before the legacy
	// chunk/summarize/drop pipeline.
	ProactiveCompression bool `json:"proactive_compression" toml:"proactive_compression"` // default true
	// ModelContextLimit overrides the model's ContextLimit for the compressor.
	// When zero, model.ContextLimit is used.
	ModelContextLimit int `json:"model_context_limit" toml:"model_context_limit"`
	// HierarchicalSummarization enables recursive re-summarization where
	// summaries that exceed SummaryLevelThreshold tokens are themselves
	// summarized at the next level up to MaxSummaryLevel.
	HierarchicalSummarization bool `json:"hierarchical_summarization" toml:"hierarchical_summarization"`
	// MaxSummaryLevel is the maximum recursion depth for hierarchical
	// summarization (default 3).
	MaxSummaryLevel int `json:"max_summary_level" toml:"max_summary_level"`
	// SummaryLevelThreshold is the token count at which a summary is
	// re-summarized at the next level (default 500).
	SummaryLevelThreshold int `json:"summary_level_threshold" toml:"summary_level_threshold"`
	// OverflowStrategy controls what happens when context hits the hard limit.
	// Valid values: "drop" (keep system + last N), "summarize" (legacy partial),
	// "restart" (summarize full conversation, fresh context). Default: "restart".
	OverflowStrategy string `json:"overflow_strategy" toml:"overflow_strategy"`
}

// LLMKVRewindConfig configures KV slot rewind (context-engineering branch
// 06 leaf 01, C9). JSON5 key: llm.kv_rewind. Default OFF (opt-in per
// docs/agents/opt-in-defaults.md): disabled => RewindAndWarm makes ZERO
// HTTP calls.
type LLMKVRewindConfig struct {
	// Enabled turns the erase+rewarm composition on for llama-tier
	// endpoints. Default false.
	Enabled bool `json:"enabled"    toml:"enabled"`
	// VerifyVia names the verification telemetry. "ttft" (the only value
	// today): the e2e gate asserts via metrics.db AvgTTFTMs deltas;
	// RewindAndWarm itself never computes metrics.
	VerifyVia string `json:"verify_via" toml:"verify_via"`
}

// LLMAKVConfig configures the AKV payload client (context-engineering
// branch 06 leaf 03, C10). JSON5 key: llm.akv. Default OFF: with enabled
// false the drop_message/reposition fields are NEVER constructed on any
// request. Requires an AKV-patched SGLang server (meept never installs
// server software); a capability probe gates the fields per (host,
// session).
type LLMAKVConfig struct {
	// Enabled turns the AKV lane on. Default false.
	Enabled bool `json:"enabled" toml:"enabled"`
	// K is the observation-drop window: only tool-role observations older
	// than the last K sent-turn boundaries are eligible. Default 12.
	K int `json:"k" toml:"k"`
	// RepositionStart is the first sent-turn boundary (inclusive, 0-based
	// turn counter) after which repositions may fire. Default 4.
	RepositionStart int `json:"reposition_start" toml:"reposition_start"`
	// RepositionEvery is the reposition cadence in turn boundaries past
	// RepositionStart (every Nth boundary). Default 2.
	RepositionEvery int `json:"reposition_every" toml:"reposition_every"`
}

// QuotaRetryConfig configures quota-reset resilience: detection of provider
// quota/usage-limit errors, bounded waits for the reset window, and deferral
// polling. See the quota-reset-resilience plan (docs/plans/).
//
// Zero-value semantics: because Load/LoadJSON5Config unmarshal user config
// ONTO DefaultConfig(), an unset section inherits these defaults from
// DefaultConfig(). For a zero-value struct used directly (e.g. a Resolver
// built without the daemon config object), call Normalize to apply
// enabled-with-defaults. Defaults: enabled, 24h max wait, 1h default
// estimate, 10m defer re-check interval.
type QuotaRetryConfig struct {
	// Enabled turns quota error detection/retry on. Default true.
	Enabled bool `json:"enabled"             toml:"enabled"`
	// MaxWait is the upper bound on any quota wait/block/defer. When the
	// computed reset horizon exceeds MaxWait, callers soft-stop instead of
	// waiting. Default 24h.
	MaxWait time.Duration `json:"max_wait"            toml:"max_wait"`
	// DefaultEstimate is assumed to remain until reset when the provider
	// does not disclose a reset time. Default 1h.
	DefaultEstimate time.Duration `json:"default_estimate"    toml:"default_estimate"`
	// DeferCheckInterval is the re-check cadence for deferred tasks.
	// Default 10m.
	DeferCheckInterval time.Duration `json:"defer_check_interval" toml:"defer_check_interval"`
}

// Defaults for llm.quota_retry (quota-reset-resilience plan leaf 02).
const (
	DefaultQuotaRetryMaxWait            = 24 * time.Hour
	DefaultQuotaRetryDefaultEstimate    = time.Hour
	DefaultQuotaRetryDeferCheckInterval = 10 * time.Minute
)

// Defaults for llm.session_affinity (session-affinity tree leaf 02,
// Contract 1). Mirrors the DefaultQuotaRetry* / DefaultFailurePolicy*
// constant pattern so Normalize-style helpers and tests share one SSOT.
const (
	// DefaultSessionAffinityIdleRelease: no LLM call for this long =>
	// upstream teardown fires (leaf 06 consumption).
	DefaultSessionAffinityIdleRelease = 30 * time.Minute
	// DefaultSessionAffinityTeardownTimeout: per-teardown-call HTTP
	// timeout (leaf 06 consumption).
	DefaultSessionAffinityTeardownTimeout = 5 * time.Second
)

// DefaultTierPolicyMaxDepth is the per-request degradation-depth limit
// llm.tiers.max_depth takes when the policy is enabled and max_depth is
// unset/zero (llm-serving-tiers tree leaf 01, Contract C1: "default 2
// when Enabled"). Inactive while disabled: a zero-value config keeps
// MaxDepth 0 so no tier logic can fire.
const DefaultTierPolicyMaxDepth = 2

// TierPolicyConfig configures the serving-tier policy (json5 key:
// llm.tiers; llm-serving-tiers tree leaf 01, Contract C1). It bounds how
// far alias rotation may degrade within one request and controls the
// degraded-tier signaling keys written into per-step response metadata.
//
// Zero-value semantics: Load/LoadJSON5Config unmarshal user config ONTO
// DefaultConfig(), so an unset section inherits the defaults below.
// Enabled defaults FALSE (opt-in per docs/agents/opt-in-defaults.md);
// while disabled every field is inert and zero bytes of metadata change.
// SignalDegraded defaults true — but is only meaningful once Enabled is
// true, so the default-on value never violates the default-off posture.
type TierPolicyConfig struct {
	// Enabled toggles the whole tier policy: depth ceilings in the
	// alias-rotation path AND metadata signaling. Default false.
	Enabled bool `json:"enabled"          toml:"enabled"`
	// MaxDepth is the per-request degradation limit: the rotation may
	// dispatch at most MaxDepth+1 members (primary + MaxDepth
	// degradations); the next hop surfaces the typed floor error.
	// Zero/unset takes DefaultTierPolicyMaxDepth when Enabled; stays
	// inactive while disabled. Default 2 when enabled.
	MaxDepth int `json:"max_depth"        toml:"max_depth"`
	// TurnCeilings maps a capability name (e.g. "small") to the
	// per-turn maximum TOTAL degradations for turns resolving that
	// capability. Absent/zero entries fall back to MaxDepth. Counters
	// live on the request context — they reset on every turn and are
	// never shared across concurrent turns.
	TurnCeilings map[string]int `json:"turn_ceilings"    toml:"turn_ceilings"`
	// SignalDegraded controls whether the llm_tier / llm_tier_degraded /
	// llm_tier_depth keys are written into per-step response metadata.
	// Only consulted when Enabled is true. Default true when enabled.
	SignalDegraded bool `json:"signal_degraded" toml:"signal_degraded"`
}

// NormalizeTierPolicyDefaults clamps the tier policy to defaults at the
// load boundary: when Enabled, a non-positive MaxDepth takes
// DefaultTierPolicyMaxDepth and a nil TurnCeilings map becomes empty
// (never nil, so consumers can index safely). When disabled, MaxDepth
// stays 0 — the policy is inactive and must not carry an effective limit.
// SignalDegraded is left as-is: its default-true value is applied by
// DefaultConfig() (which load unmarshal runs onto), and an explicit
// signal_degraded = false must survive every load. Idempotent.
func NormalizeTierPolicyDefaults(tp *TierPolicyConfig) {
	if !tp.Enabled {
		return
	}
	if tp.MaxDepth <= 0 {
		tp.MaxDepth = DefaultTierPolicyMaxDepth
	}
	if tp.TurnCeilings == nil {
		tp.TurnCeilings = map[string]int{}
	}
}

// GetEnabled returns Enabled. Part of the getter surface llm.ConfigFromSchema
// reads via its parameter interface (kept interface-based to avoid an
// internal/llm -> internal/config import cycle).
func (q *QuotaRetryConfig) GetEnabled() bool { return q.Enabled }

// GetMaxWait returns MaxWait. See GetEnabled.
func (q *QuotaRetryConfig) GetMaxWait() time.Duration { return q.MaxWait }

// GetDefaultEstimate returns DefaultEstimate. See GetEnabled.
func (q *QuotaRetryConfig) GetDefaultEstimate() time.Duration { return q.DefaultEstimate }

// GetDeferCheckInterval returns DeferCheckInterval. See GetEnabled.
func (q *QuotaRetryConfig) GetDeferCheckInterval() time.Duration { return q.DeferCheckInterval }

// FailurePolicyConfig configures the long-horizon failure-policy schedule
// (llm-resilience-forest tree 02 leaf 02, DECISIONS.md D8): exponential
// backoff from a per-class base, a 1h polling floor, and a 24h give-up
// horizon. Written to disk as llm.failure_policy. leaf 03 (retry loops)
// and leaf 05 (adaptive pacing, D15) consume these knobs.
//
// Zero-value semantics: like QuotaRetryConfig, Load/LoadJSON5Config
// unmarshal user config ONTO DefaultConfig(), so an unset section inherits
// the defaults below; NormalizeFailurePolicyDefaults clamps zero/negative
// durations and a non-positive ShortRetries for a directly-constructed
// zero-value struct.
type FailurePolicyConfig struct {
	// Horizon is the give-up cap: a failing model is retried only until
	// now+Horizon; past it the turn fails with a user-facing error and
	// the queue/goal-loop applies its own retry policy (D8). Default 24h.
	Horizon time.Duration `json:"horizon"             toml:"horizon"` // default 24h
	// BaseThrottle is the first-retry delay for provider-load throttling
	// (429 without quota signal) and the fallback base for all other
	// classes. Default 30s.
	BaseThrottle time.Duration `json:"base_throttle"       toml:"base_throttle"` // default 30s
	// BaseQuota402Extra is added to base_throttle for payment-required
	// quota errors: 402 waits start minutes longer than the 429 path
	// (D5). Default 5m.
	BaseQuota402Extra time.Duration `json:"base_quota_402_extra" toml:"base_quota_402_extra"` // default 5m
	// PollFloor is the polling floor: once an exponential step would
	// exceed it, all subsequent steps are exactly PollFloor (exact, no
	// jitter). Default 1h.
	PollFloor time.Duration `json:"poll_floor"          toml:"poll_floor"` // default 1h
	// ShortRetries is the bounded immediate-retry budget for
	// server-error (5xx) responses in the client retry loops (tree 02
	// leaf 03 consumes). Default 3.
	ShortRetries int `json:"short_retries"       toml:"short_retries"` // default 3
	// Pacing gates adaptive outbound pacing (D15; tree 02 leaf 05
	// consumes the full PacingConfig on this schema). Default on —
	// disable with pacing.enabled = false.
	Pacing PacingConfig `json:"pacing"              toml:"pacing"`
}

// PacingConfig configures adaptive pacing below a provider's effective
// rate-limit ceiling (DECISIONS.md D15). Default on (default flipped from
// the original opt-in after the ticket-reservation gap fix); leaf 05 owns
// the AdaptivePacer that consumes it.
type PacingConfig struct {
	// Enabled turns adaptive pacing on. Default true. Set false to
	// restore the unpaced pass-through (a disabled — or nil — pacer
	// never waits).
	Enabled bool `json:"enabled"      toml:"enabled"`
	// Target429PerHour is the tolerated throttle-429 rate per provider per
	// hour; a higher observed rate holds the pacing gap at its floor
	// (leaf 05: "tolerate at most N throttle 429/hour/provider"). Default 1.
	Target429PerHour int `json:"target_429_per_hour" toml:"target_429_per_hour"` // default 1
	// MinInterval is the shortest gap between outbound requests to one
	// provider. Default 1s.
	MinInterval time.Duration `json:"min_interval" toml:"min_interval"`
	// MaxInterval is the ceiling on the learned pacing gap. Default 30s.
	MaxInterval time.Duration `json:"max_interval" toml:"max_interval"`
}

// Defaults for llm.failure_policy (tree 02 leaf 02, DECISIONS.md D5/D8).
const (
	DefaultFailurePolicyHorizon           = 24 * time.Hour
	DefaultFailurePolicyBaseThrottle      = 30 * time.Second
	DefaultFailurePolicyBaseQuota402Extra = 5 * time.Minute
	DefaultFailurePolicyPollFloor         = time.Hour
	DefaultFailurePolicyShortRetries      = 3

	DefaultPacingEnabled       = true
	DefaultPacingTarget429Hour = 1
	DefaultPacingMinInterval   = time.Second
	DefaultPacingMaxInterval   = 30 * time.Second
)

// GetHorizon returns Horizon. Part of the getter surface internal/llm reads
// through an anonymous parameter interface (kept interface-based to avoid
// an internal/llm -> internal/config import cycle).
func (f *FailurePolicyConfig) GetHorizon() time.Duration { return f.Horizon }

// GetBaseThrottle returns BaseThrottle. See GetHorizon.
func (f *FailurePolicyConfig) GetBaseThrottle() time.Duration { return f.BaseThrottle }

// GetBaseQuota402Extra returns BaseQuota402Extra. See GetHorizon.
func (f *FailurePolicyConfig) GetBaseQuota402Extra() time.Duration { return f.BaseQuota402Extra }

// GetPollFloor returns PollFloor. See GetHorizon.
func (f *FailurePolicyConfig) GetPollFloor() time.Duration { return f.PollFloor }

// GetShortRetries returns ShortRetries. See GetHorizon.
func (f *FailurePolicyConfig) GetShortRetries() int { return f.ShortRetries }

// GetPacing returns the pacing sub-block (tree 02 leaf 05, D15). See
// GetHorizon for the interface rationale.
func (f *FailurePolicyConfig) GetPacing() PacingConfig { return f.Pacing }

// NormalizeFailurePolicyDefaults clamps invalid failure_policy values to
// defaults: negative durations become the field default, zero means unset
// and takes the default; non-positive ShortRetries takes the default;
// pacing intervals normalize the same way and max < min lifts max to min.
// Idempotent on valid values. Pacing.Enabled is left as-is: the default-on
// value is applied by DefaultConfig() (which load unmarshal runs onto), and
// an explicit pacing.enabled = false must survive every load.
func NormalizeFailurePolicyDefaults(f *FailurePolicyConfig) {
	if f.Horizon <= 0 {
		f.Horizon = DefaultFailurePolicyHorizon
	}
	if f.BaseThrottle <= 0 {
		f.BaseThrottle = DefaultFailurePolicyBaseThrottle
	}
	if f.BaseQuota402Extra <= 0 {
		f.BaseQuota402Extra = DefaultFailurePolicyBaseQuota402Extra
	}
	if f.PollFloor <= 0 {
		f.PollFloor = DefaultFailurePolicyPollFloor
	}
	if f.ShortRetries <= 0 {
		f.ShortRetries = DefaultFailurePolicyShortRetries
	}
	if f.Pacing.Target429PerHour <= 0 {
		f.Pacing.Target429PerHour = DefaultPacingTarget429Hour
	}
	if f.Pacing.MinInterval <= 0 {
		f.Pacing.MinInterval = DefaultPacingMinInterval
	}
	if f.Pacing.MaxInterval <= 0 {
		f.Pacing.MaxInterval = DefaultPacingMaxInterval
	}
	if f.Pacing.MaxInterval < f.Pacing.MinInterval {
		f.Pacing.MaxInterval = DefaultPacingMaxInterval
	}
}

// NormalizeQuotaRetryDefaults clamps invalid quota_retry values to defaults:
// negative durations (JSON5 numeric values) become the field default; zero
// durations mean unset and take the default. Enabled is left as-is — the
// default-true behavior is provided by DefaultConfig(), and Normalize is
// safe to call repeatedly (idempotent on valid values).
func NormalizeQuotaRetryDefaults(q *QuotaRetryConfig) {
	if q.MaxWait <= 0 {
		q.MaxWait = DefaultQuotaRetryMaxWait
	}
	if q.DefaultEstimate <= 0 {
		q.DefaultEstimate = DefaultQuotaRetryDefaultEstimate
	}
	if q.DeferCheckInterval <= 0 {
		q.DeferCheckInterval = DefaultQuotaRetryDeferCheckInterval
	}
}

// LLMMetricsConfig configures HTTP-level metrics collection.
type LLMMetricsConfig struct {
	Enabled             bool   `json:"enabled"               toml:"enabled"`               // default true
	DBPath              string `json:"db_path"               toml:"db_path"`               // default "~/.meept/metrics.db"
	RetentionDays       int    `json:"retention_days"        toml:"retention_days"`        // default 7
	StatsRefreshMinutes int    `json:"stats_refresh_minutes" toml:"stats_refresh_minutes"` // default 5
}

// MetricsConfig configures top-level metrics export (JSON5 key: "metrics").
// The local SQLite metrics store (llm.metrics) is unrelated: it always
// records in-process. This section controls whether metrics LEAVE the host.
//
//gendoc:section metrics
//gendoc:desc Metrics export configuration. Local SQLite collection is always on; metrics.otlp opts into shipping metric batches to an external OTLP receiver.
//gendoc:example [metrics] otlp.enabled = true
type MetricsConfig struct {
	// OTLP configures the optional OTLP metrics exporter. Default OFF:
	// metrics stay in the per-host SQLite store until explicitly opted in.
	OTLP OTLPMetricsConfig `json:"otlp" toml:"otlp"`

	// OTLPTraces configures the optional OTLP trace exporter (leaf 07:
	// chat turns and task steps as spans). Default OFF — see
	// OTLPTracesConfig (defined in otlp_traces.go).
	OTLPTraces OTLPTracesConfig `json:"otlp_traces" toml:"otlp_traces"`
}

// OTLPMetricsConfig configures the OTLP metrics exporter (metrics.otlp).
// Default OFF per docs/agents/opt-in-defaults.md: no exporter is
// constructed, no metric leaves the host, and boot logs exactly one Warn
// line stating that export is disabled. When enabled, the daemon batches
// agent metrics (turns, tool calls, token usage) and POSTs them as
// OTLP/HTTP JSON to <endpoint>/v1/metrics (stdlib net/http only — no
// otel SDK dependency; internal/metrics.OTLPMetricSink is the bridge).
type OTLPMetricsConfig struct {
	// Enabled turns the exporter on. Default false.
	Enabled bool `json:"enabled" toml:"enabled"`
	// Endpoint is the OTLP receiver base URL. Default
	// "http://localhost:4317". Batches POST to <endpoint>/v1/metrics.
	Endpoint string `json:"endpoint" toml:"endpoint"`
	// Interval is the batch export cadence. Zero/negative means the 30s
	// default (normalized at the config load boundary).
	Interval time.Duration `json:"interval" toml:"interval"`
}

// Defaults for metrics.otlp (opt-in exporter).
const (
	DefaultOTLPEndpoint       = "http://localhost:4317"
	DefaultOTLPExportInterval = 30 * time.Second
)

// NormalizeOTLPMetricsDefaults clamps invalid metrics.otlp values to
// defaults: zero/negative interval takes the 30s default; an empty
// endpoint takes http://localhost:4317. Enabled is left as-is — default
// false is the documented opt-in posture. Idempotent on valid values.
func NormalizeOTLPMetricsDefaults(c *OTLPMetricsConfig) {
	if c.Interval <= 0 {
		c.Interval = DefaultOTLPExportInterval
	}
	if c.Endpoint == "" {
		c.Endpoint = DefaultOTLPEndpoint
	}
}

// BudgetConfig holds token budget settings.
//
// meept.json5 is the SINGLE source of truth for budget values. No Go code
// invents a non-zero limit: DefaultConfig() is the all-zero, disabled posture,
// and a zero field always means "unlimited" for that limit (never a default
// cap).
//
// Enabled is the ONE global budget switch. When false (the default) NO budget
// is enforced anywhere: not the hourly/daily/per-task/per-session token and
// cost limits, not the RPM rate limit, and not the hierarchical
// task/phase/turn budget (which additionally requires a positive
// agent.budget.total). When true, the configured limits apply.
//
// Mode selects how a breach is handled when Enabled is true (Contract C7,
// sovereign-router-parity tree leaf 08):
//   - "enforce" (the DEFAULT; an absent, empty, or unknown value maps to
//     enforce): a breached budget returns BudgetExceededError, unchanged.
//   - "steer": a breach never refuses a turn. The budget check reports
//     "allowed", an Advisory reports the breach, and ONE advisory signal
//     (class "budget_advisory") rides the existing agent.quota_wait topic.
type BudgetConfig struct {
	Enabled              bool    `json:"enabled"              toml:"enabled"`
	Mode                 string  `json:"mode"                 toml:"mode"`
	HourlyTokenLimit     int     `json:"hourly_token_limit"   toml:"hourly_token_limit"`
	DailyTokenLimit      int     `json:"daily_token_limit"    toml:"daily_token_limit"`
	DailyCostLimit       float64 `json:"daily_cost_limit"     toml:"daily_cost_limit"`
	HourlyCostLimit      float64 `json:"hourly_cost_limit"    toml:"hourly_cost_limit"`
	RateLimitRPM         int     `json:"rate_limit_rpm"       toml:"rate_limit_rpm"`
	Aggressiveness       float64 `json:"aggressiveness"       toml:"aggressiveness"`
	PerTaskTokenLimit    int     `json:"per_task_token_limit" toml:"per_task_token_limit"`
	PerSessionTokenLimit int     `json:"per_session_token_limit" toml:"per_session_token_limit"`
	PerTaskCostLimit     float64 `json:"per_task_cost_limit"  toml:"per_task_cost_limit"`
	PerSessionCostLimit  float64 `json:"per_session_cost_limit" toml:"per_session_cost_limit"`
}
