package config

import (
	"time"
)

// SelfImproveConfig holds self-improvement settings.
type SelfImproveConfig struct {
	Enabled               bool            `json:"enabled"                  toml:"enabled"`
	DataDir               string          `json:"data_dir"                 toml:"data_dir"`
	MaxIterationsPerCycle int             `json:"max_iterations_per_cycle" toml:"max_iterations_per_cycle"`
	MaxFixesPerCycle      int             `json:"max_fixes_per_cycle"      toml:"max_fixes_per_cycle"`
	AutoRunIntervalHours  int             `json:"auto_run_interval_hours"  toml:"auto_run_interval_hours"`
	AIInfra               AIInfraConfig   `json:"ai_infra"                 toml:"ai_infra"`
	Sandbox               SandboxConfig   `json:"sandbox"                  toml:"sandbox"`
	Safety                SafetyConfig    `json:"safety"                   toml:"safety"`
	Detection             DetectionConfig `json:"detection"                toml:"detection"`
	// TraceAnalysis gates the HALO RLM trace-analysis activation path
	// (wave-2 wire): a periodic scheduler job loads the memory trace-store
	// reader over TraceStorePath, runs the agent.RLMAnalyzer over it, and
	// surfaces selfimprove.IssueDetector.ScanTraces findings. Opt-in,
	// default false — enabling it is a product decision
	// (docs/agents/opt-in-defaults.md posture).
	TraceAnalysis TraceAnalysisConfig `json:"trace_analysis" toml:"trace_analysis"`
}

// TraceAnalysisConfig configures the [selfimprove].trace_analysis section.
type TraceAnalysisConfig struct {
	// Enabled turns on the periodic trace-analysis scan. Default false.
	Enabled bool `json:"enabled" toml:"enabled"`
	// TraceStorePath is the trace JSONL source for memory.LoadTraceStore.
	// Empty resolves at wiring time to <daemon.data_dir>/traces.jsonl.
	TraceStorePath string `json:"trace_store_path" toml:"trace_store_path"`
	// Interval is the scan cadence (cron "@every" duration). Default 6h.
	Interval time.Duration `json:"interval" toml:"interval"`
}

// LearningConfig holds LoRA learning pipeline settings.
type LearningConfig struct {
	Enabled     bool                    `json:"enabled"       toml:"enabled"`
	DataDir     string                  `json:"data_dir"      toml:"data_dir"`
	AdaptersDir string                  `json:"adapters_dir"  toml:"adapters_dir"`
	Capture     LearningCaptureConfig   `json:"capture"       toml:"capture"`
	Training    LearningTrainingConfig  `json:"training"      toml:"training"`
	Retention   LearningRetentionConfig `json:"retention"    toml:"retention"`
}

// LearningCaptureConfig holds settings for passive research capture.
type LearningCaptureConfig struct {
	Enabled         bool     `json:"enabled"             toml:"enabled"`
	IncludeTools    []string `json:"include_tools"       toml:"include_tools"`
	MinQualityScore float64  `json:"min_quality_score"   toml:"min_quality_score"`
}

// LearningTrainingConfig holds settings for LoRA training.
type LearningTrainingConfig struct {
	DefaultModel       string `json:"default_model"          toml:"default_model"`
	AutoTrainThreshold int    `json:"auto_train_threshold"   toml:"auto_train_threshold"`
	ManualOnly         bool   `json:"manual_only"            toml:"manual_only"`
}

// LearningRetentionConfig holds dataset retention settings.
type LearningRetentionConfig struct {
	MaxDatasetSizeMB int `json:"max_dataset_size_mb" toml:"max_dataset_size_mb"`
	KeepVersions     int `json:"keep_versions"       toml:"keep_versions"`
}

// AIInfraConfig holds AI infrastructure settings for self-improvement.
type AIInfraConfig struct {
	Enabled         bool    `json:"enabled"          toml:"enabled"`
	BaseURL         string  `json:"base_url"         toml:"base_url"`
	APIKeyEnv       string  `json:"api_key_env"      toml:"api_key_env"`
	AnalysisModel   string  `json:"analysis_model"   toml:"analysis_model"`
	GenerationModel string  `json:"generation_model" toml:"generation_model"`
	ReviewModel     string  `json:"review_model"     toml:"review_model"`
	TimeoutSeconds  float64 `json:"timeout_seconds"  toml:"timeout_seconds"`
	MaxRetries      int     `json:"max_retries"      toml:"max_retries"`
}

