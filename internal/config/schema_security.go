package config

import (
	"fmt"
	"net"
	"slices"
	"strings"
	"time"
)

// SecurityConfig holds security settings.
//
//gendoc:section security
//gendoc:desc Security configuration including input sanitization, path restrictions, output monitoring, shell command scanning, and audit logging.
//gendoc:example [security] sanitize_inputs = true
type SecurityConfig struct {
	SanitizeInputs              bool     `json:"sanitize_inputs"               toml:"sanitize_inputs"`
	SanitizeStrictness          string   `json:"sanitize_strictness"           toml:"sanitize_strictness"` // "permissive", "standard", "strict"
	LLMFilterExternal           bool     `json:"llm_filter_external"           toml:"llm_filter_external"`
	RequireConfirmationHigh     bool     `json:"require_confirmation_high"     toml:"require_confirmation_high"`
	RequireConfirmationCritical bool     `json:"require_confirmation_critical" toml:"require_confirmation_critical"`
	BlockFinancial              bool     `json:"block_financial"               toml:"block_financial"`
	AllowedPaths                []string `json:"allowed_paths"                 toml:"allowed_paths"`
	BlockedPaths                []string `json:"blocked_paths"                 toml:"blocked_paths"`

	// Output monitoring
	MonitorOutput bool `json:"monitor_output" toml:"monitor_output"` // Enable credential detection in LLM output
	RedactOutput  bool `json:"redact_output"  toml:"redact_output"`  // Automatically redact detected credentials

	// Shell command security
	ScanShellCommands bool   `json:"scan_shell_commands" toml:"scan_shell_commands"` // Enable Tirith command scanning
	TirithBinary      string `json:"tirith_binary"       toml:"tirith_binary"`       // Path to tirith binary

	// Audit logging
	EnableAuditLog bool   `json:"enable_audit_log" toml:"enable_audit_log"` // Enable security audit logging
	AuditDBPath    string `json:"audit_db_path"    toml:"audit_db_path"`    // Path to audit log database

	// Override matching behavior
	// When true, uses strict glob/exact matching for permission overrides.
	// When false (default), uses lenient three-strategy cascade (substring, glob, trimmed substring).
	// Changing this will affect existing overrides - migrate with caution.
	StrictOverrideMatching bool `json:"strict_override_matching" toml:"strict_override_matching"`

	// Taint tracking for information flow security
	Taint TaintConfig `json:"taint" toml:"taint"`

	// AgentHandoffMode governs inter-agent handoff defense
	// ([security.agent_handoff_mode], R0 decision D3 in
	// docs/research/agent-boundary-taint-findings.md):
	//   "off"   - no handoff scanning; segment labeling still applied
	//   "warn"  (default) - deny-pattern hits inside untrusted handoff
	//             segments are logged with provenance; nothing is blocked
	//   "block" - a deny-pattern hit on an untrusted handoff segment
	//             blocks the handoff with a collaboration error
	// Empty or invalid values fall back to "warn" (audit-first rollout;
	// flipping to "block" is a product decision per
	// docs/agents/opt-in-defaults.md).
	AgentHandoffMode string `json:"agent_handoff_mode" toml:"agent_handoff_mode"`

	// InjectionMode governs the injection-findings enforcement tier
	// ([security.injection_mode], G-SEC F7, leaf 09):
	//   ""           (default) - today's behavior, byte-identical: the
	//                sanitizer's critical-threat path blocks, findings warn
	//   "warn"     - explicit tier-1: findings are reported as warnings,
	//                content passes through; the injection tier never blocks
	//   "quarantine" - opt-in tier-2: HIGH-confidence findings (critical per
	//                isCriticalThreat) have their content REPLACED in the
	//                sanitized context by the sanitizer notice + an
	//                injection_quarantined audit record; medium/low warns
	// Empty or invalid values fall back to the no-change posture — NEVER
	// default-on: false-positive quarantine bricks sessions (master.md
	// Open Qs; docs/agents/opt-in-defaults.md).
	InjectionMode string `json:"injection_mode" toml:"injection_mode"`

	// Path fencing for agent sandboxing
	FenceEnabled   bool     `json:"fence_enabled"    toml:"fence_enabled"`
	FenceAllowRead []string `json:"fence_allow_read" toml:"fence_allow_read"`

	// SSRF guard for outbound web tool fetches (web_fetch, web_search)
	SSRF SSRFConfig `json:"ssrf" toml:"ssrf"`

	// Declarative shell command permission table ([security.shell_permissions]).
	// Prefix-keyed allow/ask/deny policy evaluated before tirith scanning.
	ShellPermissions ShellPermissionsConfig `json:"shell_permissions" toml:"shell_permissions"`

	// RequireConfirmSendActions arms the #304 base-rule confirmation
	// gate ([security] require_confirm_send_actions): a BuiltinRules row
	// with RequiresConfirmation=true (send_message and friends) returns
	// NeedsConfirm=true on the base path even at Medium risk. The
	// daemon arms it with the HITL confirm sink (tool_calls.confirm +
	// the attention feed), so a parked call is operator-resolvable —
	// never a silent hard-deny.
	RequireConfirmSendActions bool `json:"require_confirm_send_actions" toml:"require_confirm_send_actions"`

	// Groups holds agent-group permission settings ([security.groups]).
	// Leaf 02 of agent-groups branch-01 adds ONLY the decision-log knob;
	// the full groups model (members, fs_roots, tools_allowed) is leaf
	// 04's struct and will extend this section.
	Groups SecurityGroupsConfig `json:"groups" toml:"groups"`

	// JevCommandGate configures the graded command-safety score gate
	// ([security.jev_command_gate], docs/plans/20261103-wiring-gap-remediation/
	// 04-jev-gate-wiring.md). Field names mirror jevgate.ScoreGateConfig
	// (internal/jevgate/serialize.go); the daemon adapter maps verbatim.
	// Opt-in: all defaults false/conservative per docs/agents/opt-in-defaults.md.
	JevCommandGate JevGateConfig `json:"jev_command_gate" toml:"jev_command_gate"`

	// Egress policy for the secrets proxy ([security.egress]): ordered
	// host-suffix/CIDR allow/ask/deny rules consulted before secret injection.
	Egress EgressConfig `json:"egress" toml:"egress"`

	// PII unmasking proxy ([security.pii]): detect-and-swap pre-LLM with
	// restore-on-output. Opt-in: zero value = fully disabled, byte-identical
	// daemon behavior.
	Pii PiiConfig `json:"pii" toml:"pii"`
}

