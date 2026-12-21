package config

// MemoryBackend defines the storage backend for memory.
type MemoryBackend string

const (
	// MemoryBackendLocal uses the built-in local SQLite store (episodic FTS5 +
	// task memory under memory.data_dir). This is the default: no external
	// service is required.
	MemoryBackendLocal MemoryBackend = "local"
	// MemoryBackendSQLite is a legacy alias of MemoryBackendLocal: the
	// built-in store has always been SQLite-backed, so the value keeps its
	// exact historical behavior.
	MemoryBackendSQLite MemoryBackend = "sqlite"
	// MemoryBackendMemvid is the legacy default name. Despite the name it
	// never meant "always use the memvid HTTP service": with [memvid]
	// enabled = false (the shipped default) it resolves to the built-in
	// local store, and with the service enabled it uses memvid with a
	// local-store fallback. Kept for existing configs; prefer "local"
	// for the built-in store.
	//
	// Deprecated: use "local" unless you run the memvid service.
	MemoryBackendMemvid MemoryBackend = "memvid"
)

// MemorySecurityConfig holds memory security settings.
type MemorySecurityConfig struct {
	// Enabled turns on security scanning for memory operations
	Enabled bool `json:"enabled" toml:"enabled"`
	// FailClosed blocks memory operations when scanner is unavailable (default: true)
	FailClosed bool `json:"fail_closed" toml:"fail_closed"`
	// LogBlocked logs blocked memory store attempts
	LogBlocked bool `json:"log_blocked" toml:"log_blocked"`
}

// MemoryCachingConfig holds memory prefix caching settings (Hermes pattern).
type MemoryCachingConfig struct {
	// Enabled turns on frozen snapshot prefix caching
	Enabled bool `json:"enabled" toml:"enabled"`
	// RefreshOnSessionEnd refreshes the snapshot at session end
	RefreshOnSessionEnd bool `json:"refresh_on_session_end" toml:"refresh_on_session_end"`
}

// MemoryCategoryLimit holds character limit settings for a memory category.
type MemoryCategoryLimit struct {
	Enabled        bool `json:"enabled"         toml:"enabled"`
	CharacterLimit int  `json:"character_limit" toml:"character_limit"`
}

// MemoryLimitsConfig holds character limit settings for different memory categories.
type MemoryLimitsConfig struct {
	Episodic     MemoryCategoryLimit `json:"episodic"      toml:"episodic"`
	TaskCode     MemoryCategoryLimit `json:"task_code"     toml:"task_code"`
	TaskGeneral  MemoryCategoryLimit `json:"task_general"  toml:"task_general"`
	TaskCommands MemoryCategoryLimit `json:"task_commands" toml:"task_commands"`
	Personality  MemoryCategoryLimit `json:"personality"   toml:"personality"`
}

// MemoryExpirationConfig holds memory expiration settings.
type MemoryExpirationConfig struct {
	// Enabled turns on access-based expiration
	Enabled bool `json:"enabled" toml:"enabled"`
	// AccessExpirationDays is the number of days without access before expiration (0 = disabled)
	AccessExpirationDays int `json:"access_expiration_days" toml:"access_expiration_days"`
	// SummarizeBeforeDelete creates a summary before deleting expired memories
	SummarizeBeforeDelete bool `json:"summarize_before_delete" toml:"summarize_before_delete"`
	// SummaryCategory is the category for summary memories
	SummaryCategory string `json:"summary_category" toml:"summary_category"`
}

// MemoryVersioningConfig holds versioned memory settings.
type MemoryVersioningConfig struct {
	Enabled     bool `json:"enabled"      toml:"enabled"`
	MaxVersions int  `json:"max_versions" toml:"max_versions"`
}

