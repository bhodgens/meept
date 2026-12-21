// Package config provides configuration loading and validation for meept.
package config

import (
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/langcode"
	"github.com/bhodgens/meept/internal/secrets"
)

// Agent ID constants used throughout the codebase as identifiers. These are
// the canonical IDs referenced by routing tables, review policies, and
// worker bootstrapping. The canonical definitions live in AGENT.md files
// under config/agents/<id>/AGENT.md; these constants exist so Go callers
// can reference agent IDs without string literals.
const (
	AgentIDDispatcher = "dispatcher"
	AgentIDCoder      = "coder"
	AgentIDDebugger   = "debugger"
	AgentIDPlanner    = "planner"
	AgentIDAnalyst    = "analyst"
	AgentIDCommitter  = "committer"
	AgentIDScheduler  = "scheduler"
	AgentIDChat       = "chat"
	AgentIDResearcher = "researcher"

	// Knowledge-work specialists (Plan 2: Agent Roster Extension).
	AgentIDWriter    = "writer"
	AgentIDArchitect = "architect"
	AgentIDSkeptic   = "skeptic"
	AgentIDLibrarian = "librarian"

	// Media specialists (image/video generation + image identification).
	AgentIDImageGen = "image-gen"
	AgentIDVideoGen = "video-gen"
	AgentIDImageID  = "image-id"
)

// Agent role constants used for role validation and assignment.
const (
	AgentRoleDispatcher     = "dispatcher"
	AgentRoleExecutor       = "executor"
	AgentRoleConversational = "conversational"
	AgentRoleReviewer       = "reviewer"
	AgentRoleBot            = "bot"
)

// Config is the root configuration structure loaded from meept.toml.
//
//gendoc:section config
//gendoc:desc Root configuration structure containing all subsystem configurations.
//gendoc:example [config] daemon.socket_path = "~/.meept/meept.sock"
type Config struct {
	Daemon              DaemonConfig              `json:"daemon"             toml:"daemon"`
	Transport           TransportConfig           `json:"transport"          toml:"transport"`
	LLM                 LLMConfig                 `json:"llm"                toml:"llm"`
	Memory              MemoryConfig              `json:"memory"             toml:"memory"`
	Memvid              MemvidConfig              `json:"memvid"             toml:"memvid"`
	MultiAgent          MultiAgentConfig          `json:"multiagent"         toml:"multiagent"`
	Agents              AgentsConfig              `json:"agents"             toml:"agents"`
	Agent               AgentConfig               `json:"agent"              toml:"agent"`
	Security            SecurityConfig            `json:"security"           toml:"security"`
	ToolProviders       ToolProvidersConfig       `json:"tool_providers"     toml:"tool_providers"`
	Scheduler           SchedulerConfig           `json:"scheduler"          toml:"scheduler"`
	Queue               QueueConfig               `json:"queue"              toml:"queue"`
	Workers             WorkersConfig             `json:"workers"            toml:"workers"`
	Isolation           IsolationConfig           `json:"isolation"          toml:"isolation"`
	Telegram            TelegramConfig            `json:"telegram"           toml:"telegram"`
	Web                 WebConfig                 `json:"web"                toml:"web"`
	MCP                 MCPConfig                 `json:"mcp"                toml:"mcp"`
	ACP                 ACPConfig                 `json:"acp"                toml:"acp"`
	Plugins             PluginsConfig             `json:"plugins"            toml:"plugins"`
	Workspace           WorkspaceConfig           `json:"workspace"          toml:"workspace"`
	Skills              SkillsConfig              `json:"skills"             toml:"skills"`
	SelfImprove         SelfImproveConfig         `json:"selfimprove"        toml:"selfimprove"`
	Eval                EvalConfig                `json:"eval"               toml:"eval"`
	Orchestrator        OrchestratorConfig        `json:"orchestrator"       toml:"orchestrator"`
	Shadow              ShadowConfig              `json:"shadow"             toml:"shadow"`
	DistributedMemory   DistributedMemoryConfig   `json:"distributed_memory" toml:"distributed_memory"`
	QAgent              QAgentConfig              `json:"q_agent"            toml:"q_agent"`
	CodeIntel           CodeIntelConfig           `json:"code_intel"         toml:"code_intel"`
	Calendar            CalendarConfig            `json:"calendar"           toml:"calendar"`
	Tooling             ToolingConfig             `json:"tooling"            toml:"tooling"`
	Compaction          CompactionConfig          `json:"compaction"         toml:"compaction"`
	Spill               SpillConfig               `json:"spill"              toml:"spill"`
	AuditLog            AuditLogConfig            `json:"auditlog"           toml:"auditlog"`
	Session             SessionConfig             `json:"session"            toml:"session"`
	Cluster             ClusterConfig             `json:"cluster"             toml:"cluster"`
	Bots                BotsConfig                `json:"bots"                toml:"bots"`
	Employees           EmployeesConfig           `json:"employees"           toml:"employees"`
	Plans               PlansConfig               `json:"plans"               toml:"plans"`
	Projects            ProjectsConfig            `json:"projects"            toml:"projects"`
	ProjectsRecent      ProjectRecentConfig       `json:"projects_recent"     toml:"projects_recent"`
	STT                 STTConfig                 `json:"stt"                 toml:"stt"`
	TTS                 TTSConfig                 `json:"tts"                 toml:"tts"`
	Voice               VoiceConfig               `json:"voice"                toml:"voice"`
	OAuth               OAuthConfig               `json:"oauth"               toml:"oauth"`
	Analytics           AnalyticsConfig           `json:"analytics,omitzero" toml:"analytics"`
	Notifications       NotificationsConfig       `json:"notifications,omitzero" toml:"notifications"`
	Runtime             RuntimeConfig             `json:"runtime"             toml:"runtime"`
	PTY                 PTYConfig                 `json:"pty"                  toml:"pty"`
	Reasoning           ReasoningGlobalConfig     `json:"reasoning"            toml:"reasoning"`
	Hooks               HooksConfig               `json:"hooks"                toml:"hooks"`
	ReflectionCollector ReflectionCollectorConfig `json:"reflection_collector" toml:"reflection_collector"`
	Backup              BackupConfig              `json:"backup"              toml:"backup"`
	PeerSync            PeerSyncConfig            `json:"peer_sync"           toml:"peer_sync"`
	ConfigSync          ConfigSyncConfig          `json:"config_sync"         toml:"config_sync"`
	Learning            LearningConfig            `json:"learning"            toml:"learning"`
	Media               MediaConfig               `json:"media"               toml:"media"`
	Secrets             SecretsConfig             `json:"secrets"             toml:"secrets"`
	Browser             BrowserConfig             `json:"browser"             toml:"browser"`
	Transcript          TranscriptConfig          `json:"transcript"          toml:"transcript"`
	MultiUser           MultiUserConfig           `json:"multiuser"           toml:"multiuser"`
	Hermes              HermesConfig              `json:"hermes"               toml:"hermes"`
	Metrics             MetricsConfig             `json:"metrics"              toml:"metrics"`
	GitHub              GitHubConfig              `json:"github"               toml:"github"`
	Intake              IntakeConfig              `json:"intake"               toml:"intake"`
	// Tools is the ROOT [tools] section (registry tool-execution
	// defaults, HI-3) — NOT the nested [agent.tools] (AgentToolsConfig)
	// above. The daemon arms tools.Registry from it at construction.
	Tools      ToolsConfig      `json:"tools"                toml:"tools"`
	Kanban     KanbanConfig     `json:"kanban"               toml:"kanban"`
	Slack      SlackConfig      `json:"slack"                toml:"slack"`
	Signal     SignalConfig     `json:"signal"               toml:"signal"`
	Delegation DelegationConfig `json:"delegation,omitzero"  toml:"delegation"`
	Contact    ContactConfig    `json:"contact,omitzero"     toml:"contact"`
	Ledger     LedgerConfig     `json:"ledger"               toml:"ledger"`
	Parking    ParkingConfig    `json:"parking"              toml:"parking"`
	Awareness  AwarenessConfig  `json:"awareness"            toml:"awareness"`
	// RefusalSupervisor configures the opt-in refusal-supervisor judge
	// lane (refusal-supervisor plan C-RS1, A1): the refusal_supervisor
	// block of meept.json5 — a small local judge that inspects
	// near-boundary replies and can disclose, one-hop retry, sanitize,
	// or surface per the resolved action. Absent/zero block = feature
	// off (byte-identical); defaults resolve through the
	// RefusalSupervisorConfig Resolved* methods (config.go). Field docs
	// and a live-usage quickstart: docs/workflows/refusal-supervisor.md.
	RefusalSupervisor RefusalSupervisorConfig `json:"refusal_supervisor,omitempty" toml:"refusal_supervisor,omitempty"`
}