// PiiConfig is the [security.pii] section: the PII unmasking proxy
// (detector -> [PII:<uuid>] tokens pre-LLM, session-bounded restore at the
// ScanOutput choke point). Opt-in: Enabled defaults false.
type PiiConfig struct {
	// Enabled turns on the pii swap/restore lanes. Default false: no
	// masking, no restore, no store open.
	Enabled bool `json:"enabled" toml:"enabled"`
	// Classes restricts detection to the listed classes (e.g.
	// "EMAIL_ADDRESS", "PHONE_NUMBER", "SSN", "CREDIT_CARD", "IPV4",
	// "IBAN"). Empty means all default classes (R0 D1).
	Classes []string `json:"classes" toml:"classes"`
	// RestoreWindow bounds how long a swap row restores (research D4).
	// 0 = session lifetime (no expiry).
	RestoreWindow time.Duration `json:"restore_window" toml:"restore_window"`
	// SecretRestore gates the #XXXX# secret-placeholder restore lane
	// (research D6). The obfuscator's maps are process-wide (not
	// session-scoped), so this lane is separately opt-in on top of
	// Enabled. Default false.
	SecretRestore bool `json:"secret_restore" toml:"secret_restore"`
}

// SecurityGroupsConfig is the [security.groups] section (C3 groups model).
// Owned by leaf 02 (groups model) of the agent-groups tree; leaf 02 of
// branch-01 added DecisionLogLevel first so the decision-audit knob has a
// defined home from day one.
//
//gendoc:section security.groups
//gendoc:desc Agent group policy model: named policies (tool allow/deny, memory scope ceiling, fence roots, network class, model aliases) bound to agent/group/user subjects, with fail-closed default management and decision-audit log level.
//gendoc:example [security.groups] default_managed = false, decision_log_level = "deny-warn"
type SecurityGroupsConfig struct {
	// DecisionLogLevel controls the tool-permission decision audit lines:
	//   "deny-warn" (default) — denies at WARN, allows at DEBUG
	//   "all"                 — every decision at INFO
	//   "off"                 — no decision lines
	// Invalid values fall back to "deny-warn" at load time.
	DecisionLogLevel string `json:"decision_log_level" toml:"decision_log_level"`

	// Policies is the named policy table (C3). A policy bundles tool
	// allow/deny lists, the memory scope ceiling ("", "project", "user",
	// "global"), additional fence roots, a network class
	// ("unrestricted", "allowlist", "none"), and allowed model aliases
	// (empty = unrestricted). Deny always beats allow (D4).
	Policies []GroupsPolicyConfig `json:"policies" toml:"policies"`

	// Bindings attaches policies to subjects. Subject form:
	// "agent:<id>", "group:<name>", or "user:<id>"; scope is "daemon" or
	// "project:<id>". Referencing an unknown policy fails boot validation.
	Bindings []GroupsBindingConfig `json:"bindings" toml:"bindings"`

	// DefaultManaged routes agents with NO matching binding through the
	// fail-closed "default" policy (D7). Default false: ungrouped agents
	// keep the legacy spec-allowlist behavior unchanged. Flipping the
	// default is a product decision (docs/agents/opt-in-defaults.md).
	DefaultManaged bool `json:"default_managed" toml:"default_managed"`

	// AdminAgents lists agent ids allowed to mutate membership via the
	// groups.* RPC write gate (C5). Default: ["agent-update"].
	AdminAgents []string `json:"admin_agents,omitempty" toml:"admin_agents"`

	// AdminUsers lists user ids whose human keys may mutate membership
	// (C5 human half of the write gate).
	AdminUsers []string `json:"admin_users,omitempty" toml:"admin_users"`
}