// MemoryConfig holds memory subsystem settings.
//
//gendoc:section memory
//gendoc:desc Memory subsystem configuration including backend selection, consolidation, episodic/task/personality memory types, embeddings, security, caching, limits, expiration, and versioning.
//gendoc:example [memory] backend = "local"
type MemoryConfig struct {
	// Backend specifies the storage backend: "local" (default, the built-in
	// SQLite store), "sqlite" (legacy alias of "local"), or "memvid"
	// (legacy name - uses the memvid HTTP service when [memvid] enabled,
	// falling back to the local store otherwise)
	Backend                    MemoryBackend     `json:"backend"                      toml:"backend"`
	DataDir                    string            `json:"data_dir"                     toml:"data_dir"`
	ConsolidationIntervalHours int               `json:"consolidation_interval_hours" toml:"consolidation_interval_hours"`
	Episodic                   EpisodicConfig    `json:"episodic"                     toml:"episodic"`
	Task                       TaskMemoryConfig  `json:"task"                         toml:"task"`
	Personality                PersonalityConfig `json:"personality"                  toml:"personality"`
	Embeddings                 EmbeddingConfig   `json:"embeddings"                   toml:"embeddings"`
	// Security holds memory security settings
	Security MemorySecurityConfig `json:"security" toml:"security"`
	// Caching holds memory prefix caching settings
	Caching MemoryCachingConfig `json:"caching" toml:"caching"`
	// Limits holds character limit settings for memory categories
	Limits MemoryLimitsConfig `json:"limits" toml:"limits"`
	// Expiration holds memory expiration settings
	Expiration MemoryExpirationConfig `json:"expiration" toml:"expiration"`
	// Versioning holds versioned memory settings
	Versioning MemoryVersioningConfig `json:"versioning" toml:"versioning"`
	// Distill holds memory distillation settings (lessons/procedures).
	Distill MemoryDistillConfig `json:"distill" toml:"distill"`
	// ProjectOverrides allows per-project character limit overrides
	ProjectOverrides map[string]MemoryLimitsConfig `json:"project_overrides" toml:"project_overrides"`
	// Epistemic holds epistemic memory settings (ambient extraction,
	// auto-trust weight, review prompts). See EpistemicConfig.
	Epistemic EpistemicConfig `json:"epistemic" toml:"epistemic"`
	// Usefulness holds memory usefulness voting settings. See
	// MemoryUsefulnessConfig.
	Usefulness MemoryUsefulnessConfig `json:"usefulness" toml:"usefulness"`
	// Bridges holds cross-memory bridging-fact generation settings
	// (IndexRAG stage 2, branch 09). Default ON per D1 (plan
	// docs/plans/20261030-memory-second-brain); the substitution-experiment
	// leaf (07) may flip it back if the eval loses. See MemoryBridgesConfig.
	Bridges MemoryBridgesConfig `json:"bridges" toml:"bridges"`
	// Knowledge holds the knowledge-asset store settings (tree 04).
	// Default ON per D1-D3 (plan docs/plans/20261030-memory-second-brain):
	// the knowledge_* tools register out of the box; set
	// memory.knowledge.enabled = false to opt out. See KnowledgeConfig.
	Knowledge KnowledgeConfig `json:"knowledge" toml:"knowledge"`
	// Conflict holds LLM conflict detection for distilled claim extraction
	// (tree 02). Default OFF: when disabled the L1 extract handler stores
	// candidates directly — no recall, no conflict LLM call. See
	// ConflictConfig.
	Conflict ConflictConfig `json:"conflict" toml:"conflict"`
	// VectorHybrid gates the ShardManager-powered hybrid searcher
	// (vector.HybridSearcher over the live ShardManager + the manager's FTS
	// keyword lane) and its memory.search.hybrid RPC surface. Opt-in, default
	// false (docs/agents/opt-in-defaults.md): when disabled the legacy
	// Manager.SearchHybrid path is byte-identical and no hybrid searcher is
	// constructed. See VectorHybridConfig.
	VectorHybrid VectorHybridConfig `json:"vector_hybrid" toml:"vector_hybrid"`
	// L0Enabled turns on the raw-conversation L0 tier (tree 01 layered
	// async distillation): conversation turns are appended to
	// <memory.data_dir>/l0/YYYY-MM-DD.jsonl and distilled asynchronously
	// into L1 claims + L2 session scenes via the persistent queue.
	// Default true per D3 (plan docs/plans/20261030-memory-second-brain:
	// full default-on; cost is local compute). Set false to opt out —
	// nothing records and no memory.l1_extract / memory.l2_scene job is
	// enqueued.
	//
	//gendoc:desc L0 raw-conversation tier: append-only daily JSONL of conversation turns distilled asynchronously into L1 claims (memory.l1_extract) and L2 session-scene files (memory.l2_scene) on the persistent queue; retention prunes whole daily files on the consolidation tick. Default on (memory second-brain decision D3).
	//gendoc:example [memory] l0_enabled = true, l0_retention_days = 30
	L0Enabled bool `json:"l0_enabled" toml:"l0_enabled"`
	// L0RetentionDays is the retention window for daily L0 files: whole
	// files older than this many days are pruned during the consolidation
	// pass (no new ticker). Default 30; <= 0 disables pruning.
	L0RetentionDays int `json:"l0_retention_days" toml:"l0_retention_days"`
	// Tiers configures the memory-tier policy engine (tree 02 leaf 02,
	// contract C5; wiring-gap leaf 03-tierpolicy-daemon T1): the opt-in
	// background evict/compress/demote policy over the episodic tier.
	// Entirely OFF at the zero value (docs/agents/opt-in-defaults.md);
	// the daemon constructs the engine only when enabled. See
	// MemoryTiersConfig.
	Tiers MemoryTiersConfig `json:"tiers" toml:"tiers"`
}

