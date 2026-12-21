package config

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"github.com/bhodgens/meept/internal/pathutil"
)

// TelegramConfig holds Telegram bot settings.
type TelegramConfig struct {
	Enabled      bool    `json:"enabled"       toml:"enabled"`
	Token        string  `json:"token"         toml:"token"`
	CreatorID    int64   `json:"creator_id"    toml:"creator_id"`
	AllowedUsers []int64 `json:"allowed_users" toml:"allowed_users"` // Telegram user IDs allowed to interact (empty = all)
	AllowedChats []int64 `json:"allowed_chats" toml:"allowed_chats"` // Telegram chat IDs allowed (empty = all)
	PollTimeout  int     `json:"poll_timeout"  toml:"poll_timeout"`  // Long polling timeout in seconds
}

// WebConfig holds web API settings.
type WebConfig struct {
	Enabled   bool   `json:"enabled"    toml:"enabled"`
	Host      string `json:"host"       toml:"host"`
	Port      int    `json:"port"       toml:"port"`
	SecretKey string `json:"secret_key" toml:"secret_key"`
}

// MCPConfig holds MCP settings.
type MCPConfig struct {
	Enabled    bool   `json:"enabled"     toml:"enabled"`
	ConfigFile string `json:"config_file" toml:"config_file"`
	// CheckUpdates gates the default-on version check against npm/PyPI
	// (issue #167). Once at boot and every UpdateCheckIntervalHours the
	// daemon reads every enabled server's pinned npx/uvx command, queries
	// the matching registry, and notifies via SecurityNotify when the
	// pinned version is older than the published latest. This is
	// notification-only: it NEVER rewrites mcp_servers.json5 or upgrades a
	// pin. Defaults true; an explicit `false` in the config file opts out.
	// Absent-key defaulting is handled at the load boundary by
	// NormalizeMCPDefaults, armed with the presence sentinel below.
	CheckUpdates bool `json:"check_mcp_updates" toml:"check_mcp_updates"`
	// UpdateCheckIntervalHours is the interval between registry checks
	// (issue #167). Non-positive values fall back to 24 at the load
	// boundary; zero is not a valid "disable" (use CheckUpdates=false).
	UpdateCheckIntervalHours int `json:"mcp_update_check_interval_hours" toml:"mcp_update_check_interval_hours"`
	// checkUpdatesSet records an EXPLICIT check_mcp_updates key so the
	// load boundary can honor an opt-out while defaulting an absent key
	// true (a bare bool cannot distinguish false from missing).
	checkUpdatesSet bool `json:"-" toml:"-"`
}