// JevGateConfig configures the [security.jev_command_gate] section
// (graded command-safety score gate). Field names mirror
// jevgate.ScoreGateConfig verbatim; the daemon adapter maps one-to-one.
// Defaults: disabled; score_threshold 0.90 (conservative; the frozen
// contract value), confidence_threshold 0.10 (veto-only posture -
// low confidence forces the human ask, never an allow).
type JevGateConfig struct {
	// Enabled arms the score gate on shell commands. Default false.
	Enabled bool `json:"enabled" toml:"enabled"`
	// ScoreThreshold is the minimum Jev score for an automatic allow.
	// Below threshold escalates to the human confirmation flow.
	ScoreThreshold float64 `json:"score_threshold" toml:"score_threshold"`
	// ConfidenceThreshold is the confidence VETO floor: confidence below
	// this forces ASK regardless of score. Default 0.10.
	ConfidenceThreshold float64 `json:"confidence_threshold" toml:"confidence_threshold"`
}

// GroupsPolicyConfig is one [security.groups.policies] entry (C3 Policy).
type GroupsPolicyConfig struct {
	// Name uniquely identifies the policy; bindings reference it.
	Name string `json:"name" toml:"name"`
	// ToolsAllowed lists registered tool names the policy grants.
	ToolsAllowed []string `json:"tools_allowed,omitempty" toml:"tools_allowed"`
	// ToolsDenied lists registered tool names the policy revokes; deny
	// beats allow (D4).
	ToolsDenied []string `json:"tools_denied,omitempty" toml:"tools_denied"`
	// MemoryMaxScope caps memory retrieval: "" (unrestricted),
	// "project", "user", or "global". The narrowest wins across groups.
	MemoryMaxScope string `json:"memory_max_scope,omitempty" toml:"memory_max_scope"`
	// FSRoots lists additional path-fence roots for the group's members.
	FSRoots []string `json:"fs_roots,omitempty" toml:"fs_roots"`
	// NetworkClass restricts outbound network access:
	// "" / "unrestricted", "allowlist", or "none". Most restrictive wins.
	NetworkClass string `json:"network_class,omitempty" toml:"network_class"`
	// AllowedModels restricts model aliases (empty = unrestricted).
	AllowedModels []string `json:"allowed_models,omitempty" toml:"allowed_models"`
}