// MemoryTiersConfig is the user-facing [memory.tiers] knob set for the
// memory-tier policy engine (tierpolicy.TiersConfig mirrored into the
// config schema; the daemon adapter maps it onto the engine). All knobs
// are OPT-IN: Enabled defaults false, and a disabled config stays inert
// (no goroutine, zero cost).
//
//gendoc:desc Memory-tier policy engine: opt-in background tick that compresses and evicts old episodic memories above band ratios, and demotes stale or low-usefulness claims to the episodic tier (flag-not-delete). Entirely off unless enabled.
//gendoc:example [memory.tiers] enabled = true, evict_over_ratio = 0.9, retention_days = 30
type MemoryTiersConfig struct {
	// Enabled turns on the policy engine background tick. Default false
	// (opt-in-defaults rule; flipping it is a product decision).
	Enabled bool `json:"enabled" toml:"enabled"`
	// EvictOverRatio is the hard eviction band start (fraction of the
	// episodic ceiling). <= 0 or >= 1 resolves to 0.9 once enabled.
	EvictOverRatio float64 `json:"evict_over_ratio" toml:"evict_over_ratio"`
	// CompressOverRatio is the soft compression band start. <= 0 or >= 1
	// resolves to 0.8 once enabled.
	CompressOverRatio float64 `json:"compress_over_ratio" toml:"compress_over_ratio"`
	// IntervalSeconds is the background tick period. <= 0 resolves to
	// 300 once enabled.
	IntervalSeconds int `json:"interval_seconds" toml:"interval_seconds"`
	// DryRun makes the engine report would-be counts without mutating
	// any store. Default false.
	DryRun bool `json:"dry_run" toml:"dry_run"`
	// RetentionDays is the candidate-cutoff window: episodic memories
	// older than this many days are eviction/compression candidates;
	// younger ones never qualify (the tick reads GetOldMemories with
	// now-minus-retention, never an unbounded window). <= 0 resolves to
	// 30 once enabled.
	RetentionDays int `json:"retention_days" toml:"retention_days"`
	// Demotion carries the semantic-claim demotion thresholds. See
	// MemoryTiersDemotionConfig.
	Demotion MemoryTiersDemotionConfig `json:"demotion" toml:"demotion"`
}

// NormalizeMemoryTiersDefaults clamps invalid memory.tiers values to
// their defaults (wiring-gap leaf 03-tierpolicy-daemon T1; mirrors
// tierpolicy.ResolveTiersConfig and NormalizeTierPolicyDefaults so all
// three tier knob sets behave identically at the load boundary). A
// disabled config is left untouched (inert engine; nothing consumes
// the knob values while off, so the template's documented defaults
// survive verbatim). An enabled config gets every unset/negative field
// resolved (0.9 / 0.8 / 300s / 30d retention / 30d staleness / 0.1
// usefulness floor). Idempotent: feeding resolved values through again
// is a no-op.
func NormalizeMemoryTiersDefaults(mt *MemoryTiersConfig) {
	if mt == nil || !mt.Enabled {
		return
	}
	if mt.EvictOverRatio <= 0 || mt.EvictOverRatio >= 1 {
		mt.EvictOverRatio = 0.9
	}
	if mt.CompressOverRatio <= 0 || mt.CompressOverRatio >= 1 {
		mt.CompressOverRatio = 0.8
	}
	if mt.IntervalSeconds <= 0 {
		mt.IntervalSeconds = 300
	}
	if mt.RetentionDays <= 0 {
		mt.RetentionDays = 30
	}
	if mt.Demotion.StaleDays <= 0 {
		mt.Demotion.StaleDays = 30
	}
	if mt.Demotion.MinUsefulness <= 0 || mt.Demotion.MinUsefulness >= 1 {
		mt.Demotion.MinUsefulness = 0.1
	}
}

