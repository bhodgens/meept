// Package agents provides agent definition discovery, parsing, and merging.
//
// Agents can be defined in AGENT.md files with YAML frontmatter, following
// the same pattern as skills. The package supports a 3-tier discovery
// hierarchy where higher-priority tiers shadow lower ones.
package agents

import "slices"

import "time"

import (
	"gopkg.in/yaml.v3"

	"github.com/bhodgens/meept/internal/config"
)

// Priority levels for agent discovery (lower is higher priority).
const (
	PriorityProject = 0 // .meept/agents/ (project-local)
	PriorityUser    = 1 // ~/.meept/agents/ (user-global)
	PrioritySystem  = 2 // ~/.config/meept/agents/ (system-wide)
	PriorityBundled = 3 // config/agents/ (bundled defaults)
)

// AgentMetadata holds the parsed YAML frontmatter from an AGENT.md file.
//
//nolint:revive // stutter with package name is intentional for API clarity
type AgentMetadata struct {
	// ID is the unique identifier for this agent (e.g., "coder").
	ID string `yaml:"id"`

	// Name is a human-readable name for the agent.
	Name string `yaml:"name"`

	// Role defines the agent's role: "dispatcher", "executor", "reviewer".
	Role string `yaml:"role"`

	// Description is a one-liner for UI/API display.
	Description string `yaml:"description,omitempty"`

	// Enabled controls whether the agent is loaded. Nil/absent = true (default on).
	// Set explicitly to false in AGENT.md to disable an agent.
	Enabled *bool `yaml:"enabled,omitempty"`

	// CanDelegate controls whether delegate_task is added to the agent's tool set.
	CanDelegate bool `yaml:"can_delegate"`

	// Model can be an alias name or direct model reference.
	Model string `yaml:"model,omitempty"`

	// ModelAlias names a models.json5 alias to resolve for this agent's
	// turns, independent of the agent id (e.g. a "notes" agent bound to
	// the "small" alias). Scalar field: on discovery shadowing the
	// higher-priority tier wins outright (no union merge). Precedence at
	// loop build time: model: > model_alias: > same-id alias > global
	// default (see internal/agent modelRefForAgent).
	ModelAlias string `yaml:"model_alias,omitempty"`

	// EnhancerModel is the small/cheap model used to expand a brief into
	// generator-ready prose before an image or video backend is called.
	// Empty = alias "small" (resolves to small_model).
	EnhancerModel string `yaml:"enhancer_model,omitempty"`

	// EscalationModel is the model (alias name or "provider/model" ref)
	// used for the next fix attempt when verification exhausts
	// max_fix_loops. Mirrors the AgentSpec pipeline field (D1, D14);
	// empty = escalation disabled (escalate-to-user fallback).
	EscalationModel string `yaml:"escalation_model,omitempty"`

	// RefusalModel is the per-agent refusal fallback (alias name or
	// "provider/model" ref). Empty = inherit the global models.json5
	// refusal_model slot; both empty = refusal fallback disabled for this
	// agent (precedence: per-agent spec field > global slot > off).
	RefusalModel string `yaml:"refusal_model,omitempty"`

	// SupervisorModel is the per-agent refusal-supervisor judge model
	// (alias name or "provider/model" ref; refusal-supervisor plan
	// C-RS1/A1/D2). Empty = inherit the global models.json5
	// supervisor_model slot; both empty = the classifier lane
	// (precedence: per-agent spec field > global slot > classifier lane
	// — mirrors the RefusalModel chain). Scalar field: on discovery
	// shadowing the higher-priority tier wins outright (no union merge),
	// exactly like refusal_model/model_alias. The underscore key parses
	// natively via the yaml tag.
	SupervisorModel string `yaml:"supervisor_model,omitempty"`

	// SupervisorRetryBudget overrides the global refusal_supervisor
	// retry_budget for this agent. 0 = inherit the global budget
	// (default 1). Scalar field: on discovery shadowing the
	// higher-priority tier's non-zero value wins; an omitted key stays 0
	// and preserves the base at merge time (the spec merge treats 0 as
	// "inherit"). The underscore key parses natively via the yaml tag.
	SupervisorRetryBudget int `yaml:"supervisor_retry_budget,omitempty"`

	// PromptComponents lists component IDs (e.g., "base.constitution") that wrap
	// the AGENT.md body when assembling the system prompt.
	PromptComponents []string `yaml:"prompt_components,omitempty"`

	// ReviewsDomain declares the review domain (code|debug|plan|analysis|test)
	// for reviewer agents. Used by ReviewPolicy.SelectReviewer for dynamic
	// reviewer routing. Empty for non-reviewer agents.
	ReviewsDomain string `yaml:"reviews_domain,omitempty"`

	// AdditionalTools are tools beyond baseline that this agent can use.
	AdditionalTools []string `yaml:"additional_tools,omitempty"`

	// Capabilities are capability tags for model selection.
	Capabilities []string `yaml:"capabilities,omitempty"`

	// AvailableSkills lists skill names this agent can invoke.
	AvailableSkills []string `yaml:"available_skills,omitempty"`

	// SkillTriggers maps keywords to skill names for automatic invocation.
	SkillTriggers map[string]string `yaml:"skill_triggers,omitempty"`

	// Intents lists the classifier lanes (intent names) this agent is the
	// destination for, e.g. ["code", "review", "tooluse"]. The lane-to-agent
	// routing index in internal/agent is built from this field, so a new
	// specialist becomes routable by adding AGENT.md frontmatter alone - no
	// Go change. Empty/absent = the agent declares no lanes and is reachable
	// only by explicit handoff.
	Intents []string `yaml:"intents,omitempty"`

	// Groups lists the agent groups this agent belongs to (e.g. membership
	// in [coders, oncall]). A single word key, so it parses natively in the
	// underscore form (no altMeta lane needed). Scalar-replacement semantics
	// on shadowing and merge: a higher tier or override replaces the list
	// outright (model_alias precedent), never a union.
	Groups []string `yaml:"groups,omitempty"`

	// MemoryMaxScope caps this agent's memory recall scope (leaf
	// 03-agent-recall-wiring C3): "" / "project" (default), "user",
	// "global". The underscore key parses natively via the yaml tag.
	MemoryMaxScope string `yaml:"memory_max_scope,omitempty"`

	// DelegateContext declares the context handoff scope when THIS agent
	// is spawned as a delegated child (DSH-1 fork-seed gate):
	// "" / "task" (default — the child starts from its task brief alone,
	// exactly like any meept agent; a fork request degrades to a fresh
	// brief) or "full" (a Mode:"fork" spawn seeds this child with the
	// parent's completed-turn transcript snapshot at the spawn boundary).
	// The knob lives on the DELEGATED agent's own configuration — the
	// requesting parent cannot force transcript inheritance onto an
	// agent that did not opt in. Unknown values fail safe to "task" at
	// the fork gate (internal/agent delegate.go), mirroring
	// memory_max_scope's fail-safe posture (no parse-time validation).
	DelegateContext string `yaml:"delegate_context,omitempty"`

	// MaxIterations is the maximum reasoning cycles.
	MaxIterations int `yaml:"max_iterations,omitempty"`

	// TimeoutSeconds is the maximum duration for a single request.
	TimeoutSeconds int `yaml:"timeout_seconds,omitempty"`

	// MaxTokensPerTurn limits tokens per turn.
	MaxTokensPerTurn int `yaml:"max_tokens_per_turn,omitempty"`

	// MaxConversationTokens is the total token budget per conversation turn.
	MaxConversationTokens int `yaml:"max_conversation_tokens,omitempty"`

	// MaxMemoryRefs limits memory references to inject.
	MaxMemoryRefs int `yaml:"max_memory_refs,omitempty"`

	// Temperature controls LLM randomness (nil = use default).
	Temperature *float64 `yaml:"temperature,omitempty"`

	// TopP controls nucleus sampling (nil = use default).
	TopP *float64 `yaml:"top_p,omitempty"`

	// Reasoning holds per-agent reasoning/thinking settings (effort tier,
	// self-modulation bounds, budget override). Nil = defer to model default.
	Reasoning *AgentReasoningMetadata `yaml:"reasoning,omitempty"`

	// Verification configures post-completion verification for this agent.
	// Nil = use DefaultVerificationConfig() at spec conversion time.
	Verification *VerificationMetadata `yaml:"verification,omitempty" json:"verification,omitempty"`

	// Gate configures the roster quality gate (e.g. "go test ./...") that
	// runs after turns which mutated the workspace. Nil = no gate. The
	// registry converts it to a RosterGateConfig; see
	// internal/agent/roster_gate.go. This is the per-agent AGENT.md path and
	// is orthogonal to employees.defaults.gate.enabled (the employee kill
	// switch).
	Gate *GateMetadata `yaml:"gate,omitempty" json:"gate,omitempty"`

	// Executor selects the turn producer for this agent: "" or "local" =
	// the built-in LLM reasoning loop (default), "acp" = an external ACP
	// harness named by ACP.Agent (see docs/workflows/acp-employees.md).
	// Any other value is a parse error.
	Executor string `yaml:"executor,omitempty" json:"executor,omitempty"`

	// ACP carries the external ACP harness binding used when Executor is
	// "acp". Nil for local-loop agents; required (with a non-empty Agent)
	// when Executor is "acp".
	ACP *ACPAgentMetadata `yaml:"acp,omitempty" json:"acp,omitempty"`
}