// GroupsBindingConfig is one [security.groups.bindings] entry (C3 Binding).
type GroupsBindingConfig struct {
	// Subject is "agent:<id>", "group:<name>", or "user:<id>".
	Subject string `json:"subject" toml:"subject"`
	// Policy names the policy applied to the subject (must exist).
	Policy string `json:"policy" toml:"policy"`
	// Scope is "daemon" or "project:<id>".
	Scope string `json:"scope,omitempty" toml:"scope"`
}

// EgressConfig configures outbound egress policy for proxied child traffic.
//
//gendoc:section security.egress
//gendoc:desc Host/CIDR allow-ask-deny policy for the egress proxy, with NO_PROXY scrubbing and DNS-rebinding defense.
//gendoc:example [security.egress] mode = "proxy"
type EgressConfig struct {
	// Mode selects behavior: "allow" (default, passthrough unchanged),
	// "deny" (all proxied egress blocked), or "proxy" (rules consulted
	// pre-injection; no match permits).
	Mode string `json:"mode" toml:"mode"`
	// Rules is the ordered first-match-wins rule table. Match is a host
	// suffix (e.g. ".example.com") or CIDR (e.g. "10.0.0.0/8"); Action is
	// "allow", "ask", or "deny".
	Rules []EgressRuleConfig `json:"rules" toml:"rules"`
	// ScrubNoProxy clears NO_PROXY/no_proxy for children when the proxy is
	// active so traffic actually flows through it. Default true.
	ScrubNoProxy bool `json:"scrub_no_proxy" toml:"scrub_no_proxy"`
}

// EgressRuleConfig is one [security.egress.rules] entry.
type EgressRuleConfig struct {
	Match  string `json:"match"  toml:"match"`  // host suffix or CIDR
	Action string `json:"action" toml:"action"` // allow | ask | deny
}

// ShellPermissionsConfig configures the declarative shell permission table.
//
//gendoc:section security.shell_permissions
//gendoc:desc Declarative command-prefix allow/ask/deny policy evaluated before tirith pattern scanning.
//gendoc:example [security.shell_permissions] preset = "workspace"
type ShellPermissionsConfig struct {
	// Preset selects a shipped rule set: "workspace" (default), "readonly",
	// or "danger" (empty). Use "" only with a custom rules map.
	Preset string `json:"preset" toml:"preset"`
	// Rules overrides/extends the preset. Keys are command prefixes
	// (e.g. "git push", "rm -rf"); values are "allow", "ask", or "deny".
	Rules map[string]string `json:"rules" toml:"rules"`
}

