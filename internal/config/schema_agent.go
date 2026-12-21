package config

import (
	"fmt"
	"log/slog"
	"sort"
	"time"
)

// AgentConfig holds agent loop settings.
//
//gendoc:section agent
//gendoc:desc Agent configuration including progress streaming, caching, error handling, review workflow, validation, and watchdog monitoring.
//gendoc:example [agent] progress_enabled = true
type AgentConfig struct {
	// ProgressEnabled turns on streaming progress updates
	ProgressEnabled bool `json:"progress_enabled" toml:"progress_enabled"`
	// ProgressIntervalSeconds is the minimum interval between progress events
	ProgressIntervalSeconds int `json:"progress_interval_seconds" toml:"progress_interval_seconds"`
	// Cache holds tool result caching settings
	Cache CacheConfig `json:"cache" toml:"cache"`
	// Errors holds error handling settings
	Errors ErrorsConfig `json:"errors" toml:"errors"`
	// Review holds code review settings
	Review ReviewConfig `json:"review" toml:"review"`
	// Validation holds task completion validation settings
	Validation ValidationConfig `json:"validation" toml:"validation"`
	// CompletionStrict gates the HI-1 strict completion semantics (plan
	// 20261218-review-hardening): a task with a terminalized step that was
	// never reviewed (TaskStep.Unreviewed) and carries no Evidence rows
	// cannot silently reach completed — the completion check parks it at
	// awaiting_approval for a human; a needs_info review verdict terminalizes
	// the step as needs_info and parks the task the same way.
	// Registry.CompleteJob's count-only auto-complete additionally requires
	// Task.AllStepsHaveTerminalEvidence. Default TRUE (owner ruling
	// 2026-12-18, master.md Open Question 2); set false to restore the
	// pre-HI-1 self-report behavior byte-identically (rollback flag).
	CompletionStrict bool `json:"completion_strict" toml:"completion_strict"`
	// Watchdog holds agent monitoring settings
	Watchdog WatchdogConfig `json:"watchdog" toml:"watchdog"`
	// Queues holds steering and follow-up message queue settings
	Queues AgentQueuesConfig `json:"queues" toml:"queues"`
	// Compaction holds context compaction settings
	Compaction AgentCompactionConfig `json:"compaction" toml:"compaction"`
	// AppendOnlyPrompt gates the append-only turn prompt (plan
	// 20261202-context-engineering contract C3): iteration 1 of a turn
	// renders the prompt once and freezes it; iterations 2..N append only
	// the new assistant/tool messages. Opt-in, default false
	// (docs/agents/opt-in-defaults.md) — flag-off is byte-identical legacy.
	AppendOnlyPrompt AppendOnlyPromptConfig `json:"append_only_prompt" toml:"append_only_prompt"`
	// Selection gates scored membership selection (plan
	// 20261202-context-engineering contract C8, leaves 05-01+05-02):
	// protected-set-first ranked packing to budget_tokens with
	// supersession stale marks. Opt-in, default false
	// (docs/agents/opt-in-defaults.md) — flag-off is byte-identical
	// windowing. See SelectionConfig.
	Selection SelectionConfig `json:"selection" toml:"selection"`
	// AtomicCompaction gates the memory.Compactor (HALO Phase 6 atomic
	// tool-turn compaction, internal/memory/consolidation_compact.go) in the
	// L0 distill path: L1 extraction prompts see merged tool+observation
	// records and a summary turn instead of the raw window. Opt-in, default
	// false (docs/agents/opt-in-defaults.md) — when disabled the distill
	// prompt is byte-identical to the pre-wiring behavior and no Compactor is
	// constructed. See AtomicCompactionConfig.
	AtomicCompaction AtomicCompactionConfig `json:"atomic_compaction" toml:"atomic_compaction"`
	// ToolDigest gates deterministic digest of oversized tool outputs at
	// entry (20261202-context-engineering leaf 03-03): digest + spill
	// recall pointer render INSIDE the tool-output fence. Opt-in, default
	// false (docs/agents/opt-in-defaults.md) — flag-off is byte-identical
	// legacy truncation. See ToolDigestConfig.
	ToolDigest ToolDigestConfig `json:"tool_digest" toml:"tool_digest"`
	// PromptMasking gates break-even observation masking (plan
	// 20261202-context-engineering contract C4, leaf 03-02): at masked-
	// cadence steps older tool observations are rewritten to a one-line
	// placeholder in the resend view when the break-even rule passes.
	// Opt-in, default false (docs/agents/opt-in-defaults.md) — flag-off
	// never calls Decide and the resend bytes are untouched. See
	// PromptMaskingConfig.
	PromptMasking PromptMaskingConfig `json:"prompt_masking" toml:"prompt_masking"`
	// Reflection holds auto-fix reflection loop settings
	Reflection AgentReflectionConfig `json:"reflection" toml:"reflection"`
	// Lint holds linting and test runner settings
	Lint AgentLintConfig `json:"lint" toml:"lint"`
	// Compression holds prompt compression settings for tool outputs and conversation
	Compression AgentCompressionConfig `json:"compression" toml:"compression"`
	// WorkerPool configures the per-session AgentLoop worker pool.
	// When enabled, the daemon constructs an agent.Manager and a lazy
	// WorkerPool for session-scoped dispatch. Zero-value fields fall back
	// to daemon.DefaultWorkerPoolConfig() at wiring time.
	WorkerPool AgentWorkerPoolConfig `json:"worker_pool" toml:"worker_pool"`
	// Retry configures exponential backoff retry behavior for LLM, tool, and HTTP operations.
	Retry AgentRetryConfig `json:"retry" toml:"retry"`
	// StateTracking configures the agent state machine observability hooks.
	StateTracking AgentStateTrackingConfig `json:"state_tracking" toml:"state_tracking"`
	// Budget configures hierarchical task/phase/turn token budgets. It is
	// subordinate to the single global switch llm.budget.enabled: the
	// hierarchy is wired only when that switch is true AND Total > 0.
	Budget AgentBudgetConfig `json:"budget" toml:"budget"`
	// ParallelToolExec configures dependency-aware parallel tool execution.
	ParallelToolExec AgentParallelToolConfig `json:"parallel_tool_execution" toml:"parallel_tool_execution"`
	// Guards configures loop-safety guards (leaf 07): no-progress ladder,
	// duplicate-search rollback, reasoning-only watchdog. Zero values
	// normalize to ship-on defaults via NormalizeAgentGuardsDefaults.
	Guards AgentGuardsConfig `json:"guards" toml:"guards"`
	// Tools configures tool-call handling for the agent loop, including
	// grammar-constrained (GBNF) tool calling.
	Tools AgentToolsConfig `json:"tools" toml:"tools"`
	// ContextAssembler configures allocator-derived per-section context
	// budgets (context-memory-engine leaf 03). Opt-in: zero value keeps
	// every loop budget path byte-identical to the pre-assembler
	// behavior.
	ContextAssembler ContextAssemblerConfig `json:"context_assembler" toml:"context_assembler"`
	// ToolTimeoutProbeEnabled registers the e2e-only "timeout_probe"
	// instrumentation tool (a sleep probe declaring a short cooperative
	// budget) so the live-turn TOOL_TIMEOUT path (contract B1) stays
	// hermetic-testable without touching production registries or agent
	// grants. Default false: production registries never carry the probe.
	ToolTimeoutProbeEnabled bool `json:"tool_timeout_probe_enabled" toml:"tool_timeout_probe_enabled"`
}

