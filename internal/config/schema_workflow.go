package config

import (
	"fmt"
	"path/filepath"
	"time"
)

// BotsConfig holds configuration for the persistent bot framework.
type BotsConfig struct {
	Enabled                     bool   `json:"enabled" toml:"enabled"`
	DataDir                     string `json:"data_dir" toml:"data_dir"`
	MaxConcurrentBots           int    `json:"max_concurrent_bots" toml:"max_concurrent_bots"`
	DefaultDailyBudgetCents     int    `json:"default_daily_budget_cents" toml:"default_daily_budget_cents"`
	AutoPauseOnConsecutiveFails int    `json:"auto_pause_on_consecutive_failures" toml:"auto_pause_on_consecutive_failures"`
	WebhookEnabled              bool   `json:"webhook_enabled" toml:"webhook_enabled"`
}

// EmployeesConfig configures the AI Employee framework. The employee layer
// wraps the existing bot persistence/runtime with a constitution, goal loop,
// and enforcement engine. See docs/workflows/employees.md for the full
// feature spec and docs/superpowers/specs/2026-06-23-ai-employee-design.md
// for the design rationale.
type EmployeesConfig struct {
	// Enabled turns on the employee layer. When true, bots loaded from
	// ~/.meept/bots/ must carry a constitution or the loader refuses to
	// start them. When false, the legacy bot runtime is used as-is.
	Enabled bool `json:"enabled" toml:"enabled"`

	// Audit configures the constitution enforcement engine.
	Audit EmployeesAuditConfig `json:"audit" toml:"audit"`

	// AutoPause controls when an employee is automatically paused by the
	// enforcement engine. A paused employee cannot self-resume; only an
	// operator can call `meept agents resume <id>`.
	AutoPause EmployeesAutoPauseConfig `json:"auto_pause" toml:"auto_pause"`

	// Defaults holds per-aspect defaults merged under each employee's own
	// definition. Currently only gate is defined.
	Defaults EmployeesDefaultsConfig `json:"defaults" toml:"defaults"`

	// GoalAutoAdvance gates the autonomous round-driver continuation loop
	// (dsh-convergence C4c/leaf 03). When true (the default, the leaf's
	// zero-human-turns contract), the driver reserves and triggers round
	// N+1 itself whenever an armed goal settles under its round cap;
	// goals still auto-block at the cap with code "round-limit". When
	// false, rounds advance only through the manual
	// agents.goals.round.advance RPC/CLI surface.
	GoalAutoAdvance *bool `json:"goal_auto_advance,omitempty" toml:"goal_auto_advance"`
}

// GoalAutoAdvanceEnabled reports the resolved goal_auto_advance value: true
// unless explicitly set false (the leaf contract default is autonomous).
func (c *EmployeesConfig) GoalAutoAdvanceEnabled() bool {
	if c == nil || c.GoalAutoAdvance == nil {
		return true
	}
	return *c.GoalAutoAdvance
}

// EmployeesDefaultsConfig carries employee-layer default blocks.
type EmployeesDefaultsConfig struct {
	// Gate configures the default quality gate (completion check) for all
	// employees/goals that do not declare their own gate.command. An empty
	// Command means no gate (legacy model-judgment-only completion).
	Gate EmployeesGateConfig `json:"gate" toml:"gate"`
}

// EmployeesGateConfig mirrors the quality-gate settings in
// internal/employee.GateConfig. It lives in the config package to avoid an
// import from config → employee; the Manager translates between the two
// shapes. See docs/workflows/employees.md ("Quality gate").
type EmployeesGateConfig struct {
	// Enabled is the global kill switch for quality gates. When false
	// (the default), no completion gate runs even if a command is set
	// on a goal or in this defaults block. When true, a non-empty
	// Command on the goal (or this default) is executed before a goal
	// may be marked complete.
	Enabled bool `json:"enabled" toml:"enabled"`
	// Command is the shell command run in the employee's project directory.
	// Exit 0 passes; anything else fails. Empty = no gate (legacy).
	Command string `json:"command" toml:"command"`
	// TimeoutSeconds kills the gate command after this many seconds.
	// Zero/negative = 300.
	TimeoutSeconds int `json:"timeout_seconds" toml:"timeout_seconds"`
	// SkipWhenUnchanged skips re-running a previously failed gate when the
	// workspace (git status + HEAD) hash is unchanged since the failure.
	SkipWhenUnchanged bool `json:"skip_when_unchanged" toml:"skip_when_unchanged"`
}

// Validate validates the EmployeesConfig.
func (c *EmployeesConfig) Validate() error {
	// Validate audit config
	if err := c.Audit.Validate(); err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	return nil
}

// Validate validates the EmployeesAuditConfig.
func (c *EmployeesAuditConfig) Validate() error {
	// Validate drift threshold is 0-1
	if c.DriftPauseThreshold < 0 || c.DriftPauseThreshold > 1 {
		return fmt.Errorf("drift_pause_threshold must be between 0 and 1, got %f", c.DriftPauseThreshold)
	}
	return nil
}