// SandboxConfig holds sandbox settings for self-improvement.
type SandboxConfig struct {
	WorktreeDir        string  `json:"worktree_dir"         toml:"worktree_dir"`
	CleanupOnSuccess   bool    `json:"cleanup_on_success"   toml:"cleanup_on_success"`
	CleanupOnFailure   bool    `json:"cleanup_on_failure"   toml:"cleanup_on_failure"`
	MaxWorktrees       int     `json:"max_worktrees"        toml:"max_worktrees"`
	TestTimeoutSeconds float64 `json:"test_timeout_seconds" toml:"test_timeout_seconds"`
}

// SafetyConfig holds safety settings for self-improvement.
type SafetyConfig struct {
	RequireHumanApproval   bool     `json:"require_human_approval"    toml:"require_human_approval"`
	MaxFilesPerFix         int      `json:"max_files_per_fix"         toml:"max_files_per_fix"`
	MaxLinesChangedPerFix  int      `json:"max_lines_changed_per_fix" toml:"max_lines_changed_per_fix"`
	BlockedPaths           []string `json:"blocked_paths"             toml:"blocked_paths"`
	AllowedRiskLevels      []string `json:"allowed_risk_levels"       toml:"allowed_risk_levels"`
	BlockCriticalRisk      bool     `json:"block_critical_risk"       toml:"block_critical_risk"`
	RequireTestsPass       bool     `json:"require_tests_pass"        toml:"require_tests_pass"`
	MinConfidenceThreshold float64  `json:"min_confidence_threshold"  toml:"min_confidence_threshold"`
}

// DetectionConfig holds detection settings for self-improvement.
type DetectionConfig struct {
	ScanPytest           bool     `json:"scan_pytest"           toml:"scan_pytest"`
	ScanRuntimeLogs      bool     `json:"scan_runtime_logs"     toml:"scan_runtime_logs"`
	ScanTypeCheck        bool     `json:"scan_type_check"       toml:"scan_type_check"`
	ScanLint             bool     `json:"scan_lint"             toml:"scan_lint"`
	LogFile              string   `json:"log_file"              toml:"log_file"`
	LogLookbackHours     int      `json:"log_lookback_hours"    toml:"log_lookback_hours"`
	PytestArgs           []string `json:"pytest_args"           toml:"pytest_args"`
	MypyArgs             []string `json:"mypy_args"             toml:"mypy_args"`
	RuffArgs             []string `json:"ruff_args"             toml:"ruff_args"`
	CodeErrorPatterns    []string `json:"code_error_patterns"   toml:"code_error_patterns"`
	MaxCodeIssuesPerFile int      `json:"max_code_issues_per_file" toml:"max_code_issues_per_file"`
	DeduplicateTODOs     bool     `json:"deduplicate_todos"     toml:"deduplicate_todos"`
}