// ParkingConfig groups parked-turn persistence options (tree
// 20261110-parked-turns-as-jobs).
type ParkingConfig struct {
	// QueueBackend stores parked turns as queue jobs (type "parked_turn",
	// wake = next_retry_at, owner = claimed_by) instead of parks.db.
	// Opt-in, default false: disabled keeps the sqlite park path
	// byte-identical (docs/agents/opt-in-defaults.md).
	QueueBackend bool `json:"queue_backend" toml:"queue_backend"`
}

// GitHubConfig configures the GitHub PR/CI tool set ([github]). Disabled by
// default — the eight github_* tools register with the daemon only when
// enabled=true. TokenSecret is resolved at registration time, not loaded
// here: a path that exists on disk (or points through ~/.meept) is read as
// a token FILE (whitespace-trimmed, missing/empty fails closed with
// githubsvc.ErrNoToken); anything else is treated as a named secret in the
// secrets broker. The token itself NEVER lives in this config.
//
//gendoc:section github
//gendoc:desc GitHub PR/CI tool set: enable flag, token source (file path or broker secret name), default owner/repo target, optional GitHub Enterprise base URL.
//gendoc:example [github] enabled = true, token_secret = "~/.meept/github-token", default_owner = "octo"
type GitHubConfig struct {
	Enabled      bool   `json:"enabled"       toml:"enabled"`
	TokenSecret  string `json:"token_secret"  toml:"token_secret"`
	DefaultOwner string `json:"default_owner" toml:"default_owner"`
	DefaultRepo  string `json:"default_repo"  toml:"default_repo"`
	BaseURL      string `json:"base_url,omitempty" toml:"base_url,omitempty"`
}

// DelegationConfig configures the delegation subsystem ([delegation] block,
// dsh-convergence B4): the model-selection policy applied to every spawned
// child's provider/model route.
//
//gendoc:section delegation
//gendoc:desc Delegation model-selection policy: enable per-child provider/model selection and the exact allowed_routes allowlist (empty = allow all).
//gendoc:example [delegation] enabled = true, allowed_routes = [["openai","gpt-5"],["anthropic","claude-sonnet"]]
type DelegationConfig struct {
	// Enabled turns on per-child model selection (dsh B4). When false (the
	// default), request provider/model fields are ignored and the child
	// inherits the configured (or parent) route — the pre-existing behavior.
	Enabled bool `json:"enabled" toml:"enabled"`

	// AllowedRoutes is the exact provider+model allowlist a child's
	// resolved route must match before it may spawn. An empty list means
	// NO allowlist is in force: every resolvable route is permitted. Each
	// entry is a [provider, model] pair (or an object with provider/model
	// keys in JSON5). Enforced by modelselect.PreflightRoute at the spawn
	// boundary — an unlisted route fails the delegation visibly, with no
	// child created.
	AllowedRoutes []AllowedModelRouteConfig `json:"allowed_routes,omitempty" toml:"allowed_routes"`
}

// AllowedModelRouteConfig is one exact provider+model pair in the
// [delegation] allowed_routes allowlist.
type AllowedModelRouteConfig struct {
	Provider string `json:"provider" toml:"provider"`
	Model    string `json:"model"    toml:"model"`
}