// EmployeesAuditConfig configures the constitution audit checkpoints
// (post-turn and periodic). The pre-exec gate is always on when the
// employee layer is enabled; these settings only affect the LLM-based
// audit checkpoints.
type EmployeesAuditConfig struct {
	// Model is the alias (from config/models.json5) used for the post-turn
	// and periodic audits. Small models are recommended to keep audit cost
	// low relative to the employee's working model. When empty (the default),
	// the daemon falls back to the top-level small_model, then default_model.
	Model string `json:"model" toml:"model"`

	// PeriodicInterval is the global default cadence for the periodic
	// bulk audit (Checkpoint 3). Per-employee AssessmentInterval overrides
	// this for the GoalLoop; this value is used when the employee doesn't
	// declare its own interval.
	PeriodicInterval time.Duration `json:"periodic_interval" toml:"periodic_interval"`

	// DriftPauseThreshold is the drift score (0.0-1.0) above which the
	// periodic auditor auto-pauses the employee. Drift measures slow
	// divergence from the constitution across many turns; a single
	// turn can't trigger it.
	DriftPauseThreshold float64 `json:"drift_pause_threshold" toml:"drift_pause_threshold"`

	// FindingsRetentionDays controls how long audit findings are kept in
	// SQLite before being archived. Older findings are pruned by a
	// scheduler job.
	FindingsRetentionDays int `json:"findings_retention_days" toml:"findings_retention_days"`

	// ApprovalTimeout is the duration after which a plan stuck in
	// PendingApproval is auto-rejected (spec line 591). Default: 168h.
	ApprovalTimeout time.Duration `json:"approval_timeout" toml:"approval_timeout"`
}

// EmployeesAutoPauseConfig controls the auto-pause policy. When any of
// these conditions fire and the corresponding flag is true, the employee
// is paused and an audit finding is written at the critical severity.
type EmployeesAutoPauseConfig struct {
	// OnCriticalFinding pauses when the post-turn or periodic auditor
	// emits a finding at "critical" severity.
	OnCriticalFinding bool `json:"on_critical_finding" toml:"on_critical_finding"`

	// OnDrift pauses when the periodic auditor's drift score exceeds
	// Audit.DriftPauseThreshold.
	OnDrift bool `json:"on_drift" toml:"on_drift"`

	// OnNeverViolation pauses when the pre-exec gate or post-turn auditor
	// detects a violation of a constitution's "never" rules.
	OnNeverViolation bool `json:"on_never_violation" toml:"on_never_violation"`

	// RequireOperatorResume prevents an employee from resuming itself
	// after an auto-pause. Only an explicit `meept agents resume <id>`
	// from an operator clears the pause.
	RequireOperatorResume bool `json:"require_operator_resume" toml:"require_operator_resume"`
}