// AgentToolsConfig holds [agent.tools] settings. GBNFConstrained is the
// global kill-switch for grammar-constrained tool calling: when true, the
// LLM client attaches a grammar to chat requests on endpoints that declare
// a matching tool_constraint capability. Default false.
//
// SchemaMode controls how tool definitions are exposed to the LLM
// (loop-economics leaf 02): "indexed" (the default when empty) stubs
// non-core tools to one-line descriptions ending in " use tool_view{name}.";
// "full" ships every tool's complete parameter schema (legacy behavior).
// AlwaysFull lists tool names that always ship full schemas under indexed
// mode; an empty/nil list falls back to DefaultAlwaysFullTools() at loop
// wiring time.
type AgentToolsConfig struct {
	GBNFConstrained bool `json:"gbnf_constrained" toml:"gbnf_constrained"`
	// SchemaMode is the global tool-schema mode: "", "full", or "indexed".
	// Empty means "indexed" (indexed is default-on; "full" restores legacy).
	SchemaMode string `json:"schema_mode" toml:"schema_mode"`
	// AlwaysFull names tools that always ship their complete parameter
	// schema even under indexed mode. Nil/empty -> DefaultAlwaysFullTools().
	AlwaysFull []string `json:"always_full" toml:"always_full"`
	// DeterministicTools enables cached-fetch mode: web_fetch/websearch
	// serve exclusively from the local fixture cache
	// (~/.meept/tool-cache or $MEEPT_TOOL_CACHE_DIR); a cache miss fails
	// with an explicit "cache-miss" error and never touches the network.
	// Used by meept-bench for reproducible suites. The
	// MEEPT_DETERMINISTIC_TOOLS env var ORs with this at call time.
	DeterministicTools bool `json:"deterministic_tools" toml:"deterministic_tools"`
	// CodemodeEnabled gates the `codemode` tool (token-efficiency branch 02):
	// when true the daemon registers the codemode builtin on the shared tool
	// registry and unions it into every agent's filtered tool allow-list;
	// when false (the default) the tool is absent end-to-end (registry,
	// LLM definitions, and grants). Opt-in: default false means the daemon
	// behaves byte-identically to pre-codemode when the key is omitted.
	CodemodeEnabled bool `json:"codemode_enabled" toml:"codemode_enabled"`
	// DynamicToolExposure is the master switch for the as-needed tool-exposure
	// mechanism (token-efficiency branch 03 leaf 01): when true the
	// predicted/search exposure modes below are live. Default false =
	// byte-identical legacy (full/indexed only), per
	// docs/agents/opt-in-defaults.md.
	DynamicToolExposure bool `json:"dynamic_tool_exposure" toml:"dynamic_tool_exposure"`
	// ToolExposure is the single tool-exposure knob: "" | "full" | "indexed"
	// | "predicted" | "search". "predicted"/"search" only take effect while
	// DynamicToolExposure is on; with the flag off they are downgraded to
	// "indexed" at load (one warn, byte-identical legacy payload). Resolution
	// order: per-model > per-agent frontmatter > this global value >
	// "predicted" (flag on). See docs/research/dynamic-tools-design.md §1/§3.4.
	ToolExposure string `json:"tool_exposure" toml:"tool_exposure"`
	// PredictedBudget is N, the predicted-subset cap for predicted mode: how
	// many intent-selected tools get full schemas per turn. Default 25;
	// valid 1..30 — values above 30 clamp to 30 with one warn (N=31 costs
	// MORE than the indexed baseline, so >30 can never be the better
	// choice).
	PredictedBudget int `json:"predicted_budget" toml:"predicted_budget"`
}