// OrchestratorConfig holds hierarchical orchestrator settings.
type OrchestratorConfig struct {
	MaxPlanSteps                int     `json:"max_plan_steps"                toml:"max_plan_steps"`
	MaxResearchSteps            int     `json:"max_research_steps"            toml:"max_research_steps"`
	PlannerTimeout              int     `json:"planner_timeout"               toml:"planner_timeout"`
	TokenBudgetAlert            int     `json:"token_budget_alert"            toml:"token_budget_alert"`
	MaxHandoffSteps             int     `json:"max_handoff_steps"             toml:"max_handoff_steps"`
	HandoffUseAmendment         bool    `json:"handoff_use_amendment"         toml:"handoff_use_amendment"`
	AmbiguityThreshold          float64 `json:"ambiguity_threshold"           toml:"ambiguity_threshold"`           // dispatcher: blocks routing when analyzer ambiguity >= this
	InterviewAmbiguityThreshold float64 `json:"interview_ambiguity_threshold" toml:"interview_ambiguity_threshold"` // planner: conducts interview for plan-mode when >= this
	MaxStepsPerPhase            int     `json:"max_steps_per_phase"           toml:"max_steps_per_phase"`           // Thread C+F: per-phase step cap
	MaxPhases                   int     `json:"max_phases"                    toml:"max_phases"`                    // Thread C+F: phase count soft cap
	// MaxReplanExtensions bounds the Ralph loop's progress-based replan
	// budget extensions per task (F-NEW-10 replan storm): total replans
	// stay <= max_iterations + max_replan_extensions. Default 2; 0
	// disables extensions (the hard cap always sticks).
	MaxReplanExtensions int `json:"max_replan_extensions" toml:"max_replan_extensions"`
	// StepRetryInterval bounds the retry sweep for semaphore-blocked
	// ready steps (usability remediation 02-routing/04, W12/F-ORCH-28),
	// in seconds: a wave that blocks with no in-flight steps never
	// receives a completion event, so without a bounded timer those
	// steps hang forever. Default 15; 0 disables the ticker (legacy
	// event-driven-only reschedule).
	StepRetryInterval int `json:"step_retry_interval" toml:"step_retry_interval"`
	// ClassifierFailFast disables classifier alias rotation: when true,
	// the intent analyzer fails the turn with the primary classifier's
	// error instead of rotating to weaker alias members. Default false —
	// production keeps rotation; exists to make classifier failures
	// honest during testing/iteration.
	ClassifierFailFast bool `json:"classifier_fail_fast" toml:"classifier_fail_fast"`
	// ClassifierBootFailFast gates daemon startup on classifier-runtime
	// health (F-D8): when true (the default), a LOCAL SPAWNED runtime in
	// the classifier chain (models.json5 classifier_model / classifier
	// alias members carrying a lifecycle block) that is not healthy after
	// its configured health window is a FATAL boot failure — the daemon
	// logs an ERROR naming the endpoint, model path and spawn command,
	// then exits non-zero. An unhealthy classifier at boot is a platform
	// failure, not a degradation to tolerate. Set false to skip the gate
	// (e.g. classifier endpoint provided externally and started out of
	// band). Cloud-only classifier chains (no local runtime) never trip
	// the gate regardless of this setting.
	ClassifierBootFailFast bool `json:"classifier_boot_fail_fast" toml:"classifier_boot_fail_fast"`
	// TrivialFastLane (04-clutter/02, F-ORCH-5): routes simple
	// interrogatives/arithmetic ("What is 2+2? Answer briefly.") straight
	// to the chat lane before the LLM classifier verdict is consumed --
	// no task row, one brief reply. The lane is a CLASSIFICATION
	// shortcut inside the same classify -> RouteToAgent chain: it never
	// bypasses sanitization, session binding, or the security fence.
	// Artifact verbs (create/write/fix/plan/...) still task-route.
	// Default true (Q2 ratified at dispatch); false = byte-identical
	// legacy classification.
	TrivialFastLane bool `json:"trivial_fast_lane" toml:"trivial_fast_lane"`
	// TaskApprovalStepThreshold (06-planning/03, master Q1): the
	// minimum number of planned steps that triggers the planner's
	// approval gate. Default 5 (the historical default, preserved
	// THROUGH config); 0 DISABLES the gate -- the planner must never
	// resurrect a configured 0 into the default.
	TaskApprovalStepThreshold int `json:"task_approval_step_threshold" toml:"task_approval_step_threshold"`
	// Prefilter configures the Stage-0 embedding prefilter
	// (classifier-observability follow-up): embed the input, cosine-match
	// against labeled intent centroids, and route directly when confident
	// — skipping the analyzer + router LLM calls entirely. Default
	// disabled; when enabled but the centroids file is missing, the
	// prefilter is inert and all traffic flows through the LLM path
	// unchanged.
	Prefilter ClassifierPrefilterConfig `json:"classifier_prefilter" toml:"classifier_prefilter"`
	// Classifier configures LLM intent-classifier ancillary gates that are
	// not part of the Stage-0 prefilter. Currently only the one-way
	// session-state upgrade (docs/plans/quickplan-session-upgrade/): when
	// enabled, a boundary-lane verdict upgrades to quickplan at dispatch
	// time if the session holds an approved/executing plan or active
	// tracked tasks. Session evidence is never a classifier feature and
	// never downgrades a verdict. Default false = byte-identical legacy
	// behavior; the gate itself lives in internal/agent/session_state_gate.go.
	Classifier ClassifierConfig `json:"classifier" toml:"classifier"`
	// SessionDrift configures the session drift detector (issue #41): a
	// temporal anomaly check on the per-session intent-embedding stream.
	// Default off, log-only — the established first production mode.
	SessionDrift SessionDriftConfig `json:"session_drift" toml:"session_drift"`
	// BurstDetection configures the tool-failure burst detector (issue
	// #43): a temporal anomaly check on the per-session dispatch outcome
	// stream. Default off, log-only.
	BurstDetection BurstDetectionConfig `json:"burst_detection" toml:"burst_detection"`
	// TurnWatchdog configures the async-turn liveness reaper
	// (async-turn-migration leaf 06): a periodic pass marks submitted
	// turns that stopped making progress as failed (turn.terminal
	// handler_case=turn_reaped) so every submitted turn eventually
	// reaches a terminal state. Liveness-based and workload-independent —
	// it replaces the old static task-wait semantics for async turns.
	TurnWatchdog TurnWatchdogConfig `json:"turn_watchdog" toml:"turn_watchdog"`
	// SyncChatEnabled is the legacy blocking-chat opt-in (async-turn-
	// migration leaf 07). Default FALSE: task-dispatched turns always
	// ack immediately (chat.submit) and results arrive via turn.terminal.
	// When true, task-dispatched turns block the chat RPC up to the 110s
	// sync-wait ceiling and may return the "still running" stub — kept
	// only so un-migrated external integrations keep working during the
	// migration tail. The meept-bench source special-case ALSO requires
	// this flag; under the default it is async like every other client.
	SyncChatEnabled bool `json:"sync_chat_enabled" toml:"sync_chat_enabled"`
	// SyncWaitStall bounds the legacy sync wait by INACTIVITY instead of
	// fixed elapsed time (stall-based sync-wait ceiling): each 2s poll of
	// the task store compares the task state and the step set against the
	// previous poll; any change resets the progress timer. When no change
	// is seen for longer than this duration the wait returns the degraded
	// still-running reply (best APPROVED/completed step result first).
	// Default 0 = stall detection ENABLED with a 30m hard cap
	// (sync_wait_max). Explicitly setting a negative value selects the
	// legacy behavior: a fixed 110s elapsed ceiling (byte-identical with
	// the pre-stall implementation), regardless of sync_wait_max.
	SyncWaitStall time.Duration `json:"sync_wait_stall" toml:"sync_wait_stall"`
	// SyncWaitMax is the hard elapsed cap for the legacy sync wait when
	// stall detection is enabled. The wait returns the same degraded reply
	// at the cap even if the task keeps visibly progressing. Default 30m.
	// NOTE: raising this above ~110s brings the legacy path back under the
	// chat proxy's fixed timeout (internal/rpc/proxy.go registers "chat"
	// with max(120s, this value + 15s)) — the proxy is bumped to match, so
	// the graceful reply still lands before any transport timeout.
	SyncWaitMax time.Duration `json:"sync_wait_max" toml:"sync_wait_max"`
}