// PlansConfig holds configuration for the plan system.
type PlansConfig struct {
	Mode         string                  `json:"mode"          toml:"mode"`
	Threshold    PlansThresholdConfig    `json:"threshold"     toml:"threshold"`
	Storage      PlansStorageConfig      `json:"storage"       toml:"storage"`
	Approval     PlansApprovalConfig     `json:"approval"      toml:"approval"`
	Confirmation PlansConfirmationConfig `json:"confirmation"  toml:"confirmation"`

	// ParallelPhases enables frontier-based phase dispatch: multiple
	// plan phases run concurrently when their Produces/Consumes
	// dependencies allow. Default false = strict serial phases
	// (legacy behavior). Meaningful parallelism requires plans whose
	// phases declare Produces/Consumes artifacts. See
	// docs/workflows/agent-orchestration.md (phase frontier section).
	ParallelPhases bool `json:"parallel_phases" toml:"parallel_phases"`

	// Draft→seal→compile planning pipeline (default false;
	// legacy JSON spec_plan path used when false). See
	// docs/workflows/agent-orchestration.md (plan compiler pipeline
	// section).
	PlanCompilerEnabled bool `json:"plan_compiler_enabled" toml:"plan_compiler_enabled"`

	// ComplexMaxCritiqueRounds caps the draft-critique-refine rounds the
	// TierComplex critique loop runs before the draft seals with a
	// Known Risks section (tiered-iteration leaf 02). Default 2;
	// zero/negative values clamp to the default at the load boundary
	// (NormalizePlansDefaults).
	ComplexMaxCritiqueRounds int `json:"complex_max_critique_rounds" toml:"complex_max_critique_rounds"`

	// SelfSealEnabled gates the planner's autonomous self-seal
	// (tiered-iteration leaf 02; default FALSE — ships dark). False =
	// quick_plan TierComplex falls back to single-shot with a Warn and
	// plan mode runs the critique rounds then waits at the human seal
	// step. True = quick_plan TierComplex runs the full
	// draft-critique-refine flow and seals with provenance
	// "planner-self" without a human in the loop.
	SelfSealEnabled bool `json:"self_seal_enabled" toml:"self_seal_enabled"`

	// FreshCriticDisabled disables the fresh-context evidence critic
	// (plan-20261101-fresh-context-critic contract C1). Default ON per
	// the 2026-11-02 operator decision (docs/plans/20261101-fresh-
	// context-critic/master.md contract C1): an absent key decodes
	// false, which means the critic runs; an explicit true disables it.
	// A true-by-default bool cannot be expressed with an enable-named
	// field, so the knob ships in disable form.
	FreshCriticDisabled bool `json:"fresh_critic_disabled"   toml:"fresh_critic_disabled"`

	// HostileCriticDisabled disables the hostile second-pass critic on
	// a different model (plan-20261101-fresh-context-critic contract
	// C1). Default ON per the 2026-11-02 operator decision; an absent
	// key means the hostile pass runs (and still skips at runtime via
	// the C5 gate while the hostile_critic_model slot is empty or
	// same-model); an explicit true turns the pass off entirely.
	HostileCriticDisabled bool `json:"hostile_critic_disabled" toml:"hostile_critic_disabled"`

	// InterviewOptionsDisabled disables the structured interview option
	// objects (plan-20261101-fresh-context-critic contract C1). Default
	// ON per the 2026-11-02 operator decision; an explicit true falls
	// interview questions back to plain strings.
	InterviewOptionsDisabled bool `json:"interview_options_disabled" toml:"interview_options_disabled"`

	// StalledExecutingSweep bounds how long an executing plan may sit with
	// terminal-or-missing child tasks before the stalled-execution sweep
	// fails it and publishes plan.failed (leaf 10, 20261121
	// interactive-usability). Default 6h via DefaultConfig; 0 disables the
	// sweep. NormalizePlansDefaults never overwrites this field: an
	// explicit zero is a deliberate off switch, so only DefaultConfig
	// carries the 6h default and the daemon wiring passes the loaded value
	// straight through.
	StalledExecutingSweep time.Duration `json:"stalled_executing_sweep" toml:"stalled_executing_sweep"`

	// requireApprovalSet is the load-boundary sentinel distinguishing an
	// EXPLICIT approval.require_approval=false from an absent key (an
	// absent bool and a false bool decode identically). The JSON5/TOML
	// loader arms it via a post-decode hook; NormalizePlansDefaults reads
	// it: sentinel down -> default the gate ON (leaf 10 master C-6, a
	// ratified product decision); sentinel up -> the user's explicit
	// value wins untouched. Constructed-in-code configs (tests, wiring)
	// carry a down sentinel, so they too receive the true default unless
	// they set the field AND arm the sentinel through
	// ArmRequireApprovalSentinel.
	requireApprovalSet bool `json:"-" toml:"-"`
}

// ArmRequireApprovalSentinel marks a PlansConfig as carrying an EXPLICIT
// approval.require_approval value decoded from a config file. Called by the
// config loader's post-decode hook; never by feature code.
func (c *PlansConfig) ArmRequireApprovalSentinel() {
	if c == nil {
		return
	}
	c.requireApprovalSet = true
}

// NormalizePlansDefaults clamps the tiered-iteration planning knobs to
// their defaults (leaf 02 contract: a non-positive round cap means
// "default 2", never "unbounded" or "zero rounds"). Applied at the load
// boundary so every consumer sees normalized values.
//
// Leaf 10 (20261121 interactive-usability, master C-6, a ratified product
// decision): plans.approval.require_approval defaults TRUE. The sentinel
// (armed by the loader only when the config file explicitly named the key)
// separates "absent" from "false": absent/constructed configs get the
// human gate; an explicit false still wins. The evolver sink keeps its own
// unconditional override (components_wiki.go) — machine-origin plans always
// require approval regardless of this knob.
//
// StalledExecutingSweep is deliberately NOT normalized: DefaultConfig
// carries the 6h default and an explicit 0 is the documented off switch.
func NormalizePlansDefaults(c *PlansConfig) {
	if c.ComplexMaxCritiqueRounds <= 0 {
		c.ComplexMaxCritiqueRounds = 2
	}
	if !c.requireApprovalSet {
		c.Approval.RequireApproval = true
	}
}

// Validate validates the PlansConfig.
func (c *PlansConfig) Validate() error {
	// Validate mode if set
	if c.Mode != "" {
		switch c.Mode {
		case "off", "always", "threshold":
			// valid
		default:
			return fmt.Errorf("invalid mode %q: must be off, always, or threshold", c.Mode)
		}
	}
	return nil
}

// PlansThresholdConfig holds threshold-based plan triggering settings.
type PlansThresholdConfig struct {
	MinSteps           int      `json:"min_steps"            toml:"min_steps"`
	ComplexityKeywords []string `json:"complexity_keywords"  toml:"complexity_keywords"`
	AlwaysPlanIntents  []string `json:"always_plan_intents"  toml:"always_plan_intents"`
}

// PlansStorageConfig holds plan file storage settings.
type PlansStorageConfig struct {
	DefaultPath      string `json:"default_path"       toml:"default_path"`
	FilenameTemplate string `json:"filename_template"  toml:"filename_template"`
	ExternalPath     string `json:"external_path"      toml:"external_path"`
}