// Validate checks the [agent.tools] section. Unknown schema_mode values are
// rejected with an error naming agent.tools.schema_mode so a typo fails fast
// at config load instead of silently shipping full schemas; the
// tool_exposure check below follows the same fail-fast style. Validate also
// normalizes predicted_budget at this point (the daemon calls ValidateAll
// before any component starts; the normalization is idempotent, so repeat
// validation is silent).
func (c *AgentToolsConfig) Validate() error {
	NormalizeAgentToolsDefaults(c)
	switch c.SchemaMode {
	case "", "full", "indexed":
	default:
		return fmt.Errorf("agent.tools.schema_mode: invalid value %q (must be \"\", \"full\", or \"indexed\")", c.SchemaMode)
	}
	// tool_exposure (branch 03 leaf 01, design §3.4): with the
	// dynamic_tool_exposure flag OFF, "predicted"/"search" are downgraded to
	// the indexed legacy default with a single warn (byte-identical legacy
	// payload — the whole mechanism stays off); with the flag ON, all four
	// mode values are valid. Any other value is a load error naming
	// agent.tools.tool_exposure.
	switch c.ToolExposure {
	case "", "full", "indexed":
	case "predicted", "search":
		if !c.DynamicToolExposure {
			slog.Warn("agent.tools.tool_exposure: dynamic_tool_exposure is off; downgrading", "tool_exposure", c.ToolExposure, "effective", "indexed")
			c.ToolExposure = "indexed"
		}
	default:
		return fmt.Errorf("agent.tools.tool_exposure: invalid value %q (must be \"\", \"full\", \"indexed\", \"predicted\", or \"search\")", c.ToolExposure)
	}
	return nil
}

// DefaultAgentToolsPredictedBudget is the predicted-subset cap N for
// tool_exposure "predicted" mode (branch 03 leaf 01, design §7): 00A
// Table 4 — D(N=25) saves 1,110 est-tok/turn while N=31 costs more than
// the indexed baseline, so 25 stays on the favorable side of break-even.
// Values above MaxAgentToolsPredictedBudget clamp to the bound with one
// warn; non-positive values take the default.
const (
	DefaultAgentToolsPredictedBudget = 25
	MaxAgentToolsPredictedBudget     = 30
)

// NormalizeAgentToolsDefaults fills load-boundary defaults for
// [agent.tools] (branch 03 leaf 01, design §3.4): PredictedBudget 0/negative
// -> default 25; >30 -> clamped to 30 with one warn (N=31 costs more than
// the indexed baseline, so it can never be the better choice).
func NormalizeAgentToolsDefaults(c *AgentToolsConfig) {
	if c.PredictedBudget <= 0 {
		c.PredictedBudget = DefaultAgentToolsPredictedBudget
	}
	if c.PredictedBudget > MaxAgentToolsPredictedBudget {
		slog.Warn("agent.tools.predicted_budget: value above 30 clamped; N=31 costs more than the indexed baseline", "predicted_budget", c.PredictedBudget, "effective", MaxAgentToolsPredictedBudget)
		c.PredictedBudget = MaxAgentToolsPredictedBudget
	}
}

// DefaultAlwaysFullTools returns the curated core-tool list that keeps its
// full parameter schema under indexed schema mode. Returns a fresh copy on
// every call so callers may mutate the result freely.
func DefaultAlwaysFullTools() []string {
	return []string{
		"shell", "file_read", "file_edit", "file_write",
		"memory_search", "memory_store", "web_fetch", "web_search",
		"platform_status", "tool_view",
		// tool_search (branch 03 leaf 01): the as-needed discoverer — a
		// stubbed discoverer is undiscoverable, so the meta-tool pair
		// tool_search + tool_view is always-full in dynamic exposure
		// modes (design §1 layer 3, §6).
		"tool_search",
		// transcript_fetch: 5 params with distinct types (url/timestamps/
		// language/offset/max_chars) — the indexed one-liner gives the
		// model no parameter schema, and models then call it with empty
		// args ("no URL specified"). Live-smoke finding, 2026-09-07.
		"transcript_fetch",
		// json_extract: the extraction consumer is typically a small model
		// that will not pay a tool_view round-trip before calling the tool;
		// without the full schema the researcher answered "partial" instead
		// of calling it (live smoke, 2026-09-12). 5-param nested-object
		// schema; only agents with the tool (researcher today) see it.
		"json_extract",
		// job-tools: job_start/status/stop all take arguments (command /
		// job_id) — under indexed schema mode a stubbed discoverer gives
		// the model no parameter schema and it calls them empty-handed.
		"job_start", "job_status", "job_stop",
	}
}

// AgentGuardsConfig mirrors agent.GuardConfig for the [agent.guards] TOML
// section. It lives here because internal/config cannot import internal/agent
// (the dependency points the other way). Zero values mean "use default".
type AgentGuardsConfig struct {
	NoProgressWarnAt        int  `json:"no_progress_warn_at"         toml:"no_progress_warn_at"`
	NoProgressVetoAt        int  `json:"no_progress_veto_at"         toml:"no_progress_veto_at"`
	GracefulAfterVetoes     int  `json:"graceful_after_vetoes"       toml:"graceful_after_vetoes"`
	DuplicateSearchRollback bool `json:"duplicate_search_rollback"   toml:"duplicate_search_rollback"`
	RollbackWindow          int  `json:"rollback_window"             toml:"rollback_window"`
	ReasoningTokenCap       int  `json:"reasoning_token_cap"         toml:"reasoning_token_cap"`
	ReasoningStreakTurns    int  `json:"reasoning_streak_turns"      toml:"reasoning_streak_turns"`
	// RepeatErrorLimit is the loop-level repeat-identical-error breaker
	// budget (agent.guards.repeat_error_limit): how many times the same
	// (tool, canonical args, error first line) triple may fail within one
	// logical work scope before further identical calls are refused
	// without execution and the turn terminalizes. Default 3. Zero or
	// negative values fall back to the default. Raise it above the
	// tool-retry breaker's veto threshold (5) when a suite must observe
	// the tool-level veto end to end.
	RepeatErrorLimit int `json:"repeat_error_limit"          toml:"repeat_error_limit"`
}