// TurnWatchdogConfig is the liveness-reaper knob block (async-turn-
// migration leaf 06). Enabled defaults TRUE — without a reaper a vanished
// turn would leave its client waiting forever, which is the silent-death
// failure mode this leaf exists to close. Zero IntervalSeconds maps to 30,
// zero StaleAfterSeconds maps to 600 (normalized in DefaultConfig) — 600s tolerates a legitimate silent LLM+tool stretch (a single multi-minute step emits no intermediate events; the bench gate showed 2-minute silent steps are routine).
type TurnWatchdogConfig struct {
	// Enabled turns on the reaper. Default true.
	Enabled bool `json:"enabled" toml:"enabled"`
	// IntervalSeconds is the seconds between reap passes. 0 → 30.
	IntervalSeconds int `json:"interval_seconds" toml:"interval_seconds"`
	// StaleAfterSeconds is how long a turn must go without progress
	// before it is reaped as failed. 0 → 120.
	StaleAfterSeconds int `json:"stale_after_seconds" toml:"stale_after_seconds"`
}

// ClassifierConfig configures LLM intent-classifier ancillary gates that
// are not part of the Stage-0 embedding prefilter.
type ClassifierConfig struct {
	// SessionStateUpgrade enables the one-way session-evidence upgrade to
	// quickplan at dispatch time (docs/plans/quickplan-session-upgrade/):
	// when an LLM verdict lands in a boundary lane (code/plan/review/
	// debug/git/analyze) AND the session holds quickplan-shaped state
	// (approved/executing plan, active tracked tasks) AND the input
	// carries lexical orchestration evidence, the verdict upgrades to
	// quickplan. One-way: session evidence never downgrades a quickplan
	// verdict. Default false = byte-identical legacy behavior.
	SessionStateUpgrade bool `json:"session_state_upgrade" toml:"session_state_upgrade"`
}