// PlansApprovalConfig holds plan approval workflow settings.
type PlansApprovalConfig struct {
	RequireApproval bool `json:"require_approval" toml:"require_approval"`
	AllowRevision   bool `json:"allow_revision"   toml:"allow_revision"`
	MaxRevisions    int  `json:"max_revisions"    toml:"max_revisions"`
}

// PlansConfirmationConfig holds plan confirmation settings.
type PlansConfirmationConfig struct {
	RequireSignoff bool `json:"require_signoff" toml:"require_signoff"`
}

// ProjectsConfig holds configuration for the project system.
type ProjectsConfig struct {
	Enabled       bool   `json:"enabled"                        toml:"enabled"`
	BaseDir       string `json:"base_dir"                       toml:"base_dir"`
	DefaultBranch string `json:"default_branch"                 toml:"default_branch"`
	// WorktreePerPlan is DEPRECATED (worktree-hygiene plan, contract C7):
	// it stays parseable but has no effect; config load emits one Warn
	// naming the [hygiene] block as the successor posture (see
	// warnDeprecatedConfig in config.go).
	WorktreePerPlan string `json:"worktree_per_plan"            toml:"worktree_per_plan"`
	// WorktreeIsolationThreshold is DEPRECATED (worktree-hygiene plan,
	// contract C7): it stays parseable but has no effect; config load
	// emits one Warn naming the [hygiene] block as the successor posture.
	WorktreeIsolationThreshold int  `json:"worktree_isolation_threshold"   toml:"worktree_isolation_threshold"`
	AutoDetect                 bool `json:"auto_detect"                    toml:"auto_detect"`
	// MaxWorktreesPerProject is WIRED (worktree-hygiene plan, contract
	// C7): CreateWorktree (internal/project/worktree.go) refuses creation
	// past the limit with a named error. 0 = unlimited (documented new
	// semantics; the shipped template default is 10).
	MaxWorktreesPerProject int `json:"max_worktrees_per_project"      toml:"max_worktrees_per_project"`
	// CleanupOrphanedWorktrees is WIRED as consumed-by-prune
	// (worktree-hygiene plan, contract C7): `meept worktree prune`
	// (sibling leaf 06) reads it as the auto-posture alias OR'd with
	// hygiene.PruneMergedWorktrees; the legacy startup orphan sweep in
	// internal/daemon (components_boot_session.go) also consumes it.
	CleanupOrphanedWorktrees bool `json:"cleanup_orphaned_worktrees"     toml:"cleanup_orphaned_worktrees"`
	// FenceEnabled was removed (issue #195): it had zero readers — the
	// live switch is security.fence_enabled (default-on since #137).
	// A stale [projects] fence_enabled key in an installed config is
	// now silently ignored by the tolerant loaders (no
	// DisallowUnknownFields on either the JSON5 or the TOML path).
	// AllowReadSystemPaths was removed the same way (issue #218): zero
	// readers — the live knob is security.fence_allow_read. A stale
	// projects.allow_read_system_paths key loads cleanly and is ignored.
	AutoSyncOnAttach bool `json:"auto_sync_on_attach"            toml:"auto_sync_on_attach"`
	// WorktreeRoot is WIRED (issue #318): populated from
	// hygiene.worktree_root at the daemon boot site
	// (components_boot_session.go) and consumed by CreateWorktree
	// (internal/project/worktree.go). Non-empty means worktrees are created
	// under <root>/<projectID>/<id>; empty keeps the per-project
	// <project>/.git-worktrees default byte-identical.
	WorktreeRoot string `json:"worktree_root"                   toml:"worktree_root"`
}

// ProjectRecentConfig controls the retention policy for recent project paths.
// Recents are stored in the project_recents table and pruned periodically
// via a scheduled daemon job (SchedulePruneJob).
type ProjectRecentConfig struct {
	// MaxEntries caps the number of recent paths retained (default 50).
	// Older entries beyond this cap are removed first.
	MaxEntries int `json:"max_entries" toml:"max_entries"`
	// TTLDays removes entries whose last_used_at predates now-TTLDays
	// (default 30). Set to 0 to disable TTL pruning.
	TTLDays int `json:"ttl_days" toml:"ttl_days"`
}

// CalendarConfig holds Google Calendar integration settings.
// OAuth credentials are managed via the shared OAuth device-code flow
// (see 'meept config oauth connect google-calendar').
type CalendarConfig struct {
	// Enabled turns on Google Calendar integration
	Enabled bool `json:"enabled" toml:"enabled"`
	// ClientID is the Google OAuth2 client ID (supports ${ENV_VAR} expansion)
	ClientID string `json:"client_id" toml:"client_id"`
	// ClientSecret is the Google OAuth2 client secret (supports ${ENV_VAR} expansion)
	ClientSecret string `json:"client_secret" toml:"client_secret"`
	// CalendarID is the Google Calendar ID (default: "primary")
	CalendarID string `json:"calendar_id" toml:"calendar_id"`
	// ReminderEnabled turns on the reminder watcher for upcoming events
	ReminderEnabled bool `json:"reminder_enabled" toml:"reminder_enabled"`
	// ReminderCheckInterval is how often to check for upcoming events (default: 5m).
	// time.Duration: the JSON5 loader's duration preprocessing turns quoted
	// "5m" values into nanosecond integers, so a string field breaks the
	// JSON5 write→reload round-trip.
	ReminderCheckInterval time.Duration `json:"reminder_check_interval" toml:"reminder_check_interval"`
	// ReminderAdvanceMinutes triggers reminders this many minutes before an event
	ReminderAdvanceMinutes int `json:"reminder_advance_minutes" toml:"reminder_advance_minutes"`
}