// Defaults for [agent.guards] — keep in sync with agent.DefaultGuardConfig().
const (
	DefaultCfgNoProgressWarnAt     = 3
	DefaultCfgNoProgressVetoAt     = 5
	DefaultCfgGracefulAfterVetoes  = 3
	DefaultCfgRollbackWindow       = 10
	DefaultCfgReasoningTokenCap    = 16384
	DefaultCfgReasoningStreakTurns = 3
	// DefaultCfgRepeatErrorLimit mirrors agent.maxIdenticalToolErrors
	// (internal/config cannot import internal/agent).
	DefaultCfgRepeatErrorLimit = 3
)

// NormalizeAgentGuardsDefaults fills ship-on defaults for zero-valued fields.
func NormalizeAgentGuardsDefaults(g *AgentGuardsConfig) {
	if g.NoProgressWarnAt <= 0 {
		g.NoProgressWarnAt = DefaultCfgNoProgressWarnAt
	}
	if g.NoProgressVetoAt <= 0 {
		g.NoProgressVetoAt = DefaultCfgNoProgressVetoAt
	}
	if g.GracefulAfterVetoes <= 0 {
		g.GracefulAfterVetoes = DefaultCfgGracefulAfterVetoes
	}
	if g.RollbackWindow <= 0 {
		g.RollbackWindow = DefaultCfgRollbackWindow
	}
	if g.ReasoningTokenCap <= 0 {
		g.ReasoningTokenCap = DefaultCfgReasoningTokenCap
	}
	if g.ReasoningStreakTurns <= 0 {
		g.ReasoningStreakTurns = DefaultCfgReasoningStreakTurns
	}
	if g.RepeatErrorLimit <= 0 {
		g.RepeatErrorLimit = DefaultCfgRepeatErrorLimit
	}
}

// AgentRetryConfig configures exponential backoff retry behavior for LLM, tool, and HTTP operations.
type AgentRetryConfig struct {
	Enabled       bool                          `json:"enabled"        toml:"enabled"`
	DefaultBudget int                           `json:"default_budget" toml:"default_budget"` // Max retries per operation chain
	Backoff       AgentBackoffConfig            `json:"backoff"        toml:"backoff"`
	PerOperation  map[string]AgentBackoffConfig `json:"per_operation"  toml:"per_operation"` // keys: "llm", "tool_web", "tool_shell", "http"
}

// AgentBackoffConfig holds per-operation backoff parameters.
// BaseDelay/MaxDelay are time.Duration: the JSON5 loader's duration
// preprocessing converts quoted "1s"-style values to nanosecond integers
// for unmarshaling, and the TOML path accepts Go duration strings — a
// plain string field here broke the JSON5 write→reload round-trip
// (configui savepaths tests).
type AgentBackoffConfig struct {
	BaseDelay  time.Duration `json:"base_delay"  toml:"base_delay"` // e.g. "1s"
	MaxDelay   time.Duration `json:"max_delay"   toml:"max_delay"`  // e.g. "30s"
	Multiplier float64       `json:"multiplier"  toml:"multiplier"`
	Jitter     float64       `json:"jitter"      toml:"jitter"`
	Budget     int           `json:"budget"      toml:"budget"` // per-operation retry budget (0 = use DefaultBudget)
}

// AgentStateTrackingConfig configures the agent state machine observability hooks.
type AgentStateTrackingConfig struct {
	Enabled    bool `json:"enabled"     toml:"enabled"`
	MaxHistory int  `json:"max_history" toml:"max_history"` // default 100
	Persist    bool `json:"persist"     toml:"persist"`     // enable SQLite persistence (Phase 5)
	EmitEvents bool `json:"emit_events" toml:"emit_events"` // publish bus events on transitions
}

// AgentBudgetConfig configures hierarchical task/phase/turn token budgets.
//
// There is ONE global budget switch, llm.budget.enabled, and this section has
// no enable flag of its own (an earlier agent.budget.enabled was removed to
// avoid two independent switches). The hierarchy is wired only when the global
// switch is true AND Total is positive; otherwise the AgentLoop keeps a nil
// hierarchy. An absent/zero Total means "unlimited" - never a default cap.
type AgentBudgetConfig struct {
	Total             int                     `json:"total"              toml:"total"`          // Total task budget in tokens (0 = no cap)
	ReservedRatio     float64                 `json:"reserved_ratio"     toml:"reserved_ratio"` // Emergency reserve fraction (0.0-1.0)
	Phases            AgentBudgetPhasesConfig `json:"phases"             toml:"phases"`
	WarningThresholds AgentBudgetThresholds   `json:"warning_thresholds" toml:"warning_thresholds"`
}

// AgentBudgetPhasesConfig configures phase-level budget allocation behavior.
//
// Subordinate: it only refines how an already-enabled hierarchy (global switch
// on + positive agent.budget.total) distributes budget. Enabled cannot turn a
// budget on by itself.
type AgentBudgetPhasesConfig struct {
	Enabled      bool `json:"enabled"       toml:"enabled"`
	AutoAllocate bool `json:"auto_allocate" toml:"auto_allocate"` // Auto-distribute if not specified
	Carryover    bool `json:"carryover"     toml:"carryover"`     // Unused phase budget carries to next phase
	Borrowing    bool `json:"borrowing"     toml:"borrowing"`     // Allow phases to borrow from reserve
}