// SSRFConfig configures the centralized SSRF guard applied to outbound
// HTTP clients (web_fetch, web_search). Enabled by default: URLs are
// restricted to http/https, resolved IPs are denied against private,
// loopback, link-local, and cloud-metadata CIDRs unless explicitly
// allowed, and every redirect hop is re-validated.
//
//gendoc:section security.ssrf
//gendoc:desc SSRF guard for web tools: scheme allowlist, IP/CIDR blocking, redirect re-validation.
//gendoc:example [security.ssrf] enabled = true
type SSRFConfig struct {
	// Enabled toggles the centralized SSRF guard. Default true. When
	// false the tools fall back to the legacy built-in checks and a
	// startup warning is logged.
	Enabled bool `json:"enabled" toml:"enabled"`
	// AllowedHosts bypass IP checks via dot-delimited suffix match
	// (e.g., "api.github.com").
	AllowedHosts []string `json:"allowed_hosts" toml:"allowed_hosts"`
	// AllowedCIDRs exempt IPs from the blocklist (e.g., "10.0.0.0/8"
	// for corporate networks).
	AllowedCIDRs []string `json:"allowed_cidrs" toml:"allowed_cidrs"`
	// BlockedCIDRs replaces the default blocklist when non-empty.
	BlockedCIDRs []string `json:"blocked_cidrs" toml:"blocked_cidrs"`
	// MaxRedirects caps redirect hops. Default 5.
	MaxRedirects int `json:"max_redirects" toml:"max_redirects"`
}

// Validate validates the SecurityConfig.
func (c *SecurityConfig) Validate() error {
	// Validate sanitize strictness if set
	if c.SanitizeInputs && c.SanitizeStrictness != "" {
		switch c.SanitizeStrictness {
		case "permissive", "standard", "strict":
			// valid
		default:
			return fmt.Errorf("invalid sanitize_strictness %q: must be permissive, standard, or strict", c.SanitizeStrictness)
		}
	}
	// Validate allowed/blocked paths don't have obvious conflicts
	if slices.Contains(c.AllowedPaths, "") {
		return fmt.Errorf("allowed_paths contains empty string")
	}
	// injection_mode (G-SEC F7, leaf 09): empty = today's unset posture;
	// only the two explicit tiers are accepted. Quarantine is opt-in —
	// never default-on (false-positive quarantine bricks sessions).
	switch c.InjectionMode {
	case "", "warn", "quarantine":
		// valid
	default:
		return fmt.Errorf("invalid injection_mode %q: must be warn, quarantine, or empty", c.InjectionMode)
	}
	if slices.Contains(c.BlockedPaths, "") {
		return fmt.Errorf("blocked_paths contains empty string")
	}
	// SSRF guard: fail fast on malformed CIDR entries at load time; the
	// ssrf package re-parses them at guard construction.
	if c.SSRF.MaxRedirects < 0 {
		return fmt.Errorf("security.ssrf.max_redirects %d: must be >= 0", c.SSRF.MaxRedirects)
	}
	for _, cidr := range append(append([]string{}, c.SSRF.AllowedCIDRs...), c.SSRF.BlockedCIDRs...) {
		if cidr == "" {
			continue
		}
		if _, _, err := net.ParseCIDR(cidr); err != nil {
			return fmt.Errorf("security.ssrf: invalid CIDR %q: %w", cidr, err)
		}
	}
	// Shell permission table: fail fast on unknown presets and malformed
	// actions at config load time.
	if sp := c.ShellPermissions; sp.Preset != "" {
		switch sp.Preset {
		case "workspace", "readonly", "danger":
			// valid
		default:
			return fmt.Errorf("security.shell_permissions.preset %q: must be workspace, readonly, danger, or empty", sp.Preset)
		}
	}
	// Jev gate: zero-value thresholds in an ENABLED gate are the disabled
	// posture (empty struct in an otherwise-enabled config) - normalize to
	// the conservative defaults rather than let 0.0 allow everything.
	if c.JevCommandGate.Enabled {
		if c.JevCommandGate.ScoreThreshold <= 0 {
			c.JevCommandGate.ScoreThreshold = 0.90
		}
		if c.JevCommandGate.ConfidenceThreshold <= 0 {
			c.JevCommandGate.ConfidenceThreshold = 0.10
		}
	}
	for prefix, action := range c.ShellPermissions.Rules {
		switch action {
		case "allow", "ask", "deny":
			// valid
		default:
			return fmt.Errorf("security.shell_permissions.rules[%q]: invalid action %q (want allow, ask, or deny)", prefix, action)
		}
		if strings.TrimSpace(prefix) == "" {
			return fmt.Errorf("security.shell_permissions.rules: empty command prefix")
		}
	}
	// Egress policy: fail fast on invalid mode/actions/malformed CIDRs at
	// config load time (the secrets package re-validates at policy build).
	if c.Egress.Mode != "" {
		switch c.Egress.Mode {
		case "allow", "deny", "proxy":
			// valid
		default:
			return fmt.Errorf("security.egress.mode %q: must be allow, deny, or proxy", c.Egress.Mode)
		}
	}
	for i, rule := range c.Egress.Rules {
		switch rule.Action {
		case "allow", "ask", "deny":
			// valid
		default:
			return fmt.Errorf("security.egress.rules[%d]: invalid action %q (want allow, ask, or deny)", i, rule.Action)
		}
		if strings.TrimSpace(rule.Match) == "" {
			return fmt.Errorf("security.egress.rules[%d]: empty match", i)
		}
		if strings.Contains(rule.Match, "/") {
			if _, _, err := net.ParseCIDR(rule.Match); err != nil {
				return fmt.Errorf("security.egress.rules[%d]: invalid CIDR %q: %w", i, rule.Match, err)
			}
		}
	}
	return nil
}