// CodeIntelConfig holds code intelligence settings (AST/LSP).
type CodeIntelConfig struct {
	// Enabled turns on code intelligence features
	Enabled bool `json:"enabled" toml:"enabled"`
	// AST holds AST parsing settings
	AST ASTConfig `json:"ast" toml:"ast"`
	// LSP holds LSP client settings
	LSP LSPConfig `json:"lsp" toml:"lsp"`
}

// ToolingConfig holds tool call serialization sidecar settings.
// Used for delegating tool call JSON encoding/decoding to a dedicated agent or service.
type ToolingConfig struct {
	// Enabled turns on the tooling sidecar (default: false)
	Enabled bool `json:"enabled" toml:"enabled"`
	// Mode is "service" (in-process) or "agent" (sidecar agent)
	Mode string `json:"mode" toml:"mode"`
	// AgentID is the agent ID to use when mode is "agent"
	AgentID string `json:"agent_id" toml:"agent_id"`
	// Model is the model override for the tooling agent (empty = default)
	Model string `json:"model" toml:"model"`
	// CacheEnabled enables caching of serialized tool calls
	CacheEnabled bool `json:"cache_enabled" toml:"cache_enabled"`
	// CacheMaxSize is the maximum number of cached serializations
	CacheMaxSize int `json:"cache_max_size" toml:"cache_max_size"`
	// CacheTTLMinutes is how long cached results remain valid
	CacheTTLMinutes int `json:"cache_ttl_minutes" toml:"cache_ttl_minutes"`
	// IncludeSchema includes JSON schema in tool call metadata
	IncludeSchema bool `json:"include_schema" toml:"include_schema"`
	// ValidateOnSerialize validates tool calls against schema before serialization
	ValidateOnSerialize bool `json:"validate_on_serialize" toml:"validate_on_serialize"`
	// LogUnknownTools logs warnings for unrecognized tool types
	LogUnknownTools bool `json:"log_unknown_tools" toml:"log_unknown_tools"`
}

// CompactionConfig configures LLM-based context compaction.
type CompactionConfig struct {
	Enabled           bool    `json:"enabled"            toml:"enabled"`
	Model             string  `json:"model"              toml:"model"`
	ReserveTokens     int     `json:"reserve_tokens"     toml:"reserve_tokens"`
	KeepRecentTokens  int     `json:"keep_recent_tokens" toml:"keep_recent_tokens"`
	MaxResponseTokens int     `json:"max_response_tokens" toml:"max_response_tokens"`
	SummaryFormat     string  `json:"summary_format"     toml:"summary_format"`
	TriggerRatio      float64 `json:"trigger_ratio"      toml:"trigger_ratio"`
	IterativeUpdates  bool    `json:"iterative_updates"  toml:"iterative_updates"`
	TrackFileOps      bool    `json:"track_file_ops"     toml:"track_file_ops"`
	TimeoutSeconds    int     `json:"timeout_seconds"    toml:"timeout_seconds"`
	// SpillEnabled turns on tool-output spilling in pruneToolOutputs: pruned
	// tool outputs are written to $MEEPT_HOME/spill/<session_id>/ and replaced
	// with a re-read pointer line instead of the irreversible truncation text.
	// Opt-in, default false (spilling is disabled unless explicitly enabled).
	SpillEnabled bool `json:"spill_enabled" toml:"spill_enabled"`
	// DecisionEnabled opts the decision-model-only compaction lane in
	// (decision-model tree, leaf 04): each history entry is scored by the
	// decision model and entries below DecisionKeepBar are dropped verbatim.
	// Default false — the existing summarizer stays the default lane, and
	// with no decision_model configured this knob is ignored entirely.
	DecisionEnabled bool `json:"decision_enabled" toml:"decision_enabled"`
	// DecisionKeepBar is the score (0-4 rubric) a history entry must reach
	// to survive decision-model compaction. Default 2.
	DecisionKeepBar int `json:"decision_keep_bar" toml:"decision_keep_bar"`
	// Progressive configures the background progressive summarizer lane
	// (context-engineering C6): a turn.terminal subscriber snapshots the
	// completed turn range and summarizes it in the BACKGROUND (max 1
	// in-flight, replace-discard), so the foreground turn never waits.
	// Opt-in — Enabled false by default (byte-identical pre-lane behavior).
	Progressive ProgressiveConfig `json:"progressive" toml:"progressive"`
}