// ACPAgentMetadata is the AGENT.md frontmatter form of the `acp:` block
// (executor: acp). The registry converts it to agent.ACPSpec. Underscore key
// forms are canonical; camelCase variants are merged in parseMetadata.
type ACPAgentMetadata struct {
	// Agent is the catalog id in acp_agents.json5 (e.g. "hermes").
	Agent string `yaml:"agent" json:"agent"`
	// Persona is the session key for the multi-session lane: N personas
	// share one catalog entry. Empty = the catalog default session.
	Persona string `yaml:"persona,omitempty" json:"persona,omitempty"`
	// CommandArgs are argv entries appended after the catalog command
	// (e.g. ["-p", "borg"] selects the hermes profile).
	CommandArgs []string `yaml:"command_args,omitempty" json:"command_args,omitempty"`
	// PermissionMode optionally overrides the global [acp] permission_mode
	// for this agent (precedence: agent definition > global config).
	PermissionMode string `yaml:"permission_mode,omitempty" json:"permission_mode,omitempty"`
	// DecisionThreshold is only meaningful with permission_mode: decision.
	DecisionThreshold float64 `yaml:"decision_threshold,omitempty" json:"decision_threshold,omitempty"`
}

// GateMetadata is the AGENT.md frontmatter form of the roster quality gate.
// The registry converts it to a per-agent gate. Contract C2 (frozen).
type GateMetadata struct {
	// Command is the shell command run in the session workdir after a
	// mutating turn. Empty means no gate.
	Command string `yaml:"command,omitempty" json:"command,omitempty"`
	// TimeoutSeconds kills the gate command after this many seconds.
	// Zero/unset = DefaultGateTimeoutSeconds (300) at conversion time.
	TimeoutSeconds int `yaml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty"`
	// SkipWhenUnchanged skips re-running a previously FAILED gate when the
	// workspace is unchanged since the failure. Absent YAML key parses as
	// true (see UnmarshalYAML).
	SkipWhenUnchanged bool `yaml:"skip_when_unchanged" json:"skip_when_unchanged"`

	// skipExplicit records that skip_when_unchanged was explicitly present
	// in the parsed frontmatter. It exists only so NormalizeGateDefaults can
	// distinguish "unset" from "false" for a plain-bool field; programmatic
	// construction without parsing leaves it false, which normalizes to the
	// true default (same documented caveat as employee.GateConfig).
	skipExplicit bool
}