// ClassifierPrefilterConfig configures the Stage-0 embedding prefilter in
// ClassifyAndRoute. The prefilter embeds the user input via an
// OpenAI-compatible /v1/embeddings endpoint (served locally, e.g. the
// Qwen3-Embedding weights under /Volumes/LLMs) and matches it against
// per-intent centroids built from testdata/eval/classifier-test-corpus.json5
// (scripts/build_prefilter_centroids.py). A cosine score at or above
// Threshold routes directly — no analyzer, no router LLM call. Lower scores
// fall through to the existing LLM classification chain unchanged, so a
// downed embedding server or missing centroids never degrade routing.
type ClassifierPrefilterConfig struct {
	// Enabled turns on the Stage-0 prefilter. Default false.
	Enabled bool `json:"enabled" toml:"enabled"`
	// BaseURL is the OpenAI-compatible embeddings root, e.g.
	// "http://127.0.0.1:8090/v1". Required when Enabled.
	BaseURL string `json:"base_url" toml:"base_url"`
	// Model is the model id sent in the embeddings request.
	Model string `json:"model" toml:"model"`
	// Dimension is the expected embedding size (Qwen3-Embedding-0.6B: 1024).
	// 0 disables the dimension check.
	Dimension int `json:"dimension" toml:"dimension"`
	// Threshold is the minimum cosine similarity for a direct route.
	// 0 uses the built-in default (0.70). In kNN mode this gates which
	// neighbors may vote; the vote itself requires full unanimity. The
	// centroid head ignores it (see centroid_floor/centroid_margin).
	Threshold float64 `json:"threshold" toml:"threshold"`
	// Head selects the Stage-0 decision algorithm (issue #34, campaign
	// iter-16 champion): "" or "knn" keeps the shipped k=5 unanimity
	// kNN gate (byte-identical legacy behavior); "centroid" runs the
	// centroid cosine-similarity gate — per-intent centroids built from
	// the loaded example vectors (normalized, mean, re-normalized with
	// the 1e-12 guard, exactly iter16_cascade3.py:103-106), accept iff
	// top centroid score >= CentroidFloor AND top1-top2 margin >=
	// CentroidMargin. Unknown values normalize to "knn" (fail safe).
	Head string `json:"head" toml:"head"`
	// CentroidFloor is the minimum centroid cosine score to route in
	// centroid mode. 0 uses the campaign champion default (0.60).
	CentroidFloor float64 `json:"centroid_floor" toml:"centroid_floor"`
	// CentroidMargin is the minimum top1-top2 centroid-score gap to
	// route in centroid mode. 0 uses the campaign champion default
	// (0.030).
	CentroidMargin float64 `json:"centroid_margin" toml:"centroid_margin"`
	// AssertOnly turns the prefilter into a silent observer: Match still
	// runs and logs its verdict (method/classification agreement data in
	// the daemon log), but the dispatcher ALWAYS falls through to the LLM
	// chain regardless of the verdict. Zero routing risk; the intended
	// first production mode per HANDOFF-STAGE0.md §9 while real-traffic
	// precision is being measured. Default false.
	AssertOnly bool `json:"assert_only" toml:"assert_only"`
	// CentroidsPath is the centroid store produced by
	// scripts/build_prefilter_centroids.py. Empty defaults to
	// ~/.meept/classifier_prefilter_centroids.json.
	CentroidsPath string `json:"centroids_path" toml:"centroids_path"`
	// TimeoutSeconds bounds each embeddings call. 0 uses the built-in
	// default (2s). The prefilter must never stall a turn: on timeout or
	// error it returns no match and the LLM chain takes over.
	TimeoutSeconds int `json:"timeout_seconds" toml:"timeout_seconds"`
	// VetoPath is the tfidf-veto model produced by
	// scripts/build_tfidf_veto.py. When set and loadable, Door-1 routes
	// require the veto model's top intent to agree with the kNN winner;
	// disagreement falls through to the LLM chain. Empty disables the
	// veto (Door 1 routes on the kNN vote alone — legacy behavior).
	VetoPath string `json:"veto_path" toml:"veto_path"`
	// EmbedHealthCheck guards the prefilter against a degraded embedding
	// pipeline (meept issue #42): when active, the input embedding is
	// scored against a fixed reference set before the kNN vote and a
	// degraded/unfamiliar embedding falls through to the LLM chain.
	EmbedHealthCheck EmbedHealthCheckConfig `json:"embed_health_check" toml:"embed_health_check"`
}