// MemoryTiersDemotionConfig carries the [memory.tiers.demotion]
// thresholds for the semantic-to-episodic claim demotion (tierpolicy
// contract C6). Zero/negative fields resolve to the documented defaults
// (30d staleness window, 0.1 usefulness floor) once memory.tiers is
// enabled.
type MemoryTiersDemotionConfig struct {
	// StaleDays is the staleness window: claims older than this many
	// days are demotion candidates. Default 30.
	StaleDays int `json:"stale_days" toml:"stale_days"`
	// MinUsefulness is the usefulness-score floor: claims scoring below
	// it are demotion candidates. (0, 1) required; outside resolves to
	// 0.1.
	MinUsefulness float64 `json:"min_usefulness" toml:"min_usefulness"`
}

// ConflictConfig gates LLM conflict detection on the L1 claim-extraction
// path (tree 02, SHARED-CONVENTIONS §2.3). When enabled, each extraction
// batch is recalled against existing claims and one memory-model call
// decides per candidate: store / merge / supersede / skip. Any detector
// failure fails open to store-all — extraction availability never depends
// on the conflict LLM.
//
//gendoc:desc LLM conflict detection over distilled claims (batch store/merge/supersede/skip decisions on the L1 extraction path, fail-open to store-all on any detector error).
//gendoc:example [memory.conflict] enabled = true
type ConflictConfig struct {
	// Enabled turns on conflict detection in the L1 extract handler.
	// Default false (opt-in-defaults rule: an extra LLM call per extraction
	// batch is a product decision per SHARED-CONVENTIONS §2.3).
	Enabled bool `json:"enabled" toml:"enabled"`
	// TopK is the maximum number of similar existing claims recalled per
	// candidate for the conflict prompt. Default 5.
	TopK int `json:"top_k" toml:"top_k"`
	// MaxBatch caps candidates per conflict LLM call. Default 20.
	MaxBatch int `json:"max_batch" toml:"max_batch"`
}

// KnowledgeConfig gates the knowledge-asset store (SQLite pages + FTS5
// full-text index + link graph; tree 04). Entirely opt-in: the wiki
// (internal/selfimprove) is a separate store with a separate code path.
//
//gendoc:desc Knowledge-asset store (knowledge_search/read/ingest tools, FTS5 full-text over ingested markdown pages) with optional watched-dir markdown ingestion and go/ast code indexing (CODE pages + call-edge impact analysis) on the consolidation tick.
//gendoc:example [memory.knowledge] enabled = true
type KnowledgeConfig struct {
	// Enabled turns on the knowledge store and registers the
	// knowledge_search / knowledge_read / knowledge_ingest tools.
	// Default true per D1-D3 (plan docs/plans/20261030-memory-second-brain
	// — SHARED-CONVENTIONS §2.5 product decision authorized there); set
	// false to opt out (wiki→inference reachability off again).
	Enabled bool `json:"enabled" toml:"enabled"`
	// IngestDir is the watched directory of *.md files ingested on the
	// periodic consolidation tick (source "dir:<relpath>", content-hash
	// diff skips unchanged files). Empty disables dir syncing. Supports
	// "~/"" prefixes.
	IngestDir string `json:"ingest_dir" toml:"ingest_dir"`
	// MaxPages bounds the stored page count (oldest-ingested evicted at
	// ingest time; <= 0 means unbounded). Default 0 (unbounded).
	MaxPages int `json:"max_pages" toml:"max_pages"`
	// CodeDirs lists Go repository roots indexed on the consolidation
	// tick by the go/ast code indexer (one CODE page per *.go file plus
	// an intra-repo call-edge table powering knowledge.ImpactedBy).
	// vendor/, testdata/, hidden dirs, and *_test.go files are always
	// skipped. Default empty = code indexing disabled.
	CodeDirs []string `json:"code_dirs" toml:"code_dirs"`
}