// NormalizeGateDefaults applies roster-gate defaults at conversion time:
// TimeoutSeconds unset/<=0 becomes DefaultGateTimeoutSeconds (300) and
// SkipWhenUnchanged defaults to true unless explicitly configured false in
// parsed frontmatter. Callers converting GateMetadata to a runtime gate
// MUST call this first.
func (m *GateMetadata) NormalizeGateDefaults() {
	if m == nil {
		return
	}
	if m.TimeoutSeconds <= 0 {
		m.TimeoutSeconds = DefaultGateTimeoutSeconds
	}
	if !m.skipExplicit {
		m.SkipWhenUnchanged = true
	}
}

// UnmarshalYAML implements yaml.Unmarshaler. It decodes the C2 field set and
// records whether skip_when_unchanged was explicitly present so
// NormalizeGateDefaults can distinguish unset (default true) from an
// explicit false.
func (m *GateMetadata) UnmarshalYAML(value *yaml.Node) error {
	var aux struct {
		Command           string `yaml:"command"`
		TimeoutSeconds    int    `yaml:"timeout_seconds"`
		SkipWhenUnchanged *bool  `yaml:"skip_when_unchanged"`
	}
	if err := value.Decode(&aux); err != nil {
		return err
	}
	m.Command = aux.Command
	m.TimeoutSeconds = aux.TimeoutSeconds
	m.SkipWhenUnchanged = aux.SkipWhenUnchanged == nil || *aux.SkipWhenUnchanged
	m.skipExplicit = aux.SkipWhenUnchanged != nil
	return nil
}