// SessionDriftConfig configures the session drift detector (meept issue
// #41): a temporal anomaly check on the per-session intent-embedding
// stream. The detector watches the sequence of embeddings a session
// produces and raises a signal when the current window deviates from the
// prior trajectory, so the dispatcher can re-run the full classification
// chain instead of trusting a per-message verdict.
type SessionDriftConfig struct {
	// Enabled turns on the drift detector. Default false.
	Enabled bool `json:"enabled" toml:"enabled"`
	// WindowSize is the length of the rolling embedding window, in
	// turns. 0 uses the built-in default.
	WindowSize int `json:"window_size" toml:"window_size"`
	// Threshold is the anomaly score above which drift is signaled.
	// 0 uses the built-in default.
	Threshold float64 `json:"threshold" toml:"threshold"`
	// LogOnly makes the signal observational: drift is logged but never
	// changes routing. Default true — the established first
	// production mode (assert_only / log-only) until precision is
	// measured on real traffic.
	LogOnly bool `json:"log_only" toml:"log_only"`
}

// BurstDetectionConfig configures the tool-failure burst detector (meept
// issue #43): a temporal anomaly check on the per-session dispatch outcome
// stream. The detector watches resolved outcomes (ok / corrected /
// failed_replan) and raises a signal when the failure pattern shifts,
// for the dispatcher to consider a replan or model switch.
type BurstDetectionConfig struct {
	// Enabled turns on the burst detector. Default false.
	Enabled bool `json:"enabled" toml:"enabled"`
	// WindowSize is the length of the rolling outcome window, in
	// turns. 0 uses the built-in default.
	WindowSize int `json:"window_size" toml:"window_size"`
	// Threshold is the anomaly score above which a burst is signaled.
	// 0 uses the built-in default.
	Threshold float64 `json:"threshold" toml:"threshold"`
	// LogOnly makes the signal observational: bursts are logged but
	// never trigger replans. Default true.
	LogOnly bool `json:"log_only" toml:"log_only"`
}

// EmbedHealthCheckConfig configures the embedding-pipeline health gate
// (issue #42). The check is pure Go and deterministic: cosine distance from
// the incoming embedding to the nearest vector in a fixed reference set of
// known-good embeddings, compared to a 95th-percentile threshold calibrated
// from the reference itself. Unhealthy => the prefilter abstains and the
// full LLM chain runs (fail safe: the check can only skip prefilter work,
// never enable a confident route on garbage).
type EmbedHealthCheckConfig struct {
	// Enabled turns on the health gate inside the prefilter. Default
	// true in the shipped config: the check has no network dependency
	// and is inert (never blocks) when ReferencePath is absent.
	Enabled bool `json:"enabled" toml:"enabled"`
	// ReferencePath is the JSON file of known-good embeddings
	// ([[float,...],...]) produced by tools/build_embed_health_ref.py
	// from the prefilter centroid store. Empty defaults to
	// ~/.meept/embed_health_reference.json. A missing file leaves the
	// check inert (logged once at startup).
	ReferencePath string `json:"reference_path" toml:"reference_path"`
}