// IntakeConfig configures the GitHub ticket intake ([intake]): a poller
// watches a repo for label-gated tickets and maps them to employee goals.
// Opt-in — disabled by default, no poller is scheduled when Enabled=false.
// PollInterval is declared as a STRING ("5m") and parsed at wiring time;
// it is registered in the json5 loader's stringDurationKeys exemption so
// the duration-rewrite pass never converts it to a nanosecond integer.
//
//gendoc:section intake
//gendoc:desc GitHub ticket intake: poll a watch_repo for label-gated tickets and map them to employee goals (opt-in; disabled by default).
//gendoc:example [intake] enabled = true, default_employee = "factory-bot", poll_interval = "5m", watch_repo = "octo/forge"
type IntakeConfig struct {
	// Enabled turns on the intake poller (default: false, opt-in).
	Enabled bool `json:"enabled" toml:"enabled"`
	// DefaultEmployee is the employee goals are created for — REQUIRED
	// when Enabled (see ValidateEnabled).
	DefaultEmployee string `json:"default_employee" toml:"default_employee"`
	// PollInterval is the poll cadence as a Go duration string
	// (default "5m"). Held as a string; parsed at wiring time.
	PollInterval string `json:"poll_interval" toml:"poll_interval"`
	// WatchRepo is the "owner/repo" repository polled for tickets —
	// REQUIRED when Enabled (see ValidateEnabled).
	WatchRepo string `json:"watch_repo" toml:"watch_repo"`
	// RequiredLabels are the labels a ticket must carry to qualify
	// (default ["factory"]).
	RequiredLabels []string `json:"required_labels" toml:"required_labels"`
	// DoneLabel marks a ticket done after write-back
	// (default "factory:done").
	DoneLabel string `json:"done_label" toml:"done_label"`
	// GateCommand is an optional quality-gate command attached to
	// goals created by intake.
	GateCommand string `json:"gate_command" toml:"gate_command"`
	// ProjectNumber is a GitHub Projects V2 project number for
	// ticket projection; 0 = projection disabled.
	ProjectNumber int64 `json:"project_number" toml:"project_number"`
	// Sources is the intake source registry (HI-6, leaf 15): a list of
	// kind-bearing entries driving daemon wiring — {kind:"github",
	// repo, required_labels} and {kind:"webhook", source_id}. Empty
	// (the shipped default) keeps the legacy single-poller shape: the
	// top-level watch_repo/required_labels fields build the one GitHub
	// source, byte-identical wiring. When non-empty the registry is
	// authoritative and each entry is validated per kind.
	Sources []IntakeSource `json:"sources" toml:"sources"`
}

// IntakeSource is one entry of intake.sources (HI-6). Kind selects the
// built-in source implementation; the kind-specific params are flat
// here because the registry is small and config decoding stays
// schema-typed (no map[string]any escape hatch).
type IntakeSource struct {
	// Kind is the registry key: "github" (poll watch repo) or "webhook"
	// (push source feeding the same ticket->goal->projection seam). Any
	// other value fails ValidateEnabled — the registry knows only
	// shipped kinds.
	Kind string `json:"kind" toml:"kind"`
	// Repo is the "owner/repo" watched — REQUIRED for kind "github".
	Repo string `json:"repo" toml:"repo"`
	// RequiredLabels is the per-source label gate (github kind; empty
	// = no gate).
	RequiredLabels []string `json:"required_labels" toml:"required_labels"`
	// SourceID identifies a webhook source (its tickets namespace as
	// intake:<sourceID>#<event_id>) — REQUIRED for kind "webhook".
	SourceID string `json:"source_id" toml:"source_id"`
}

// KanbanConfig carries the [kanban] board-projection subsystem block
// (plans/kanban-board master.md contract C9). The subsystem is DEFAULT-ON
// opt-out (DefaultConfig: Enabled=true, SidecarEnabled=true): setting
// Enabled=false is the opt-out — the daemon opens no kanban store, starts
// no projector, and registers no kanban.* RPC, and the boot path stays
// byte-identical to a config without the block.
type KanbanConfig struct {
	// Enabled turns on the kanban subsystem: store, projector, RPC
	// (default: true, opt-out — set false for the byte-identical
	// pre-kanban boot).
	Enabled bool `json:"enabled" toml:"enabled"`
	// SidecarEnabled turns on the daemon-spawned meept-kanban gateway
	// (default: true, opt-out; requires Enabled).
	SidecarEnabled bool `json:"sidecar_enabled" toml:"sidecar_enabled"`
	// SidecarBind is the sidecar's HTTP listen address (default
	// "127.0.0.1:8790"). A NON-loopback value is the explicit operator
	// knob required by C7: the sidecar refuses an accidental LAN bind
	// and logs a loud boot warning when this names a non-loopback
	// address (TLS terminates at an operator proxy; no TLS here).
	SidecarBind string `json:"sidecar_bind" toml:"sidecar_bind"`
	// WIPMode governs card.move against Column.WIP limits (C10):
	// "warn" moves but emits a kanban.board.changed note, "block"
	// refuses with ErrWIPFull. Any other value fails load validation.
	WIPMode string `json:"wip_mode" toml:"wip_mode"`
	// ReconcileInterval is the periodic full-rebuild cadence as a Go
	// duration string (default "0s" = disabled). Held as a string,
	// parsed at wiring time by 07/01-daemon-wiring — register the key
	// in stringDurationKeys (json5_loader.go) so the loader's duration
	// preprocessing keeps it a string.
	ReconcileInterval string `json:"reconcile_interval" toml:"reconcile_interval"`
	// AllowedOrigins extends the sidecar's WS Origin allow-list with
	// EXACT scheme://host[:port] entries — the documented Caddy/nginx
	// TLS-proxy deployment, where the proxy presents the public Origin
	// that the loopback-only default rejects. No wildcards, no paths,
	// no suffix matching (origin trust is exact). Empty (the default)
	// keeps the current same-origin/loopback posture byte-identical.
	// The daemon passes each entry to the sidecar as -allow-origin
	// (internal/daemon/kanban_boot.go); the sidecar never reads this
	// config itself (C7 sidecar-minimal).
	AllowedOrigins []string `json:"allowed_origins" toml:"allowed_origins"`
	// GitHubSync is the deferred inbound GitHub Projects sync knob
	// (issue bhodgens/meept#133). Code must NOT read beyond the knob.
	GitHubSync struct {
		Enabled bool `json:"enabled" toml:"enabled"`
	} `json:"github_sync" toml:"github_sync"`
}

// Validate checks the enum-typed kanban fields. Cheap and total: wip_mode
// accepts exactly "warn" and "block" per C9/C10. The empty string is valid
// too — it means the block was absent (a hand-built Config literal), and the
// wiring layer treats it as the "warn" default exactly like DefaultConfig.
// allowed_origins entries are validated unconditionally (an empty list —
// the default — stays byte-identical): each must be an exact
// scheme://host[:port] origin — http/https only, no wildcard, no path or
// trailing slash, no credentials or query. Origin trust is exact-match;
// a fuzzy-looking entry is a misconfiguration, not a feature.
func (c KanbanConfig) Validate() error {
	switch c.WIPMode {
	case "", "warn", "block":
	default:
		return fmt.Errorf("kanban.wip_mode %q invalid, want \"warn\" or \"block\"", c.WIPMode)
	}
	for _, origin := range c.AllowedOrigins {
		if !kanbanAllowedOriginValid(origin) {
			return fmt.Errorf("kanban.allowed_origins entry %q invalid, want exact scheme://host[:port] (http or https, no path, wildcard, or trailing slash)", origin)
		}
	}
	return nil
}