// MemoryBridgesConfig gates offline bridging-fact generation in the
// Consolidator (branch 09 leaf B02). The whole pass no-ops unless Enabled —
// generation NEVER runs on the chat inference path.
type MemoryBridgesConfig struct {
	// Enabled turns on bridge generation in the periodic consolidation
	// pass. Default true per D1 (plan docs/plans/20261030-memory-second-brain:
	// "Q1 a"; leaf 07's substitution experiment may flip it back if the
	// eval loses). Explicit false keeps the pass dormant.
	Enabled bool `json:"enabled" toml:"enabled"`
	// KB is the recall-path cap: the maximum number of bridging facts
	// admitted into a single assembled context (leaf B04 consumes this).
	// Default 2.
	KB int `json:"kb" toml:"kb"`
	// BridgeDFMax is the inclusive upper bound of the bridge-entity
	// document-frequency window; the lower bound is fixed at 2. Entities
	// rarer than 2 are not shared; entities more frequent than this are
	// too generic to bridge. Default 10.
	BridgeDFMax int `json:"bridge_df_max" toml:"bridge_df_max"`
	// Verify controls entailment verification of generated bridges (leaf
	// B03). Default true.
	Verify bool `json:"verify" toml:"verify"`
}

// MemoryUsefulnessConfig holds memory usefulness voting settings driving
// consolidation eviction ordering (loop-economics leaf 14).
type MemoryUsefulnessConfig struct {
	// Enabled turns on usefulness-scored eviction in consolidation.
	// Default true per D3 (plan docs/plans/20261030-memory-second-brain,
	// "enable it all by default"). Explicit false restores age-only
	// eviction ordering.
	Enabled bool `json:"enabled" toml:"enabled"`
	// FloorPct is the bottom fraction of memories (by usefulness) evicted
	// before any age-based rule. Default 0.05.
	FloorPct float64 `json:"floor_pct" toml:"floor_pct"`
	// Base is the baseline score for an unvoted, unused memory. Default 0.5.
	Base float64 `json:"base" toml:"base"`
	// Wv is the per-unit net-vote weight. Default 0.08.
	Wv float64 `json:"wv" toml:"wv"`
	// Wa is the access-count weight applied via log1p(accesses). Default 0.05.
	Wa float64 `json:"wa" toml:"wa"`
	// Ws is the per-day age penalty. Default 0.005.
	Ws float64 `json:"ws" toml:"ws"`
}

// MemoryDistillConfig gates lessons/procedures distillation.
type MemoryDistillConfig struct {
	// Enabled turns on lesson/procedure distillation. Default false
	// (opt-in until validated).
	Enabled bool `json:"enabled" toml:"enabled"`
	// SimilarityThreshold is the dedup threshold: distilled candidates
	// matching an existing memory above this are suppressed. Default 0.85.
	SimilarityThreshold float64 `json:"similarity_threshold" toml:"similarity_threshold"`
	// MinRelevance is the minimum query/intent similarity for a procedure
	// to be injected into context. Default 0.6.
	MinRelevance float64 `json:"min_relevance" toml:"min_relevance"`
}

// EpistemicConfig holds epistemic memory platform settings.
type EpistemicConfig struct {
	AmbientExtraction     AmbientExtractionConfig `json:"ambient_extraction"      toml:"ambient_extraction"`
	AutoTrustWeight       float64                 `json:"auto_trust_weight"       toml:"auto_trust_weight"`
	DetectionThreshold    float64                 `json:"detection_threshold"     toml:"detection_threshold"`
	ReviewPromptFrequency string                  `json:"review_prompt_frequency" toml:"review_prompt_frequency"`
	MaxPendingReviews     int                     `json:"max_pending_reviews"     toml:"max_pending_reviews"`
}

// AmbientExtractionConfig holds settings for extracting epistemic claims
// from conversation turns without explicit user action.
type AmbientExtractionConfig struct {
	// Enabled turns on ambient extraction. Default true per D3 (plan
	// docs/plans/20261030-memory-second-brain); explicit false opts out.
	Enabled             bool    `json:"enabled"              toml:"enabled"`
	ConfidenceThreshold float64 `json:"confidence_threshold" toml:"confidence_threshold"`
	// RejectBelow hard-drops candidates under this confidence (reason
	// "reject_band" in the rejected-candidates log). Default 0 when unset =
	// nothing hard-rejected (legacy binary behavior). Measured optimum 0.3:
	// below it candidates are overwhelmingly decoy activations.
	RejectBelow       float64  `json:"reject_below"         toml:"reject_below"`
	MaxPerTurn        int      `json:"max_per_turn"         toml:"max_per_turn"`
	ExcludeIntents    []string `json:"exclude_intents"      toml:"exclude_intents"`
	ExcludeCategories []string `json:"exclude_categories"   toml:"exclude_categories"`
	ContextWindow     int      `json:"context_window"       toml:"context_window"`
}