// EvalConfig holds eval-harness settings (harness-eval leaf 15, contract:
// two-layer flags). When Enabled is false, production behavior is unchanged
// — gates still follow each AGENT.md's gate.command. The ablation knobs are
// for eval runs and model-swap experiments; they are not a user-facing off
// switch for security (the isolation flag only affects spawn context, never
// fence/tirith).
type EvalConfig struct {
	// Enabled gates eval-run recording and the metrics observer.
	Enabled bool `json:"enabled"    toml:"enabled"`
	// Gates enables the roster coder-gate during eval runs (default on when
	// eval.enabled; AGENT.md gate.command still decides whether a gate runs
	// at all).
	Gates bool `json:"gates"      toml:"gates"`
	// StatusBar enables the [status] prompt block during eval runs.
	StatusBar bool `json:"status_bar" toml:"status_bar"`
	// Isolation enables ArtifactOnly spawn context during eval runs. This
	// flag can NEVER disable isolation — false falls back to the default
	// ArtifactOnly behavior; it cannot enable SharedTranscript.
	Isolation bool `json:"isolation"  toml:"isolation"`
}

// Validate checks the [eval] config for impossible values.
func (c *EvalConfig) Validate() error {
	return nil
}

// ShadowConfig holds shadow training settings.
type ShadowConfig struct {
	Enabled   bool                  `json:"enabled"   toml:"enabled"`
	DataDir   string                `json:"data_dir"  toml:"data_dir"`
	Shadowing ShadowShadowingConfig `json:"shadowing" toml:"shadowing"`
	Teacher   ShadowTeacherConfig   `json:"teacher"   toml:"teacher"`
	Quality   ShadowQualityConfig   `json:"quality"   toml:"quality"`
	Examples  ShadowExamplesConfig  `json:"examples"  toml:"examples"`
	Export    ShadowExportConfig    `json:"export"    toml:"export"`
	Adapters  ShadowAdaptersConfig  `json:"adapters"  toml:"adapters"`
}

// ShadowShadowingConfig controls when and how responses are shadowed.
type ShadowShadowingConfig struct {
	Mode          string   `json:"mode"           toml:"mode"`
	MinComplexity string   `json:"min_complexity" toml:"min_complexity"`
	Domains       []string `json:"domains"        toml:"domains"`
	TaskTypes     []string `json:"task_types"     toml:"task_types"`
	SampleRate    float64  `json:"sample_rate"    toml:"sample_rate"`
	QueueSize     int      `json:"queue_size"     toml:"queue_size"`
	WorkerCount   int      `json:"worker_count"   toml:"worker_count"`
}

// ShadowTeacherConfig configures the teacher model.
type ShadowTeacherConfig struct {
	Model             string  `json:"model"               toml:"model"`
	FallbackModel     string  `json:"fallback_model"      toml:"fallback_model"`
	Temperature       float64 `json:"temperature"         toml:"temperature"`
	MaxTokens         int     `json:"max_tokens"          toml:"max_tokens"`
	TimeoutSeconds    int     `json:"timeout_seconds"     toml:"timeout_seconds"`
	MaxDailyQueries   int     `json:"max_daily_queries"   toml:"max_daily_queries"`
	MaxDailyCost      float64 `json:"max_daily_cost"      toml:"max_daily_cost"`
	RequestsPerMinute int     `json:"requests_per_minute" toml:"requests_per_minute"`
}

// ShadowQualityConfig configures quality scoring.
type ShadowQualityConfig struct {
	Method               string                       `json:"method"                 toml:"method"`
	HighQualityThreshold float64                      `json:"high_quality_threshold" toml:"high_quality_threshold"`
	TrainableThreshold   float64                      `json:"trainable_threshold"    toml:"trainable_threshold"`
	PreferenceMargin     float64                      `json:"preference_margin"      toml:"preference_margin"`
	HeuristicWeights     ShadowHeuristicWeightsConfig `json:"heuristic_weights"      toml:"heuristic_weights"`
	EvalPromptTemplate   string                       `json:"eval_prompt_template"   toml:"eval_prompt_template"`
}