// AgentBudgetThresholds holds warning thresholds for each budget scope.
type AgentBudgetThresholds struct {
	Task  float64 `json:"task"  toml:"task"`  // default 0.7
	Phase float64 `json:"phase" toml:"phase"` // default 0.8
	Turn  float64 `json:"turn"  toml:"turn"`  // default 0.9
}

// AgentParallelToolConfig configures dependency-aware parallel tool execution.
type AgentParallelToolConfig struct {
	Enabled         bool                              `json:"enabled"          toml:"enabled"`
	BaseParallelism int                               `json:"base_parallelism" toml:"base_parallelism"`
	Adaptive        bool                              `json:"adaptive"         toml:"adaptive"`
	Profiles        map[string]AgentToolProfileConfig `json:"profiles"         toml:"profiles"`
}

// AgentToolProfileConfig holds per-profile parallelism settings.
type AgentToolProfileConfig struct {
	Parallelism int `json:"parallelism" toml:"parallelism"`
}

// AgentWorkerPoolConfig configures the per-session AgentLoop worker pool.
type AgentWorkerPoolConfig struct {
	Enabled           bool   `json:"enabled"            toml:"enabled"`
	MaxWorkers        int    `json:"max_workers"        toml:"max_workers"`
	MaxLoopsPerWorker int    `json:"max_loops_per_worker" toml:"max_loops_per_worker"`
	IdleTimeout       string `json:"idle_timeout"       toml:"idle_timeout"` // duration string e.g. "5m"
}

// AgentCompactionConfig holds context compaction settings for the agent.
type AgentCompactionConfig struct {
	Enabled           bool   `json:"enabled"            toml:"enabled"`
	ReserveTokens     int    `json:"reserve_tokens"      toml:"reserve_tokens"`
	KeepRecentTokens  int    `json:"keep_recent_tokens"  toml:"keep_recent_tokens"`
	MaxResponseTokens int    `json:"max_response_tokens" toml:"max_response_tokens"`
	SummaryFormat     string `json:"summary_format"      toml:"summary_format"`
	TrackFileOps      bool   `json:"track_file_ops"       toml:"track_file_ops"`
	TimeoutSeconds    int    `json:"timeout_seconds"      toml:"timeout_seconds"`
}

// ToolDigestConfig configures deterministic digest of oversized tool outputs
// at result-entry time (plan 20261202-context-engineering leaf 03-03). When
// enabled, an output over ThresholdTokens is digested (definitions, grep -n
// hits, test outcomes, head+tail) and the ORIGINAL goes to the spill
// service; the conversation keeps digest + recall pointer INSIDE the
// tool-output fence. Opt-in: Enabled defaults false
// (docs/agents/opt-in-defaults.md) and the flag-off path stays byte-identical
// (today's ToolResultMaxTokens truncation remains the default). Outputs at or
// under VerbatimMaxChars are never digested (paper verbatim rule).
type ToolDigestConfig struct {
	// Enabled turns on digest-at-entry + spill recall.
	Enabled bool `json:"enabled" toml:"enabled"`
	// ThresholdTokens is the output token size (3 chars/token) above which
	// an output is digested instead of truncated; default 3000 matches the
	// loop's ToolResultMaxTokens ceiling.
	ThresholdTokens int `json:"threshold_tokens" toml:"threshold_tokens"`
	// VerbatimMaxChars bounds the paper verbatim rule: outputs at or under
	// this many chars are kept verbatim, never digested; default 300.
	VerbatimMaxChars int `json:"verbatim_max_chars" toml:"verbatim_max_chars"`
}

// PromptMaskingConfig configures break-even observation masking (plan
// 20261202-context-engineering contract C4, leaf 03-02). Opt-in: Enabled
// defaults false (docs/agents/opt-in-defaults.md) and the flag-off path
// never calls Decide — the resend view stays byte-identical. Defaults for
// the numeric fields match the C4 policy defaults (llm.MaskingPolicyConfig
// doc comment); zero-valued numeric fields resolve through
// PromptMaskingAgentConfig.Normalized at the loop.
type PromptMaskingConfig struct {
	// Enabled turns the masking cadence on.
	Enabled bool `json:"enabled" toml:"enabled"`
	// KeepRecent is K: the newest K tool observations are never masked.
	// Default 8.
	KeepRecent int `json:"keep_recent" toml:"keep_recent"`
	// CadenceMultiplier is K'/K: the masking check fires at steps where
	// step mod (CadenceMultiplier*KeepRecent) == 0. Default 2.
	CadenceMultiplier int `json:"cadence_multiplier" toml:"cadence_multiplier"`
	// CachePriceRatio is c: cached-input price as a fraction of full
	// input price. Default 0.1. A per-model cache_price_ratio override
	// (models.json5) wins when > 0.
	CachePriceRatio float64 `json:"cache_price_ratio" toml:"cache_price_ratio"`
	// BreakEven gates the mask on the break-even rule R*c*B > (1-c)*S.
	// Default true. false skips the rule (the floor still applies).
	BreakEven bool `json:"break_even" toml:"break_even"`
	// MinSavingsFloorTokens is the minimum B (tokens removed) a mask
	// event must clear. Default 20000.
	MinSavingsFloorTokens int `json:"min_savings_floor_tokens" toml:"min_savings_floor_tokens"`
	// StaticRemainingCalls is the R estimate (REMAINING CALLS, never
	// tokens) used when the budget tracker is absent. Default 4.
	StaticRemainingCalls int `json:"static_remaining_calls" toml:"static_remaining_calls"`
}