// EpisodicConfig holds episodic memory settings.
type EpisodicConfig struct {
	Enabled         bool `json:"enabled"           toml:"enabled"`
	MaxContextItems int  `json:"max_context_items" toml:"max_context_items"`
}

// TaskMemoryConfig holds task memory settings.
type TaskMemoryConfig struct {
	Enabled bool     `json:"enabled" toml:"enabled"`
	Domains []string `json:"domains" toml:"domains"`
}

// PersonalityConfig holds personality memory settings.
type PersonalityConfig struct {
	Enabled                     bool `json:"enabled"                       toml:"enabled"`
	UpdateIntervalConversations int  `json:"update_interval_conversations" toml:"update_interval_conversations"`
}

// VectorHybridConfig gates the ShardManager-powered hybrid search surface
// (memory.vector_hybrid, plan docs/plans/2026-06-07-sharded-vector-memory.md
// "Wire ShardManager for hybrid search"). Enabled=false (the default) keeps
// the legacy Manager.SearchHybrid path byte-identical and constructs nothing.
type VectorHybridConfig struct {
	// Enabled constructs the hybrid searcher over the live ShardManager at
	// daemon startup and registers the memory.search.hybrid RPC handler.
	// Requires memory.embeddings.enabled (no embedder = no vector lane).
	Enabled bool `json:"enabled" toml:"enabled"`
	// Alpha is the vector-vs-keyword weighting (0 = pure keyword, 1 = pure
	// vector). Values outside [0,1] resolve to the searcher's 0.5 default.
	Alpha float64 `json:"alpha" toml:"alpha"`
	// Limit is the default result cap for the RPC surface when the request
	// omits one.
	Limit int `json:"limit" toml:"limit"`
}

// EmbeddingConfig holds vector embedding provider settings.
type EmbeddingConfig struct {
	Enabled       bool     `json:"enabled"         toml:"enabled"`
	Provider      string   `json:"provider"        toml:"provider"` // "openai" or "ollama"
	APIKey        string   `json:"api_key"         toml:"api_key"`
	BaseURL       string   `json:"base_url"        toml:"base_url"`
	Model         string   `json:"model"           toml:"model"`
	Dimension     int      `json:"dimension"       toml:"dimension"`
	ShardBasePath string   `json:"shard_base_path" toml:"shard_base_path"` // Directory for shard files
	MaxRAMShards  int      `json:"max_ram_shards"  toml:"max_ram_shards"`  // LRU cache size
	ShardTypes    []string `json:"shard_types"     toml:"shard_types"`     // Enabled shard types
}

// MemvidConfig holds memvid service settings.
type MemvidConfig struct {
	Enabled  bool   `json:"enabled"         toml:"enabled"`
	Endpoint string `json:"endpoint"        toml:"endpoint"`
	DataDir  string `json:"data_dir"        toml:"data_dir"`
	Timeout  int    `json:"timeout_seconds" toml:"timeout_seconds"`
}

// DistributedMemoryConfig holds settings for 2-tier distributed memory sync.
type DistributedMemoryConfig struct {
	// Enabled turns on distributed memory synchronization
	Enabled bool `json:"enabled" toml:"enabled"`
	// Mode is "local" (default, no sync) or "distributed" (sync with memvid)
	Mode string `json:"mode" toml:"mode"`
	// Sync configures synchronization behavior
	Sync SyncConfig `json:"sync" toml:"sync"`
	// Distillation configures which memories to promote
	Distillation DistillationConfig `json:"distillation" toml:"distillation"`
}