// ShadowHeuristicWeightsConfig defines scoring dimension weights.
type ShadowHeuristicWeightsConfig struct {
	Relevance    float64 `json:"relevance"    toml:"relevance"`
	Completeness float64 `json:"completeness" toml:"completeness"`
	Correctness  float64 `json:"correctness"  toml:"correctness"`
	Style        float64 `json:"style"        toml:"style"`
}

// ShadowExamplesConfig configures few-shot example management.
type ShadowExamplesConfig struct {
	Enabled          bool    `json:"enabled"            toml:"enabled"`
	MaxPerCategory   int     `json:"max_per_category"   toml:"max_per_category"`
	MinQuality       float64 `json:"min_quality"        toml:"min_quality"`
	DefaultCount     int     `json:"default_count"      toml:"default_count"`
	MaxCount         int     `json:"max_count"          toml:"max_count"`
	SimilarityWeight float64 `json:"similarity_weight"  toml:"similarity_weight"`
	RecencyWeight    float64 `json:"recency_weight"     toml:"recency_weight"`
	QualityWeight    float64 `json:"quality_weight"     toml:"quality_weight"`
	MaxContextTokens int     `json:"max_context_tokens" toml:"max_context_tokens"`
}

// ShadowExportConfig configures training data export.
type ShadowExportConfig struct {
	OutputDir                string   `json:"output_dir"                 toml:"output_dir"`
	Formats                  []string `json:"formats"                    toml:"formats"`
	MinRecords               int      `json:"min_records"                toml:"min_records"`
	IncludeLowQuality        bool     `json:"include_low_quality"        toml:"include_low_quality"`
	Deduplicate              bool     `json:"deduplicate"                toml:"deduplicate"`
	DedupSimilarityThreshold float64  `json:"dedup_similarity_threshold" toml:"dedup_similarity_threshold"`
}

// ShadowAdaptersConfig configures adapter management.
type ShadowAdaptersConfig struct {
	Enabled        bool             `json:"enabled"         toml:"enabled"`
	OllamaEndpoint string           `json:"ollama_endpoint" toml:"ollama_endpoint"`
	AutoTrain      bool             `json:"auto_train"      toml:"auto_train"`
	TrainThreshold int              `json:"train_threshold" toml:"train_threshold"`
	TrainSchedule  string           `json:"train_schedule"  toml:"train_schedule"`
	AdapterDir     string           `json:"adapter_dir"     toml:"adapter_dir"`
	LoRA           ShadowLoRAConfig `json:"lora"            toml:"lora"`
	DPO            ShadowDPOConfig  `json:"dpo"             toml:"dpo"`

	// HotSwapEnabled controls whether activated adapters are hot-swapped into
	// the serving LLM client via the Ollama activator + agent-loop callback.
	// When false, ActivateAdapter only flips the DB flag. Default true.
	HotSwapEnabled bool `json:"hot_swap_enabled" toml:"hot_swap_enabled"`

	// EvalThreshold is the minimum eval score a TrainingRun must achieve
	// before its adapter can be activated. 0.0 disables the gate. Default 0.7.
	EvalThreshold float64 `json:"eval_threshold" toml:"eval_threshold"`
}

// ShadowLoRAConfig configures LoRA training parameters.
type ShadowLoRAConfig struct {
	Rank                 int      `json:"rank"                  toml:"rank"`
	Alpha                int      `json:"alpha"                 toml:"alpha"`
	Dropout              float64  `json:"dropout"               toml:"dropout"`
	TargetModules        []string `json:"target_modules"        toml:"target_modules"`
	LearningRate         float64  `json:"learning_rate"         toml:"learning_rate"`
	Epochs               int      `json:"epochs"                toml:"epochs"`
	BatchSize            int      `json:"batch_size"            toml:"batch_size"`
	GradientAccumulation int      `json:"gradient_accumulation" toml:"gradient_accumulation"`
	WarmupRatio          float64  `json:"warmup_ratio"          toml:"warmup_ratio"`
	MaxGradNorm          float64  `json:"max_grad_norm"         toml:"max_grad_norm"`
}

// ShadowDPOConfig configures DPO training parameters.
type ShadowDPOConfig struct {
	Beta     float64 `json:"beta"      toml:"beta"`
	LossType string  `json:"loss_type" toml:"loss_type"`
}