// TaintConfig holds taint tracking configuration for information flow security.
// Taint tracking implements lattice-based information flow control, tracking
// data provenance through operations and preventing sensitive data leakage.
//
// See docs/workflows/taint-tracking.md for full documentation.
type TaintConfig struct {
	// Enabled enables taint tracking for information flow security.
	// When enabled, data from untrusted sources (user input, external requests,
	// untrusted agents) is tagged and prevented from flowing into sensitive sinks
	// (shell execution, network requests with secrets, cross-agent messages).
	Enabled bool `json:"enabled" toml:"enabled"`

	// TaintDBPath is the path to the taint tracking database.
	// Currently in-memory only; this field is reserved for future persistence.
	TaintDBPath string `json:"taint_db_path" toml:"taint_db_path"`

	// Taint label priorities (higher = more restrictive)
	// These control how taints are joined and subsumed.
	Labels TaintLabelsConfig `json:"labels" toml:"labels"`

	// Sink configuration for blocking decisions
	Sinks TaintSinksConfig `json:"sinks" toml:"sinks"`

	// Declassification settings
	Declassification TaintDeclassificationConfig `json:"declassification" toml:"declassification"`
}

// TaintLabelsConfig holds taint label priority settings.
// Higher values indicate more restrictive taint levels.
type TaintLabelsConfig struct {
	UserInput int `json:"user_input"  toml:"user_input"` // Direct user input
	Secret    int `json:"secret"      toml:"secret"`     // API keys, tokens, passwords
	Untrusted int `json:"untrusted"   toml:"untrusted"`  // From sandboxed/untrusted agents
	External  int `json:"external"    toml:"external"`   // From external network requests
	Shell     int `json:"shell"       toml:"shell"`      // Data destined for shell execution
}

// TaintSinksConfig holds taint sink blocking settings.
type TaintSinksConfig struct {
	BlockUserInputShell bool `json:"block_user_input_shell"      toml:"block_user_input_shell"` // Block user input in shell commands
	BlockSecretNetwork  bool `json:"block_secret_network"        toml:"block_secret_network"`   // Block secrets in URLs/network requests
	BlockUntrustedAgent bool `json:"block_untrusted_agent"       toml:"block_untrusted_agent"`  // Block untrusted data in cross-agent messages
	BlockExternalShell  bool `json:"block_external_shell"        toml:"block_external_shell"`   // Block external data in shell commands
}