// QAgentConfig holds configuration for the Q Agent (meta-agent for agent creation and optimization).
type QAgentConfig struct {
	// Enabled turns on Q Agent analysis and recommendations
	Enabled bool `json:"enabled" toml:"enabled"`
	// SessionIdleTriggerHours is the idle time before a session is considered complete for analysis
	SessionIdleTriggerHours int `json:"session_idle_trigger_hours" toml:"session_idle_trigger_hours"`
	// AnalysisTimeoutMinutes is the maximum duration for analysis runs
	AnalysisTimeoutMinutes int `json:"analysis_timeout_minutes" toml:"analysis_timeout_minutes"`
	// MinSessionsForPattern is the minimum sessions required to detect a pattern
	MinSessionsForPattern int `json:"min_sessions_for_pattern" toml:"min_sessions_for_pattern"`
	// MinConfidenceScore is the minimum confidence score for recommendations
	MinConfidenceScore float64 `json:"min_confidence_score" toml:"min_confidence_score"`
	// HighErrorRateThreshold is the error rate threshold for flagging issues
	HighErrorRateThreshold float64 `json:"high_error_rate_threshold" toml:"high_error_rate_threshold"`
	// HighRejectionRateThreshold is the rejection rate threshold for flagging issues
	HighRejectionRateThreshold float64 `json:"high_rejection_rate_threshold" toml:"high_rejection_rate_threshold"`
	// DurationVarianceThreshold is the duration variance threshold for detecting misconfigurations
	DurationVarianceThreshold float64 `json:"duration_variance_threshold" toml:"duration_variance_threshold"`
	// NotifyChat enables notifications via chat
	NotifyChat bool `json:"notify_chat" toml:"notify_chat"`
	// NotifyCLI enables notifications via CLI
	NotifyCLI bool `json:"notify_cli" toml:"notify_cli"`
	// NotifyMenuBar enables notifications via menu bar
	NotifyMenuBar bool `json:"notify_menu_bar" toml:"notify_menu_bar"`
	// AnalysisDir is the directory for cached analysis results
	AnalysisDir string `json:"analysis_dir" toml:"analysis_dir"`
	// OutcomesLog is the path for the outcomes log file
	OutcomesLog string `json:"outcomes_log" toml:"outcomes_log"`
}

// SyncConfig holds sync timing and behavior settings.
type SyncConfig struct {
	// HydrateOnClaim fetches relevant memories when a job is claimed
	HydrateOnClaim bool `json:"hydrate_on_claim" toml:"hydrate_on_claim"`
	// HydrationLimit is max memories to fetch during hydration
	HydrationLimit int `json:"hydration_limit" toml:"hydration_limit"`
	// DistillOnComplete promotes memories when a job completes
	DistillOnComplete bool `json:"distill_on_complete" toml:"distill_on_complete"`
	// PeriodicDistillIntervalMinutes runs distillation on a timer (0 = disabled)
	PeriodicDistillIntervalMinutes int `json:"periodic_distill_interval_minutes" toml:"periodic_distill_interval_minutes"`
	// RetryOnFailure queues failed sync operations for retry
	RetryOnFailure bool `json:"retry_on_failure" toml:"retry_on_failure"`
	// MaxRetries is the max retry attempts for failed operations
	MaxRetries int `json:"max_retries" toml:"max_retries"`
}

// DistillationConfig controls which memories get promoted to shared storage.
type DistillationConfig struct {
	// PageRankThreshold promotes memories with PageRank above this value
	PageRankThreshold float64 `json:"pagerank_threshold" toml:"pagerank_threshold"`
	// HubConnectivityThreshold promotes memories with degree >= this
	HubConnectivityThreshold int `json:"hub_connectivity_threshold" toml:"hub_connectivity_threshold"`
	// PromoteTaskCompletions always promotes task completion summaries
	PromoteTaskCompletions bool `json:"promote_task_completions" toml:"promote_task_completions"`
	// CrossAgentReferencesMin promotes memories referenced by >= N other agents
	CrossAgentReferencesMin int `json:"cross_agent_references_min" toml:"cross_agent_references_min"`
	// MinMemoryAgeMinutes requires memories to be at least this old
	MinMemoryAgeMinutes int `json:"min_memory_age_minutes" toml:"min_memory_age_minutes"`
}

// CacheConfig holds settings for tool result caching.
type CacheConfig struct {
	// Enabled turns on tool result caching
	Enabled bool `json:"enabled" toml:"enabled"`
	// MaxEntries is the maximum number of cached results
	MaxEntries int `json:"max_entries" toml:"max_entries"`
	// DefaultTTLSeconds is the default time-to-live for cache entries
	DefaultTTLSeconds int `json:"default_ttl_seconds" toml:"default_ttl_seconds"`
	// CleanupFreqSeconds is how often to cleanup expired entries
	CleanupFreqSeconds int `json:"cleanup_freq_seconds" toml:"cleanup_freq_seconds"`
	// EnabledTools is a list of tool names to cache (empty = all tools)
	EnabledTools []string `json:"enabled_tools" toml:"enabled_tools"`
}