// SelectionConfig configures scored membership selection (plan
// 20261202-context-engineering contract C8, leaf 05-selection/01+02).
// Opt-in: Enabled defaults false (docs/agents/opt-in-defaults.md); the
// flag-off path keeps GetWindowedMessages byte-identical. Numeric
// defaults match the C8 contract verbatim.
type SelectionConfig struct {
	// Enabled turns selection on (freeze-time under append-only;
	// window-replacement under legacy mode).
	Enabled bool `json:"enabled" toml:"enabled"`
	// BudgetTokens is the packing budget for the NON-protected blocks
	// (protected set is budget-exempt). Default 24000.
	BudgetTokens int `json:"budget_tokens" toml:"budget_tokens"`
	// IdentifierMinLen is the minimum code-like token length. Default 4.
	IdentifierMinLen int `json:"identifier_min_len" toml:"identifier_min_len"`
	// JaccardStale is the inclusive supersession overlap threshold
	// (exactly 0.5 counts). Default 0.5.
	JaccardStale float64 `json:"jaccard_stale" toml:"jaccard_stale"`
	// DependencyExpansion is delta for leaf 03's one-hop predecessor
	// expansion. Default 0.1.
	DependencyExpansion float64 `json:"dependency_expansion" toml:"dependency_expansion"`
	// Lambda weights the IDF-overlap channel:
	// score = importance_std + lambda * idf_overlap_std. Default 0.5.
	Lambda float64 `json:"lambda" toml:"lambda"`
	// StalePenalty is kappa: the standardized-unit score penalty a
	// stale-marked block takes (leaf 02). Default 2.0.
	StalePenalty float64 `json:"stale_penalty" toml:"stale_penalty"`
}

// AppendOnlyPromptConfig configures the append-only turn prompt (plan
// 20261202-context-engineering contract C3, internal/agent loop_snapshot.go).
// Opt-in: Enabled defaults false (docs/agents/opt-in-defaults.md) and the
// flag-off path is byte-identical legacy rendering.
type AppendOnlyPromptConfig struct {
	// Enabled freezes the turn prompt at iteration 1 and appends only the
	// new assistant/tool messages on iterations 2..N (WithFrozenPrompt).
	Enabled bool `json:"enabled" toml:"enabled"`
	// OverflowFallback names the behavior when the frozen snapshot would
	// overflow the model context (ValidateContextSize): "rerender" (the
	// only supported value, the default) re-renders via the legacy path
	// (TruncateByTokens + GetWindowedMessages) for the REST of the turn —
	// the fallback is sticky once armed.
	OverflowFallback string `json:"overflow_fallback" toml:"overflow_fallback"`
}

// AtomicCompactionConfig configures the memory.Compactor (HALO Phase 6
// atomic tool-turn compaction) when agent.atomic_compaction is enabled. Zero
// fields resolve to the Compactor's own documented defaults.
type AtomicCompactionConfig struct {
	// Enabled wires the Compactor into the L1 distill prompt assembly.
	Enabled bool `json:"enabled" toml:"enabled"`
	// MaxTurnsBeforeCompact triggers compaction above this turn count
	// (Compactor default 50).
	MaxTurnsBeforeCompact int `json:"max_turns_before_compact" toml:"max_turns_before_compact"`
	// MaxToolCallsPerTurn caps preserved tool calls per turn (default 10).
	MaxToolCallsPerTurn int `json:"max_tool_calls_per_turn" toml:"max_tool_calls_per_turn"`
	// KeepLastNTurns is the never-compacted recent tail (default 10).
	KeepLastNTurns int `json:"keep_last_n_turns" toml:"keep_last_n_turns"`
}

// AgentReflectionConfig holds reflection settings for auto-lint/test fixing.
// Multi-pass retry is handled by the orchestrator, not by the engine.
type AgentReflectionConfig struct {
	// Enabled turns on the reflection loop for auto-lint/test fixing
	Enabled bool `json:"enabled" toml:"enabled"`
	// AutoLint enables automatic linting after code edits
	AutoLint bool `json:"auto_lint" toml:"auto_lint"`
	// AutoTest enables automatic testing after successful linting
	AutoTest bool `json:"auto_test" toml:"auto_test"`
	// LintCmd is a custom lint command (empty uses built-in linters)
	LintCmd string `json:"lint_cmd" toml:"lint_cmd"`
	// TestCmd is a custom test command (empty uses built-in test runners)
	TestCmd string `json:"test_cmd" toml:"test_cmd"`
}

// ReflectionCollectorConfig configures Turbo Thread E immediate self-reflection.
// Distinct from AgentReflectionConfig (which controls auto-fix lint/test retry
// loops). This controls per-turn lesson extraction and the .meept/improvements.md
// proposal queue.
type ReflectionCollectorConfig struct {
	Enabled              bool    `json:"enabled"                        toml:"enabled"`
	AutoQueue            bool    `json:"auto_queue"                     toml:"auto_queue"`
	AutoSkillUnder       string  `json:"auto_skill_under"               toml:"auto_skill_under"`
	SkillProposalsOnly   bool    `json:"skill_proposals_only"           toml:"skill_proposals_only"`
	AutoApplyAll         bool    `json:"auto_apply_all"                 toml:"auto_apply_all"`
	InactivityMinutes    int     `json:"inactivity_minutes"             toml:"inactivity_minutes"`
	TimerIntervalMinutes int     `json:"timer_interval_minutes"         toml:"timer_interval_minutes"`
	TurnConfidenceMin    float64 `json:"turn_confidence_min"            toml:"turn_confidence_min"`
	SessionConfidenceMin float64 `json:"session_confidence_min"         toml:"session_confidence_min"`
	MaxSessionProposals  int     `json:"max_session_proposals"          toml:"max_session_proposals"`
}