// UnmarshalJSON implements default-on semantics for check_mcp_updates.
// A bare bool cannot distinguish "absent" from "explicit false", so the
// decoded document is probed with a *bool: a missing key keeps the true
// default, an explicit `false` is honored, and a non-positive interval
// falls back to 24h. This keeps installed homes that omit the whole MCP
// block (or just the new key) on the same defaults as DefaultConfig()
// without requiring changes to the shared loader (which is owned by
// another workstream). Feature code must not call this directly.
func (c *MCPConfig) UnmarshalJSON(data []byte) error {
	type plain MCPConfig // avoid recursing into this method
	// Decode INTO the current value so defaults carried by DefaultConfig()
	// (ConfigFile in particular) survive a partial MCP block. A fresh
	// zero value here would silently empty ConfigFile for installed homes.
	decoded := plain(*c)
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var probe struct {
		CheckUpdates *bool `json:"check_mcp_updates"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return err
	}
	*c = MCPConfig(decoded)
	if probe.CheckUpdates != nil {
		c.CheckUpdates = *probe.CheckUpdates
		c.checkUpdatesSet = true
	} else {
		c.CheckUpdates = true
		c.checkUpdatesSet = false
	}
	NormalizeMCPDefaults(c)
	return nil
}

// ArmCheckUpdatesSentinel marks an MCPConfig as carrying an explicit
// check_mcp_updates value. Exposed for loader/TOML paths that need to
// signal presence separately from the JSON5 unmarshaler above.
func (c *MCPConfig) ArmCheckUpdatesSentinel() {
	if c == nil {
		return
	}
	c.checkUpdatesSet = true
}

// NormalizeMCPDefaults restores the default-on version check for configs
// that omit check_mcp_updates (absent bool decodes as false) and clamps a
// non-positive interval to 24h. An explicit false (sentinel armed) is
// preserved. Safe to call on a zero-value MCPConfig.
func NormalizeMCPDefaults(c *MCPConfig) {
	if c == nil {
		return
	}
	if !c.checkUpdatesSet {
		c.CheckUpdates = true
	}
	if c.UpdateCheckIntervalHours <= 0 {
		c.UpdateCheckIntervalHours = 24
	}
}

// ACPConfig holds Agent Client Protocol client settings.
type ACPConfig struct {
	Enabled    bool   `json:"enabled"     toml:"enabled"`
	AgentsFile string `json:"agents_file" toml:"agents_file"`
	// DialTimeout is the spawn-and-initialise wait, in seconds. The
	// default (60) covers cold starts of python/node ACP servers, which
	// exceed 10s (the hermes harness took ~25s: hooks scan + provider
	// init in the live smoke 2026-10-23).
	DialTimeout int `json:"dial_timeout" toml:"dial_timeout"`
	// CallTimeout is the per-RPC wait, in seconds. The default (600)
	// keeps a busy harness turn from being cut mid-flight: a single turn
	// can exceed 120s (hermes ran a 45s terminal tool and the full turn
	// blew past 120s in the live smoke 2026-10-23).
	CallTimeout    int    `json:"call_timeout"      toml:"call_timeout"`
	MaxAgents      int    `json:"max_agents"        toml:"max_agents"`
	PermissionMode string `json:"permission_mode"   toml:"permission_mode"`
	// DecisionThreshold is the confidence bar for permission_mode "decision"
	// (valid range (0, 1]; only read in that mode, so zero is accepted for
	// the other modes). Independent of decision_gate_enabled /
	// compaction.decision_* knobs — [acp] owns its own knobs.
	DecisionThreshold float64 `json:"decision_threshold" toml:"decision_threshold"`
	// RelayTimeout is the human-relay wait, in seconds, for permission_mode
	// "human" and for decision-lane escalation (decision_escalate_to_human).
	// Must be > 0 only when the relay is actually reachable — mode "human" or
	// escalation on; unused elsewhere, so a non-positive value is accepted.
	RelayTimeout int `json:"relay_timeout" toml:"relay_timeout"`
	// DecisionEscalateToHuman routes every NON-allow outcome in
	// permission_mode "decision" through the human relay instead of
	// cancelling outright. Default false keeps the fail-closed cancel.
	DecisionEscalateToHuman bool `json:"decision_escalate_to_human" toml:"decision_escalate_to_human"`
	// ApproverIdentity controls the self-approval gate on
	// acp.permissions.resolve / .list (audit M5). "" or "enforce" (the
	// default) rejects callers that are the daemon or a daemon-spawned
	// process (an agent answering its own permission request) and fails
	// closed when the caller cannot be identified. "off" disables the
	// gate (documented escape hatch; approvals stay attributed).
	ApproverIdentity string `json:"approver_identity" toml:"approver_identity"`
	// ResolveRank turns on the tighten-only decision-model second opinion
	// for allow/always resolves that PASSED the approver gate (audit M5
	// Phase 2b-rank). The rank can only reject an allow (the pending
	// request stays answerable); it never approves and never rescues an
	// identity-gate rejection. Requires a configured decision_model slot;
	// with no model, on rank error, or below decision_threshold the human
	// verdict stands (fail-open is correct for a tighten-only layer).
	// Opt-in, default false.
	ResolveRank bool `json:"resolve_rank" toml:"resolve_rank"`
}

// Validate checks the [acp] section. Invalid timeouts, agent caps, or
// permission modes fail fast at config load.
func (c *ACPConfig) Validate() error {
	if c.DialTimeout <= 0 {
		return fmt.Errorf("dial_timeout must be > 0")
	}
	if c.CallTimeout <= 0 {
		return fmt.Errorf("call_timeout must be > 0")
	}
	if c.MaxAgents < 1 || c.MaxAgents > 32 {
		return fmt.Errorf("max_agents must be between 1 and 32")
	}
	switch c.PermissionMode {
	case "permissive", "deny", "human":
	case "decision":
		if c.DecisionThreshold <= 0 || c.DecisionThreshold > 1 {
			return fmt.Errorf("decision_threshold must be in (0, 1] when permission_mode is \"decision\"")
		}
	default:
		return fmt.Errorf("permission_mode must be \"permissive\", \"deny\", \"decision\", or \"human\"")
	}
	// The relay wait only binds when the relay is actually reachable:
	// permission_mode "human" or decision-lane escalation. Elsewhere a
	// non-positive relay_timeout is unused and accepted (same convention
	// as decision_threshold outside "decision" mode).
	if (c.PermissionMode == "human" || c.DecisionEscalateToHuman) && c.RelayTimeout <= 0 {
		return fmt.Errorf("relay_timeout must be > 0 when permission_mode is \"human\" or decision_escalate_to_human is enabled")
	}
	switch c.ApproverIdentity {
	case "", "enforce", "off":
	default:
		return fmt.Errorf("approver_identity must be \"enforce\" or \"off\" (empty = enforce)")
	}
	return nil
}

// PluginsConfig holds plugin settings.
type PluginsConfig struct {
	Enabled   bool   `json:"enabled"   toml:"enabled"`
	Directory string `json:"directory" toml:"directory"`
}

// WorkspaceConfig holds workspace settings.
type WorkspaceConfig struct {
	Enabled          bool   `json:"enabled"           toml:"enabled"`
	BaseDir          string `json:"base_dir"          toml:"base_dir"`
	AutoCommit       bool   `json:"auto_commit"       toml:"auto_commit"`
	CommitOnPlan     bool   `json:"commit_on_plan"    toml:"commit_on_plan"`
	CommitOnStep     bool   `json:"commit_on_step"    toml:"commit_on_step"`
	CleanupCompleted bool   `json:"cleanup_completed" toml:"cleanup_completed"`
}

// SkillsConfig holds skills settings.
type SkillsConfig struct {
	Enabled            bool     `json:"enabled"                 toml:"enabled"`
	SearchPaths        []string `json:"search_paths"            toml:"search_paths"`         // Additional skill directories beyond defaults
	AutoReload         bool     `json:"auto_reload"             toml:"auto_reload"`          // Watch for skill file changes
	CacheSize          int      `json:"max_cached_skills"       toml:"max_cached_skills"`    // Max skills to cache in lazy loader (default: 50)
	AutoDiscoverHermes bool     `json:"auto_discover_hermes"    toml:"auto_discover_hermes"` // Auto-discover ~/.hermes/skills (default: true)
	// ClaudeSkillsEnabled discovers ~/.claude/skills into agent turns.
	// Default false: another tool's user-global skills must not be injected
	// into meept agent turns. A name-only match pulled unrelated Claude skills
	// into a coder turn (2026-09-12) and the agent abandoned its actual task.
	ClaudeSkillsEnabled   bool                `json:"claude_skills_enabled"   toml:"claude_skills_enabled"`  // Discover ~/.claude/skills (default: false)
	HermesSkillsDir       string              `json:"hermes_skills_dir"       toml:"hermes_skills_dir"`      // Path to Hermes skills directory (default: ~/.hermes/skills)
	ValidatePrerequisites bool                `json:"validate_prerequisites"  toml:"validate_prerequisites"` // Validate Hermes skill prerequisites before execution (default: true)
	Evolver               SkillsEvolverConfig `json:"evolver"                 toml:"evolver"`                // Closed-loop skill evolution settings
	Wiki                  SkillsWikiConfig    `json:"wiki"                    toml:"wiki"`                   // Wiki knowledge store (raw/consolidated evidence base)
	State                 SkillsStateConfig   `json:"state"                   toml:"state"`                  // SKILL.state execution mode settings
	Ranking               SkillsRankingConfig `json:"ranking"                 toml:"ranking"`                // Embedding-rank ordering of the model-facing skill listing (branch 04 leaf 02; opt-in, default OFF)
}

// SkillsRankingConfig configures embedding-rank ordering of the no-cap
// skill listing (token-efficiency branch 04, leaf 02; Q4 user ruling:
// always rank, never hide/cap). When Enabled and a reachable
// OpenAI-compatible embeddings endpoint is configured, the "## Active
// Skills" listing is ordered by cosine similarity between the episode's
// task text and each skill's name+description embedding, computed ONCE per
// episode (cache-stable). Ranking is order-only: every visible skill is
// still listed. Disabled (the default), a missing/unreachable endpoint, or
// any embedding failure leaves the listing alphabetical — byte-identical to
// the leaf-01 shipped behavior.
type SkillsRankingConfig struct {
	// Enabled turns on embedding-rank ordering. Default false (opt-in
	// defaults invariant, docs/agents/opt-in-defaults.md).
	Enabled bool `json:"enabled" toml:"enabled"`
	// BaseURL is the OpenAI-compatible embeddings root, e.g.
	// "http://127.0.0.1:8090/v1" (scripts/embed_server.py serves the
	// Qwen3-Embedding weights in that shape). Required when Enabled;
	// empty with Enabled=true disables ranking at wiring time (warn).
	BaseURL string `json:"base_url" toml:"base_url"`
	// Model is the model id sent in the embeddings request (e.g.
	// "qwen3-emb"). Empty is sent through as-is; the local embed server
	// ignores it.
	Model string `json:"model" toml:"model"`
	// TimeoutSeconds bounds each embeddings call. 0 uses the built-in
	// default (2s). The embedder must never stall an episode build.
	TimeoutSeconds int `json:"timeout_seconds" toml:"timeout_seconds"`
}

// SkillsWikiConfig configures the wiki knowledge store (arXiv:2608.27454).
// The store is inert until wired into the daemon's learning pipeline and
// evolver; enabled=true alone changes no runtime behavior.
type SkillsWikiConfig struct {
	Enabled bool   `json:"enabled" toml:"enabled"` // default true
	Dir     string `json:"dir"     toml:"dir"`     // default "~/.meept/wiki"
}

// SkillsStateConfig configures SKILL.state execution mode — a per-skill
// persistent state layer (arXiv:2608.26263) routed through the skill-state
// runtime instead of the conversation loop. Opt-in by config.
type SkillsStateConfig struct {
	Enabled       bool `json:"enabled"         toml:"enabled"`         // default false
	MaxStateChars int  `json:"max_state_chars" toml:"max_state_chars"` // prompt budget for the state JSON block; default 2000
}

// SkillsEvolverConfig configures the skill evolver — the scheduled process
// that reads usage stats and learned patterns, decides skill improvements,
// and applies them gated by the verifier.
type SkillsEvolverConfig struct {
	Enabled                    bool          `json:"enabled"                        toml:"enabled"`
	Interval                   time.Duration `json:"interval"                       toml:"interval"`                     // Default 6h
	MinInjections              int           `json:"min_injections"                 toml:"min_injections"`               // Default 5
	MinEffectiveness           float64       `json:"min_effectiveness"              toml:"min_effectiveness"`            // Prune threshold; default 0.2
	PatternPromotionConfidence float64       `json:"pattern_promotion_confidence"   toml:"pattern_promotion_confidence"` // Default 0.7
	PatternPromotionUseCount   int           `json:"pattern_promotion_use_count"    toml:"pattern_promotion_use_count"`  // Default 5
	MinProposalConfidence      float64       `json:"min_proposal_confidence"        toml:"min_proposal_confidence"`      // Default 0.7; reflection proposals below this confidence are dropped before reaching the verifier
	AutoApply                  bool          `json:"auto_apply"                     toml:"auto_apply"`                   // Default false (requires plan approval)
	RunOnStart                 bool          `json:"run_on_start"                   toml:"run_on_start"`                 // Default false; when true, scheduler runs one cycle immediately on Start (noisy on daemon startup)
	PlanDir                    string        `json:"plan_dir"                       toml:"plan_dir"`                     // Evolver plan sink; default "" -> ~/.meept/plans/evolver (user-scoped, machine-originated plans)
	PlanRetentionDays          int           `json:"plan_retention_days"            toml:"plan_retention_days"`          // Default 14; sink plans older than this are auto-pruned each cycle (draft/cancelled/failed rows + md deleted, stale pending_approval cancelled). <=0 disables retention.
}

// DefaultEvolverPlanDir is the user-scoped sink where machine-originated
// (evolver) plans land. Machine plans must never depend on the daemon's
// arbitrary CWD, and must never pollute a repo's docs/plans (which is
// reserved for human-authored plans).
const DefaultEvolverPlanDir = "~/.meept/plans/evolver"

// NormalizeEvolverDefaults normalizes the skills.evolver section: an empty
// PlanDir resolves to the user-scoped sink (~-expanded), a ~-prefixed PlanDir
// is expanded, and a relative PlanDir is rejected (machine plan landing must
// not depend on the daemon's arbitrary CWD). Mirrors the load-boundary
// normalization contract of NormalizeQuotaRetryDefaults.
func NormalizeEvolverDefaults(e *SkillsEvolverConfig) error {
	if e.PlanDir == "" {
		e.PlanDir = DefaultEvolverPlanDir
	}
	expanded := pathutil.ExpandPath(e.PlanDir)
	if !filepath.IsAbs(expanded) {
		return fmt.Errorf("skills.evolver.plan_dir %q: relative paths are not supported; use an absolute or ~-prefixed path", e.PlanDir)
	}
	e.PlanDir = expanded
	return nil
}