// DefaultGateTimeoutSeconds is the roster gate timeout applied when
// GateMetadata.TimeoutSeconds is unset.
const DefaultGateTimeoutSeconds = 300

// VerificationMetadata is the AGENT.md frontmatter form of per-agent
// verification config. The registry converts it to agent.VerificationConfig.
type VerificationMetadata struct {
	// Enabled controls whether verification runs after this agent completes.
	// Nil = use default (true).
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	// Model overrides the model used for verification.
	Model string `yaml:"model,omitempty" json:"model,omitempty"`
	// AutoTrigger controls whether verification triggers automatically.
	// Nil = use default (true).
	AutoTrigger *bool `yaml:"auto_trigger,omitempty" json:"auto_trigger,omitempty"`
	// MaxFixLoops is the maximum number of fix-reverify cycles.
	// 0 = use default (3).
	MaxFixLoops int `yaml:"max_fix_loops,omitempty" json:"max_fix_loops,omitempty"`
}

// AgentReasoningMetadata is the AGENT.md frontmatter form of the per-agent
// reasoning config. The registry converts it to llm.AgentReasoningConfig at
// load time.
type AgentReasoningMetadata struct {
	// Effort is the initial reasoning tier (e.g. "high", "xhigh").
	Effort string `yaml:"effort,omitempty"`

	// AllowSelfModulation permits the agent loop to change effort between
	// turns. Default false.
	AllowSelfModulation bool `yaml:"allow_self_modulation"`

	// MinEffort / MaxEffort bound self-modulation. Empty = no bound on
	// that side.
	MinEffort string `yaml:"min_effort,omitempty"`
	MaxEffort string `yaml:"max_effort,omitempty"`

	// BudgetTokens overrides the tier→budget mapping for this agent.
	BudgetTokens *int `yaml:"budget_tokens,omitempty"`

	// Force bypasses capability gating.
	Force bool `yaml:"force"`
}

// IsEnabled reports whether the agent should be loaded. Nil (absent in
// frontmatter) is treated as true per the AGENT.md schema contract.
func (m *AgentMetadata) IsEnabled() bool {
	if m == nil || m.Enabled == nil {
		return true
	}
	return *m.Enabled
}

// AgentDefinition represents a fully parsed agent definition from AGENT.md.
//
//nolint:revive // stutter with package name is intentional for API clarity
type AgentDefinition struct {
	// Metadata from YAML frontmatter.
	AgentMetadata `yaml:",inline"`

	// Body contains the markdown instructions for the agent.
	Body string `json:"body"`

	// Path is the filesystem path the agent was loaded from.
	Path string `json:"path"`

	// Priority indicates the discovery tier (0=project, 1=user, 2=system, 3=bundled).
	Priority int `json:"priority"`
}

// Timeout returns the timeout as a time.Duration.
func (d *AgentDefinition) Timeout() time.Duration {
	if d.TimeoutSeconds <= 0 {
		return 5 * time.Minute // default
	}
	return time.Duration(d.TimeoutSeconds) * time.Second
}

// HasTool checks if the agent has a specific additional tool.
func (d *AgentDefinition) HasTool(tool string) bool {
	return slices.Contains(d.AdditionalTools, tool)
}

// HasCapability checks if the agent has a specific capability.
func (d *AgentDefinition) HasCapability(capability string) bool {
	return slices.Contains(d.Capabilities, capability)
}

// HasSkill checks if the agent has access to a specific skill.
func (d *AgentDefinition) HasSkill(skill string) bool {
	return slices.Contains(d.AvailableSkills, skill)
}

// GetSkillForTrigger returns the skill name for a trigger keyword.
func (d *AgentDefinition) GetSkillForTrigger(keyword string) string {
	if d.SkillTriggers == nil {
		return ""
	}
	return d.SkillTriggers[keyword]
}

// DefaultMetadata returns sensible default values for agent metadata.
func DefaultMetadata() AgentMetadata {
	return AgentMetadata{
		Role:             config.AgentRoleExecutor,
		Description:      "",  // empty default; AGENT.md should provide one
		Enabled:          nil, // nil means true per IsEnabled() contract; explicit for clarity
		CanDelegate:      false,
		PromptComponents: nil, // no components → body-only system prompt
		ReviewsDomain:    "",  // empty for non-reviewer agents
		MaxIterations:    25,
		TimeoutSeconds:   300,
		MaxTokensPerTurn: 4096,
		MaxMemoryRefs:    20,
	}
}

// DiscoveryTier represents a directory tier for agent discovery.
type DiscoveryTier struct {
	Path     string
	Priority int
}