// AgentLintConfig holds linting and test runner settings.
type AgentLintConfig struct {
	// GoFlags are flags passed to go test
	GoFlags []string `json:"go_flags" toml:"go_flags"`
	// PytestFlags are flags passed to pytest
	PytestFlags []string `json:"pytest_flags" toml:"pytest_flags"`
	// JestFlags are flags passed to jest
	JestFlags []string `json:"jest_flags" toml:"jest_flags"`
	// TimeoutSeconds is the maximum time for lint/test operations
	TimeoutSeconds int `json:"timeout_seconds" toml:"timeout_seconds"`
	// MaxOutputLines limits the number of output lines captured
	MaxOutputLines int `json:"max_output_lines" toml:"max_output_lines"`
}

// AgentCompressionConfig holds prompt compression settings for tool outputs and conversation.
// When enabled, large tool results and conversation messages are compressed before being
// sent to the LLM, reducing token usage by 60-90% while maintaining reversibility via CCR.
type AgentCompressionConfig struct {
	// Enabled turns on prompt compression for tool outputs and conversation history.
	// default: false (disabled until feature is stabilized)
	Enabled bool `json:"enabled" toml:"enabled"`
	// MinTokensToCompress is the minimum token count for compression to be attempted.
	// Messages smaller than this are passed through uncompressed to avoid overhead.
	// default: 500
	MinTokensToCompress int `json:"min_tokens_to_compress" toml:"min_tokens_to_compress"`
	// Strategy is the compression strategy: "smart_crusher" (JSON), "code" (AST),
	// "log" (log files), "search" (grep results), or "auto" (content-aware routing).
	// default: "auto"
	Strategy string `json:"strategy" toml:"strategy"`
	// TTL is how long compressed originals are retained in the CCR store.
	// default: 1h
	TTL time.Duration `json:"ttl" toml:"ttl"`
	// LogCompression enables compression for log tool outputs.
	// default: true
	LogCompression bool `json:"log_compression" toml:"log_compression"`
	// CodeCompression enables AST-aware code compression for file reads and edits.
	// default: true
	CodeCompression bool `json:"code_compression" toml:"code_compression"`
	// SearchCompression enables compression for grep/search result outputs.
	// default: true
	SearchCompression bool `json:"search_compression" toml:"search_compression"`
	// JSONCompression enables SmartCrusher compression for JSON tool outputs.
	// default: true
	JSONCompression bool `json:"json_compression" toml:"json_compression"`
	// CompressUserMessages enables compression of user messages (not just tool outputs).
	// For coding agents, this is typically false (user messages are short queries).
	// Set true for document compression or RAG pipelines.
	// default: false
	CompressUserMessages bool `json:"compress_user_messages" toml:"compress_user_messages"`
	// TargetRatio is the target compression ratio (kept tokens / original tokens).
	// Only applies to lossy compressors. 0.3 = keep 30%, discard 70%.
	// default: 0.0 (use compressor defaults)
	TargetRatio float64 `json:"target_ratio" toml:"target_ratio"`
}

// WatchdogConfig holds agent monitoring and timeout settings.
type WatchdogConfig struct {
	// Enabled turns on watchdog monitoring
	Enabled bool `json:"enabled" toml:"enabled"`
	// TimeoutMinutes is the timeout in minutes before aborting (default: 10)
	TimeoutMinutes int `json:"timeout_minutes" toml:"timeout_minutes"`
	// HeartbeatIntervalSec is the heartbeat interval in seconds (default: 30)
	HeartbeatIntervalSec int `json:"heartbeat_interval_sec" toml:"heartbeat_interval_sec"`
	// MaxIterations is the maximum iterations before aborting (default: 50)
	MaxIterations int `json:"max_iterations" toml:"max_iterations"`
	// StuckIterationCount is iterations without progress before flagged as stuck (default: 5)
	StuckIterationCount int `json:"stuck_iteration_count" toml:"stuck_iteration_count"`
	// LLMStallSeconds is the no-progress window on a single OPEN LLM call
	// (delegate stall watchdog, 2026-12-02). The clock runs from the call's
	// start and re-arms on every streamed delta; only the call window is
	// watched, so a bounded tool sweep (build/test) is never mistaken for a
	// hang. A provider stall with silent retry backoff — the shape that
	// burned 36% of subagent wall in the plan-execution timing audit —
	// aborts after this window instead of hanging for hours. 0 -> 1800
	// (a non-streaming single call must be able to run 25+ minutes on a
	// slow endpoint). Negative -> disabled globally (per-child budget
	// stamps then opt their own window back in).
	LLMStallSeconds int `json:"llm_stall_seconds" toml:"llm_stall_seconds"`
}

// AgentQueuesConfig holds steering and follow-up message queue settings.
type AgentQueuesConfig struct {
	// Enabled controls whether the steering/follow-up queue feature is active.
	// When false, agent loops are created without message queues and all
	// messages go through the standard synchronous path.
	Enabled bool `json:"enabled" toml:"enabled"`
	// SteeringDrain controls how the steering queue drains.
	// Always "one" -- only one steering message is valid at a time.
	SteeringDrain string `json:"steering_drain" toml:"steering_drain"`
	// FollowUpDrain controls how the follow-up queue drains.
	// "one" returns a single message, "all" returns all pending.
	FollowUpDrain string `json:"followup_drain" toml:"followup_drain"`
	// MaxSteering is the maximum number of steering messages allowed.
	// Low value -- they're urgent and should interrupt immediately.
	MaxSteering int `json:"max_steering" toml:"max_steering"`
	// MaxFollowUp is the maximum number of follow-up messages allowed.
	MaxFollowUp int `json:"max_followup" toml:"max_followup"`
	// PersistFollowUp enables hybrid persistence (write-behind to SQLite).
	PersistFollowUp bool `json:"persist_followup" toml:"persist_followup"`
	// FlushDelayMs was removed (issue #228): the write-behind async path it
	// tuned was deleted with issue #189 (A2-9); production persistence runs
	// exclusively through PersistSync, so the knob had zero downstream
	// consumers. A stale queues.flush_delay_ms key in an installed config is
	// now silently ignored by the tolerant loaders.
}