// kanbanAllowedOriginValid is the config-side twin of the gateway's
// normalizeOrigin: http/https, host present, no path/query/userinfo,
// no wildcard character. Kept stdlib-parse based so load-time validation
// and serve-time normalization agree.
func kanbanAllowedOriginValid(origin string) bool {
	trimmed := strings.TrimSpace(origin)
	if trimmed == "" || strings.ContainsAny(trimmed, "*?") {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	if u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	// Browsers send bare origins; a path (even "/") or a trailing slash
	// is an operator pasting a URL, not an Origin.
	if u.Path != "" {
		return false
	}
	return true
}

// ValidateEnabled checks the REQUIRED-when-enabled fields: it names EVERY
// missing one so the operator can fix the config in one pass. No-op when
// Enabled=false.
func (c IntakeConfig) ValidateEnabled() error {
	if !c.Enabled {
		return nil
	}
	var missing []string
	if c.DefaultEmployee == "" {
		missing = append(missing, "default_employee")
	}
	if c.WatchRepo == "" {
		missing = append(missing, "watch_repo")
	}
	if len(missing) > 0 {
		return fmt.Errorf("intake.enabled requires intake.%s to be set", strings.Join(missing, " and intake."))
	}
	// Per-kind source-registry validation (HI-6, leaf 15): the registry
	// knows only shipped kinds, and each kind's required params must be
	// present. Empty Sources is the legacy single-poller shape — valid.
	for i, src := range c.Sources {
		switch src.Kind {
		case "github":
			owner, repo, ok := strings.Cut(src.Repo, "/")
			if !ok || owner == "" || repo == "" {
				return fmt.Errorf("intake.sources[%d]: kind \"github\" requires a valid repo \"owner/repo\", got %q", i, src.Repo)
			}
		case "webhook":
			if src.SourceID == "" {
				return fmt.Errorf("intake.sources[%d]: kind \"webhook\" requires source_id", i)
			}
		default:
			return fmt.Errorf("intake.sources[%d]: unknown kind %q (registry knows %q and %q)", i, src.Kind, "github", "webhook")
		}
	}
	return nil
}

// SlackConfig configures the HITL Slack approval channel ([comm.slack],
// json key "slack"): a services.PushChannel that publishes pending ACP
// permission requests as interactive Slack messages and resolves approver
// button clicks through the ACP human permission relay. Opt-in — disabled
// by default; when disabled nothing registers, no route is served, and no
// goroutine runs. Mirrors slack.SlackConfig (internal/comm/slack); config
// does not import the channel package and the daemon maps the fields in
// internal/daemon/slack_wiring.go, per the ResolverConfig convention.
// BotToken and SigningSecret support the ${VAR} env indirection the JSON5
// loader applies (ExpandEnvVars) before decoding; the values themselves
// are never logged.
//
//gendoc:section slack
//gendoc:desc HITL Slack approval channel: post pending ACP permission requests to a fixed channel and resolve approver clicks via the permission relay (opt-in; disabled by default).
//gendoc:example [slack] enabled = true, bot_token = "${SLACK_BOT_TOKEN}", signing_secret = "${SLACK_SIGNING_SECRET}", channel_id = "C0123456789"
type SlackConfig struct {
	// Enabled turns the channel on (default: false, opt-in).
	Enabled bool `json:"enabled" toml:"enabled"`
	// BotToken is the Slack bot token (xoxb-...), chat:write scope.
	// Env indirection (${VAR}) only — never plaintext in logs.
	BotToken string `json:"bot_token" toml:"bot_token"`
	// SigningSecret is the Slack app signing secret used to verify the
	// v0 HMAC signature on interaction callbacks.
	SigningSecret string `json:"signing_secret" toml:"signing_secret"`
	// ChannelID is the fixed Slack channel the approval cards post to.
	ChannelID string `json:"channel_id" toml:"channel_id"`
	// AllowedUserIDs are the Slack user IDs allowed to answer approval
	// requests. Empty allows NOBODY (fail closed) — unlike the Telegram
	// precedent where empty means all.
	AllowedUserIDs []string `json:"allowed_user_ids" toml:"allowed_user_ids"`
	// APIBaseURL overrides the Slack Web API base (default
	// https://slack.com/api); tests point it at a local server.
	// Never logged.
	APIBaseURL string `json:"api_base_url" toml:"api_base_url"`
}

// ValidateEnabled checks the REQUIRED-when-enabled fields of the Slack
// block: bot_token, signing_secret, and channel_id must all be set when
// Enabled=true; no-op when disabled.
func (c SlackConfig) ValidateEnabled() error {
	if !c.Enabled {
		return nil
	}
	var missing []string
	if strings.TrimSpace(c.BotToken) == "" {
		missing = append(missing, "bot_token")
	}
	if strings.TrimSpace(c.SigningSecret) == "" {
		missing = append(missing, "signing_secret")
	}
	if strings.TrimSpace(c.ChannelID) == "" {
		missing = append(missing, "channel_id")
	}
	if len(missing) > 0 {
		return fmt.Errorf("slack.enabled requires slack.%s to be set", strings.Join(missing, " and slack."))
	}
	return nil
}

// HermesConfig configures the native Hermes gateway interop ([hermes]):
// meept drives a running Hermes API Server over HTTP (status, one-shot
// chat, async runs with steer/stop, session reads). Disabled by default —
// enabling it is an explicit user decision. The API key NEVER lives in
// meept.json5: api_key_env names the environment variable Hermes' key is
// read from at call time.
//
//gendoc:section hermes
//gendoc:desc Native Hermes gateway interop: HTTP client config for the Hermes API Server (status/chat/runs/sessions). Key via env indirection only.
//gendoc:example [hermes] enabled = true, base_url = "http://127.0.0.1:8642"
type HermesConfig struct {
	// Enabled turns on the hermes builtin tool family (default: false).
	Enabled bool `json:"enabled" toml:"enabled"`
	// BaseURL is the Hermes gateway API Server root (default:
	// "http://127.0.0.1:8642", Hermes' documented default).
	BaseURL string `json:"base_url" toml:"base_url"`
	// APIKeyEnv names the environment variable carrying the Hermes
	// API_SERVER_KEY. Env indirection ONLY — the key itself must never
	// be stored in meept config files.
	APIKeyEnv string `json:"api_key_env" toml:"api_key_env"`
	// TimeoutSeconds bounds a single client request (default 300 —
	// synchronous chat turns are long).
	TimeoutSeconds int `json:"timeout_seconds" toml:"timeout_seconds"`
	// AutoApprove forwards hermes `approve` verb decisions to the remote
	// gateway WITHOUT meept-side user confirmation (default false —
	// the approve verb returns a phase-1 confirmation prompt first).
	AutoApprove bool `json:"auto_approve" toml:"auto_approve"`
}

// BrowserConfig configures the headless browser automation tool family
// ([browser]). Disabled by default: when enabled=false the browser_* tools
// are absent from the registry entirely.
//
//gendoc:section browser
//gendoc:desc Headless Chrome automation tools (browser_navigate/click/type/read_text/screenshot/close), SSRF-guarded.
//gendoc:example [browser] enabled = true
type BrowserConfig struct {
	// Enabled toggles the browser tool family. Default false. When true,
	// a chrome/chromium binary must be discoverable at startup.
	Enabled bool `json:"enabled" toml:"enabled"`
	// ChromePath overrides binary discovery (absolute path to a
	// chrome/chromium executable). Empty means auto-discover.
	ChromePath string `json:"chrome_path" toml:"chrome_path"`
	// Headless launches Chrome without a visible window. Default true.
	Headless *bool `json:"headless" toml:"headless"`
	// MaxPages caps concurrent per-session browser instances. Default 3.
	MaxPages int `json:"max_pages" toml:"max_pages"`
}

// HeadlessEnabled returns the effective headless setting (default true).
func (c BrowserConfig) HeadlessEnabled() bool {
	return c.Headless == nil || *c.Headless
}

// TranscriptConfig configures the transcript_fetch tool ([transcript]).
// Disabled by default: the tool shells out to an external Python dependency
// (youtube-transcript-api), so it is opt-in like [browser]. When enabled=false
// the transcript_fetch tool is absent from the registry entirely.
//
//gendoc:section transcript
//gendoc:desc YouTube transcript ingest (transcript_fetch) via the youtube-transcript-api Python package.
//gendoc:example [transcript] enabled = true
type TranscriptConfig struct {
	// Enabled toggles the transcript_fetch tool. Default false: enabling
	// requires the youtube-transcript-api Python package on the host.
	Enabled bool `json:"enabled" toml:"enabled"`
	// PythonPath overrides the interpreter used for the subprocess. Default
	// "python3".
	PythonPath string `json:"python_path" toml:"python_path"`
	// ModuleName is the Python module the subprocess imports. Default
	// "youtube-transcript-api".
	ModuleName string `json:"module_name" toml:"module_name"`
	// TimeoutSeconds bounds the subprocess run. Default 60.
	TimeoutSeconds int `json:"timeout_seconds" toml:"timeout_seconds"`
	// FallbackOutputDir is the directory relative output_path values
	// join when the session context carries no working directory (the
	// tool is called outside a workspace). Mirrors MediaConfig.OutputDir
	// resolution; default "~/.meept/media" when empty.
	FallbackOutputDir string `json:"fallback_output_dir" toml:"fallback_output_dir"`
	// SummarizeEnabled opts in to transcript_fetch's summarize mode at
	// the config level. The tool itself does not read this field —
	// registration gating is daemon wiring (leaf 04). Default false.
	SummarizeEnabled bool `json:"summarize_enabled" toml:"summarize_enabled"`
	// SummarizeModel names the summarizer model to use. Default "":
	// daemon-side resolution (summarizer_model -> small_model) decides
	// the concrete client (leaf 04), not the tool.
	SummarizeModel string `json:"summarize_model" toml:"summarize_model"`
}

// DefaultTranscriptConfig returns transcript ingest defaults.
func DefaultTranscriptConfig() TranscriptConfig {
	return TranscriptConfig{
		Enabled:           false,
		PythonPath:        "python3",
		ModuleName:        "youtube-transcript-api",
		TimeoutSeconds:    60,
		FallbackOutputDir: "~/.meept/media",
		SummarizeEnabled:  false,
		SummarizeModel:    "",
	}
}

// SecretsConfig holds declared secrets loaded into the daemon's secret broker
// at startup. Children receive only MEEPT_SECRET:<name> placeholders; real
// values stay in broker memory (see internal/secrets).
type SecretsConfig struct {
	// Sources maps secret name -> where its value is loaded from.
	// Declared as an alias of internal/secrets.Source so config and broker
	// share one definition.
	Sources SecretSources `json:"sources" toml:"sources"`

	// Proxy configures the egress proxy that resolves placeholders in
	// outgoing requests (behavior owned by leaf 04; declared here so the
	// knob exists).
	Proxy SecretsProxyConfig `json:"proxy" toml:"proxy"`
}

// SecretSources is the secret-name -> source map. An alias of the broker
// package's Source type keeps the two layers in lockstep.
type SecretSources map[string]secrets.Source

// SecretsProxyConfig holds egress-proxy settings. Enabled defaults to false;
// leaf 04 implements behavior against this shape.
type SecretsProxyConfig struct {
	Enabled bool   `json:"enabled" toml:"enabled"`
	Listen  string `json:"listen"  toml:"listen"` // default "127.0.0.1:0" (ephemeral) when enabled
}

// MediaConfig holds output settings for generate_image / generate_video.
// Models themselves live in models.json5 (same provider/id + capabilities as LLMs).
type MediaConfig struct {
	OutputDir      string `json:"output_dir"      toml:"output_dir"`
	TimeoutSeconds int    `json:"timeout_seconds" toml:"timeout_seconds"`
}

// DefaultMediaConfig returns media output defaults.
func DefaultMediaConfig() MediaConfig {
	return MediaConfig{
		OutputDir:      "~/.meept/media",
		TimeoutSeconds: 180,
	}
}

// EffectiveMediaConfig fills empty output fields from defaults.
func EffectiveMediaConfig(cfg MediaConfig) MediaConfig {
	out := DefaultMediaConfig()
	if cfg.OutputDir != "" {
		out.OutputDir = cfg.OutputDir
	}
	if cfg.TimeoutSeconds > 0 {
		out.TimeoutSeconds = cfg.TimeoutSeconds
	}
	return out
}

// ReasoningGlobalConfig holds global reasoning/thinking settings, currently
// the tier→budget mapping that overrides the hardcoded defaults in
// internal/llm.defaultBudgetTable.
type ReasoningGlobalConfig struct {
	Budgets map[string]int `json:"budgets,omitempty" toml:"budgets"`
}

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
	Enabled                    bool   `json:"enabled"                        toml:"enabled"`
	BaseDir                    string `json:"base_dir"                       toml:"base_dir"`
	DefaultBranch              string `json:"default_branch"                 toml:"default_branch"`
	WorktreePerPlan            string `json:"worktree_per_plan"              toml:"worktree_per_plan"`
	WorktreeIsolationThreshold int    `json:"worktree_isolation_threshold"   toml:"worktree_isolation_threshold"`
	AutoDetect                 bool   `json:"auto_detect"                    toml:"auto_detect"`
	MaxWorktreesPerProject     int    `json:"max_worktrees_per_project"      toml:"max_worktrees_per_project"`
	CleanupOrphanedWorktrees   bool   `json:"cleanup_orphaned_worktrees"     toml:"cleanup_orphaned_worktrees"`
	// FenceEnabled was removed (issue #195): it had zero readers — the
	// live switch is security.fence_enabled (default-on since #137).
	// A stale [projects] fence_enabled key in an installed config is
	// now silently ignored by the tolerant loaders (no
	// DisallowUnknownFields on either the JSON5 or the TOML path).
	// AllowReadSystemPaths was removed the same way (issue #218): zero
	// readers — the live knob is security.fence_allow_read. A stale
	// projects.allow_read_system_paths key loads cleanly and is ignored.
	AutoSyncOnAttach bool `json:"auto_sync_on_attach"            toml:"auto_sync_on_attach"`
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

	// SummaryPromptTruncationLimit is the maximum character length of the user
	// prompt sent to the LLM during session summarization. Prompts exceeding
	// this limit are truncated. Default 8000.
	SummaryPromptTruncationLimit int `json:"summary_prompt_truncation_limit" toml:"summary_prompt_truncation_limit"`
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

// DaemonConfig holds daemon-specific settings.
//
//gendoc:section daemon
//gendoc:desc Configuration for the daemon process including socket, logging, and data directory.
//gendoc:example [daemon] socket_path = "~/.meept/meept.sock"
type DaemonConfig struct {
	SocketPath string `json:"socket_path"         toml:"socket_path"`
	PIDFile    string `json:"pid_file"             toml:"pid_file"`
	LogLevel   string `json:"log_level"             toml:"log_level"`
	// LogMaxBytes caps $MEEPT_HOME/meept.log. 0 or less selects
	// logrotate.DefaultMaxBytes (256 MiB). Three generations are retained, so the
	// worst-case cost is 3x this value. This exists because the log was
	// previously opened with a bare O_APPEND and never capped: on 2026-10-08 a
	// runaway task loop drove it to 145 GB and filled a 927 GB disk.
	LogMaxBytes        int64         `json:"log_max_bytes" toml:"log_max_bytes"`
	DataDir            string        `json:"data_dir" toml:"data_dir"`
	ShutdownTimeout    time.Duration `json:"shutdown_timeout"     toml:"shutdown_timeout"`
	ChatTimeoutSeconds int           `json:"chat_timeout_seconds" toml:"chat_timeout_seconds"` // Chat response timeout in seconds (default: 120)
	// DefaultWorkingDir is the LAST-RESORT working directory for a chat or
	// dispatched turn. It is consulted only after the session chain
	// (WorktreePath > ProjectPath > detection-context CWD) and the user's
	// ACTIVE project both come up empty, and it is never the daemon's own
	// process CWD (AGENTS.md). Empty (the default) means "no last resort":
	// such a turn fails actionably with tools.ErrNoWorkingDir instead of
	// writing relative paths somewhere unintended.
	DefaultWorkingDir string `json:"default_working_dir"   toml:"default_working_dir"`
	// TurnJournalEnabled opts in to the turn-level durable journal
	// (internal/agent/turnjournal, docs/plans/20261031-turn-journal):
	// an append-only step ledger over <DataDir>/turnjournal.db so a
	// daemon killed mid-turn resumes at the NEXT STEP instead of
	// re-running the job from step 1. Default FALSE (zero value):
	// opt-in per docs/agents/opt-in-defaults.md - flipping the default
	// is a product decision. When false the store is never opened and
	// legacy behaviour is byte-identical. Wiring lands in leaves
	// 02/03 of that tree; this field is respected nowhere else yet.
	TurnJournalEnabled bool `json:"turn_journal_enabled"   toml:"turn_journal_enabled"`
	// AllowInMemory is the operator opt-in for the in-memory session
	// store fallback (HI-2, review-hardening finding B). When the
	// SQLite session store fails to open at boot, the daemon REFUSES
	// to start by default (false): serving chat on a store that forgets
	// every session at exit is worse than not starting, and the old
	// Warn-and-continue path made the data loss invisible. With
	// allow_in_memory=true the daemon boots degraded instead — it logs
	// ERROR, sets Components.DegradedPersistence, and every status
	// surface (RPC "status"/"daemon.status", GET /api/v1/status)
	// carries "persistence":"degraded" so clients can see the loss of
	// durability. Shipped default FALSE is deliberate (opt-in rule,
	// docs/agents/opt-in-defaults.md): the fallback is a footgun, not a
	// feature.
	AllowInMemory    bool                 `json:"allow_in_memory"        toml:"allow_in_memory"`
	Uploads          UploadsConfig        `json:"uploads"              toml:"uploads"`
	UserInstructions InstructionConfig    `json:"user_instructions"    toml:"user_instructions"`
	Verification     VerificationDefaults `json:"verification"         toml:"verification"`
	OutputFilters    OutputFiltersConfig  `json:"output_filters"       toml:"output_filters"`
}

// OutputFiltersConfig holds daemon-level output-filter defaults
// (output-filters tree, leaf 04).
//
// Enabled defaults to TRUE (2026-09-22 decision, set in Defaults() below): the
// filter stage is part of the shipped validation pipeline, and the chain is
// host-adaptive — an empty filters list resolves to the always-safe content
// filters plus whatever script linters exist on this host, so a machine without
// node/python never sees linter rejections from a missing binary.
//
// The zero VALUE of this field is still false, which is what a config that
// omits the key entirely decodes to. That comment previously claimed the default
// was FALSE and contradicted Defaults(); corrected here so the two agree
// (bughunt L2).
type OutputFiltersConfig struct {
	// Enabled gates the output-filter stage in the step-completion path.
	Enabled bool `json:"enabled" toml:"enabled"`
	// MaxPasses caps rewrite sweeps before the chain reports
	// non-convergence (chain-level convergence cap; chain default 2).
	MaxPasses int `json:"max_passes" toml:"max_passes"`
	// MaxFilterRetries caps filter-rejection requeues. Independent of
	// validation retries in both directions (master.md Contract 3).
	MaxFilterRetries int `json:"max_filter_retries" toml:"max_filter_retries"`
	// Filters lists the builtin filter names to run, in order
	// (json_format, language_en, lint_go).
	Filters []string `json:"filters" toml:"filters"`
	// ExpectedLanguage is the language code the language filter treats as
	// correct output ("en", "de", "zh", ...). Default "en". A maintainer
	// wanting French output sets "fr" and provides a word list (see
	// LanguageFilter docs); CJK/other-script languages need no list.
	// The literal filter name "language_en" in Filters stays a compat
	// alias: it resolves to THIS code, not hardcoded English.
	//
	// Spelled loosely on purpose: the code is normalized before use, so
	// "EN", "en-US", and "fr" all work (see
	// validator.NormalizeLanguageCode). A code detection can never name
	// is a startup error, not a filter that silently rejects everything —
	// see Validate.
	ExpectedLanguage string `json:"expected_language" toml:"expected_language"`
}

// Validate checks [daemon.output_filters]. expected_language is fail-fast
// (bughunt wave M5): an unknown code used to pass through verbatim, match
// no word table, and reject EVERY prose output — including correct
// output — burning filter retries to rejected_exhausted on the chat path,
// signalled only by a lang= reason string. An unknown code now fails at
// config load, where the mistake is visible and costs nothing.
//
// A code is accepted when detection can name it without user data
// (langcode.IsKnown) or when the operator shipped the word table that makes
// it detectable ($MEEPT_HOME/validator/lang/<code>.txt). Both tests use the
// shared langcode vocabulary — the same authority the validator's filter
// reads — so the accepted set is exactly the set of codes the filter can
// match, never a second, drifting list.
//
// Empty keeps the frozen default and is always valid.
func (c *OutputFiltersConfig) Validate() error {
	if c.ExpectedLanguage == "" {
		return nil
	}
	if langcode.IsKnown(c.ExpectedLanguage) {
		return nil
	}
	code, ok := langcode.Normalize(c.ExpectedLanguage)
	if !ok {
		return fmt.Errorf("daemon.output_filters.expected_language: invalid value %q (want an ISO-639 code such as \"en\", \"de\", \"zh\")", c.ExpectedLanguage)
	}
	langDir := filepath.Join(MeeptHome(), "validator", "lang")
	if langcode.HasWordTable(c.ExpectedLanguage, langDir) {
		return nil
	}
	return fmt.Errorf("daemon.output_filters.expected_language: unknown language %q — no built-in detection for it and no word table at %s (drop a <code>.txt word list there, or use one of the detected languages)",
		c.ExpectedLanguage, filepath.Join(langDir, code+".txt"))
}

// VerificationDefaults holds daemon-level verification defaults.
type VerificationDefaults struct {
	// Enabled controls whether verification is on by default.
	Enabled bool `json:"enabled" toml:"enabled"`
	// DefaultModel is the default model for verification. Empty = use agent's model.
	DefaultModel string `json:"default_model" toml:"default_model"`
	// MaxFixLoops is the default maximum fix-reverify cycles.
	MaxFixLoops int `json:"max_fix_loops" toml:"max_fix_loops"`
	// AutoTriggerThreshold is the number of consecutive failures before auto-triggering verification.
	AutoTriggerThreshold int `json:"auto_trigger_threshold" toml:"auto_trigger_threshold"`
}

// InstructionConfig holds user instruction automation settings.
type InstructionConfig struct {
	Enabled bool `json:"enabled"       toml:"enabled"`
}

// UploadsConfig configures the file upload service for multimodal content.
type UploadsConfig struct {
	Enabled         bool     `json:"enabled"          toml:"enabled"`
	MaxSizeMB       int      `json:"max_size_mb"      toml:"max_size_mb"`
	AllowedTypes    []string `json:"allowed_types"    toml:"allowed_types"`
	GCRetentionDays int      `json:"gc_retention_days" toml:"gc_retention_days"`
	GCIntervalHours int      `json:"gc_interval_hours" toml:"gc_interval_hours"`
}

// TransportConfig controls which transports the daemon exposes.
// Clients can connect via either transport based on preference/availability.
type TransportConfig struct {
	RPC  RPCTransportConfig  `json:"rpc"  toml:"rpc"`
	HTTP HTTPTransportConfig `json:"http" toml:"http"`
}

// RPCTransportConfig configures the Unix socket RPC transport.
type RPCTransportConfig struct {
	Enabled    bool   `json:"enabled"     toml:"enabled"`     // Enable Unix socket RPC (default: true)
	SocketPath string `json:"socket_path" toml:"socket_path"` // Unix socket path (default: "~/.meept/meept.sock")
	// AllowedUIDs restricts Unix-socket RPC connections to these
	// kernel-verified peer UIDs. Empty (default) disables the check
	// entirely — single-user path, connections are logged (peer_cred_log)
	// but never rejected on this basis. Non-empty + EnforceAllowedUIDs:
	// unlisted peers are closed at the accept stage before any handler
	// runs.
	AllowedUIDs []int `json:"allowed_uids" toml:"allowed_uids"`
	// EnforceAllowedUIDs (leaf 08, finding F) makes a non-empty
	// AllowedUIDs list reject unlisted peers instead of only warning.
	// Default true — a configured list is the operator's intent; set it
	// false as the rollback flag to restore log-only behavior without
	// deleting the list. Irrelevant while AllowedUIDs is empty.
	EnforceAllowedUIDs bool `json:"enforce_allowed_uids" toml:"enforce_allowed_uids"`
	// PeerCredLog controls per-connection Debug logging of the peer UID
	// (default: true).
	PeerCredLog bool `json:"peer_cred_log" toml:"peer_cred_log"`
}

// HTTPTransportConfig configures the HTTP REST transport.
type HTTPTransportConfig struct {
	Enabled bool   `json:"enabled"       toml:"enabled"` // Enable HTTP server (default: false; shipped config template enables it)
	Addr    string `json:"addr"          toml:"addr"`    // Listen address (default: "127.0.0.1:8081" — loopback only; never widen this unless you intend to expose the daemon, see docs/reference/http-api-security.md). Resolve the effective address via ListenAddr, never read this directly.
	// Port is a convenience alias for the port half of Addr: set it (e.g. 18095)
	// when you want the default loopback host without spelling out
	// "127.0.0.1". Addr wins when both are set, and when neither is set the
	// HTTP server binds its own loopback default (127.0.0.1:8081).
	//
	// Why this alias exists: `transport.http.port` used to be a key this
	// struct never declared, so JSON5/TOML decoding dropped it silently. A
	// config carrying only `port` bound the Addr default instead, and the
	// resulting collision with another local service on the same port went
	// unnoticed for days — no error, no warning, the daemon simply listened
	// somewhere else. Every consumer reads ListenAddr() so that can't recur.
	Port           int      `json:"port"          toml:"port"`                // Listen port alias; ignored when addr is set
	UseTLS         bool     `json:"use_tls"       toml:"use_tls"`             // Enable HTTPS (server ALWAYS uses TLS; field is accepted for compat — see comment)
	AutoTLSCert    bool     `json:"auto_tls_cert" toml:"auto_tls_cert"`       // Auto-generate self-signed cert (server auto-generates whenever cert files are missing)
	TLSCertFile    string   `json:"tls_cert_file" toml:"tls_cert_file"`       // TLS certificate file path
	TLSKeyFile     string   `json:"tls_key_file"  toml:"tls_key_file"`        // TLS key file path
	TLSMinVersion  string   `json:"tls_min_version" toml:"tls_min_version"`   // Minimum TLS version
	RequireAuth    bool     `json:"require_auth"  toml:"require_auth"`        // Require API key auth
	APIKeys        []string `json:"api_keys"      toml:"api_keys"`            // Valid API keys
	REST           bool     `json:"rest"          toml:"rest"`                // Enable REST API
	WebSocket      bool     `json:"websocket"     toml:"websocket"`           // Enable WebSocket
	WSPath         string   `json:"ws_path"       toml:"ws_path"`             // WebSocket endpoint path
	MCP            bool     `json:"mcp"           toml:"mcp"`                 // Enable MCP over HTTP+SSE
	MCPPath        string   `json:"mcp_path"      toml:"mcp_path"`            // MCP endpoint path
	RateLimitRPM   int      `json:"rate_limit_rpm"  toml:"rate_limit_rpm"`    // Per-IP request rate limit (0 = default 120 req/min)
	RateLimitBurst int      `json:"rate_limit_burst" toml:"rate_limit_burst"` // Per-IP burst size (0 = default 30)
	// TrustXForwardedFor keys the per-IP rate limiter on X-Forwarded-For /
	// X-Real-IP. Only true when the listener sits behind a trusted proxy that
	// rewrites those headers; default false keys on RemoteAddr so a remote
	// client cannot rotate limiter buckets by spoofing XFF.
	TrustXForwardedFor bool `json:"trust_xff"        toml:"trust_xff"`
}

// ListenAddr returns the address the HTTP listener should bind.
//
// Precedence: Addr when set (it carries the full host:port, including
// host-less forms such as ":8081"), else "127.0.0.1:<Port>" when Port is set,
// else "" — callers then fall through to the binding default in
// internal/comm/http (NewServer: "127.0.0.1:8081").
//
// Every consumer of the config's HTTP address MUST resolve it through this
// method rather than reading Addr directly, so the `port` alias cannot be
// silently dropped again (see the Port field doc for the incident).
func (c HTTPTransportConfig) ListenAddr() string {
	if c.Addr != "" {
		return c.Addr
	}
	if c.Port > 0 {
		return fmt.Sprintf("127.0.0.1:%d", c.Port)
	}
	return c.Addr
}

// MultiUserConfig configures opt-in multi-user authentication for the HTTP
// transport ([multiuser]).
//
// Disabled by default: when Enabled is false, the daemon never constructs
// an auth.Store and the legacy flat transport.http.api_keys path behaves
// identically to before multi-user support existed.
type MultiUserConfig struct {
	// Enabled toggles multi-user key validation. Default false.
	Enabled bool `json:"enabled" toml:"enabled"`
	// UsersFile is the path to the JSON5 users store. Tilde (~) paths are
	// expanded at load time. Default: ~/.meept/users.json5.
	UsersFile string `json:"users_file" toml:"users_file"`
}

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
	// (llm-resilience-forest tree 05 leaf 01). Default OFF.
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
	// Enabled turns discovery on. Default false — zero behavior change
	// when off (no syncer constructed, no network traffic).
	Enabled bool `json:"enabled" toml:"enabled"`
	// Interval is the re-sync cadence. Zero/negative means the 6h default
	// (deliberately slow: the OpenRouter fetch shares the pricing sync's
	// politeness budget).
	Interval time.Duration `json:"interval" toml:"interval"`
	// AllowContextOverride lets a discovered value replace a non-zero
	// CATALOG context value. Explicit models.json5 context_limit values
	// always win regardless of this flag (master Contract 3 precedence).
	AllowContextOverride bool `json:"allow_context_override" toml:"allow_context_override"`
}

// Defaults for llm.context_discovery (tree 05 leaf 01).
const (
	DefaultContextDiscoveryInterval = 6 * time.Hour
)

// NormalizeContextDiscoveryDefaults clamps invalid context_discovery
// values to defaults: negative durations become the field default; zero
// means unset and takes the default. Idempotent on valid values.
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

// ParseLogLevel converts a string log level to slog.Level.
//
// The name is matched case-insensitively with surrounding whitespace ignored:
// meept.json5 in the wild carries both the lowercase documented forms
// ("debug", "info", "warn", "error" — see docs/configuration/config-sync.md)
// and the uppercase forms the config editor writes ("DEBUG"), and a
// case-sensitive match silently resolved every lowercase value to INFO —
// which made daemon.log_level look inert. Unrecognised values fall back to
// info; callers that want to warn about them use ParseLogLevelValue.
func ParseLogLevel(level string) slog.Level {
	lvl, _ := ParseLogLevelValue(level)
	return lvl
}