// ProgressiveConfig is the [compaction.progressive] block (C6). Defaults
// mirror llm.DefaultProgressiveConfig (the APEC best config); the internal
// type lives in internal/llm so the config package never imports llm
// (import-direction rule, same split as the budget tables).
type ProgressiveConfig struct {
	// Enabled opts the background summarizer lane in. Default false.
	Enabled bool `json:"enabled" toml:"enabled"`
	// TauSoft is the context-usage fraction above which the lane may
	// launch a background segment. Default 0.5.
	TauSoft float64 `json:"tau_soft" toml:"tau_soft"`
	// TauHard is the fraction at which the loop falls back to the
	// SYNCHRONOUS full compaction when no READY block exists. Default 0.9.
	TauHard float64 `json:"tau_hard" toml:"tau_hard"`
	// SummaryCapTokens caps the accepted summary size. Default 40000.
	SummaryCapTokens int `json:"summary_cap_tokens" toml:"summary_cap_tokens"`
	// TailBudgetTokens is the token budget reserved for the windowed
	// tail. Default 20000.
	TailBudgetTokens int `json:"tail_budget_tokens" toml:"tail_budget_tokens"`
	// PrefixSoftCapTokens is the accumulated-prefix soft cap at which the
	// lane stops launching segments and rolls the epoch. Default 136000.
	PrefixSoftCapTokens int `json:"prefix_soft_cap_tokens" toml:"prefix_soft_cap_tokens"`
	// MaxInflight caps concurrent background jobs. Default 1.
	MaxInflight int `json:"max_inflight" toml:"max_inflight"`
}

// SpillConfig configures the tool-output spill store under
// $MEEPT_HOME/spill/ (written by the compactor when compaction.spill_enabled
// is true; swept by the spill retention sweep).
type SpillConfig struct {
	// RetentionDays is how long spilled tool outputs are kept before the
	// retention sweep deletes them. Default 30. Consumed by the spill
	// retention sweep (plans/context-reduction/08-spill-retention.md).
	RetentionDays int `json:"retention_days" toml:"retention_days"`
}

// AuditLogConfig configures retention of the tamper-evident audit hash
// chain (internal/auditlog; plans/20261218-review-hardening leaf 05,
// finding H). The daily retention loop prunes rows older than
// RetentionDays AND beyond the newest KeepLast, anchoring the pruned tail
// with a chain_checkpoint record.
type AuditLogConfig struct {
	// RetentionDays is how long audit chain records are kept. <= 0 disables
	// the prune sweep entirely (keep forever). Default 90.
	RetentionDays int `json:"retention_days" toml:"retention_days"`
	// KeepLast is the minimum number of newest records the prune always
	// spares, regardless of age. <= 0 disables the prune sweep. Default
	// 10000.
	KeepLast int `json:"keep_last" toml:"keep_last"`
}

// SessionConfig holds session persistence and branching settings.
type SessionConfig struct {
	// Persistence enables session restore from SQLite on startup.
	Persistence bool `json:"persistence" toml:"persistence"`
	// Branching enables conversation branching (legacy flag, superseded by BranchesEnabled).
	Branching bool `json:"branching" toml:"branching"`
	// BranchSummaryThreshold is the minimum abandoned messages before summarization.
	BranchSummaryThreshold int `json:"branch_summary_threshold" toml:"branch_summary_threshold"`
	// RestoreMessageLimit is the maximum messages to restore (0 = all).
	RestoreMessageLimit int `json:"restore_message_limit" toml:"restore_message_limit"`
	// MaxBranches limits the number of branches per session.
	MaxBranches int `json:"max_branches" toml:"max_branches"`
	// AutoFork enables automatic forking on context overflow.
	// Values: "never", "ask", "always"
	AutoFork string `json:"auto_fork" toml:"auto_fork"`
	// Compaction enables automatic context compaction.
	Compaction bool `json:"compaction" toml:"compaction"`
	// CompactionThreshold is the token count that triggers compaction.
	CompactionThreshold int `json:"compaction_threshold" toml:"compaction_threshold"`
	// CompactionTargetRatio is the target context ratio after compaction.
	CompactionTargetRatio float64 `json:"compaction_target_ratio" toml:"compaction_target_ratio"`

	// BranchesEnabled controls whether the legacy branch feature is available.
	// Default false (branches deprecated in favor of threads). When false,
	// BranchManager.NavigateToBranch returns an error. Tests that exercise
	// branching must opt in by setting this to true.
	BranchesEnabled bool `json:"branches_enabled" toml:"branches_enabled"`

	// ThreadsEnabled controls whether the thread feature is available.
	// Default true (threads replace branches).
	ThreadsEnabled bool `json:"threads_enabled" toml:"threads_enabled"`

	// SQLiteBusyTimeoutMs is the busy timeout (in milliseconds) for the SQLite
	// session store's _busy_timeout PRAGMA. Default 5000.
	SQLiteBusyTimeoutMs int `json:"sqlite_busy_timeout_ms" toml:"sqlite_busy_timeout_ms"`

	// SummaryPromptTruncationLimit is the maximum character length of the
	// user prompt sent to the LLM during session summarization. Prompts exceeding
	// this limit are truncated. Default 8000.
	SummaryPromptTruncationLimit int `json:"summary_prompt_truncation_limit" toml:"summary_prompt_truncation_limit"`

	// AutoProject controls auto-minting a project for UNBOUND sessions
	// (project-model proposal §2, .scratch/project-model-proposal.md).
	// When a session is created with no explicit project and no client
	// CWD, mode "on" binds it to a relevant existing project (conservative
	// name/path match) or mints a fresh git-inited project under
	// auto_project_root, so the session gets a working dir, a fenced tool
	// posture, project-scoped memory, and a project.list entry. Mode
	// "off" (the default) keeps the legacy UNBOUND posture exactly.
	// Values: "off", "on".
	AutoProject string `json:"auto_project" toml:"auto_project"`
	// AutoProjectRoot is where auto-minted projects live. Daemon-home
	// relative by default (~/.meept/auto-projects, riding the MEEPT_HOME
	// redirect) — NOT repo-relative: an UNBOUND session by definition has
	// no repo context, so a $ROOT-anchored default would be undefined for
	// the exact population this feature serves (proposal §2.1). Empty
	// falls back to the same daemon-home default at boot wiring.
	AutoProjectRoot string `json:"auto_project_root" toml:"auto_project_root"`

	// Aging configures time-series aging of sessions.db into monthly archive
	// files (session-fidelity C-H3 / master GC10). Opt-in: enabled defaults
	// false.
	Aging AgingConfig `json:"aging" toml:"aging"`
}