// ErrorsConfig holds error handling settings.
type ErrorsConfig struct {
	// DetailedErrors enables detailed error messages
	DetailedErrors bool `json:"detailed_errors" toml:"detailed_errors"`
	// IncludeExamples adds usage examples to error messages
	IncludeExamples bool `json:"include_examples" toml:"include_examples"`
	// MaxSuggestionLength limits the length of error suggestions
	MaxSuggestionLength int `json:"max_suggestion_length" toml:"max_suggestion_length"`
}

// ReviewConfig holds code review settings for the multi-agent system.
type ReviewConfig struct {
	// Enabled turns on automatic code review
	Enabled bool `json:"enabled" toml:"enabled"`
	// RequireReview lists intent types that require review
	RequireReview []string `json:"require_review" toml:"require_review"`
	// SkipReview lists intent types that skip review
	SkipReview []string `json:"skip_review" toml:"skip_review"`
	// MaxRevisionCycles is the maximum revision cycles before auto-approval
	MaxRevisionCycles int `json:"max_revision_cycles" toml:"max_revision_cycles"`
	// AutoApprovePatterns lists glob patterns that are auto-approved
	AutoApprovePatterns []string `json:"auto_approve_patterns" toml:"auto_approve_patterns"`
}

// ValidationConfig holds task completion validation settings.
type ValidationConfig struct {
	// Enabled turns on task completion validation
	Enabled bool `json:"enabled" toml:"enabled"`
	// RequireValidation lists tool hints that require validation
	RequireValidation []string `json:"require_validation" toml:"require_validation"`
	// SkipValidation lists tool hints that skip validation
	SkipValidation []string `json:"skip_validation" toml:"skip_validation"`
	// SkipValidationAgents lists agents that skip validation
	SkipValidationAgents []string `json:"skip_validation_agents" toml:"skip_validation_agents"`
	// MaxValidationLoops is the maximum validation loops before escalation
	MaxValidationLoops int `json:"max_validation_loops" toml:"max_validation_loops"`
}

// MultiAgentConfig holds multi-agent orchestration settings.
type MultiAgentConfig struct {
	Enabled            bool   `json:"enabled"              toml:"enabled"`
	DispatcherModel    string `json:"dispatcher_model"     toml:"dispatcher_model"`
	DefaultModel       string `json:"default_model"        toml:"default_model"`
	ClassifierModel    string `json:"classifier_model"     toml:"classifier_model"` // Model for intent classification (defaults to small_model)
	MaxMemoryRefs      int    `json:"max_memory_refs"      toml:"max_memory_refs"`
	ContextSearchLimit int    `json:"context_search_limit" toml:"context_search_limit"`
}

// AgentsConfig holds agent configuration settings.
type AgentsConfig struct {
	// Enabled enables the multi-agent system with TOML-based agent definitions.
	Enabled bool `json:"enabled" toml:"enabled"`

	// ConfigDirs are directories to search for agent definition TOML files.
	// Searched in order; later directories override earlier ones.
	ConfigDirs []string `json:"config_dirs" toml:"config_dirs"`

	// PromptsDir is the base directory for prompt components.
	PromptsDir string `json:"prompts_dir" toml:"prompts_dir"`

	// DefaultModel is the fallback model for agents that don't specify one.
	DefaultModel string `json:"default_model" toml:"default_model"`

	// DispatcherID is the agent ID that handles intake/routing.
	DispatcherID string `json:"dispatcher_id" toml:"dispatcher_id"`

	// CapabilityMatchEnabled enables the keyword-based capability matcher
	// used as a fast routing step in the dispatcher. Default false: when
	// disabled the dispatcher skips keyword-based capability matching and
	// relies on the LLM intent classifier (with keyword-table fallback).
	CapabilityMatchEnabled bool `json:"capability_match_enabled" toml:"capability_match_enabled"`
}

// ToolProvidersConfig is the [tool_providers] block in meept.json5:
// per-provider enable/disable for the compiled-in tool provider seam
// (internal/toolprov). Absent map or absent entry = enabled
// (default-true: migrated native groups keep working on existing
// installs). Explicit enabled=false turns a provider off.
//
// Names not known to the daemon are NOT a config error: they pass
// through EnabledNames and toolprov.RegisterAll rejects them with the
// known-names list. internal/config never imports internal/toolprov -
// the daemon joins the two by passing toolprov.Names() as `all`.
type ToolProvidersConfig struct {
	Providers map[string]ToolProviderEntry `json:"providers" toml:"providers"`
}

// ToolProviderEntry is one provider's configuration. Enabled is a
// pointer so an absent key stays distinct from an explicit value; nil
// (or a missing map entry) means enabled.
type ToolProviderEntry struct {
	Enabled *bool `json:"enabled,omitempty" toml:"enabled,omitempty"`
}

// EnabledNames maps the full provider universe `all` (typically
// toolprov.Names()) to the enabled subset, sorted. A name is enabled
// unless its config entry explicitly sets enabled=false. Unknown names
// pass through; RegisterAll rejects them downstream.
func (c ToolProvidersConfig) EnabledNames(all []string) []string {
	out := make([]string, 0, len(all))
	for _, name := range all {
		if entry, ok := c.Providers[name]; ok && entry.Enabled != nil && !*entry.Enabled {
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
