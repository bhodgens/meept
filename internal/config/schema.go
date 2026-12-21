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