// AgingConfig configures sessions.db time-series aging (session-fidelity
// C-H3 / master GC10). Defaults: enabled=false, grace_days=45,
// cold_grace_days=365, archive_dir="" (= <data_dir>/archive),
// search_archives=false, auto_thaw=true, interval_hours=24.
type AgingConfig struct {
	// Enabled turns on the periodic rollover maintenance ticker. Even when
	// false, boot recovery runs and the ArchivedStore facade serves archived
	// sessions.
	Enabled bool `json:"enabled" toml:"enabled"`
	// GraceDays is the minimum age for an already soft-archived session to
	// become rollover-eligible.
	GraceDays int `json:"grace_days" toml:"grace_days"`
	// ColdGraceDays is the age ceiling after which any eligible session
	// (archived or not) is rolled over.
	ColdGraceDays int `json:"cold_grace_days" toml:"cold_grace_days"`
	// ArchiveDir is the monthly archive directory; empty means
	// <data_dir>/archive resolved at boot wiring.
	ArchiveDir string `json:"archive_dir" toml:"archive_dir"`
	// SearchArchives makes archive fan-out the default for search when the
	// caller does not pass an explicit include_archives override.
	SearchArchives bool `json:"search_archives" toml:"search_archives"`
	// AutoThaw transparently moves an archive-resident session back into hot
	// storage on message reads. When false, message reads return
	// ErrArchivedReadOnly.
	AutoThaw bool `json:"auto_thaw" toml:"auto_thaw"`
	// IntervalHours is the maintenance ticker period in hours.
	IntervalHours int `json:"interval_hours" toml:"interval_hours"`
	// KeepHotDays is the collection-member hot-retention override in days
	// after last activity (default 90). Members are eligible at
	// last_activity + keep_hot_days; archived/cold grace do not apply to
	// members. Ignored while NeverArchiveHot is effectively true.
	KeepHotDays int `json:"keep_hot_days" toml:"keep_hot_days"`
	// NeverArchiveHot keeps collection members hot: they are never archived
	// or pruned. nil means true (the default).
	NeverArchiveHot *bool `json:"never_archive_hot,omitempty" toml:"never_archive_hot,omitempty"`
	// RollTogether moves all members of a collection into ONE archive file
	// bucketed by the newest member's UTC month, only when every member is
	// eligible this run. nil means true (the default).
	RollTogether *bool `json:"roll_together,omitempty" toml:"roll_together,omitempty"`
	// PruneInsteadOfArchive deletes eligible sessions from hot storage
	// instead of writing archive files (default false).
	PruneInsteadOfArchive bool `json:"prune_instead_of_archive" toml:"prune_instead_of_archive"`
}

// EffectiveNeverArchiveHot resolves the never_archive_hot knob: nil pointer
// means true (the default), an explicit pointer value wins.
func (a AgingConfig) EffectiveNeverArchiveHot() bool {
	return a.NeverArchiveHot == nil || *a.NeverArchiveHot
}

// EffectiveRollTogether resolves the roll_together knob: nil pointer means
// true (the default), an explicit pointer value wins.
func (a AgingConfig) EffectiveRollTogether() bool {
	return a.RollTogether == nil || *a.RollTogether
}

// NormalizeSessionAgingDefaults restores zero-valued aging knobs to their
// documented defaults at the load boundary (an unset block stays inert because
// Enabled defaults false).
func NormalizeSessionAgingDefaults(a *AgingConfig) {
	if a == nil {
		return
	}
	if a.GraceDays == 0 {
		a.GraceDays = 45
	}
	if a.ColdGraceDays == 0 {
		a.ColdGraceDays = 365
	}
	if a.IntervalHours == 0 {
		a.IntervalHours = 24
	}
	if a.KeepHotDays == 0 {
		a.KeepHotDays = 90
	}
}