// TaintDeclassificationConfig holds declassification settings.
type TaintDeclassificationConfig struct {
	// RequireApprovalHigh requires user approval for high-risk declassification.
	RequireApprovalHigh bool `json:"require_approval_high" toml:"require_approval_high"`

	// SafeOperations lists operations that automatically declassify data.
	// Examples: "sanitize", "validate", "hash"
	SafeOperations []string `json:"safe_operations" toml:"safe_operations"`
}

// DefaultOneShotWindow is the default one-shot (TimingAt) catch-up and
// scheduling horizon: a one-shot whose due time is more than this far in the
// past is marked failed (never fired, re-runnable via RunNow), and a one-shot
// due more than this far in the future is rejected at schedule time.
const DefaultOneShotWindow = 2 * time.Hour

// SchedulerConfig holds scheduler settings.
type SchedulerConfig struct {
	Enabled  bool   `json:"enabled"  toml:"enabled"`
	Timezone string `json:"timezone" toml:"timezone"`

	// OneShotWindow bounds the one-shot (TimingAt) horizon, both directions:
	// an overdue one-shot due within this window fires on boot ("run at T"
	// means "run as soon as possible after T"); one due further back is
	// marked failed (never ran, re-runnable via RunNow), and scheduling a
	// one-shot due further ahead than this window is rejected at schedule
	// time (use a cron schedule for far-future triggers). Duration string
	// ("2h", "30m"); zero-value/empty/unparseable = DefaultOneShotWindow
	// (2h) — see EffectiveOneShotWindow.
	OneShotWindow string `json:"one_shot_window" toml:"one_shot_window"`
}

// EffectiveOneShotWindow resolves the one-shot horizon, falling back to
// DefaultOneShotWindow (2h) when the knob is unset, unparseable, or
// non-positive — the zero-value default per the [scheduler] knob contract.
func (c SchedulerConfig) EffectiveOneShotWindow() time.Duration {
	if d, err := time.ParseDuration(c.OneShotWindow); err == nil && d > 0 {
		return d
	}
	return DefaultOneShotWindow
}

// QueueConfig holds job queue settings.
type QueueConfig struct {
	DBPath     string `json:"db_path"     toml:"db_path"`
	MaxRetries int    `json:"max_retries" toml:"max_retries"`

	// InteractiveWindow is the D11/Q1 recency window for the session
	// interactivity signal: a session counts as interactive if it received
	// a user message within this window (or holds the foreground flag).
	// A duration string ("5m") rather than time.Duration on purpose: the
	// JSON5 loader rewrites bare duration tokens to nanosecond integers,
	// which cannot unmarshal into a string field — and rejecting the whole
	// config over this knob would be worse than falling back to the Q1
	// default in the getter.
	InteractiveWindow string `json:"interactive_window" toml:"interactive_window"`

	// HardClaims (HI-5, leaf 13) partitions claim visibility at the store.
	// false (default) = today's soft preference: a job's AgentID pins
	// ordering for that agent's workers but an unpinned (generic pool)
	// worker may still claim ANY pending job. true = hard mode: a generic
	// (empty-agentID) worker claims ONLY wildcard jobs (AgentID == ""), and
	// jobs pinned to another agent stay invisible to every claimant that
	// isn't their pinned agent. See ClaimNextForAgent in internal/queue.
	HardClaims bool `json:"hard_claims" toml:"hard_claims"`
}

// WorkersConfig holds worker pool settings.
type WorkersConfig struct {
	PoolSize           int      `json:"pool_size"            toml:"pool_size"`
	IdleTimeoutSeconds int      `json:"idle_timeout_seconds" toml:"idle_timeout_seconds"`
	DefaultCaps        []string `json:"default_caps"         toml:"default_caps"`
}

// IsolationConfig holds task isolation settings.
type IsolationConfig struct {
	BaseDir     string `json:"base_dir"      toml:"base_dir"`
	AutoGitInit bool   `json:"auto_git_init" toml:"auto_git_init"`
	AutoTest    bool   `json:"auto_test"     toml:"auto_test"`
}