// ValidateSessionAging checks the [session.aging] block at the load boundary:
// non-negative thresholds and grace_days < cold_grace_days.
func ValidateSessionAging(s *SessionConfig) error {
	if s == nil {
		return nil
	}
	a := s.Aging
	if a.GraceDays < 0 {
		return fmt.Errorf("session.aging.grace_days: must be non-negative (got %d)", a.GraceDays)
	}
	if a.ColdGraceDays < 0 {
		return fmt.Errorf("session.aging.cold_grace_days: must be non-negative (got %d)", a.ColdGraceDays)
	}
	if a.IntervalHours < 0 {
		return fmt.Errorf("session.aging.interval_hours: must be non-negative (got %d)", a.IntervalHours)
	}
	if a.KeepHotDays < 0 {
		return fmt.Errorf("session.aging.keep_hot_days: must be non-negative (got %d)", a.KeepHotDays)
	}
	if a.GraceDays >= a.ColdGraceDays {
		return fmt.Errorf("session.aging: grace_days (%d) must be less than cold_grace_days (%d)", a.GraceDays, a.ColdGraceDays)
	}
	return nil
}

// ResolveArchiveDir returns the configured archive directory, defaulting to
// <dataDir>/archive when archive_dir is empty.
func (a AgingConfig) ResolveArchiveDir(dataDir string) string {
	if a.ArchiveDir != "" {
		return a.ArchiveDir
	}
	return filepath.Join(dataDir, "archive")
}

// ValidateSessionsAutoProject checks the [sessions] auto-project knobs at
// the load boundary (same posture as ValidateVoiceOmni: an unknown enum is
// a named load error, never a silently ignored knob). The off-default block
// always passes. An empty mode normalizes to "off" so configs that set the
// key to "" explicitly stay loadable.
func ValidateSessionsAutoProject(s *SessionConfig) error {
	switch s.AutoProject {
	case "", "off", "on":
	default:
		return fmt.Errorf("sessions.auto_project: %w", invalidAutoProjectModeError(s.AutoProject))
	}
	return nil
}

// invalidAutoProjectModeError is a wrap target so callers can errors.As the
// rejected mode out of the load error without parsing the message.
type invalidAutoProjectModeError string

func (e invalidAutoProjectModeError) Error() string {
	return string(e) + " is invalid: must be \"off\" or \"on\""
}

// NormalizeSessionsAutoProject applies the load-boundary defaults: an empty
// mode becomes "off". The root keeps an empty value here (it means "the
// daemon-home default"), expanded and defaulted at boot wiring.
func NormalizeSessionsAutoProject(s *SessionConfig) {
	if s.AutoProject == "" {
		s.AutoProject = "off"
	}
}

// ASTConfig holds AST parsing settings.
type ASTConfig struct {
	// CacheEnabled enables parse result caching
	CacheEnabled bool `json:"cache_enabled" toml:"cache_enabled"`
	// CacheMaxSize is the maximum number of cached parse results
	CacheMaxSize int `json:"cache_max_size" toml:"cache_max_size"`
	// CacheTTLMinutes is how long cached results remain valid
	CacheTTLMinutes int `json:"cache_ttl_minutes" toml:"cache_ttl_minutes"`
}

// LSPConfig holds LSP client settings.
type LSPConfig struct {
	// Enabled turns on LSP client features
	Enabled bool `json:"enabled" toml:"enabled"`
	// Servers maps language IDs to server configurations
	Servers map[string]LSPServerConfig `json:"servers" toml:"servers"`
	// AutoStartServers starts LSP servers on demand
	AutoStartServers bool `json:"auto_start_servers" toml:"auto_start_servers"`
	// ConnectionTimeoutSeconds is the timeout for connecting to LSP servers
	ConnectionTimeoutSeconds int `json:"connection_timeout_seconds" toml:"connection_timeout_seconds"`
	// DiagnosticsTimeoutSeconds is the timeout for LSP diagnostics on write
	DiagnosticsTimeout int `json:"diagnostics_timeout" toml:"diagnostics_timeout"`
	// FormatOnWrite enables formatting on write
	FormatOnWrite bool `json:"format_on_write" toml:"format_on_write"`
	// DiagnosticsOnWrite enables diagnostics on write
	DiagnosticsOnWrite bool `json:"diagnostics_on_write" toml:"diagnostics_on_write"`
}

// LSPServerConfig configures a single LSP server.
type LSPServerConfig struct {
	// Command is the command to start the server
	Command string `json:"command" toml:"command"`
	// Args are command line arguments
	Args []string `json:"args" toml:"args"`
	// Transport is "stdio" or "tcp"
	Transport string `json:"transport" toml:"transport"`
	// Host is the TCP host (for tcp transport)
	Host string `json:"host" toml:"host"`
	// Port is the TCP port (for tcp transport)
	Port int `json:"port" toml:"port"`
	// Languages are the language IDs this server handles
	Languages []string `json:"languages" toml:"languages"`
}
