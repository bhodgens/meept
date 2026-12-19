// Package config provides configuration loading and validation for meept.
package config

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/langcode"
	"github.com/bhodgens/meept/internal/pathutil"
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
	// neighbors may vote; the vote itself requires full unanimity.
	Threshold float64 `json:"threshold" toml:"threshold"`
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

// GetLimitsForProject returns the character limits for a specific project path.
// If project-specific overrides exist, they are returned; otherwise defaults are used.
func (c *MemoryConfig) GetLimitsForProject(projectPath string) MemoryLimitsConfig {
	if c.ProjectOverrides != nil {
		if overrides, exists := c.ProjectOverrides[projectPath]; exists {
			return overrides
		}
	}
	return c.Limits
}

// NormalizeDecisionLogDefaults clamps security.groups.decision_log_level
// to a valid level (agent-groups branch-01 leaf 02): empty and invalid
// values fall back to "deny-warn"; "deny-warn" | "all" | "off" pass
// through. Applied at the config Load boundary so the executor seam
// never sees an undefined level.
func NormalizeDecisionLogDefaults(g *SecurityGroupsConfig) {
	switch g.DecisionLogLevel {
	case "deny-warn", "all", "off":
		// valid — keep
	default:
		g.DecisionLogLevel = "deny-warn"
	}
}

// DefaultConfig returns a configuration with sane defaults.
func DefaultConfig() *Config {
	// streamReplyDefault is the shipped ON default for voice.stream_reply
	// (branch 02 CT4). A pointer field so an explicit false in JSON5 is
	// distinguishable from absent; DefaultConfig materializes the ON value.
	streamReplyDefault := true
	return &Config{
		Daemon: DaemonConfig{
			SocketPath: "~/.meept/meept.sock",
			PIDFile:    "~/.meept/meept.pid",
			LogLevel:   "INFO",
			DataDir:    "~/.meept",
			Uploads: UploadsConfig{
				Enabled:         true,
				MaxSizeMB:       20,
				AllowedTypes:    []string{"image/png", "image/jpeg", "image/gif", "image/webp"},
				GCRetentionDays: 7,
				GCIntervalHours: 24,
			},
			Verification: VerificationDefaults{
				Enabled:              true,
				MaxFixLoops:          3,
				AutoTriggerThreshold: 3,
			},
			OutputFilters: OutputFiltersConfig{
				// Enabled defaults to TRUE (2026-09-22 decision): the
				// filter stage is part of the shipped validation pipeline.
				// The chain is host-adaptive - an empty filters list
				// resolves to the always-safe content filters plus every
				// script linter whose toolchain exists on this host, so a
				// fresh install without node/python never sees linter
				// rejections caused by a missing binary.
				Enabled:          true,
				MaxPasses:        2,
				MaxFilterRetries: 2,
			},
		},
		Transport: TransportConfig{
			RPC: RPCTransportConfig{
				Enabled:     true,
				SocketPath:  "~/.meept/meept.sock",
				PeerCredLog: true,
				// Leaf 08: a non-empty allowed_uids list means intent,
				// so enforcement ships default-on. Empty list (the
				// default) is unaffected either way.
				EnforceAllowedUIDs: true,
			},
			HTTP: HTTPTransportConfig{
				Enabled: false,
				// Addr intentionally left empty: the empty value is what lets
				// `transport.http.port` take effect through ListenAddr(), and
				// the HTTP server supplies the identical loopback default
				// (127.0.0.1:8081) when both are unset. Seeding it here would
				// silently shadow `port` on every config that omits `addr` —
				// exactly the incident the port alias exists to prevent.
				// Shipped configs (config/meept.json5, gui-connect-setup) set
				// `addr` explicitly.
				RequireAuth: true,
				TLSCertFile: "~/.meept/certs/tls.crt",
				TLSKeyFile:  "~/.meept/certs/tls.key",
			},
		},
		MultiUser: MultiUserConfig{
			Enabled:   false,
			UsersFile: "~/.meept/users.json5",
		},
		Hermes: HermesConfig{
			Enabled:        false,
			BaseURL:        "http://127.0.0.1:8642",
			APIKeyEnv:      "HERMES_API_SERVER_KEY",
			TimeoutSeconds: 300,
			AutoApprove:    false,
		},
		LLM: LLMConfig{
			ModelsDir: "~/.meept/models",
			// Budget: NO budget. Enabled=false and every limit 0 means
			// "unlimited" everywhere - a zero limit is unlimited, never a
			// default cap. Budget VALUES live only in meept.json5 (the SSOT);
			// Go never invents one.
			Budget: BudgetConfig{
				Enabled:              false,
				HourlyTokenLimit:     0,
				DailyTokenLimit:      0,
				DailyCostLimit:       0.0,
				HourlyCostLimit:      0.0,
				RateLimitRPM:         0, // 0 = unlimited
				Aggressiveness:       0.5,
				PerTaskTokenLimit:    0,
				PerSessionTokenLimit: 0,
				PerTaskCostLimit:     0.0,
				PerSessionCostLimit:  0.0,
			},
			Broker: LLMBrokerConfig{
				MaxErrorRate:    0.10,
				MaxP95LatencyMS: 30000,
				FallbackEnabled: true,
			},
			AdaptiveTimeout: LLMAdaptiveTimeoutConfig{
				Enabled:                true,
				StddevMultiplier:       3.0,
				StddevTokenRateTimeout: true,
				MinTimeoutSeconds:      10,
				MaxTimeoutSeconds:      300,
				WarmupRequests:         20,
				WindowHours:            24,
			},
			ContextFirewall: LLMContextFirewallConfig{
				Enabled:                    true,
				SummarizeHistory:           true,
				SmallModelContextThreshold: 32768,
				IterationBudgetRatio:       0.30,
				ConversationBudgetRatio:    0.50,
				ChunkLargeInputs:           true,
				ChunkThresholdRatio:        0.25,
				WrapUpThreshold:            0.50,
				HardLimit:                  0.80,
				DropContextOnHardLimit:     true,
				ProactiveCompression:       true,
				MaxSummaryLevel:            3,
				SummaryLevelThreshold:      500,
				OverflowStrategy:           "restart",
			},
			QuotaRetry: QuotaRetryConfig{
				Enabled:            true,
				MaxWait:            DefaultQuotaRetryMaxWait,
				DefaultEstimate:    DefaultQuotaRetryDefaultEstimate,
				DeferCheckInterval: DefaultQuotaRetryDeferCheckInterval,
			},
			FailurePolicy: FailurePolicyConfig{
				Horizon:           DefaultFailurePolicyHorizon,
				BaseThrottle:      DefaultFailurePolicyBaseThrottle,
				BaseQuota402Extra: DefaultFailurePolicyBaseQuota402Extra,
				PollFloor:         DefaultFailurePolicyPollFloor,
				ShortRetries:      DefaultFailurePolicyShortRetries,
				Pacing: PacingConfig{
					Enabled:          DefaultPacingEnabled,
					Target429PerHour: DefaultPacingTarget429Hour,
					MinInterval:      DefaultPacingMinInterval,
					MaxInterval:      DefaultPacingMaxInterval,
				},
			},
			ContextDiscovery: ContextDiscoveryConfig{
				// Default OFF (D13 leaf): discovery is opt-in; zero
				// behavior change and zero network traffic when off.
				Enabled:  false,
				Interval: DefaultContextDiscoveryInterval,
			},
			SessionAffinity: SessionAffinityConfig{
				// Default ON (session-affinity tree): unknown headers
				// are ignored by gateways that do not support them.
				// An empty header name after override disables the
				// corresponding client's affinity header.
				Enabled:         true,
				Header:          "session_id",
				AnthropicHeader: "session_id",
				IdleRelease:     DefaultSessionAffinityIdleRelease,
				TeardownTimeout: DefaultSessionAffinityTeardownTimeout,
			},
			KVRewind: LLMKVRewindConfig{
				// Default OFF (context-engineering branch 06, C9):
				// opt-in per docs/agents/opt-in-defaults.md; the
				// disabled path makes ZERO HTTP calls.
				Enabled:   false,
				VerifyVia: "ttft",
			},
			AKV: LLMAKVConfig{
				// Default OFF (context-engineering branch 06, C10):
				// drop_message/reposition are never constructed; when
				// enabled the capability probe gates the fields per
				// (host, session). K/reposition defaults are the AKV
				// README canonical values.
				Enabled:         false,
				K:               12,
				RepositionStart: 4,
				RepositionEvery: 2,
			},
			Tiers: TierPolicyConfig{
				// Default OFF (llm-serving-tiers leaf 01, Contract C1):
				// opt-in per docs/agents/opt-in-defaults.md; zero
				// behavior change and no metadata keys when off.
				// SignalDegraded defaults true but is only consulted
				// once Enabled flips on; MaxDepth stays 0 here (inactive
				// while disabled) and normalizes to
				// DefaultTierPolicyMaxDepth at the load boundary when
				// an override enables the policy without a depth.
				Enabled:        false,
				MaxDepth:       0,
				SignalDegraded: true,
			},
			Metrics: LLMMetricsConfig{
				Enabled:             true,
				DBPath:              "~/.meept/metrics.db",
				RetentionDays:       7,
				StatsRefreshMinutes: 5,
			},
			Cache: LLMSimpleFeatureConfig{
				Semantic: SemanticCacheConfig{
					// Default ON since the audit-P4 owner ruling
					// (2026-11-27): an absent key means true because
					// Load unmarshals onto DefaultConfig; an
					// explicit enabled=false still wins (opt-out
					// per docs/agents/opt-in-defaults.md). Safe
					// by construction: with no embedder resolving
					// the tier degrades to exact-only (structurally
					// dead cache, never an error), and exact-key
					// serving is itself gated on
					// llm.cache.enabled. Threshold 0.95 per the R0
					// research addendum (supersedes C4's 0.92),
					// consulted only while Enabled.
					Enabled:    true,
					Threshold:  DefaultSemanticCacheThreshold,
					MaxEntries: DefaultSemanticCacheMaxEntries,
					TTLMin:     0, // mirrors llm.cache.default_ttl_min at wiring
				},
			},
		},
		Memory: MemoryConfig{
			Backend:                    MemoryBackendLocal, // built-in local store; memvid service via [memvid] enabled = true
			DataDir:                    "~/.meept/memory",
			ConsolidationIntervalHours: 6,
			Episodic: EpisodicConfig{
				Enabled:         true,
				MaxContextItems: 20,
			},
			Distill: MemoryDistillConfig{
				Enabled:             false,
				SimilarityThreshold: 0.85,
				MinRelevance:        0.6,
			},
			// Bridges: DEFAULT-ON per D1 (plan
			// docs/plans/20261030-memory-second-brain: "Q1 a" - enable by
			// default now; the substitution-experiment leaf (07) may flip it
			// back if it loses the eval). Explicit false still wins.
			Bridges: MemoryBridgesConfig{
				Enabled:     true,
				KB:          2,
				BridgeDFMax: 10,
				Verify:      true,
			},
			// Knowledge store: DEFAULT-ON per D1-D3 (plan
			// docs/plans/20261030-memory-second-brain, decision D3 "full
			// default-on"; SHARED-CONVENTIONS §2.5 product decision authorized
			// there). An explicit memory.knowledge.enabled = false still wins:
			// user text unmarshal-overwrites the DefaultConfig baseline.
			Knowledge: KnowledgeConfig{
				Enabled:   true,
				IngestDir: "",
				MaxPages:  0,
				CodeDirs:  nil,
			},
			// Conflict detection: opt-in, disabled by default
			// (SHARED-CONVENTIONS §2.3 — when off the L1 handler stores
			// candidates directly with no recall and no extra LLM call).
			Conflict: ConflictConfig{
				Enabled:  false,
				TopK:     5,
				MaxBatch: 20,
			},
			// ShardManager hybrid search: opt-in, default false (plan
			// docs/plans/2026-06-07-sharded-vector-memory.md "Wire
			// ShardManager for hybrid search" — flipping a default is a
			// product decision per docs/agents/opt-in-defaults.md).
			VectorHybrid: VectorHybridConfig{
				Enabled: false,
				Alpha:   0.5,
				Limit:   10,
			},
			// L0 raw-conversation tier: DEFAULT-ON per D3 (plan
			// docs/plans/20261030-memory-second-brain: full default-on, L0
			// capture + L1 extraction + L2 scenes on every daemon; cost is
			// local compute). Explicit memory.l0_enabled = false still wins
			// (opt-out preserved); retention default 30 days.
			L0Enabled:       true,
			L0RetentionDays: 30,
			Task: TaskMemoryConfig{
				Enabled: true,
				Domains: []string{"general", "code", "commands"},
			},
			Personality: PersonalityConfig{
				Enabled:                     true,
				UpdateIntervalConversations: 10,
			},
			Security: MemorySecurityConfig{
				Enabled:    true,
				FailClosed: true,
				LogBlocked: true,
			},
			Caching: MemoryCachingConfig{
				Enabled:             true,
				RefreshOnSessionEnd: true,
			},
			Limits: MemoryLimitsConfig{
				Episodic: MemoryCategoryLimit{
					Enabled:        true,
					CharacterLimit: 2200,
				},
				TaskCode: MemoryCategoryLimit{
					Enabled:        true,
					CharacterLimit: 3000,
				},
				TaskGeneral: MemoryCategoryLimit{
					Enabled:        true,
					CharacterLimit: 2200,
				},
				TaskCommands: MemoryCategoryLimit{
					Enabled:        true,
					CharacterLimit: 1500,
				},
				Personality: MemoryCategoryLimit{
					Enabled:        true,
					CharacterLimit: 1375,
				},
			},
			Expiration: MemoryExpirationConfig{
				Enabled:               true,
				AccessExpirationDays:  90,
				SummarizeBeforeDelete: true,
				SummaryCategory:       "archived",
			},
			Versioning: MemoryVersioningConfig{
				Enabled:     true,
				MaxVersions: 10,
			},
			ProjectOverrides: make(map[string]MemoryLimitsConfig),
			Embeddings: EmbeddingConfig{
				Provider:  "ollama",
				BaseURL:   "http://localhost:11434",
				Model:     "nomic-embed-text",
				Dimension: 768,
			},
			// Usefulness voting: DEFAULT-ON per D3 (plan
			// docs/plans/20261030-memory-second-brain: the consolidation
			// eviction ordering is part of the "enable it all" decision).
			// Numeric sub-knobs stay 0 here: memory.ResolveUsefulEviction
			// substitutes the package defaults for zero values (floor 0.05,
			// base 0.5, the documented weights). Explicit
			// memory.usefulness.enabled = false still wins.
			Usefulness: MemoryUsefulnessConfig{
				Enabled:  true,
				FloorPct: 0,
				Base:     0,
				Wv:       0,
				Wa:       0,
				Ws:       0,
			},
			// Epistemic ambient extraction: DEFAULT-ON per D3 (plan
			// docs/plans/20261030-memory-second-brain). Confidence/max
			// sub-knobs stay 0: the extractor + hook substitute the spec
			// defaults (threshold 0.7, max_per_turn 3). Explicit
			// memory.epistemic.ambient_extraction.enabled = false wins.
			Epistemic: EpistemicConfig{
				AmbientExtraction: AmbientExtractionConfig{
					Enabled:             true,
					ConfidenceThreshold: 0,
					RejectBelow:         0,
					MaxPerTurn:          0,
				},
			},
		},
		Memvid: MemvidConfig{
			Enabled:  false,
			Endpoint: "http://localhost:8765",
			DataDir:  "~/.meept/memvid",
			Timeout:  30,
		},
		MultiAgent: MultiAgentConfig{
			Enabled:            true,
			DispatcherModel:    "", // Use default
			DefaultModel:       "",
			ClassifierModel:    "", // Empty = use small_model
			MaxMemoryRefs:      20,
			ContextSearchLimit: 10,
		},
		Agents: AgentsConfig{
			Enabled:      false,
			ConfigDirs:   []string{"~/.meept/agents", "config/agents"},
			PromptsDir:   "config/prompts",
			DefaultModel: "", // Empty = use llm.default_model
			DispatcherID: "dispatcher",
		},
		Agent: AgentConfig{
			ProgressEnabled:         true, // Enabled by default for TUI progress bars
			ProgressIntervalSeconds: 30,
			// HI-1 strict completion ships ON (owner ruling 2026-12-18;
			// plans/20261218-review-hardening Open Question 2). Rollback:
			// agent.completion_strict = false restores pre-HI-1 behavior.
			CompletionStrict: true,
			Cache: CacheConfig{
				Enabled:            false, // Disabled by default
				MaxEntries:         1000,
				DefaultTTLSeconds:  300, // 5 minutes
				CleanupFreqSeconds: 60,  // 1 minute
				EnabledTools: []string{
					"file_read",
					"list_directory",
					"memory_search",
					"memory_get_context",
					"platform_status",
					"platform_agents",
					"platform_tools",
				},
			},
			Errors: ErrorsConfig{
				DetailedErrors:      true,
				IncludeExamples:     true,
				MaxSuggestionLength: 500,
			},
			Review: ReviewConfig{
				Enabled:             true,
				RequireReview:       []string{"code", "refactor", "debug", "git"},
				SkipReview:          []string{"chat", "report", "recall", "search"},
				MaxRevisionCycles:   3,
				AutoApprovePatterns: []string{"*.md", "LICENSE"},
			},
			Validation: ValidationConfig{
				Enabled:              true,
				RequireValidation:    []string{"code", "refactor", "debug", "git", "fix", "commit"},
				SkipValidation:       []string{"chat", "report", "recall", "search", "analyze", "platform"},
				SkipValidationAgents: []string{"chat", "analyst"},
				MaxValidationLoops:   3,
			},
			Watchdog: WatchdogConfig{
				Enabled:              true,
				TimeoutMinutes:       10,
				HeartbeatIntervalSec: 30,
				MaxIterations:        50,
				StuckIterationCount:  5,
				LLMStallSeconds:      1800,
			},
			Queues: AgentQueuesConfig{
				Enabled:         true,
				SteeringDrain:   "one",
				FollowUpDrain:   "one",
				MaxSteering:     1,
				MaxFollowUp:     20,
				PersistFollowUp: true,
			},
			Compression: AgentCompressionConfig{
				Enabled:              false, // Disabled by default until feature is stabilized
				MinTokensToCompress:  500,
				Strategy:             "auto",
				TTL:                  time.Hour,
				LogCompression:       true,
				CodeCompression:      true,
				SearchCompression:    true,
				JSONCompression:      true,
				CompressUserMessages: false,
				TargetRatio:          0.0, // Use compressor defaults
			},
			Retry: AgentRetryConfig{
				Enabled:       true,
				DefaultBudget: 5, // Max retries per operation chain
				Backoff: AgentBackoffConfig{
					BaseDelay:  time.Second,
					MaxDelay:   30 * time.Second,
					Multiplier: 2.0,
					Jitter:     0.3, // 30% jitter
				},
				// PerOperation is nil/empty — consumer code applies per-operation defaults.
			},
			StateTracking: AgentStateTrackingConfig{
				Enabled:    true,
				MaxHistory: 100,
				Persist:    false, // SQLite persistence deferred (Phase 5)
				EmitEvents: true,
			},
			Budget: AgentBudgetConfig{
				// NO budget by default: Total 0 means the hierarchy is never
				// wired. The single global switch is llm.budget.enabled - set
				// it true AND give a positive total to turn the hierarchical
				// task/phase/turn budget on.
				Total:         0,
				ReservedRatio: 0.1, // 10% emergency reserve
				Phases: AgentBudgetPhasesConfig{
					Enabled:      false,
					AutoAllocate: true,
					Carryover:    true,
					Borrowing:    true,
				},
				WarningThresholds: AgentBudgetThresholds{
					Task:  0.7, // Warn at 70% of task budget
					Phase: 0.8, // Warn at 80% of phase budget
					Turn:  0.9, // Warn at 90% of turn budget
				},
			},
			ParallelToolExec: AgentParallelToolConfig{
				Enabled:         true,
				BaseParallelism: 4,
				Adaptive:        true,
				Profiles: map[string]AgentToolProfileConfig{
					"io_bound":  {Parallelism: 10},
					"cpu_bound": {Parallelism: 2},
					"stateful":  {Parallelism: 1},
					"exclusive": {Parallelism: 1},
				},
			},
			AtomicCompaction: AtomicCompactionConfig{
				// HALO Phase 6 atomic tool-turn compaction (plan
				// docs/plans/2026-07-17-halo-implementation-status.md
				// priority #1): opt-in, default false
				// (docs/agents/opt-in-defaults.md).
				Enabled:               false,
				MaxTurnsBeforeCompact: 50,
				MaxToolCallsPerTurn:   10,
				KeepLastNTurns:        10,
			},
			AppendOnlyPrompt: AppendOnlyPromptConfig{
				// Append-only turn prompt (20261202-context-engineering
				// C3): opt-in, default false
				// (docs/agents/opt-in-defaults.md); fallback rerender is
				// the documented default.
				Enabled:          false,
				OverflowFallback: "rerender",
			},
			Selection: SelectionConfig{
				// Scored membership selection (20261202-context-
				// engineering C8, leaves 05-01+05-02): opt-in, default
				// false (docs/agents/opt-in-defaults.md); flag-off keeps
				// GetWindowedMessages byte-identical. Numeric defaults
				// are the C8 contract values.
				Enabled:             false,
				BudgetTokens:        24000,
				IdentifierMinLen:    4,
				JaccardStale:        0.5,
				DependencyExpansion: 0.1,
				Lambda:              0.5,
				StalePenalty:        2.0,
			},
			ToolDigest: ToolDigestConfig{
				// Digest-at-entry + spill recall (20261202-context-
				// engineering leaf 03-03): opt-in, default false
				// (docs/agents/opt-in-defaults.md); flag-off keeps the
				// legacy ToolResultMaxTokens truncation byte-identical.
				// Threshold 3000 tokens == the loop ceiling; verbatim 300
				// chars is the paper rule.
				Enabled:          false,
				ThresholdTokens:  3000,
				VerbatimMaxChars: 300,
			},
			PromptMasking: PromptMaskingConfig{
				// Break-even observation masking (20261202-context-
				// engineering leaf 03-02): opt-in, default false
				// (docs/agents/opt-in-defaults.md); flag-off never calls
				// Decide. Numeric defaults mirror the C4 policy
				// (Normalized applies them at the loop).
				Enabled:               false,
				KeepRecent:            8,
				CadenceMultiplier:     2,
				CachePriceRatio:       0.1,
				BreakEven:             true,
				MinSavingsFloorTokens: 20000,
				StaticRemainingCalls:  4,
			},
		},
		Security: SecurityConfig{
			SanitizeInputs:              true,
			SanitizeStrictness:          "standard",
			LLMFilterExternal:           false,
			RequireConfirmationHigh:     true,
			RequireConfirmationCritical: true,
			BlockFinancial:              true,
			AllowedPaths:                []string{"~/*"},
			BlockedPaths:                []string{"~/.ssh/*", "~/.gnupg/*", "~/.meept/meept.toml"},
			// Issue #137: the #138 per-session path jail (re-homed in
			// 9f17e855/#157) armed only when this switch is on, and it was
			// off everywhere — DefaultConfig, the shipped config, the bench
			// rig, and the live daemon config — so the jail stayed dead in
			// production and a hallucinated absolute write (e.g. into the
			// rig clone dir) still succeeded through the wide
			// allowed_paths glob. The jail only NARROWS (in-session-root
			// allowed, outside refused; --nofence and unbound sessions
			// exempt), so it is the documented default posture:
			// "Restrict tools to project worktree path". Set
			// security.fence_enabled=false to opt out daemon-wide.
			FenceEnabled:      true,
			MonitorOutput:     true,
			RedactOutput:      true,
			ScanShellCommands: true,
			TirithBinary:      "tirith",
			// Audit capture default-ON (user decision 2026-11-06, closing
			// bughunt 2026-11-06 security F-2).
			EnableAuditLog: true,
			AuditDBPath:    "~/.meept/audit.db",
			SSRF: SSRFConfig{
				Enabled:      true,
				MaxRedirects: 5,
			},
			ShellPermissions: ShellPermissionsConfig{
				Preset: "workspace",
			},
			Groups: SecurityGroupsConfig{
				DecisionLogLevel: "deny-warn",
				AdminAgents:      []string{"agent-update"},
			},
			JevCommandGate: JevGateConfig{
				ScoreThreshold:      0.90,
				ConfidenceThreshold: 0.10,
			},
			Egress: EgressConfig{
				ScrubNoProxy: true,
			},
		},
		Scheduler: SchedulerConfig{
			Enabled: true,

			Timezone: "UTC",
		},
		Queue: QueueConfig{
			// DBPath empty by default: components.go resolves the fallback
			// <daemon.data_dir>/queue.db, which is ~/.meept/queue.db on
			// every stock install (daemon.data_dir defaults to ~/.meept).
			// An explicit queue.db_path still wins (relocated installs);
			// config/meept.json5 ships the explicit value.
			DBPath:            "",
			MaxRetries:        3,
			InteractiveWindow: "5m", // Q1: default interactivity window (D11)
		},
		Workers: WorkersConfig{
			PoolSize:           4,
			IdleTimeoutSeconds: 300,
			DefaultCaps:        []string{"code", "reasoning"},
		},
		Isolation: IsolationConfig{
			BaseDir:     "~/.meept/sandboxes",
			AutoGitInit: true,
			AutoTest:    true,
		},
		Telegram: TelegramConfig{
			Enabled:     false,
			Token:       "",
			CreatorID:   0,
			PollTimeout: 30,
		},
		Web: WebConfig{
			Enabled:   false,
			Host:      "127.0.0.1",
			Port:      8420,
			SecretKey: "",
		},
		MCP: MCPConfig{
			Enabled:                  false,
			ConfigFile:               "~/.meept/mcp_servers.json5",
			CheckUpdates:             true,  // issue #167: default-on version check, notification only
			UpdateCheckIntervalHours: 24,    // issue #167: once at boot, then every 24h
			checkUpdatesSet:          false, // absent key -> default-on; explicit false honored by UnmarshalJSON
		},
		ACP: ACPConfig{
			Enabled:                 false,
			AgentsFile:              "~/.meept/acp_agents.json5",
			DialTimeout:             60,
			CallTimeout:             600,
			MaxAgents:               3,
			PermissionMode:          "permissive",
			DecisionThreshold:       0.5,
			RelayTimeout:            120,
			DecisionEscalateToHuman: false,
		},
		Plugins: PluginsConfig{
			Enabled:   true,
			Directory: "~/.meept/plugins",
		},
		Workspace: WorkspaceConfig{
			Enabled:          true,
			BaseDir:          "~/.meept/workspaces",
			AutoCommit:       true,
			CommitOnPlan:     true,
			CommitOnStep:     true,
			CleanupCompleted: false,
		},
		Skills: SkillsConfig{
			Enabled:               true,
			SearchPaths:           []string{},
			AutoReload:            false,
			CacheSize:             50,
			AutoDiscoverHermes:    true,
			HermesSkillsDir:       "~/.hermes/skills",
			ValidatePrerequisites: true,
			Evolver: SkillsEvolverConfig{
				Enabled:                    false,
				Interval:                   6 * time.Hour,
				MinInjections:              5,
				MinEffectiveness:           0.2,
				PatternPromotionConfidence: 0.7,
				PatternPromotionUseCount:   5,
				MinProposalConfidence:      0.7,
				AutoApply:                  false,
				RunOnStart:                 false,
				PlanRetentionDays:          14,
			},
			Wiki: SkillsWikiConfig{
				Enabled: true,
				Dir:     "~/.meept/wiki",
			},
			State: SkillsStateConfig{
				Enabled:       false,
				MaxStateChars: 2000,
			},
		},
		Parking: ParkingConfig{
			// Queue-backed parks are opt-in (tree 20261110-parked-turns-
			// as-jobs): false keeps the sqlite parks.db path
			// byte-identical.
			QueueBackend: false,
		},
		SelfImprove: SelfImproveConfig{
			Enabled:               false,
			DataDir:               "~/.meept/selfimprove",
			MaxIterationsPerCycle: 5,
			MaxFixesPerCycle:      10,
			AutoRunIntervalHours:  0,
			AIInfra: AIInfraConfig{ //nolint:gosec // G101: APIKeyEnv holds an env var NAME, not a credential
				Enabled:         false,
				BaseURL:         "http://localhost:8100",
				APIKeyEnv:       "MEEPT_AI_INFRA_KEY",
				AnalysisModel:   "claude-opus-4-5-20251101",
				GenerationModel: "claude-sonnet-4-5-20241022",
				ReviewModel:     "claude-opus-4-5-20251101",
				TimeoutSeconds:  120.0,
				MaxRetries:      3,
			},
			Sandbox: SandboxConfig{
				WorktreeDir:        "~/.meept/selfimprove/worktrees",
				CleanupOnSuccess:   true,
				CleanupOnFailure:   false,
				MaxWorktrees:       5,
				TestTimeoutSeconds: 300.0,
			},
			Safety: SafetyConfig{
				RequireHumanApproval:   true,
				MaxFilesPerFix:         10,
				MaxLinesChangedPerFix:  500,
				BlockedPaths:           []string{},
				AllowedRiskLevels:      []string{"low", "medium", "high"},
				BlockCriticalRisk:      true,
				RequireTestsPass:       true,
				MinConfidenceThreshold: 0.7,
			},
			Detection: DetectionConfig{
				ScanPytest:       true,
				ScanRuntimeLogs:  true,
				ScanTypeCheck:    true,
				ScanLint:         true,
				LogFile:          "~/.meept/meept.log",
				LogLookbackHours: 24,
				PytestArgs:       []string{"-v", "--tb=short"},
				MypyArgs:         []string{"--ignore-missing-imports"},
				RuffArgs:         []string{},
			},
		},
		Eval: EvalConfig{
			Enabled:   false,
			Gates:     true,
			StatusBar: true,
			Isolation: true,
		},
		Orchestrator: OrchestratorConfig{
			MaxPlanSteps: 10,
			// TaskApprovalStepThreshold (06-planning/03, master Q1):
			// the historical approval-gate default lives HERE (never in
			// a planner clamp): 5 steps gate, 0 disables.
			MaxResearchSteps:            3,
			PlannerTimeout:              120,
			TokenBudgetAlert:            5000,
			AmbiguityThreshold:          0.6,
			InterviewAmbiguityThreshold: 0.6,
			MaxStepsPerPhase:            8,
			MaxPhases:                   12,
			TaskApprovalStepThreshold:   5,     // default gate at 5 steps; 0 (operator override) disables
			MaxReplanExtensions:         2,     // F-NEW-10: hard ceiling on Ralph progress extensions per task
			StepRetryInterval:           15,    // W12: bounded retry sweep for semaphore-blocked steps (0 disables)
			ClassifierFailFast:          false, // production keeps rotation; fail-fast is a testing mode
			// ClassifierBootFailFast (F-D8): a local classifier runtime that
			// never becomes healthy at boot is fatal by default; opt out
			// with orchestrator.classifier_boot_fail_fast = false.
			ClassifierBootFailFast: true,
			// TrivialFastLane (04-clutter/02): trivial questions answer
			// inline, no task machinery. Default-on per Q2; set
			// orchestrator.trivial_fast_lane = false for legacy routing.
			TrivialFastLane: true,
			Prefilter: ClassifierPrefilterConfig{
				Enabled:    false,
				BaseURL:    "",
				Model:      "",
				Dimension:  0,
				Threshold:  0.70,
				AssertOnly: false,
				// CentroidsPath empty → ~/.meept/classifier_prefilter_centroids.json
				TimeoutSeconds: 2,
				// Embed-pipeline health gate (issue #42): default on —
				// pure Go, deterministic, no network dependency, and
				// inert (never blocks routing) when the reference file
				// is absent. Empty ReferencePath →
				// ~/.meept/embed_health_reference.json.
				EmbedHealthCheck: EmbedHealthCheckConfig{
					Enabled:       true,
					ReferencePath: "",
				},
			},
			// Session drift (issue #41): default off, log-only.
			// One-way session-evidence upgrade to quickplan: default off
			// (docs/plans/quickplan-session-upgrade/).
			Classifier: ClassifierConfig{
				SessionStateUpgrade: false,
			},
			SessionDrift: SessionDriftConfig{
				Enabled:    false,
				WindowSize: 0,
				Threshold:  0,
				LogOnly:    true,
			},
			// Tool-failure burst detection (issue #43): default off,
			// log-only.
			BurstDetection: BurstDetectionConfig{
				Enabled:    false,
				WindowSize: 0,
				Threshold:  0,
				LogOnly:    true,
			},
			// Sync chat is legacy (async-turn-migration leaf 07): the default is
			// async-everywhere — chat.submit acks and turn.terminal delivers.
			SyncChatEnabled: false,
			// Stall-based sync-wait ceiling: sync_wait_stall 0 means stall
			// detection is ENABLED (return the degraded reply after the
			// configured inactivity window) with a 30m hard cap; a negative
			// value restores the legacy fixed 110s elapsed ceiling.
			SyncWaitStall: 0,
			SyncWaitMax:   30 * time.Minute,
			// Async-turn liveness reaper (async-turn-migration leaf 06):
			// enabled by default — a vanished submitted turn must reach a
			// terminal state instead of leaving the client waiting forever.
			TurnWatchdog: TurnWatchdogConfig{
				Enabled:           true,
				IntervalSeconds:   30,
				StaleAfterSeconds: 600,
			},
		},
		Learning: LearningConfig{
			Enabled:     true,
			DataDir:     "~/.meept/learning",
			AdaptersDir: "~/.meept/adapters",
			Capture: LearningCaptureConfig{
				Enabled:         true,
				IncludeTools:    []string{"memory_search", "file_read", "grep", "web_search"},
				MinQualityScore: 0.6,
			},
			Training: LearningTrainingConfig{
				DefaultModel:       "lfm2.5-8b",
				AutoTrainThreshold: 500,
				ManualOnly:         true,
			},
			Retention: LearningRetentionConfig{
				MaxDatasetSizeMB: 100,
				KeepVersions:     3,
			},
		},
		Media: DefaultMediaConfig(),
		Transcript: TranscriptConfig{
			// Frozen section defaults; the enabled gate stays false
			// (external dependency, opt-in like [browser]).
			Enabled:           DefaultTranscriptConfig().Enabled,
			PythonPath:        DefaultTranscriptConfig().PythonPath,
			ModuleName:        DefaultTranscriptConfig().ModuleName,
			TimeoutSeconds:    DefaultTranscriptConfig().TimeoutSeconds,
			FallbackOutputDir: DefaultTranscriptConfig().FallbackOutputDir,
			SummarizeEnabled:  DefaultTranscriptConfig().SummarizeEnabled,
			SummarizeModel:    DefaultTranscriptConfig().SummarizeModel,
		},
		Secrets: SecretsConfig{
			// Empty non-nil map: no secrets declared by default. Real values
			// are loaded into the broker at startup; children only ever see
			// MEEPT_SECRET:<name> placeholders.
			Sources: SecretSources{},
			Proxy: SecretsProxyConfig{
				// Disabled by default; leaf 04 (egress proxy) fills behavior.
				Enabled: false,
				Listen:  "",
			},
		},
		Shadow: ShadowConfig{
			Enabled: false,
			DataDir: "~/.meept/shadow",
			Shadowing: ShadowShadowingConfig{
				Mode:          "async",
				MinComplexity: "moderate",
				Domains:       []string{},
				TaskTypes:     []string{},
				SampleRate:    0.5,
				QueueSize:     1000,
				WorkerCount:   2,
			},
			Teacher: ShadowTeacherConfig{
				Model:             "",
				FallbackModel:     "",
				Temperature:       0.0,
				MaxTokens:         4096,
				TimeoutSeconds:    120,
				MaxDailyQueries:   500,
				MaxDailyCost:      10.0,
				RequestsPerMinute: 30,
			},
			Quality: ShadowQualityConfig{
				Method:               "hybrid",
				HighQualityThreshold: 0.85,
				TrainableThreshold:   0.6,
				PreferenceMargin:     0.1,
				HeuristicWeights: ShadowHeuristicWeightsConfig{
					Relevance:    0.30,
					Completeness: 0.25,
					Correctness:  0.35,
					Style:        0.10,
				},
				EvalPromptTemplate: "",
			},
			Examples: ShadowExamplesConfig{
				Enabled:          true,
				MaxPerCategory:   100,
				MinQuality:       0.8,
				DefaultCount:     3,
				MaxCount:         5,
				SimilarityWeight: 0.7,
				RecencyWeight:    0.2,
				QualityWeight:    0.1,
				MaxContextTokens: 2000,
			},
			Export: ShadowExportConfig{
				OutputDir:                "~/.meept/shadow/exports",
				Formats:                  []string{"jsonl", "dpo"},
				MinRecords:               100,
				IncludeLowQuality:        false,
				Deduplicate:              true,
				DedupSimilarityThreshold: 0.95,
			},
			Adapters: ShadowAdaptersConfig{
				Enabled:        false,
				OllamaEndpoint: "http://localhost:11434",
				AutoTrain:      false,
				TrainThreshold: 500,
				TrainSchedule:  "",
				AdapterDir:     "~/.meept/shadow/adapters",
				HotSwapEnabled: true,
				EvalThreshold:  0.7,
				LoRA: ShadowLoRAConfig{
					Rank:                 16,
					Alpha:                32,
					Dropout:              0.05,
					TargetModules:        []string{"q_proj", "v_proj", "k_proj", "o_proj"},
					LearningRate:         2e-4,
					Epochs:               3,
					BatchSize:            4,
					GradientAccumulation: 4,
					WarmupRatio:          0.03,
					MaxGradNorm:          1.0,
				},
				DPO: ShadowDPOConfig{
					Beta:     0.1,
					LossType: "sigmoid",
				},
			},
		},
		DistributedMemory: DistributedMemoryConfig{
			Enabled: false,
			Mode:    "local",
			Sync: SyncConfig{
				HydrateOnClaim:                 true,
				HydrationLimit:                 20,
				DistillOnComplete:              true,
				PeriodicDistillIntervalMinutes: 30,
				RetryOnFailure:                 true,
				MaxRetries:                     3,
			},
			Distillation: DistillationConfig{
				PageRankThreshold:        0.3,
				HubConnectivityThreshold: 5,
				PromoteTaskCompletions:   true,
				CrossAgentReferencesMin:  2,
				MinMemoryAgeMinutes:      5,
			},
		},
		QAgent: QAgentConfig{
			Enabled:                    true,
			SessionIdleTriggerHours:    12,
			AnalysisTimeoutMinutes:     30,
			MinSessionsForPattern:      5,
			MinConfidenceScore:         0.7,
			HighErrorRateThreshold:     0.2,
			HighRejectionRateThreshold: 0.3,
			DurationVarianceThreshold:  3.0,
			NotifyChat:                 true,
			NotifyCLI:                  true,
			NotifyMenuBar:              false,
			AnalysisDir:                "~/.meept/q_analysis",
			OutcomesLog:                "~/.meept/q_outcomes.jsonl",
		},
		CodeIntel: CodeIntelConfig{
			Enabled: true,
			AST: ASTConfig{
				CacheEnabled:    true,
				CacheMaxSize:    100,
				CacheTTLMinutes: 5,
			},
			LSP: LSPConfig{
				Enabled:                  false,
				Servers:                  make(map[string]LSPServerConfig),
				AutoStartServers:         true,
				ConnectionTimeoutSeconds: 10,
			},
		},
		Tooling: ToolingConfig{
			Enabled:             false,
			Mode:                "service",
			AgentID:             "tooling",
			Model:               "",
			CacheEnabled:        true,
			CacheMaxSize:        500,
			CacheTTLMinutes:     60,
			IncludeSchema:       true,
			ValidateOnSerialize: false,
			LogUnknownTools:     true,
		},
		Calendar: CalendarConfig{
			Enabled:                false,
			CalendarID:             "primary",
			ReminderEnabled:        false,
			ReminderCheckInterval:  5 * time.Minute,
			ReminderAdvanceMinutes: 10,
		},
		Compaction: CompactionConfig{
			Enabled:           false,
			ReserveTokens:     16384,
			KeepRecentTokens:  20000,
			MaxResponseTokens: 13107,
			SummaryFormat:     "structured",
			TriggerRatio:      0.60,
			IterativeUpdates:  true,
			TrackFileOps:      true,
			TimeoutSeconds:    30,
			SpillEnabled:      false,
			DecisionEnabled:   false, // decision-model compaction lane: opt-in (decision-model leaf 01)
			DecisionKeepBar:   2,
			Progressive: ProgressiveConfig{
				// Background progressive summarizer (C6): opt-in,
				// defaults = APEC best config (mirrors
				// llm.DefaultProgressiveConfig).
				Enabled:             false,
				TauSoft:             0.5,
				TauHard:             0.9,
				SummaryCapTokens:    40000,
				TailBudgetTokens:    20000,
				PrefixSoftCapTokens: 136000,
				MaxInflight:         1,
			},
		},
		Spill: SpillConfig{
			RetentionDays: 30,
		},
		AuditLog: AuditLogConfig{
			// Leaf 05 (finding H): bounded audit chain growth. Defaults
			// per plans/20261218-review-hardening/05-audit-retention.md.
			RetentionDays: 90,
			KeepLast:      10000,
		},
		Tools: ToolsConfig{
			// HI-3 (plans/20261218-review-hardening/03-registry-timeout.md):
			// registry-applied default tool-execution timeout, seconds.
			DefaultTimeoutSecs: 120,
		},
		Session: SessionConfig{
			Persistence:                  false,
			Branching:                    false,
			BranchSummaryThreshold:       3,
			RestoreMessageLimit:          0,
			BranchesEnabled:              false, // Deprecated: use threads instead
			ThreadsEnabled:               true,
			SQLiteBusyTimeoutMs:          5000,
			SummaryPromptTruncationLimit: 8000,
		},
		Cluster: DefaultClusterConfig(),
		Bots: BotsConfig{
			Enabled:                     false,
			DataDir:                     "~/.meept/bots",
			MaxConcurrentBots:           10,
			DefaultDailyBudgetCents:     500, // $5.00
			AutoPauseOnConsecutiveFails: 5,
			WebhookEnabled:              false,
		},
		Employees: EmployeesConfig{
			Enabled: true,
			Audit: EmployeesAuditConfig{
				Model:                 "",
				PeriodicInterval:      6 * time.Hour,
				DriftPauseThreshold:   0.3,
				FindingsRetentionDays: 90,
			},
			AutoPause: EmployeesAutoPauseConfig{
				OnCriticalFinding:     true,
				OnDrift:               true,
				OnNeverViolation:      true,
				RequireOperatorResume: true,
			},
		},
		STT: STTConfig{
			Enabled:   false,
			Engine:    "whisper",
			Language:  "en",
			AutoSend:  false,
			Whisper:   WhisperConfig{BinPath: "whisper-cli", ModelPath: "", Threads: 4},
			Parakeet:  ParakeetConfig{BinPath: "parakeet-transcribe", ModelPath: ""},
			Recording: RecordingConfig{RecorderBin: "ffmpeg", SampleRate: 16000, Channels: 1, Format: "wav"},
		},
		TTS: TTSConfig{
			Enabled:   false,
			Engine:    "piper",
			Voice:     "danny-medium",
			VoicePath: "",
			Piper:     PiperTTSConfig{BinPath: "piper", ModelPath: "", ConfigPath: "", Speaker: ""},
			Playback:  TTSPlaybackConfig{Volume: 1.0, Rate: 1.0, AudioDevice: ""},
			Behavior:  TTSBehaviorConfig{ReadOwnMessages: false, InterruptOnNewMsg: true, QueueMessages: false, MaxQueueSize: 5},
		},
		Voice: VoiceConfig{
			Enabled: false,
			// Issue #215: the shipped greeting deliberately contains NO
			// yes/no/identity vocabulary — "I'm here" as the greeting
			// made the child's echo guard drop the caller's "Yeah, I'm
			// here." affirmative (the opening branch's most common
			// input). Keep DefaultVoiceGreeting collision-free if
			// reworded.
			GreetingLine: DefaultVoiceGreeting,
			// Rumble legacy-server defaults: GPU coexistence knobs for an
			// OPERATOR-run vLLM server (never daemon-spawned) plus the
			// derived default STT dial URL when stt_provider = "rumble"
			// and stt_base_url is empty. Boot is byte-identical for every
			// other STT provider.
			RumbleRuntime:       DefaultVoiceRumbleRuntimeConfig(),
			IdleStopSeconds:     30,
			Filler:              []string{"Hold on, let me check."},
			SupervisorEnabled:   true,
			SupervisorTimeoutMs: 400,
			TimeoutSecs:         30,
			MaxConcurrentCalls:  2,
			// DailyDialCap 0 = unlimited outbound dials (backward
			// compatible; issue #165 follow-up). Explicit here so an
			// operator reading the defaults sees the unit/convention.
			DailyDialCap:         0,
			MaxCallMinutes:       15,
			SilencePromptSeconds: 45,
			// Dedicated dead-air nudge + the hangup window after it.
			// H default 45 == S default 45 => nudge@45, hangup@90:
			// byte-identical endpoints to the legacy double-window
			// (docs/agents/opt-in-defaults.md: the template reproduces
			// today's behavior; the operator sets S=10 for the live ask).
			SilencePrompt: "Are you still there?",
			// C5 (plan 20261113-filler-clips leaf 05): the farewell pool
			// ships non-empty (frozen list); the two lane-list overrides
			// stay empty so the existing scalars keep binding —
			// zero-config behavior is byte-identical to pre-leaf.
			Farewell:                  DefaultVoiceFarewellLines(),
			SilenceHangupAfterSeconds: 45,
			FillerGraceMs:             2500,
			TurnConfirmMs:             900,
			// Caller-hot evidence hold (branch 01): 300 ms out of the
			// box; 0 turns the gate off (legacy immediate dispatch).
			// Per-employee override: employee_leg[].caller_hot_hold_ms.
			CallerHotHoldMs: 300,
			// Branch 02: sentence streaming is ON out of the box.
			StreamReply: &streamReplyDefault,
			// C6 (phase2-context-warm leaf 02): partial context warm
			// is opt-in (default false = byte-identical); the floor
			// ships at its frozen default so a flag flip alone works.
			ContextWarm:          false,
			ContextWarmMinTokens: 60,
			FragmentConfirmMs:    3000,
			// min_turn_words is opt-in: default 0 = short-final gate
			// disabled (docs/agents/opt-in-defaults.md). Loud-room
			// operators set N>=2 to drop background-fragment finals.
			MinTurnWords: 0,
			// The gate's exemption set ships populated (defaults only
			// bind when the gate is on — inert at MinTurnWords 0).
			ExemptPhrases: DefaultVoiceExemptPhrases(),
			// energy_gate opt-in false; min_rms 0 = unused while off.
			EnergyGate:     false,
			MinRMS:         0,
			FragmentDecayS: 0,
			ReplyExemptS:   15,
			// turn_timeout_seconds is opt-in: default 0 = disabled
			// (docs/agents/opt-in-defaults.md). The silence timer is
			// suspended while a voice turn is in flight, so an operator
			// who wants a hard bound on a hung employee LLM sets this.
			TurnTimeoutSeconds:  0,
			ReorderWindowFrames: 10,
			ReorderGapMs:        60,
			DefaultLeg:          "phone",
			// O3 (plan 20261110-caller-authz): unapproved callers keep the
			// message lane + ledger. Fresh slice per call via the helper so
			// consumers may mutate without aliasing the default.
			UnapprovedCallerAllowedTools: DefaultUnapprovedCallerAllowedTools(),
			Local: LocalConfig{
				Enabled: false, BargeInRms: 3000,
				// C-O10/A6: the shipped default-on LOCAL CLI recording
				// (commit 85bf112bb) is PRESERVED — true is the config
				// default, never a behavior flip.
				RecordAudio: true,
			},
			// Omni director lane defaults (plan 20261128-voice-omni-leg,
			// C-O2/A3): provider ships EMPTY so the zero-config daemon
			// stays cascade (byte-identical legacy); inject mode
			// paraphrase + router auto + 400 ms budget are the C-O1/C-O7
			// contract defaults, inert while no omni leg exists.
			OmniInjectMode:      "paraphrase",
			OmniRouter:          "auto",
			OmniRouterTimeoutMs: DefaultOmniRouterTimeoutMs,
			// C-O10/A6: hosted raw-audio retention ships OFF (opt-in);
			// the zero value already encodes false — this explicit row
			// documents the inverse posture against the local default
			// above.
			Hosted: VoiceHostedConfig{RecordAudio: false},
			Messaging: MessagingConfig{
				Enabled: false, FromNumber: "", ProfileID: "", DLRWaitSeconds: 30,
				AllowedNumbers: nil, // empty = all recipients (backward compatible)
				// MaxMessagesPerCall / MaxMessagesPerDay are both 0 = unlimited
				// (backward compatible; issue #165 slices 1-2).
				MaxMessagesPerCall: 0,
				MaxMessagesPerDay:  0,
				// ConsentMaxPerDay 0 = wiring default 20 (small, fail-closed;
				// owner ruling 2a — dedicated consent-lane client cap, never
				// unlimited).
				ConsentMaxPerDay: 0,
			},
		},
		Contact: ContactConfig{
			DefaultChannels: []string{"telnyx_voice", "signal_voice", "signal_msg", "telnyx_sms"},
			HopDelayMS:      5000,
		},
		Ledger: LedgerConfig{
			AutoRepair:    false,
			IntervalHours: DefaultLedgerIntervalHours,
		},
		// Plans: leaf 10 (20261121 interactive-usability, master C-6,
		// ratified) flips approval.require_approval to default TRUE — a
		// fresh install gets the human gate; an explicit false in the
		// user's config still wins (NormalizePlansDefaults + the loader
		// sentinel). stalled_executing_sweep defaults 6h; an explicit 0
		// disables the sweep.
		Plans: PlansConfig{
			Approval: PlansApprovalConfig{
				RequireApproval: true,
				MaxRevisions:    3,
			},
			StalledExecutingSweep: 6 * time.Hour,
		},
		Awareness: AwarenessConfig{
			Enabled:        false, // D1 opt-in (plan 20261110-situational)
			RefreshMinutes: DefaultAwarenessRefreshMinutes,
		},
		ReflectionCollector: ReflectionCollectorConfig{
			Enabled:              true,
			AutoQueue:            true,
			AutoSkillUnder:       ".meept/skills/auto/",
			SkillProposalsOnly:   true,
			AutoApplyAll:         false,
			InactivityMinutes:    15,
			TimerIntervalMinutes: 30,
			TurnConfidenceMin:    0.6,
			SessionConfidenceMin: 0.7,
			MaxSessionProposals:  3,
		},
		// GitHub PR/CI tool set (opt-in, disabled by default).
		GitHub: GitHubConfig{
			Enabled:      false,
			TokenSecret:  "",
			DefaultOwner: "",
			DefaultRepo:  "",
			BaseURL:      "",
		},
		// GitHub ticket intake poller (opt-in, disabled by default).
		Intake: IntakeConfig{
			Enabled:         false,
			DefaultEmployee: "",
			PollInterval:    "5m",
			WatchRepo:       "",
			RequiredLabels:  []string{"factory"},
			DoneLabel:       "factory:done",
			GateCommand:     "",
			ProjectNumber:   0,
		},
		// Kanban board projection (default-on; plan tree
		// tui-gui-consistency-fixes 04-config-docs/01 flips the C9 opt-in).
		// wip_mode/reconcile_interval are the enforced defaults of C10/C9;
		// the GitHubSync knob exists for issue #133 only — no code reads it.
		Kanban: KanbanConfig{
			Enabled:           true,
			SidecarEnabled:    true,
			SidecarBind:       "127.0.0.1:8790",
			WIPMode:           "warn",
			ReconcileInterval: "0s",
		},
		// HITL Slack approval channel (opt-in, disabled by default; T4).
		// APIBaseURL mirrors slack.DefaultAPIBaseURL (internal/comm/slack).
		Slack: SlackConfig{
			Enabled:        false,
			BotToken:       "",
			SigningSecret:  "",
			ChannelID:      "",
			AllowedUserIDs: nil,
			APIBaseURL:     "https://slack.com/api",
		},
		// signal-cli sidecar (opt-in, disabled by default; contact
		// channels C3). SocketPath stays empty: it resolves to
		// $MEEPT_HOME/signal/signal.sock at wiring time so MEEPT_HOME
		// set AFTER DefaultConfig() still wins.
		Signal: SignalConfig{
			Enabled:             false,
			Binary:              "signal-cli",
			Account:             "",
			SocketPath:          "",
			IdleStopSeconds:     0,
			RestartBackoffMs:    0,
			RestartMaxBackoffMs: 0,
			MsgPerMinute:        3,
			AllowedUUIDs:        nil,
		},
	}
}

// ParseLogLevelValue converts a configured log level name to an slog.Level and
// reports whether the name was recognised. Names are matched
// case-insensitively (surrounding whitespace ignored). The empty name means
// "unset" and resolves to info without being reported as unrecognised;
// anything else unrecognised resolves to info with ok=false so the caller can
// emit exactly one startup warning naming the offending value.
func ParseLogLevelValue(level string) (slog.Level, bool) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return slog.LevelDebug, true
	case "", "info":
		return slog.LevelInfo, true
	case "warn", "warning":
		return slog.LevelWarn, true
	case "error":
		return slog.LevelError, true
	default:
		return slog.LevelInfo, false
	}
}

// ShutdownTimeout returns the configured shutdown timeout, falling back to 10s.
func (c *Config) ShutdownTimeout() time.Duration {
	if c.Daemon.ShutdownTimeout > 0 {
		return c.Daemon.ShutdownTimeout
	}
	return 10 * time.Second
}

// ChatTimeout returns the configured chat response timeout, falling back to 2m.
func (c *Config) ChatTimeout() time.Duration {
	if c.Daemon.ChatTimeoutSeconds > 0 {
		return time.Duration(c.Daemon.ChatTimeoutSeconds) * time.Second
	}
	return 2 * time.Minute
}

// InteractiveWindow returns the D11 session-interactivity recency window
// (queue.interactive_window), falling back to the Q1 default of 5 minutes
// when unset or unparseable. Leaf 02 consumes this when stamping enqueued
// jobs with the interactive flag.
func (c *Config) InteractiveWindow() time.Duration {
	if d, err := time.ParseDuration(c.Queue.InteractiveWindow); err == nil && d > 0 {
		return d
	}
	return 5 * time.Minute
}

// OAuthConfig holds configuration for the OAuth token management system.
type OAuthConfig struct {
	Enabled         bool                          `json:"enabled"          toml:"enabled"`
	RefreshInterval string                        `json:"refresh_interval" toml:"refresh_interval"`
	RefreshMargin   string                        `json:"refresh_margin"   toml:"refresh_margin"`
	EncryptionKey   string                        `json:"encryption_key"   toml:"encryption_key"`
	TokenDir        string                        `json:"token_dir"        toml:"token_dir"`
	Providers       map[string]OAuthProviderEntry `json:"providers"       toml:"providers"`
}

// OAuthProviderEntry holds per-provider OAuth overrides.
type OAuthProviderEntry struct {
	ClientID     string `json:"client_id"     toml:"client_id"`
	ClientSecret string `json:"client_secret" toml:"client_secret"`
}

// AnalyticsConfig holds configuration for the analytics system.
type AnalyticsConfig struct {
	Enabled       bool `json:"enabled,omitempty"          toml:"enabled"`
	RetentionDays int  `json:"retention_days,omitempty"   toml:"retention_days"`
}

// NotificationsConfig holds configuration for desktop notifications.
type NotificationsConfig struct {
	Enabled      bool            `json:"enabled,omitempty"        toml:"enabled"`
	Retention    int             `json:"retention,omitempty"      toml:"retention"`
	MaxPerMinute int             `json:"max_per_minute,omitempty" toml:"max_per_minute"`
	EnableTypes  map[string]bool `json:"enable_types,omitempty"   toml:"enable_types"`
	// DoNotDisturb globally suppresses all desktop notifications when true.
	// Unlike the per-type/per-channel filters in NotificationPreferences,
	// this flag is checked at the EventEmitter dispatch layer and blocks
	// every notification regardless of type, priority, or source.
	DoNotDisturb bool `json:"do_not_disturb,omitempty" toml:"do_not_disturb"`

	// Enabled is the kill-switch for the proactive notification bot
	// stack (automation plan 2026-06-21 Plans 1.x/3.x):
	// NotificationBot + CostTracker budget enforcement + push history +
	// notification preferences + telegram push channel. Default zero
	// value = OFF (additive opt-in, same posture as [intake]) so a
	// wiring bug can never break message delivery at boot. The desktop
	// notification emitter path above does NOT read this flag — it stays
	// always-on exactly as before. Constructed by
	// internal/daemon/notification_bot_wiring.go (wireNotificationBot).
	BotNotifyOn         []string          `json:"bot_notify_on,omitempty"           toml:"bot_notify_on"`
	BotRateLimitPerHour int               `json:"bot_rate_limit_per_hour,omitempty" toml:"bot_rate_limit_per_hour"`
	BotTelegramChatIDs  []string          `json:"bot_telegram_chat_ids,omitempty"   toml:"bot_telegram_chat_ids"`
	BotTemplates        map[string]string `json:"bot_templates,omitempty"           toml:"bot_templates"`

	// SecurityChannel selects the delivery channel for MCP security alerts
	// (issues #166/#167): "" (default) emits nothing and preserves the
	// pre-feature behavior byte-identically; "bot" routes through the
	// NotificationBot's TriggerSecurityAlert (Telegram); "push" publishes
	// a security.alert bus event that QuotaNotifier delivers via PushService.
	// Unknown values are treated as "" (off).
	SecurityChannel string `json:"security_channel,omitempty" toml:"security_channel"`
}

// ResolverConfig configures sandboxed-backend selection for [runtime]. It
// mirrors runtime.ResolverConfig (config does not import runtime; mapping
// happens in internal/daemon/components.go per existing convention).
//
//	Order: "auto" (docker > bwrap > local), "bwrap", "docker", or "local".
//	RequireSandbox: when true and no qualifying backend is available,
//	startup REFUSES command execution (fail closed) instead of degrading
//	to unsandboxed local exec.
type ResolverConfig struct {
	Order          string `json:"sandbox_backend_order" toml:"sandbox_backend_order"`
	RequireSandbox bool   `json:"require_sandbox"       toml:"require_sandbox"`
}

// BwrapRuntimeConfig configures the bubblewrap backend. Mirrors
// runtime.BwrapConfig (config does not import runtime; mapping happens in
// internal/daemon/components.go per existing convention).
type BwrapRuntimeConfig struct {
	BinaryPath string   `json:"binary_path" toml:"binary_path"`
	ExtraArgs  []string `json:"extra_args"  toml:"extra_args"`
	TmpfsDirs  []string `json:"tmpfs_dirs"  toml:"tmpfs_dirs"`
}

// RuntimeConfig holds configuration for execution backends (local, Docker).
type RuntimeConfig struct {
	// Enabled controls whether runtime backends are initialized.
	Enabled bool `json:"enabled" toml:"enabled"`
	// DefaultBackend is "local" or "docker".
	DefaultBackend string `json:"default_backend" toml:"default_backend"`
	// Docker holds Docker-specific configuration.
	Docker DockerRuntimeConfig `json:"docker" toml:"docker"`
	// EnvPolicy controls how child process environments are built
	// (allowlist vs inherit). Normalized by NormalizeRuntimeDefaults.
	EnvPolicy EnvPolicyConfig `json:"env_policy" toml:"env_policy"`
	// Sandbox controls sandboxed-backend selection and fail-closed
	// semantics. See ResolverConfig.
	Sandbox ResolverConfig `json:"sandbox" toml:"sandbox"`
	// Bwrap holds bubblewrap backend settings used when the sandbox
	// resolver selects the bwrap backend.
	Bwrap BwrapRuntimeConfig `json:"bwrap" toml:"bwrap"`
	// Seatbelt holds the macOS confinement policy applied to local-backend
	// children (deny-read roots, write allow-list, process-info/exec
	// denies). Enabled defaults false: the legacy posture is network-class
	// confinement only, byte-identical to the pre-seatbelt behavior.
	Seatbelt SeatbeltRuntimeConfig `json:"seatbelt" toml:"seatbelt"`
}

// SeatbeltRuntimeConfig is the [runtime.seatbelt] block. Field-mirrors
// runtime.SeatbeltConfig (same convention as EnvPolicyConfig above;
// internal/config does not import internal/runtime). Paths must be
// absolute; a relative path is refused at wiring time.
type SeatbeltRuntimeConfig struct {
	// Enabled activates fs/process confinement in addition to the network
	// class. False (default) ignores every other field.
	Enabled bool `json:"enabled" toml:"enabled"`
	// DenyRead lists absolute path subtrees the child cannot read.
	DenyRead []string `json:"deny_read" toml:"deny_read"`
	// AllowWrite, when non-empty, confines writes to these subtrees.
	AllowWrite []string `json:"allow_write" toml:"allow_write"`
	// DenyWrite carves write-denied holes inside an allowed root.
	DenyWrite []string `json:"deny_write" toml:"deny_write"`
	// BlockProcessInfo denies ps-style process inspection.
	BlockProcessInfo bool `json:"block_process_info" toml:"block_process_info"`
	// DenyExec lists binaries the child may not exec (e.g. /usr/bin/sudo).
	DenyExec []string `json:"deny_exec" toml:"deny_exec"`
}

// EnvPolicyConfig configures child environment construction. This mirrors the
// shape of runtime.EnvPolicyConfig (internal/runtime/envpolicy.go) rather than
// importing it: internal/config does NOT import internal/runtime today, and
// the existing convention is field mirroring + explicit mapping in
// internal/daemon/components.go (see RuntimeConfig.Docker vs
// runtime.DockerConfig). Keeping it that way preserves the current dependency
// direction and avoids any import-cycle risk.
type EnvPolicyConfig struct {
	// Mode is "allowlist" (default after normalization) or "inherit".
	Mode string `json:"env_mode" toml:"env_mode"`
	// Allowlist lists extra variable names passed through in allowlist mode.
	Allowlist []string `json:"env_allowlist" toml:"env_allowlist"`
	// DenyGlobs are name globs (path.Match syntax) always stripped in
	// allowlist mode. Defaults applied by NormalizeRuntimeDefaults.
	DenyGlobs []string `json:"env_deny_globs" toml:"env_deny_globs"`
}

// DefaultEnvDenyGlobs is the default set of env-name deny globs applied when
// DenyGlobs is empty: common secret-ish suffixes/patterns.
var DefaultEnvDenyGlobs = []string{"*KEY*", "*TOKEN*", "*SECRET*", "*PASSWORD*", "*CREDENTIAL*"}

// DefaultEnvAllowlist is the default extra-allowlist applied in allowlist
// mode (on top of runtime.BaseEnvKeys): variables commonly needed by shells
// that carry no credential value.
var DefaultEnvAllowlist = []string{"SSH_AUTH_SOCK", "DISPLAY"}

// NormalizeRuntimeDefaults fills safe defaults for [runtime].env_policy:
// empty Mode becomes "allowlist"; empty DenyGlobs become the standard
// credential-glob set; empty Allowlist gets a small non-secret convenience
// set. Explicit user values are preserved untouched.
func NormalizeRuntimeDefaults(rc *RuntimeConfig) {
	if rc.EnvPolicy.Mode == "" {
		rc.EnvPolicy.Mode = "allowlist"
	}
	if len(rc.EnvPolicy.DenyGlobs) == 0 {
		rc.EnvPolicy.DenyGlobs = append([]string(nil), DefaultEnvDenyGlobs...)
	}
	if len(rc.EnvPolicy.Allowlist) == 0 {
		rc.EnvPolicy.Allowlist = append([]string(nil), DefaultEnvAllowlist...)
	}
}

// DockerRuntimeConfig holds Docker backend settings.
type DockerRuntimeConfig struct {
	// Image is the default container image.
	Image string `json:"image" toml:"image"`
	// VolumeBinds maps host paths to container paths.
	VolumeBinds []string `json:"volume_binds" toml:"volume_binds"`
	// TimeoutSeconds is the default command timeout.
	TimeoutSeconds int `json:"timeout_seconds" toml:"timeout_seconds"`
	// AutoCleanup removes containers after use.
	AutoCleanup bool `json:"auto_cleanup" toml:"auto_cleanup"`
}

// TestHarnessConfig holds test harness settings.
type TestHarnessConfig struct {
	// Enabled controls test harness validation.
	Enabled bool `json:"enabled" toml:"enabled"`
	// InstallCommand runs before tests (e.g., "go mod download").
	InstallCommand string `json:"install_command" toml:"install_command"`
	// TestCommand runs tests (e.g., "go test ./...").
	TestCommand string `json:"test_command" toml:"test_command"`
	// TimeoutSeconds is the test timeout.
	TimeoutSeconds int `json:"timeout_seconds" toml:"timeout_seconds"`
}

// STTConfig holds configuration for speech-to-text transcription.
type STTConfig struct {
	Enabled   bool            `json:"enabled"       toml:"enabled"`
	Engine    string          `json:"engine"        toml:"engine"`
	Language  string          `json:"language"      toml:"language"`
	AutoSend  bool            `json:"auto_send"     toml:"auto_send"`
	Whisper   WhisperConfig   `json:"whisper"       toml:"whisper"`
	Parakeet  ParakeetConfig  `json:"parakeet"      toml:"parakeet"`
	Native    NativeConfig    `json:"native"        toml:"native"`
	Recording RecordingConfig `json:"recording"     toml:"recording"`
}

// WhisperConfig holds whisper.cpp engine settings.
type WhisperConfig struct {
	BinPath   string `json:"bin_path"   toml:"bin_path"`
	ModelPath string `json:"model_path" toml:"model_path"`
	Threads   int    `json:"threads"    toml:"threads"`
}

// ParakeetConfig holds parakeet.cpp engine settings.
type ParakeetConfig struct {
	BinPath   string `json:"bin_path"   toml:"bin_path"`
	ModelPath string `json:"model_path" toml:"model_path"`
}

// NativeConfig holds native (OS-level) speech recognition settings.
type NativeConfig struct {
	// macOS Speech framework / Windows SAPI - no extra config needed.
}

// RecordingConfig holds audio recording settings for STT.
type RecordingConfig struct {
	RecorderBin string `json:"recorder_bin" toml:"recorder_bin"`
	SampleRate  int    `json:"sample_rate"  toml:"sample_rate"`
	Channels    int    `json:"channels"     toml:"channels"`
	Format      string `json:"format"       toml:"format"`
}

// PTYConfig holds pseudo-terminal streaming settings.
type PTYConfig struct {
	Enabled         bool   `json:"enabled"          toml:"enabled"`
	MaxSessions     int    `json:"max_sessions"     toml:"max_sessions"`
	MaxTerminalRows int    `json:"max_terminal_rows" toml:"max_terminal_rows"`
	MaxTerminalCols int    `json:"max_terminal_cols" toml:"max_terminal_cols"`
	SocketPath      string `json:"socket_path"      toml:"socket_path"`
	TLSEnabled      bool   `json:"tls_enabled"      toml:"tls_enabled"`
}

// TTSConfig holds text-to-speech settings for client-side speech synthesis.
type TTSConfig struct {
	Enabled   bool   `json:"enabled"   toml:"enabled"`
	Engine    string `json:"engine"    toml:"engine"` // "piper" | "platform"
	Voice     string `json:"voice"     toml:"voice"`  // voice identifier e.g. "danny-medium"
	VoicePath string `json:"voice_path" toml:"voice_path"`

	// Piper-specific settings
	Piper PiperTTSConfig `json:"piper"    toml:"piper"`

	// Playback settings
	Playback TTSPlaybackConfig `json:"playback" toml:"playback"`

	// Behavior settings
	Behavior TTSBehaviorConfig `json:"behavior" toml:"behavior"`
}

// VoiceRumbleRuntimeConfig is the [voice.rumble_runtime] block: frozen
// coexistence knobs for a LEGACY, operator-run vLLM Rumble server, plus the
// source of the derived default STT dial URL. The daemon NEVER spawns this
// sidecar: plan 20261118-rumble-stt-provider leaf 02 T2 is SUPERSEDED by the
// native WS adapter (plan 20261119-rumble-native-streaming) - the live
// server is FastAPI + transformers, and vLLM cannot serve the native
// streaming route for this checkpoint. The GPU memory fraction stays
// EXPLICIT (safe range 0.20-0.25) for operators who run vLLM manually
// beside qwen3-tts on one RTX 3060; vLLM's 0.92 default is unsafe there.
// The block's live consumer is BaseURL(): when the resolved STT vendor is
// "rumble" and voice.stt_base_url is empty, the daemon keys frame derives
// the dial URL from EndpointKey (internal/daemon/rumble_wiring.go).
type VoiceRumbleRuntimeConfig struct {
	GPUMemoryUtilization float64 `json:"gpu_memory_utilization" toml:"gpu_memory_utilization"`
	MaxModelLen          int     `json:"max_model_len"          toml:"max_model_len"`
	EndpointKey          string  `json:"endpoint_key"           toml:"endpoint_key"`
	HealthPath           string  `json:"health_path"            toml:"health_path"`
	AutoStopOnExit       bool    `json:"auto_stop_on_exit"      toml:"auto_stop_on_exit"`
}

// RumbleLoopbackAddr is the frozen loopback host:port of the legacy Rumble
// STT server. ONE source of truth for the default endpoint key and the
// BaseURL fallback below (the former daemon-side copy of these defaults
// was deleted as dead code when leaf 02 T2 was superseded).
//
// PORT COLLISION (issue #207): 8091 is inside the range a co-resident
// haru duplex engine could pick. The haru leg now defaults base_port to
// 8100 and remaps 8091 at pool construction, so the collision is
// resolved haru-side; this constant stays frozen because the endpoint
// key ("rumble:"+addr) is persisted identity — moving it is a config
// migration wave, not an in-place edit.
const RumbleLoopbackAddr = "127.0.0.1:8091"

// DefaultVoiceRumbleRuntimeConfig returns the frozen safe coexistence defaults
// used by the commented [voice.rumble_runtime] template block.
func DefaultVoiceRumbleRuntimeConfig() VoiceRumbleRuntimeConfig {
	return VoiceRumbleRuntimeConfig{
		GPUMemoryUtilization: RumbleGPUMemoryUtilizationDefault,
		MaxModelLen:          4096,
		EndpointKey:          "rumble:" + RumbleLoopbackAddr,
		HealthPath:           "/health",
		AutoStopOnExit:       true,
	}
}

// BaseURL returns the STT dial URL derived from this block: the address
// half of EndpointKey ("rumble:<host>:<port>") over http. A zero-value or
// malformed block falls back to the frozen loopback default, so a config
// that omits rumble_runtime entirely still derives a usable URL. This is
// the production reader of the block's endpoint identity; the daemon
// never spawns a process from it (leaf 02 T2 SUPERSEDED, see the type
// comment). An explicit voice.stt_base_url always wins over this value.
func (r VoiceRumbleRuntimeConfig) BaseURL() string {
	key := r.EndpointKey
	if key == "" {
		key = "rumble:" + RumbleLoopbackAddr
	}
	// Key shape "<runtime>:<host>:<port>": the dial address is everything
	// after the FIRST colon (an IPv6 host keeps its own colons).
	if i := strings.IndexByte(key, ':'); i >= 0 {
		addr := key[i+1:]
		if strings.Contains(addr, ":") {
			return "http://" + addr
		}
	}
	return "http://" + RumbleLoopbackAddr
}

// Rumble GPU-fraction safety bounds (the documented coexistence range in
// the VoiceRumbleRuntimeConfig comment): the sidecar shares one RTX 3060
// with qwen3-tts, so vLLM's 0.92 default is unsafe. Shared by the config
// load-boundary normalizer and the daemon spawn renderer so the clamp
// has ONE source of truth (bughunt 2026-11-19 M18/H1).
const (
	// RumbleGPUMemoryUtilizationDefault is the frozen safe fraction.
	RumbleGPUMemoryUtilizationDefault = 0.20
	// RumbleGPUMemoryUtilizationMax is the top of the safe range; values
	// above it clamp down here, never render verbatim into spawn args.
	RumbleGPUMemoryUtilizationMax = 0.25
)

// NormalizeVoiceRumbleDefaults enforces the documented GPU-fraction safe
// range on [voice.rumble_runtime] at the load boundary (bughunt M18/H1:
// a typo like 0.92 (vLLM's unsafe default) would starve qwen3-tts on the
// shared GPU when an operator reuses these knobs for a manual vLLM run).
// Clamp posture (NormalizeVoiceAcousticDefaults style): > max clamps to
// 0.25; non-positive, NaN, or Inf restores the frozen 0.20 default. A
// zero-value block (the file omits rumble_runtime entirely) keeps the
// frozen defaults untouched. Idempotent on valid values. The daemon
// never spawns from this block (leaf 02 T2 SUPERSEDED); its live reader
// is BaseURL(), which the keys-frame stt_base_url derivation consumes.
func NormalizeVoiceRumbleDefaults(r *VoiceRumbleRuntimeConfig) {
	if r == nil {
		return
	}
	if *r == (VoiceRumbleRuntimeConfig{}) {
		return // zero-value block: the frozen defaults stay frozen
	}
	gpu := r.GPUMemoryUtilization
	switch {
	case gpu <= 0 || math.IsNaN(gpu) || math.IsInf(gpu, 0):
		r.GPUMemoryUtilization = RumbleGPUMemoryUtilizationDefault
	case gpu > RumbleGPUMemoryUtilizationMax:
		r.GPUMemoryUtilization = RumbleGPUMemoryUtilizationMax
	}
}

type VoiceConfig struct {
	// TurnTimeoutSeconds (json turn_timeout_seconds) is the opt-in hard
	// cap on one voice turn (final prompt dispatched -> turn-final say
	// flushed). The silence timer is suspended while a turn is in flight
	// (a slow cloud LLM must not be reaped mid-generation), so this cap
	// is the only bound on a hung employee LLM. Default 0 = disabled
	// (opt-in defaults rule, docs/agents/opt-in-defaults.md). Declared
	// here in lieu of an in-field comment, which would split the field
	// block's gofmt alignment group.
	Enabled         bool   `json:"enabled"                toml:"enabled"`
	IdleStopSeconds int    `json:"idle_stop_seconds"      toml:"idle_stop_seconds"`
	OnnxRuntimeLib  string `json:"onnx_runtime_lib"       toml:"onnx_runtime_lib"`
	STTProvider     string `json:"stt_provider"           toml:"stt_provider"`
	TTSProvider     string `json:"tts_provider"           toml:"tts_provider"`

	// ---- rumble streaming/kwargs selectors (plan 20261119, C6) ----
	// All ADDITIVE/OPTIONAL: a zero value (empty string / nil / 0) is
	// byte-identical to legacy. These cross the daemon->child C1 keys
	// line (internal/daemon/voice_keys.go) and configure the Rumble chat
	// template plus the pseudo-stream partial decorator child-side.
	// Absent on an old daemon line they decode as zero/nil.
	// ChatTemplateLanguage is a language NAME ("English"), not a BCP-47
	// code; it is sent verbatim as chat_template_kwargs.language.
	ChatTemplateLanguage string `json:"chat_template_language"`
	// The three bools are pointers so nil means "omit this key" and the
	// server default applies (digits true, filler false, verbatim true).
	ChatTemplateDigits   *bool `json:"chat_template_digits,omitempty"`
	ChatTemplateFiller   *bool `json:"chat_template_filler,omitempty"`
	ChatTemplateVerbatim *bool `json:"chat_template_verbatim,omitempty"`
	// STTPartialMs is the client-side pseudo-stream proxy interval in ms.
	// 0 (default) returns the base provider unwrapped: native partial
	// vendors (rumble, deepgram) stream on their own, and batch vendors
	// stay byte-identical. A positive value wraps a BATCH vendor (e.g.
	// whisper) in PseudoStreamSTT, which snapshots a growing PCM buffer
	// into successive full utterances and emits Final:false partials plus
	// one Final:true. FUTURE-USE KNOB: those partials are client-side
	// snapshots, not server incremental input; the proxy re-recognizes a
	// growing buffer (O(n^2)) and does not reduce time-to-first-word.
	// It is ignored for native partial vendors. The default config
	// template leaves it commented out with this rationale.
	STTPartialMs int `json:"stt_partial_ms"`

	// GreetingLine is the fact-free line spoken once on call connect.
	// Empty falls back to Filler[0] (the greeting is filler-class; an
	// empty filler list plus empty greeting disables the greeting).
	// The shipped default (DefaultVoiceGreeting) deliberately contains
	// NO yes/no/identity vocabulary: the child's echo window records
	// every say frame's text, so a greeting phrased like "I'm here"
	// makes the guard drop the caller's "Yeah, I'm here." affirmative
	// (issue #215).
	GreetingLine string   `json:"greeting"               toml:"greeting"`
	Filler       []string `json:"filler"                 toml:"filler"`
	// FillerGraceMs is how long a dispatched turn may run before the
	// talk loop speaks a filler line (dead-air defect 2026-11-10:
	// filler fired immediately on EVERY prompt, so "give me a second"
	// preceded fast answers). 0 = speak immediately (legacy).
	FillerGraceMs int `json:"filler_grace_ms" toml:"filler_grace_ms"`
	// TurnConfirmMs is the child-side turn-aggregation confirm window
	// (startguard C1, live call local-496a3fd0d2ab3fc6): consecutive
	// FINAL transcripts arriving within this window of each other are
	// aggregated into ONE employee-turn prompt instead of dispatching
	// a turn per breath-pause fragment (the provider flushes segments
	// at 500 ms wall-idle; a normal mid-sentence breath is 300-600 ms,
	// so per-final dispatch answered fragments of one sentence).
	// Default 900; 0 = legacy per-final dispatch.
	TurnConfirmMs int `json:"turn_confirm_ms" toml:"turn_confirm_ms"`
	// CallerHotHoldMs is the caller-hot evidence-hold window (ms) for the
	// child's C1 barge-in-final dispatch (plan 20261128-voice-turn-streaming
	// branch 01, CT4): before dispatching a FINAL that landed while the
	// answer was live, the child checks whether above-floor mic energy was
	// seen within this window BEFORE the final. Hot (mid-utterance breath):
	// the fragment merges into the pending buffer and rides the confirm
	// timer; cold (true turn end): dispatch is immediate, byte-identical
	// to today. Default 300; 0 = gate OFF (full legacy behavior). Carried
	// to the child as the additive keys selector `caller_hot_ms`.
	CallerHotHoldMs int `json:"caller_hot_hold_ms" toml:"caller_hot_hold_ms"`
	// StreamReply gates LLM->TTS sentence streaming (plan
	// 20261128-voice-turn-streaming branch 02, CT4): a POINTER so nil/absent
	// resolves to streaming ON (the new default); an explicit false restores
	// the legacy post-completion path byte-identically. Global-only.
	StreamReply *bool `json:"stream_reply" toml:"stream_reply"`
	// ContextWarm (phase2-context-warm C6, opt-in, default FALSE): route
	// live-call STT PARTIALS (last:false) into llm.Client.Warm on a
	// debounced timer so the provider-side prompt cache already holds the
	// imminent turn's prefix when the final turn dispatches. Disabled is
	// byte-identical (docs/agents/opt-in-defaults.md); global-only (no
	// employee_leg override this wave).
	ContextWarm bool `json:"context_warm" toml:"context_warm"`
	// ContextWarmMinTokens is the token floor under which a partial is
	// never worth warming (rough 3-chars/token estimate over the rendered
	// prefix). Default 60; <=0 falls back to the default at the warmer.
	ContextWarmMinTokens int `json:"context_warm_min_tokens" toml:"context_warm_min_tokens"`
	// FragmentConfirmMs is the extra confirm budget for a FINAL that
	// looks like an unfinished thought (whisper leaves no terminal
	// punctuation / a trailing ellipsis on a mid-word cutoff): the
	// dispatch waits this long for the caller to resume so a thinking
	// pause is never answered mid-sentence (default 3000; 0 = no
	// fragment extension — the turn_confirm_ms window applies to all
	// finals). Restored 2026-11-12 (a sibling commit had dropped the
	// field while the wiring still referenced it).
	FragmentConfirmMs int `json:"fragment_confirm_ms" toml:"fragment_confirm_ms"`
	// FragmentClarify is the line spoken when a dispatched prompt still
	// ends in a trailing ellipsis after the fragment budget (the caller
	// genuinely trailed off): the talk loop speaks it and skips the LLM
	// turn. Empty (default) = legacy behavior. Restored 2026-11-12
	// alongside FragmentConfirmMs.
	FragmentClarify string `json:"fragment_clarify" toml:"fragment_clarify"`
	// MinTurnWords is the child-side short-final gate (voice-microfrag,
	// live call local-0627960006a7f3d9): in a loud room, background-TV
	// fragments ("The other", "This is...") finalize seconds apart —
	// too far for the aggregation window to merge, and a fixed word
	// filter is wrong by default because an operator command like
	// "Stop." is one word. So the threshold is operator-tunable: the
	// child drops a FINAL whose non-speech-stripped text has fewer
	// than N whitespace-separated words (dropped finals dispatch
	// nothing and never stamp barge-in speech evidence). Default 0 =
	// disabled (opt-in defaults rule, docs/agents/opt-in-defaults.md);
	// set 2 to tune out short background fragments; 1-word voice
	// commands still pass at N=1. A negative value clamps to 0.
	// Per-employee override: voice.employee_leg[].min_turn_words.
	MinTurnWords int `json:"min_turn_words" toml:"min_turn_words"`
	// ExemptPhrases is the short-final gate's exemption set (voice-peragent
	// leaf 01): a stripped final whose whole residue matches one entry
	// (case-insensitive, outer punctuation trimmed) is NEVER dropped by
	// the min_turn_words gate — one-word commands ("stop", "thanks")
	// survive at any N. Default: DefaultVoiceExemptPhrases(); an
	// explicit empty list disables exemptions. Inert while
	// min_turn_words is 0. Per-employee override replaces the set.
	ExemptPhrases []string `json:"exempt_phrases" toml:"exempt_phrases"`
	// EnergyGate turns the short-final gate into a loudness-aware gate
	// (voice-peragent leaf 01): with it ON, a short final drops ONLY when
	// the utterance window's average mic RMS is BELOW MinRMS — far-field
	// TV fragments are quiet, a near-field "Thank you." you actually
	// said is loud and passes. Default false = plain word-count gate
	// (opt-in rule). Inert while min_turn_words is 0. Per-employee
	// override: employee_leg[].energy_gate.
	EnergyGate bool `json:"energy_gate" toml:"energy_gate"`
	// MinRMS is the EnergyGate's loudness floor, in s16 RMS units on the
	// utterance-window average mic energy (same scale as
	// voice.local.barge_in_rms: 3000 ≈ conversational). 0 = unused when
	// the gate is off; with the gate ON and MinRMS 0 every short final
	// reads "loud" (the gate never drops — exemptions-only posture).
	// Per-employee override: employee_leg[].min_rms.
	MinRMS int `json:"min_rms" toml:"min_rms"`
	// FragmentDecayS escalates the short-final gate after consecutive
	// drops (voice-peragent leaf 01): while a drop happened within this
	// many seconds ago, the effective threshold is N + min(consecutive
	// drops, 3); any final that passes the gate resets the counter.
	// Detected chatter => stricter for a moment. 0 = off (the default).
	// Per-employee override: employee_leg[].fragment_decay_s.
	FragmentDecayS int `json:"fragment_decay_s" toml:"fragment_decay_s"`
	// ReplyExemptS is the short-final gate's reply window (voice-peragent
	// leaf 01): a short final arriving within this many seconds of the
	// child's OWN last spoken-audio activity is a reply to the agent,
	// not background — the gate skips it. Default 15. 0 disables the
	// exemption. Per-employee override: employee_leg[].reply_exempt_s.
	ReplyExemptS int `json:"reply_exempt_s" toml:"reply_exempt_s"`
	// BackchannelSoften is the #130 backchannel-soften toggle (default
	// FALSE = today's coordinator behavior, byte-identical): when true
	// the voice link softens the flush timing of short backchannel
	// replies ("mm-hm" reactions) against the peer's audio tail. The
	// link coordinator consumes the per-call resolved value.
	// Per-employee override: employee_leg[].backchannel_soften.
	BackchannelSoften   *bool  `json:"backchannel_soften" toml:"backchannel_soften"`
	SupervisorEmployee  string `json:"supervisor_employee"    toml:"supervisor_employee"`
	SupervisorEnabled   bool   `json:"supervisor_enabled"     toml:"supervisor_enabled"`
	SupervisorModel     string `json:"supervisor_model"       toml:"supervisor_model"`
	SupervisorTimeoutMs int    `json:"supervisor_timeout_ms"  toml:"supervisor_timeout_ms"`
	// SupervisorThreshold is the decide-path allow bar (jev-voice-
	// supervisor C4, leaf 04): when voice.supervisor_model resolves to a
	// decision-shaped model (decision_type "systemone"), the gate allows
	// a sentence at P(speak) >= threshold instead of parsing ALLOW/DENY
	// text. Zero (the default) = UNSET: the daemon wiring applies a 0.5
	// pre-calibration default when the decide path is active (a raw zero
	// would deny everything at p >= 0); leaf 07 ships the calibrated
	// number. Inert for a text-shaped supervisor model.
	SupervisorThreshold float64 `json:"supervisor_threshold,omitempty" toml:"supervisor_threshold,omitempty"`
	// SupervisorFailOpen is the decide-error posture (C4): false (the
	// default = today's pinned fail-closed behavior) denies a sentence
	// when the decision call errors; true allows it (the call keeps
	// talking rather than dropping every sentence on a decider outage).
	// Inert for a text-shaped supervisor model and for the never-pattern
	// pre-check (which never calls the model).
	SupervisorFailOpen bool     `json:"supervisor_fail_open,omitempty" toml:"supervisor_fail_open,omitempty"`
	VoiceModel         string   `json:"voice_model"            toml:"voice_model"`
	PublicStreamURL    string   `json:"public_stream_url"      toml:"public_stream_url"`
	ConnectionID       string   `json:"connection_id"          toml:"connection_id"`
	FromNumber         string   `json:"from_number"           toml:"from_number"`
	AllowedNumbers     []string `json:"allowed_numbers"       toml:"allowed_numbers"`
	// UnapprovedCallerAllowedTools is the step-1c action gate for
	// inbound callers NOT voice-approved in contacts.db (plan
	// 20261110-caller-authz, decision O3): the only tools an unapproved
	// caller's turn may execute are the message-leaving lane plus the
	// ledger. Default ["ledger_append", "send_agent_message"] (the REAL
	// builtin message tool, internal/tools/builtin/agent_message.go);
	// an explicitly empty list normalizes back to the default at the
	// load boundary — unknown callers must never ship with zero message
	// rights. Explicit non-empty lists pass through in user order, no
	// reordering, no default injection.
	UnapprovedCallerAllowedTools []string `json:"unapproved_caller_allowed_tools" toml:"unapproved_caller_allowed_tools"`
	TimeoutSecs                  int      `json:"timeout_secs"           toml:"timeout_secs"`
	MaxCallMinutes               int      `json:"max_call_minutes"       toml:"max_call_minutes"`
	SilencePromptSeconds         int      `json:"silence_prompt_seconds" toml:"silence_prompt_seconds"`
	// SilencePrompt is the dedicated dead-air nudge line spoken on the
	// FIRST silence fire (replaces the legacy filler round-robin on the
	// silence path - an answer-pending promise like "give me a second on
	// that" is wrong semantics when nothing is pending). Empty falls back
	// to the filler list for byte-compat with callers that never set it.
	SilencePrompt string `json:"silence_prompt" toml:"silence_prompt"`
	// SilencePromptLines is the C5 list shape for the dead-air nudge
	// lane (plan 20261113-filler-clips leaf 05, contract C5 FROZEN): a
	// non-empty list takes precedence over the SilencePrompt scalar
	// (ladder: row list > row scalar > global list > global scalar >
	// default). Empty/nil (the shipped default) keeps the scalar binding,
	// so zero-config behavior is byte-identical to pre-leaf. Round-robin
	// over the pool rides voice.PickLine (talk-loop wiring is leaf 04).
	SilencePromptLines []string `json:"silence_prompt_lines" toml:"silence_prompt_lines"`
	// FragmentClarifyLines is the C5 list shape for the fragment-clarify
	// lane: a non-empty list takes precedence over the FragmentClarify
	// scalar (same ladder; the employee_leg row never carried a
	// fragment-clarify scalar). Empty/nil default keeps the scalar
	// binding (byte-identical).
	FragmentClarifyLines []string `json:"fragment_clarify_lines" toml:"fragment_clarify_lines"`
	// Farewell is the C5 farewell pool (R5): the lines the talk loop may
	// speak on call teardown / detected caller bye (leaf 04 wires the
	// speech; this leaf owns only the pool). Ships a non-empty default
	// (DefaultVoiceFarewellLines, the frozen C5 list); an empty list
	// inherits the default. Per-employee override: employee_leg[].farewell
	// (row list > global list > default).
	Farewell []string `json:"farewell" toml:"farewell"`
	// SilenceHangupAfterSeconds is the hangup window H after the nudge:
	// dead air => nudge at silence_prompt_seconds (S), hangup at S+H.
	// Default 45 with S default 45 => nudge@45, hangup@90, exactly the
	// legacy double-window endpoints. 0/negative reuses S (legacy shape).
	SilenceHangupAfterSeconds int `json:"silence_hangup_after_seconds" toml:"silence_hangup_after_seconds"`
	TurnTimeoutSeconds        int `json:"turn_timeout_seconds"   toml:"turn_timeout_seconds"`
	MaxConcurrentCalls        int `json:"max_concurrent_calls"   toml:"max_concurrent_calls"`
	// DailyDialCap bounds OUTBOUND DIALS PER LOCAL CALENDAR DAY (the
	// operator's local day, like the dial counter's day key). Unit: DIALS
	// PER LOCAL DAY — NOT per hour, NOT per employee. 0 = unlimited
	// (backward compatible, the default). A positive value is enforced
	// BEFORE the Telnyx POST, the audit row and the effect reservation;
	// the counter is durable across a daemon restart. Issue #165 follow-up.
	DailyDialCap        int    `json:"daily_dial_cap"          toml:"daily_dial_cap"`
	ReorderWindowFrames int    `json:"reorder_window_frames"  toml:"reorder_window_frames"`
	ReorderGapMs        int    `json:"reorder_gap_ms"         toml:"reorder_gap_ms"`
	TelnyxPublicKey     string `json:"telnyx_public_key"      toml:"telnyx_public_key"`
	// FutureSkewSeconds (json future_skew_seconds) overrides the Telnyx
	// webhook FUTURE-skew window for the voice call-control and
	// media-socket verify paths (issue #159). The shipped default is 60s
	// (telnyx.DefaultSignatureFutureSkewWindow); 0/negative inherits it.
	// A daemon whose clock runs >window ahead of Telnyx's otherwise
	// hard-401s every voice webhook (calls connect, state events stop
	// silently). Raise it ONLY to cover measured NTP drift; the window
	// bounds replay-harvesting, so the past window stays pinned at 300s.
	// Future-skew rejections log at WARN with the measured drift.
	// Per-path override for the SMS webhook: voice.messaging.
	// future_skew_seconds (row wins for the messaging route only).
	FutureSkewSeconds int    `json:"future_skew_seconds" toml:"future_skew_seconds"`
	ChildBinaryPath   string `json:"child_binary_path"      toml:"child_binary_path"`
	LoopbackPlainAddr string `json:"loopback_plain_addr"    toml:"loopback_plain_addr"`
	DefaultEmployee   string `json:"default_employee"       toml:"default_employee"`
	DefaultLeg        string `json:"default_leg"            toml:"default_leg"`
	TTSModel          string `json:"tts_model"             toml:"tts_model"`
	TTSVoice          string `json:"tts_voice"             toml:"tts_voice"`
	// TTSRefAudio (json tts_ref_audio) is the path to the CLONE
	// REFERENCE WAV the qwen3 custom voice is keyed on (plan
	// 20261113-filler-clips leaf 02). The OpenAI-compatible shim never
	// receives the reference in a request, so this knob feeds ONLY the
	// clip-key identity: the daemon hashes the file's content (sha256)
	// into the keys line's tts_ref_hash and into every Contract C1 clip
	// key — two deployments sharing model+voice name but different
	// reference audio get different clip keys. Empty (default) = a
	// preset/non-clone voice: the hash-of-zero-bytes inner case. A
	// missing/unreadable file degrades to the same posture with a
	// one-shot WARN, never a failed call.
	TTSRefAudio string `json:"tts_ref_audio" toml:"tts_ref_audio"`
	// Voices (json voices) is the CLONE-SOURCE registry added by plan
	// 20261215-voice-clone-ensure (C1): a map from a clone voice id (the
	// exact string an employee_leg's tts_voice resolves to) to the wav +
	// transcript the voice sidecar ENSURES the clone from at agent
	// launch. An id absent from this map is a preset/already-registered
	// voice and the ensure hook skips it entirely (byte-identical
	// legacy). WAV entries may be absolute, ~-prefixed, or relative —
	// relative paths resolve under <MEEPT_HOME>/voices/, so the shipped
	// convention is voice.voices["caimlas"].wav = "caimlas.wav" with the
	// audio living at ~/.meept/voices/caimlas.wav. Resolution and the
	// exists-check happen at CALL time via CloneSource (never at config
	// load — a missing file degrades to not-a-clone at launch, per C1's
	// best-effort failure posture). nil/absent = no clone voices
	// configured; zero behavior change.
	Voices     map[string]VoiceCloneSource `json:"voices" toml:"voices"`
	STTModel   string                      `json:"stt_model"             toml:"stt_model"`
	TTSBaseURL string                      `json:"tts_base_url"          toml:"tts_base_url"`
	STTBaseURL string                      `json:"stt_base_url"          toml:"stt_base_url"`

	// RumbleRuntime carries the legacy Rumble server's coexistence knobs
	// and the source of the derived default stt_base_url (vendor "rumble"
	// only). The daemon never spawns from this block; an explicit
	// stt_base_url always wins. Zero values keep the frozen defaults.
	RumbleRuntime VoiceRumbleRuntimeConfig `json:"rumble_runtime" toml:"rumble_runtime"`

	// ReaperIntervalS (leaf 02, C3): the dead-air reaper's sweep cadence.
	// 0 => default 30s (frozen from the uptractor source); NEGATIVE
	// disables the reaper entirely (opt-out without removing the key).
	ReaperIntervalS int `json:"reaper_interval_s"      toml:"reaper_interval_s"`
	// ReaperDeadAirS: release a call only after this much caller silence.
	// 0 => default 60s; never reaped on age alone (owner-ratified
	// DEAD-AIR semantics, master C3).
	ReaperDeadAirS int `json:"reaper_dead_air_s"      toml:"reaper_dead_air_s"`
	// ReaperMaxCallMinutes: the absolute cap from call start. 0 => default
	// 30m (the talk-loop's max_call_minutes is a separate, older knob);
	// negative values disable the reaper (same posture as interval).
	ReaperMaxCallMinutes int `json:"reaper_max_call_minutes" toml:"reaper_max_call_minutes"`
	// FreshSessionPerCall (opt-in, default false): each voice call opens a
	// brand-new session instead of reusing the (employee, target) shared
	// conversation, so turn history never snowballs across calls. The day
	// brief stays the only cross-call context channel. Per-employee
	// override: employee_leg rows carry fresh_session (tri-state).
	FreshSessionPerCall bool `json:"fresh_session_per_call" toml:"fresh_session_per_call"`
	// RecordCalls (leaf 06, opt-in, default false): start a dual-channel
	// mp3 recording at call.answered. HARD-GATED by RecordConsentPin:
	// enabling without a non-empty pin is a startup REFUSAL (Error log,
	// recording forced off — fail-closed in the daemon wiring), never a
	// silent record-without-consent (all-party-consent states).
	RecordCalls bool `json:"record_calls" toml:"record_calls"`
	// RecordConsentPin is REQUIRED non-empty when RecordCalls is true:
	// the call must announce that it is being recorded (and driven by AI)
	// before any record_start. Empty + RecordCalls=true => recording
	// disabled with an Error log at wiring time.
	RecordConsentPin string              `json:"record_consent_pin" toml:"record_consent_pin"`
	Local            LocalConfig         `json:"local"                  toml:"local"`
	EmployeeLeg      []EmployeeLegConfig `json:"employee_leg"   toml:"employee_leg"`
	Messaging        MessagingConfig     `json:"messaging"              toml:"messaging"`
	// ---- voice TTS/STT optimization knobs (20261118, contract C2) ----
	// All seven are ADDITIVE and OPT-IN: zero/empty (their DefaultConfig
	// values) reproduces the pre-change wire and behavior byte-identically.
	// They are carried over the C1 keys line as omitempty selectors so every
	// later branch consumes one seam.
	SmartTurnMode int `json:"smart_turn_mode" toml:"smart_turn_mode"` // 0 = current behavior; 1 = kill switch; 2 = consume end-of-turn verdict
	// WhisperServerAddr, when non-empty, selects a persistent whisper.cpp
	// server instead of the per-utterance exec path. Empty = legacy exec.
	WhisperServerAddr string `json:"whisper_server_addr" toml:"whisper_server_addr"`
	// DeepgramEndpointMs > 0 enables the authoritative speech_final
	// endpoint fast path; 0 keeps the legacy fixed-timer endpointing.
	DeepgramEndpointMs int `json:"deepgram_endpoint_ms" toml:"deepgram_endpoint_ms"`
	// RecognitionVocabulary primes critical entities on the STT request
	// (Deepgram keyterm params / Whisper -p prompt). Empty = byte-identical.
	RecognitionVocabulary []string `json:"recognition_vocabulary" toml:"recognition_vocabulary"`
	// Qwen3ChunkSize overrides the qwen3 pcm-stream chunk_size; 0 => 4.
	Qwen3ChunkSize int `json:"qwen3_chunk_size" toml:"qwen3_chunk_size"`
	// ClipPrewarmDelayMs defers a queued clip render by this many ms
	// after the played edge; 0 = render immediately (legacy).
	ClipPrewarmDelayMs int `json:"clip_prewarm_delay_ms" toml:"clip_prewarm_delay_ms"`
	// ContextWarmWindowMs overrides the partial-context-warm debounce
	// window; 0 = resolve from turn_confirm_ms (legacy).
	ContextWarmWindowMs int `json:"context_warm_window_ms" toml:"context_warm_window_ms"`

	// ---- omni director lane (plan 20261128-voice-omni-leg, C-O2 + A2 +
	// A3 + A6; all ADDITIVE: empty/zero = cascade = today's behavior
	// byte-identically, the additive-knob convention) ----
	// OmniProvider is the hosted realtime vendor for omni-leg calls
	// ("" = cascade; "gemini" | "qwen"). Resolution mirrors the
	// tts_voice chain (employee_leg row > global; voice.ResolveOmni).
	OmniProvider string `json:"omni_provider" toml:"omni_provider"`
	// OmniModel is the hosted model id the omni session dials (vendor
	// ids are FROZEN-BY-RESEARCH per vendor; the config carries it
	// verbatim).
	OmniModel string `json:"omni_model" toml:"omni_model"`
	// OmniInjectMode is the default C-O1 inject mode for DIRECTOR
	// replies ("paraphrase" | "verbatim"; default paraphrase when
	// omni_provider is set). Per-employee override:
	// employee_leg[].omni_inject_mode; per-turn override: the loop's
	// named-parameter seam (voice.ResolveOmniMode).
	OmniInjectMode string `json:"omni_inject_mode" toml:"omni_inject_mode"`
	// OmniVoice is the preset or clone voice id for the hosted session
	// (clone per the Q-O1 gate).
	OmniVoice string `json:"omni_voice" toml:"omni_voice"`
	// OmniSystemInstruction is the hosted session's system instruction
	// (C-O2 wire field omni_system_instruction; "" = the adapter's
	// vendor default). Resolution mirrors the omni_voice chain
	// (employee_leg row > global; voice.ResolveOmni). Free-form text —
	// config material, never secret material; it rides the C1 keys
	// line ONLY on admitted legs, like the rest of the omni selectors.
	OmniSystemInstruction string `json:"omni_system_instruction" toml:"omni_system_instruction"`
	// OmniRouter is the C-O7 router policy (A3): "native" (hosted model
	// keeps the floor; no loop run) | "director" (every turn runs the
	// employee loop — pre-amendment behavior) | "auto" (classifier
	// first, fail-open to native). Default "auto".
	OmniRouter string `json:"omni_router" toml:"omni_router"`
	// OmniRouterTimeoutMs is the C-O7 classifier budget in ms (default
	// 400; non-positive clamps to the default at the load boundary).
	OmniRouterTimeoutMs int `json:"omni_router_timeout_ms" toml:"omni_router_timeout_ms"`

	// ---- C-O10 audio retention (plan 20261128-voice-omni-leg A6) ----
	// Hosted holds the hosted-leg raw-audio retention switch
	// (voice.hosted.record_audio, DEFAULT false): phone/signal/omni
	// media audio retention, the inverse posture of the local CLI
	// recording below. One-field sub-block today; additive growth
	// (inspection retention, format knobs) lands here.
	Hosted VoiceHostedConfig `json:"hosted" toml:"hosted"`
	// Haru is the local speech.cpp leg block (plan 20261129-haru-voice-leg
	// CH1; additive, zero-value = leg absent). Defaults apply ONLY when
	// Haru.Enabled at the load boundary (NormalizeVoiceAcousticDefaults);
	// a disabled/absent block stays zero-value so old configs are
	// byte-identical. Per-employee opt-out/in: employee_leg rows carry
	// haru (tri-state).
	Haru VoiceHaruConfig `json:"haru" toml:"haru"`
	// Opening is the call-opening prewarm block (plan
	// 20261130-voice-opening-prewarm CP2; ADDITIVE, zero-value = no
	// opening lane at all, so the talk loop keeps its legacy path
	// byte-identically). The frozen defaults (variants 3, class
	// "ephemeral") materialize ONLY when Opening.Enabled at the load
	// boundary (NormalizeVoiceAcousticDefaults, the haru pattern); an
	// absent/disabled block stays zero-value. Per-employee overrides:
	// employee_leg[].opening_lines (list) and .opening (tri-state).
	Opening VoiceOpeningConfig `json:"opening" toml:"opening"`
	// Inbound is the inbound-call answer choreography block (CP2;
	// ADDITIVE, zero-value = answer immediately, no personalized
	// greeting — today's behavior byte-identically). No defaults are
	// materialized: every field is a real opt-in value where 0/false is
	// the documented default.
	Inbound VoiceInboundConfig `json:"inbound" toml:"inbound"`
	// ClipStore bounds the rendered-clip store (CP2; ADDITIVE,
	// zero-value = caller resolves clipstore.SweepPolicy defaults).
	// NO enabled flag by design (addendum A2): zero passes through and
	// negatives clamp to 0 here; the 500 / 60-minute sentinels belong
	// to CP1's SweepPolicy at the call site.
	ClipStore VoiceClipStoreConfig `json:"clip_store" toml:"clip_store"`
}

// VoiceHostedConfig holds the hosted voice leg sub-block
// (voice.hosted, plan 20261128-voice-omni-leg C-O10/A6). All defaults
// preserve today's behavior: hosted raw-audio retention is OFF.
type VoiceHostedConfig struct {
	// RecordAudio retains the hosted leg's raw call audio as .raw
	// files (the omni-leg recorder tee child-side). Default FALSE
	// (opt-in retention): text transcripts (C-O9) stay unconditional
	// (opt-in retention): text transcripts (C-O9) stay unconditional
	// and are the retention story by default; this gates AUDIO FILES
	// ONLY, never transcript rows. The resolved per-employee value
	// rides the keys line as omni_record_audio.
	RecordAudio bool `json:"record_audio" toml:"record_audio"`
}

// VoiceHaruConfig is the [voice] haru block (plan 20261129-haru-voice-leg,
// master.md CH1): the local speech.cpp Haru leg's spawn + session knobs.
// ADDITIVE, zero-value = leg absent (old configs byte-identical): the
// defaults below materialize ONLY when Enabled, at the load boundary
// (NormalizeVoiceAcousticDefaults, the schema.go:6462 normalize-pass
// pattern). Owner: 01-config-schema.md; consumers: 04-child-leg.md,
// 05-daemon-wiring.md, 06-tui-docs.md.
type VoiceHaruConfig struct {
	// Enabled switches the haru leg on. Default FALSE (opt-in, the
	// additive-knob convention); the frozen defaults (base_port 8100,
	// max_instances 1, temperature 0.6, max_seconds 600,
	// max_duck_frames 130, inject_mode "speaker_mix", card.language
	// "en") apply ONLY in the normalization pass when this flag is
	// true — a disabled or absent block stays zero-value so the daemon
	// wiring never sees a phantom port.
	Enabled bool `json:"enabled"       toml:"enabled"`
	// BinaryPath is the speech.cpp binary; default "speech" (resolved
	// on PATH at spawn; leaf 03 owns the spawn path).
	BinaryPath string `json:"binary_path"   toml:"binary_path"` // speech.cpp binary; default "speech"
	// ModelPath is the GGUF model path; REQUIRED when Enabled (leaf 03
	// refuses the spawn without it).
	ModelPath string `json:"model_path"    toml:"model_path"` // GGUF path; REQUIRED when Enabled
	// VoiceRef is the clone reference wav (24k mono s16) the speech.cpp
	// session dials with (--add-voice me=<wav>; CH3 SessionConfig).
	VoiceRef string `json:"voice_ref"     toml:"voice_ref"` // clone reference wav (24k mono s16)
	// BasePort is the first instance port; default 8100 — chosen to
	// AVOID 8091 (RumbleLoopbackAddr), the legacy Rumble loopback the
	// daemon may already hold.
	BasePort int `json:"base_port"     toml:"base_port"` // first instance port; default 8100 (AVOIDS 8091 = RumbleLoopbackAddr)
	// MaxInstances caps the engine pool; default 1. RAM math (spike 00):
	// ~10.2 GB RSS EACH — raising this is a host-capacity decision.
	MaxInstances int `json:"max_instances" toml:"max_instances"` // default 1; RAM math: ~10.2 GB RSS each (spike 00)
	// Temperature is the serve-level flag; spike value 0.6 (the cold
	// default renders 100% silence — never leave it unset at spawn).
	Temperature float64 `json:"temperature"   toml:"temperature"` // serve-level flag; spike: 0.6 (cold default = 100% silence)
	// MaxSeconds is the per-instance session cap; default 600 (KV cache
	// growth on long calls; leaf 03 recycles the instance at the cap).
	MaxSeconds int `json:"max_seconds"   toml:"max_seconds"` // per-instance session cap; default 600 (KV growth)
	// MaxDuckFrames is the hard cap on consecutive ducked (zero-fed)
	// frames; default 130 (spike: >=130 causes repetition loops — the
	// cap is a correctness bound, not a tuning knob).
	MaxDuckFrames int `json:"max_duck_frames" toml:"max_duck_frames"` // default 130 (spike: >=130 causes repetition loops)
	// InjectMode selects how say-audio enters the output lane:
	// "speaker_mix" (default, PROVEN in spike 00) | "user_stream"
	// (react-not-relay; kept for research, NOT the shipped posture).
	InjectMode string `json:"inject_mode"   toml:"inject_mode"` // "speaker_mix" (default, PROVEN) | "user_stream" (react-not-relay, kept for research)
	// Card is the persona card the session starts with (CH3
	// SessionConfig.Card compact JSON).
	Card HaruCardConfig `json:"card"          toml:"card"`
}

// HaruCardConfig is the voice.haru.card block (CH1): the persona card
// fields compacted into the session start JSON. Language is REQUIRED by
// speech.cpp cards (default "en" at normalization when Enabled).
type HaruCardConfig struct {
	Name        string `json:"name"          toml:"name"`
	Persona     string `json:"persona"       toml:"persona"`
	Language    string `json:"language"      toml:"language"`    // REQUIRED by speech.cpp cards; default "en"
	Backchannel string `json:"backchannel"   toml:"backchannel"` // low|mid|high
	// EopBias is the end-of-pass bias; spike OQ3: +0.5 best.
	EopBias float64 `json:"eop_bias"      toml:"eop_bias"` // spike OQ3: +0.5 best
}

// VoiceOpeningConfig is the voice.opening block (plan
// 20261130-voice-opening-prewarm CP2): the call-opening prewarm surface —
// the pool the opening lane speaks from, the optional LLM compose knobs,
// and the store class its rendered clips land on. Owner: 02-config-and-lanes.md;
// consumers: 03 (opening pool), 05 (compose), 06 (render lane), 07
// (dispatch), 08 (answer hold). ADDITIVE: a zero block resolves to no
// pools (voice.VoiceOpeningLanes), so a config without this block is
// byte-identical to pre-tree.
type VoiceOpeningConfig struct {
	// Enabled switches the opening lane on. Default FALSE (opt-in, the
	// additive-knob convention); the frozen defaults below (variants 3,
	// class "ephemeral") materialize ONLY in the normalization pass
	// when this flag is true — a disabled or absent block stays
	// zero-value.
	Enabled bool `json:"enabled" toml:"enabled"`
	// Lines is the hand-authored, class-agnostic opening pool (CP2/R3):
	// it fills the "" fallback key, so a row's opening_lines (leaf
	// ladder rung 1) and a class branch both win over it. Empty
	// (default) = no global fallback pool.
	Lines []string `json:"lines" toml:"lines"`
	// Branches keys a pool per answer class (yes|no|who_is_this|
	// voicemail in the shipped classifier vocabulary; any other key is
	// simply never selected). A missing class resolves no pool and the
	// consumer falls back to the "" pool. Empty (default) = no class
	// pools.
	Branches map[string][]string `json:"branches" toml:"branches"`
	// Generate turns on LLM compose when Lines and Branches are BOTH
	// empty (R3: most openings are generated in practice). Default
	// FALSE: hand-authored lines never trigger a compose.
	Generate bool `json:"generate" toml:"generate"`
	// Variants is how many compose variants to keep per class. Default
	// 3, clamped 1..5 at the load boundary (a negative value clamps to
	// 1, 0 takes the default).
	Variants int `json:"variants" toml:"variants"`
	// BudgetMs is the compose+render budget for the opening lane. 0
	// (default) = fire the work and never make the caller wait for it
	// — the answer hold is governed by voice.inbound.answer_hold_ms.
	BudgetMs int `json:"budget_ms" toml:"budget_ms"`
	// Class is the clip-store lifecycle class for rendered opening
	// clips: "ephemeral" (default — one-call openings, TTL-bounded) |
	// "keyed" (personalized repeats, LRU-bounded) | "persistent" (never
	// swept). Any other value falls back to "ephemeral" with one WARN
	// at the load boundary (CP2 + addendum ruling).
	Class string `json:"class" toml:"class"`
	// Persona is the optional compose persona override (addendum A8);
	// "" (default) = none, the compose prompt keeps its own persona.
	Persona string `json:"persona" toml:"persona"`
	// Goal is the optional compose call objective (addendum A8); ""
	// (default) = none, the compose prompt keeps its own objective.
	Goal string `json:"goal" toml:"goal"`
}

// VoiceInboundConfig is the voice.inbound block (CP2): how an INBOUND
// call is answered before the first turn — the ring-to-pickup hold and
// the personalized known-caller greeting. ADDITIVE and opt-in: every
// zero value is a documented default (answer immediately, no
// personalization), so an absent block is today's behavior
// byte-identically and the normalization pass never injects a value.
type VoiceInboundConfig struct {
	// AnswerHoldMs bounds how long the answer may be held while the
	// opening clip becomes ready (R5: use the ring time). Default 0 =
	// answer immediately (legacy). The hold is bounded and fail-open —
	// leaf 08 owns the timing.
	AnswerHoldMs int `json:"answer_hold_ms" toml:"answer_hold_ms"`
	// Personalized enables the tier-2 "hey {name}" greeting for KNOWN
	// callers (R6). Default FALSE (opt-in per deployment, Q1).
	Personalized bool `json:"personalized_greeting" toml:"personalized_greeting"`
	// KnownLines is the template pool the personalized greeting picks
	// from; "{name}" is the caller-name slot. Empty (default) = no
	// personalized lines, the generic opening applies.
	KnownLines []string `json:"known_caller_lines" toml:"known_caller_lines"`
}

// VoiceClipStoreConfig is the voice.clip_store block (CP2): bounds on
// the rendered-clip store. NO enabled flag by design (addendum A2) —
// the zero value is meaningful and resolved by the CALLER into
// clipstore.SweepPolicy (CP1 sentinels 0 -> 500 / 0 -> 1h), so this
// block never materializes defaults; negatives clamp to the 0 sentinel
// at the load boundary.
type VoiceClipStoreConfig struct {
	// MaxKeyed caps how many "keyed" clips the LRU keeps. 0 (default)
	// = clipstore.SweepPolicy's 500. Negative clamps to 0.
	MaxKeyed int `json:"max_keyed" toml:"max_keyed"`
	// EphemeralTTLMin is the "ephemeral" class TTL in minutes. 0
	// (default) = clipstore.SweepPolicy's 1h (60 min). Negative clamps
	// to 0.
	EphemeralTTLMin int `json:"ephemeral_ttl_min" toml:"ephemeral_ttl_min"`
}

// Opening-lane frozen defaults and clamp bounds (CP2; applied at the load
// boundary ONLY when voice.opening.enabled). Exported so later leaves
// (compose, render lane) can fall back to the same numbers for
// hand-built configs.
const (
	// DefaultVoiceOpeningVariants is the compose-variant count.
	DefaultVoiceOpeningVariants = 3
	// MinVoiceOpeningVariants clamps a negative variants value.
	MinVoiceOpeningVariants = 1
	// MaxVoiceOpeningVariants bounds the compose fan-out.
	MaxVoiceOpeningVariants = 5
	// VoiceOpeningClassEphemeral is the default store class for
	// rendered openings: one-call clips, TTL-bounded (mirrors CP1's
	// clipstore.ClassEphemeral; config cannot import clipstore).
	VoiceOpeningClassEphemeral = "ephemeral"
	// VoiceOpeningClassKeyed is the personalized-repeat class
	// (LRU-bounded; mirrors clipstore.ClassKeyed).
	VoiceOpeningClassKeyed = "keyed"
	// VoiceOpeningClassPersistent is the never-swept class (agent
	// identity / pickup lines; mirrors clipstore.ClassPersistent).
	VoiceOpeningClassPersistent = "persistent"
)

// warnVoiceOpeningClassOnce reports an unknown voice.opening.class exactly
// once per process: normalization runs on every Load, and repeating the
// same WARN per load would drown the log.
var warnVoiceOpeningClassOnce sync.Once

// Haru defaults (CH1, frozen by spike 00): applied at the load boundary
// ONLY when voice.haru.enabled is true (NormalizeVoiceAcousticDefaults).
// Exported so leaf 03's engine pool and leaf 05's wiring can fall back to
// the same frozen numbers for hand-built configs.
const (
	// DefaultHaruBasePort avoids 8091 = RumbleLoopbackAddr.
	DefaultHaruBasePort = 8100
	// DefaultHaruMaxInstances: ~10.2 GB RSS each (spike 00).
	DefaultHaruMaxInstances = 1
	// DefaultHaruTemperature: the cold default = 100% silence (spike).
	DefaultHaruTemperature = 0.6
	// DefaultHaruMaxSeconds: per-instance KV-growth cap.
	DefaultHaruMaxSeconds = 600
	// DefaultHaruMaxDuckFrames: >=130 causes repetition loops (spike).
	DefaultHaruMaxDuckFrames = 130
	// HaruInjectModeSpeakerMix is the PROVEN inject mode (spike 00).
	HaruInjectModeSpeakerMix = "speaker_mix"
	// DefaultHaruCardLanguage: REQUIRED by speech.cpp cards.
	DefaultHaruCardLanguage = "en"
)

// MarshalJSON renders the card with EMPTY values OMITTED so a zero-value
// haru block marshals with NO card content (zero-value = leg absent, CH1):
// the defaults write-out never materializes "persona"/"backchannel"/
// "eop_bias" keys for a non-user (the TestVoiceHaruZeroValueJSONShape
// shape guard). A partially set card emits only its set fields — 0 is the
// neutral EopBias and "" the neutral string, so nothing real is lost.
func (c HaruCardConfig) MarshalJSON() ([]byte, error) {
	m := make(map[string]any, 5)
	if c.Name != "" {
		m["name"] = c.Name
	}
	if c.Persona != "" {
		m["persona"] = c.Persona
	}
	if c.Language != "" {
		m["language"] = c.Language
	}
	if c.Backchannel != "" {
		m["backchannel"] = c.Backchannel
	}
	if c.EopBias != 0 {
		m["eop_bias"] = c.EopBias
	}
	return json.Marshal(m)
}

// DefaultUnapprovedCallerAllowedTools is the [voice]
// unapproved_caller_allowed_tools default (plan 20261110-caller-authz,
// decision O3): the message-leaving lane plus the ledger append — the
// only actions an unapproved inbound caller may take. The tool names are
// the REAL builtin registry names (internal/tools/builtin/agent_message.go
// Name() == "send_agent_message", the daemon's message-taking lane wired
// via builtin.NewSendAgentMessageTool; internal/tools/builtin/ledger.go
// Name() == "ledger_append"). Returns a fresh slice on every call so
// consumers may mutate the loaded config freely (DefaultAlwaysFullTools
// precedent).
func DefaultUnapprovedCallerAllowedTools() []string {
	return []string{"ledger_append", "send_agent_message"}
}

// NormalizeUnapprovedCallerAllowedTools restores the default list when the
// loaded [voice] block carries an EMPTY unapproved_caller_allowed_tools
// (master: "normalize at load (empty -> default)"). A nil or explicit
// `[]` must NOT ship zero message rights to unknown callers. Non-empty
// user lists pass through untouched, in user order — no reordering, no
// default injection (review checklist). Idempotent on valid values.
func NormalizeUnapprovedCallerAllowedTools(v *VoiceConfig) {
	if len(v.UnapprovedCallerAllowedTools) == 0 {
		v.UnapprovedCallerAllowedTools = DefaultUnapprovedCallerAllowedTools()
	}
}

// DefaultVoiceGreeting is the [voice] greeting default (issue #215).
// It is deliberately free of yes/no/identity vocabulary: the child's
// echo window records every say frame's text, so an affirmative-shaped
// greeting ("Hello, I'm here. What can I do for you?") made the guard
// fuzzy-match and drop the caller's "Yeah, I'm here." — the exact input
// the opening branch (plan 20261130-voice-opening-prewarm) waits for.
// Pinned by TestDefaultVoiceGreetingCollisionFree; keep the reword rule
// if this line ever changes.
const DefaultVoiceGreeting = "Hello, this line is live. How can I help?"

// DefaultVoiceExemptPhrases is the [voice] exempt_phrases default set
// (voice-peragent leaf 01): the short-final gate never drops a stripped
// final whose whole residue matches one of these — the one-word/two-word
// voice commands and acknowledgements an operator actually says
// ("Stop." must survive an N=3 gate). Returns a fresh slice on every
// call so consumers may mutate the loaded config freely
// (DefaultUnapprovedCallerAllowedTools precedent).
func DefaultVoiceExemptPhrases() []string {
	return []string{"stop", "cancel", "yes", "no", "thanks", "thank you",
		"okay", "ok", "mm-hm", "mmhm", "uh-huh", "go ahead"}
}

// DefaultVoiceFarewellLines is the [voice] farewell pool default (C5,
// plan 20261113-filler-clips leaf 05, FROZEN): ["Goodbye!","Bye!","Talk
// soon."]. Returns a fresh slice per call so consumers may mutate the
// loaded config freely (DefaultVoiceExemptPhrases precedent).
func DefaultVoiceFarewellLines() []string {
	return []string{"Goodbye!", "Bye!", "Talk soon."}
}

// NormalizeVoiceAcousticDefaults clamps invalid [voice] acoustic-gate
// values at the load boundary so every consumer sees final values
// (voice-peragent leaf 01): negative min_turn_words / min_rms /
// fragment_decay_s / reply_exempt_s clamp to 0 (their disabled values),
// globally and on every employee_leg row pointer. Zero values are
// legitimate defaults — nothing here INJECTS defaults (opt-in rule).
// exempt_phrases keeps its DefaultConfig value when the file omits the
// key (load starts from DefaultConfig); an explicitly null list lands
// nil and the daemon-side resolution falls back to
// DefaultVoiceExemptPhrases(). Idempotent on valid values.
func NormalizeVoiceAcousticDefaults(v *VoiceConfig) {
	if v.MinTurnWords < 0 {
		v.MinTurnWords = 0
	}
	if v.CallerHotHoldMs < 0 {
		v.CallerHotHoldMs = 0
	}
	if v.MinRMS < 0 {
		v.MinRMS = 0
	}
	if v.FragmentDecayS < 0 {
		v.FragmentDecayS = 0
	}
	if v.ReplyExemptS < 0 {
		v.ReplyExemptS = 0
	}
	for i := range v.EmployeeLeg {
		e := &v.EmployeeLeg[i]
		if e.TurnConfirmMs != nil && *e.TurnConfirmMs < 0 {
			zero := 0
			e.TurnConfirmMs = &zero
		}
		if e.CallerHotHoldMs != nil && *e.CallerHotHoldMs < 0 {
			zero := 0
			e.CallerHotHoldMs = &zero
		}
		if e.MinTurnWords != nil && *e.MinTurnWords < 0 {
			zero := 0
			e.MinTurnWords = &zero
		}
		if e.FillerGraceMs != nil && *e.FillerGraceMs < 0 {
			zero := 0
			e.FillerGraceMs = &zero
		}
		if e.BargeInRms != nil && *e.BargeInRms < 0 {
			zero := 0
			e.BargeInRms = &zero
		}
		if e.MinRMS != nil && *e.MinRMS < 0 {
			zero := 0
			e.MinRMS = &zero
		}
		if e.FragmentDecayS != nil && *e.FragmentDecayS < 0 {
			zero := 0
			e.FragmentDecayS = &zero
		}
		if e.ReplyExemptS != nil && *e.ReplyExemptS < 0 {
			zero := 0
			e.ReplyExemptS = &zero
		}
		if e.SilencePromptSeconds != nil && *e.SilencePromptSeconds < 0 {
			zero := 0
			e.SilencePromptSeconds = &zero
		}
		if e.SilenceHangupAfterSeconds != nil && *e.SilenceHangupAfterSeconds < 0 {
			zero := 0
			e.SilenceHangupAfterSeconds = &zero
		}
	}
	// Haru frozen defaults (plan 20261129-haru-voice-leg CH1): applied
	// ONLY when voice.haru.enabled is true — a disabled or absent block
	// stays zero-value (the leg is absent; old configs byte-identical,
	// no phantom port for the daemon wiring). This pass is the plan's
	// cited schema.go:6462 normalize pattern: it rides the existing
	// load-boundary sweep on every Load path.
	if v.Haru.Enabled {
		if v.Haru.BasePort <= 0 {
			v.Haru.BasePort = DefaultHaruBasePort
		}
		if v.Haru.MaxInstances <= 0 {
			v.Haru.MaxInstances = DefaultHaruMaxInstances
		}
		if v.Haru.Temperature <= 0 {
			v.Haru.Temperature = DefaultHaruTemperature
		}
		if v.Haru.MaxSeconds <= 0 {
			v.Haru.MaxSeconds = DefaultHaruMaxSeconds
		}
		if v.Haru.MaxDuckFrames <= 0 {
			v.Haru.MaxDuckFrames = DefaultHaruMaxDuckFrames
		}
		if v.Haru.InjectMode == "" {
			v.Haru.InjectMode = HaruInjectModeSpeakerMix
		}
		if v.Haru.Card.Language == "" {
			v.Haru.Card.Language = DefaultHaruCardLanguage
		}
	}
	// Opening-lane defaults (plan 20261130-voice-opening-prewarm CP2,
	// addendum ruling): applied ONLY when voice.opening.enabled is true
	// — a disabled or absent block stays zero-value so old configs are
	// byte-identical and no phantom pool reaches the lanes resolver.
	// variants 0 -> 3, negative -> 1, above 5 -> 5; class "" ->
	// "ephemeral", an unrecognised value -> "ephemeral" with one WARN;
	// budget_ms and generate are real opt-in values (0/false default)
	// and are never injected.
	if v.Opening.Enabled {
		if v.Opening.Variants == 0 {
			v.Opening.Variants = DefaultVoiceOpeningVariants
		}
		if v.Opening.Variants < MinVoiceOpeningVariants {
			v.Opening.Variants = MinVoiceOpeningVariants
		}
		if v.Opening.Variants > MaxVoiceOpeningVariants {
			v.Opening.Variants = MaxVoiceOpeningVariants
		}
		switch v.Opening.Class {
		case "":
			v.Opening.Class = VoiceOpeningClassEphemeral
		case VoiceOpeningClassEphemeral, VoiceOpeningClassKeyed, VoiceOpeningClassPersistent:
		default:
			warnVoiceOpeningClassOnce.Do(func() {
				slog.Warn("voice.opening.class: unknown value; falling back to ephemeral",
					"class", v.Opening.Class, "effective", VoiceOpeningClassEphemeral)
			})
			v.Opening.Class = VoiceOpeningClassEphemeral
		}
	}
	// Clip-store bounds (CP2 + addendum A2): NO enabled flag, so nothing
	// here materializes a default — zero passes through and the caller
	// resolves clipstore.SweepPolicy's sentinels (0 -> 500 / 0 -> 1h).
	// A negative bound is never a legal policy; it clamps to the 0
	// sentinel so an explicit -1 cannot mean "unbounded" by accident.
	if v.ClipStore.MaxKeyed < 0 {
		v.ClipStore.MaxKeyed = 0
	}
	if v.ClipStore.EphemeralTTLMin < 0 {
		v.ClipStore.EphemeralTTLMin = 0
	}
}

// DefaultOmniRouterTimeoutMs is the C-O7 classifier budget default
// (plan 20261128-voice-omni-leg A3: 400 ms; non-positive values clamp
// to it at the load boundary).
const DefaultOmniRouterTimeoutMs = 400

// C-O10 audio-retention override vocabulary (plan
// 20261128-voice-omni-leg A6): the AGENT.md frontmatter
// voice_audio_retention / employee_leg row values. "" = inherit the
// voice.hosted.record_audio default.
const (
	// VoiceRetentionOn retains this employee's hosted call audio.
	VoiceRetentionOn = "on"
	// VoiceRetentionOff suppresses it (the row escape hatch from a
	// global opt-in).
	VoiceRetentionOff = "off"
)

// NormalizeVoiceOmniDefaults clamps invalid [voice] omni values at the
// load boundary (plan 20261128-voice-omni-leg, C-O2/A3 posture — the
// NormalizeVoiceAcousticDefaults clamp style): a non-positive
// omni_router_timeout_ms falls back to DefaultOmniRouterTimeoutMs
// (zero/absent = default, the additive-knob convention), globally and
// on every employee_leg row pointer. Enum validation (unknown
// omni_router / omni_inject_mode) is a load ERROR, not a clamp — see
// ValidateVoiceOmni.
func NormalizeVoiceOmniDefaults(v *VoiceConfig) {
	if v.OmniRouterTimeoutMs <= 0 {
		v.OmniRouterTimeoutMs = DefaultOmniRouterTimeoutMs
	}
	for i := range v.EmployeeLeg {
		e := &v.EmployeeLeg[i]
		if e.OmniRouterTimeoutMs != nil && *e.OmniRouterTimeoutMs < 0 {
			zero := 0
			e.OmniRouterTimeoutMs = &zero
		}
	}
}

// ValidateVoiceOmni rejects unknown omni enum values at the load
// boundary (C-O1 inject mode + C-O7 router enum posture — an unknown
// value errors the load rather than silently mis-routing a live call).
// Empty values are legal at every level ("" = inherit/default/cascade).
// The C-O10 retention override rides the same enum posture
// (voice_audio_retention ""|on|off).
func ValidateVoiceOmni(v *VoiceConfig) error {
	validMode := func(s string) bool {
		return s == "" || s == "paraphrase" || s == "verbatim"
	}
	validRouter := func(s string) bool {
		return s == "" || s == "native" || s == "director" || s == "auto"
	}
	validRetention := func(s string) bool {
		return s == "" || s == VoiceRetentionOn || s == VoiceRetentionOff
	}
	if !validRouter(v.OmniRouter) {
		return fmt.Errorf("voice config: omni_router %q is invalid (want native|director|auto)", v.OmniRouter)
	}
	if !validMode(v.OmniInjectMode) {
		return fmt.Errorf("voice config: omni_inject_mode %q is invalid (want paraphrase|verbatim)", v.OmniInjectMode)
	}
	for i := range v.EmployeeLeg {
		e := &v.EmployeeLeg[i]
		if !validRouter(e.OmniRouter) {
			return fmt.Errorf("voice config: employee_leg[%d] omni_router %q is invalid (want native|director|auto)", i, e.OmniRouter)
		}
		if !validMode(e.OmniInjectMode) {
			return fmt.Errorf("voice config: employee_leg[%d] omni_inject_mode %q is invalid (want paraphrase|verbatim)", i, e.OmniInjectMode)
		}
		if !validRetention(e.VoiceAudioRetention) {
			return fmt.Errorf("voice config: employee_leg[%d] voice_audio_retention %q is invalid (want on|off)", i, e.VoiceAudioRetention)
		}
	}
	return nil
}

// supervisor action vocabulary (C-RS1/A1/D3): each action is
// individually opt-in; sanitize_retry is partial_boundary-only (C-RS3)
// and carries its own model requirement below.
var validSupervisorActions = map[string]bool{
	"disclose":       true,
	"one_hop":        true,
	"surface":        true,
	"sanitize_retry": true,
}

// NormalizeRefusalSupervisorDefaults clamps non-positive supervisor
// knobs at the load boundary (refusal-supervisor leaf 01/01 Notes: a
// knob typo is a default, never a config error — the
// NormalizeVoiceOmniDefaults clamp posture). Only meaningful when
// Enabled; the zero-value block stays untouched (flag-off inertness).
// Enum validation is a load ERROR — see ValidateRefusalSupervisor.
func NormalizeRefusalSupervisorDefaults(r *RefusalSupervisorConfig) {
	if !r.Enabled {
		return
	}
	if r.TimeoutMs <= 0 {
		r.TimeoutMs = DefaultSupervisorTimeoutMs
	}
	if r.RetryBudget <= 0 {
		r.RetryBudget = DefaultSupervisorRetryBudget
	}
}

// ValidateRefusalSupervisor rejects invalid refusal_supervisor values
// at the load boundary (C-RS1/A1: an unknown value errors the load
// rather than silently mis-routing a live judge call — the
// ValidateVoiceOmni enum posture). Every error names the offending
// field so the operator can fix the exact key.
func ValidateRefusalSupervisor(r *RefusalSupervisorConfig) error {
	if !r.Enabled {
		// Flag-off inertness: nothing to validate (and nothing to
		// normalize) — the zero-value block must load byte-identically.
		return nil
	}
	for _, a := range r.Actions {
		if !validSupervisorActions[a] {
			return fmt.Errorf("refusal_supervisor.actions: unknown action %q (want disclose|one_hop|surface|sanitize_retry)", a)
		}
	}
	// An enabled block with an empty Actions list is legal: it resolves
	// to the ["disclose"] default through ResolvedActions (the committed
	// gate's sanitize_target / knob-normalization rows load exactly that
	// shape). Only an explicitly UNKNOWN value errors.
	hasSanitize := false
	for _, a := range r.Actions {
		if a == "sanitize_retry" {
			hasSanitize = true
			break
		}
	}
	if hasSanitize && r.SanitizeModel == "" {
		return fmt.Errorf("refusal_supervisor.sanitize_model: required when actions includes sanitize_retry (A1/D3: the sanitize model is its own definition — set it explicitly)")
	}
	if r.SanitizeTarget != "" && r.SanitizeTarget != "fallback" && r.SanitizeTarget != "same" {
		return fmt.Errorf("refusal_supervisor.sanitize_target %q is invalid (want fallback|same)", r.SanitizeTarget)
	}
	return nil
}

// MessagingConfig holds the Telnyx SMS messaging settings
// ([voice.messaging], contact-channels plan leaf 12 T5). Same Telnyx
// account as Call Control (one API key via the secrets Broker); the
// from number must carry a Messaging Profile (ProfileID). Enabled is
// false by default: a disabled block refuses every SMS attempt with
// ErrMessagingDisabled BEFORE any HTTP call. DLRWaitSeconds is the
// bounded wait for message.finalized before an attempt reports
// unavailable (default 30).
//
// Ops note (documented, not coded): application-to-person traffic from
// local numbers requires 10DLC brand+campaign registration (days to
// weeks); the toll-free-verified path is recommended for this use case.
type MessagingConfig struct {
	// Enabled gates the whole messaging block; false (the default)
	// refuses every attempt before any HTTP call.
	Enabled bool `json:"enabled"          toml:"enabled"`
	// FromNumber is the E.164 sender number (must be bound to the
	// Messaging Profile in the Telnyx console).
	FromNumber string `json:"from_number"      toml:"from_number"`
	// ProfileID is the Telnyx Messaging Profile id sent on every send.
	ProfileID string `json:"profile_id"       toml:"profile_id"`
	// DLRWaitSeconds bounds the wait for message.finalized; 0 inherits
	// the telnyx.DefaultDLRWaitSeconds (30) at adapter construction.
	DLRWaitSeconds int `json:"dlr_wait_seconds" toml:"dlr_wait_seconds"`
	// WebhookBaseURL is the scheme+host Telnyx webhooks are addressed
	// under (telnyx-texting plan master.md §8). Empty = no webhook_url
	// is sent on sends; the contact channel derives
	// {base}/api/v1/voice/messaging/webhook when set. Zero default.
	WebhookBaseURL string `json:"webhook_base_url" toml:"webhook_base_url"`
	// FutureSkewSeconds overrides the Telnyx webhook FUTURE-skew window
	// for the SMS/messaging webhook route ONLY (issue #159). 0 or a
	// NEGATIVE value inherits voice.future_skew_seconds (L17), which
	// itself inherits the
	// 60s package default (telnyx.DefaultSignatureFutureSkewWindow).
	// The same Ed25519 verifier serves voice and SMS paths; the knob is
	// per-path so a voice-only clock-drift workaround never silently
	// loosens the SMS replay bound (or vice versa). Future-skew
	// rejections log at WARN with the measured drift.
	FutureSkewSeconds int `json:"future_skew_seconds" toml:"future_skew_seconds"`
	// StopReply is the confirmation text sent after a STOP/START consent
	// keyword (zero default: the reply WORDING defaults live in the sms
	// pkg per the master serialization note, not in schema.go).
	StopReply string `json:"stop_reply" toml:"stop_reply"`
	// HelpReply is the reply text for HELP (zero default, same rationale
	// as StopReply).
	HelpReply string `json:"help_reply" toml:"help_reply"`
	// InboundEnabled is the D3 kill switch for the inbound SMS leg;
	// DEFAULT FALSE — the SMS leg ships opt-in and disabled daemon
	// behavior stays byte-identical. An explicit false in the doc is
	// honored (never force-defaulted true at the load boundary).
	InboundEnabled bool `json:"inbound_enabled" toml:"inbound_enabled"`
	// AllowedNumbers is the outbound SMS recipient allowlist (E.164).
	// EMPTY/NIL = refuse ALL outbound SMS (fail-closed since M14,
	// 2026-11-25, matching voice.allowed_numbers parity): list E.164
	// recipients to enable sends. A non-empty list permits ONLY exact
	// E.164 matches. The send path (telnyx.SendSMS2) refuses an
	// out-of-list or unset-list recipient before any HTTP POST with
	// ErrRecipientNotAllowed.
	AllowedNumbers []string `json:"allowed_numbers" toml:"allowed_numbers"`
	// MaxMessagesPerCall bounds how many messages ONE SendSMS2 call may
	// dispatch. Unit: MESSAGES PER SEND CALL. 0 = unlimited (backward
	// compatible). A positive value is enforced before the HTTP POST;
	// exceeding it returns ErrSendCapExceeded. Slice 1-2 of issue #165.
	MaxMessagesPerCall int `json:"max_messages_per_call" toml:"max_messages_per_call"`
	// MaxMessagesPerDay bounds how many messages the client may dispatch
	// per UTC day. Unit: MESSAGES PER UTC DAY (resets at UTC midnight).
	// 0 = unlimited (backward compatible). A positive value is enforced
	// before the HTTP POST; exceeding it returns ErrSendCapExceeded.
	// Slice 1-2 of issue #165.
	MaxMessagesPerDay int `json:"max_messages_per_day" toml:"max_messages_per_day"`
	// ConsentMaxPerDay is the day cap for the DEDICATED consent-lane
	// client (owner ruling 2a, 2026-11-27): the TCPA STOP/START/HELP
	// confirmation sender is constructed SEPARATELY from the chain-send
	// client in contact_wiring.go, so its budget never shares (nor is
	// starved by) the chain client's max_messages_per_day. The consent
	// lane skips the M14 recipient allowlist by design (arbitrary inbound
	// senders), so its day cap is its ONLY volume bound: default 20 is
	// SMALL and the wiring FAILS CLOSED — a consent client refusing at
	// its exhausted cap degrades a courtesy confirmation, never the
	// durable opt-out state (the state write does not consult the cap).
	// 0 or negative falls back to the shipped default of 20; it is never
	// unlimited.
	ConsentMaxPerDay int `json:"consent_max_per_day" toml:"consent_max_per_day"`
}

// EmployeeLegConfig is one per-agent voice routing default (voice tree
// CL4, OQ4 shape): employee_leg entries in the [voice] block pin an
// employee's default leg and TTS voice/model. Routing config lives here,
// NOT in the employee constitution (constitution is goal-scope,
// user-authored text; routing changes must not require re-registration).
// Empty Leg/TTSVoice/TTSModel fall through to per-leg config.
type EmployeeLegConfig struct {
	Employee string `json:"employee"   toml:"employee"`
	Leg      string `json:"leg"        toml:"leg"`
	TTSVoice string `json:"tts_voice"  toml:"tts_voice"`
	TTSModel string `json:"tts_model"  toml:"tts_model"`
	// FreshSession is tri-state: nil = inherit voice.fresh_session_per_call;
	// true/false = this employee's override. Pointer because JSON5 cannot
	// distinguish "absent" from false on a plain bool.
	FreshSession *bool `json:"fresh_session" toml:"fresh_session"`
	// GuidedIntake (leaf 05 uptractor-ports, opt-in per employee row,
	// default false): run this employee's calls as guided intake —
	// identify the caller, collect missing fields ONE question at a
	// time, read the record back verbatim, and save only after the
	// caller confirms (intake_save; confirm-flag gated at the tool
	// layer). Scoped per employee_leg row deliberately: guided intake is
	// the SECRETARY employee's call behavior (owner decision
	// 2026-11-11), not a generic employee knob — an employee opts in by
	// its own row, and the prompt extension + intake_save grant follow
	// that row only. Pointer (tri-state like FreshSession).
	GuidedIntake *bool `json:"guided_intake" toml:"guided_intake"`
	// ---- Per-employee acoustic controls (voice-peragent leaf 01) ----
	// Every pointer below is tri-state: nil = inherit the global
	// voice.* value; a set value (including an explicit 0/""/false)
	// overrides it for THIS employee's calls. Resolution rides
	// voice.ResolveProfile / the *_For helpers (row > global), the
	// FreshSession pattern extended to the acoustic knobs.
	//
	// TurnConfirmMs: child-side turn-aggregation confirm window (ms).
	// Explicit 0 = legacy per-final dispatch for this employee.
	TurnConfirmMs *int `json:"turn_confirm_ms" toml:"turn_confirm_ms"`
	// CallerHotHoldMs: caller-hot evidence-hold window (ms) for this
	// employee (see voice.caller_hot_hold_ms). Explicit 0 = gate off
	// for this employee even when the global gate is on; nil inherits.
	CallerHotHoldMs *int `json:"caller_hot_hold_ms" toml:"caller_hot_hold_ms"`
	// MinTurnWords: short-final gate threshold for this employee
	// (see voice.min_turn_words). Explicit 0 = gate off even if the
	// global gate is on — the per-row escape hatch from chatter tuning.
	MinTurnWords *int `json:"min_turn_words" toml:"min_turn_words"`
	// ExemptPhrases: replaces the global exemption SET for this
	// employee when non-nil (an explicit empty list = no exemptions);
	// nil inherits voice.exempt_phrases.
	ExemptPhrases []string `json:"exempt_phrases" toml:"exempt_phrases"`
	// EnergyGate / MinRMS / FragmentDecayS / ReplyExemptS: per-row
	// overrides of the matching voice.* gate improvements
	// (docs/workflows/voicechild.md gate section).
	EnergyGate     *bool `json:"energy_gate" toml:"energy_gate"`
	MinRMS         *int  `json:"min_rms" toml:"min_rms"`
	FragmentDecayS *int  `json:"fragment_decay_s" toml:"fragment_decay_s"`
	ReplyExemptS   *int  `json:"reply_exempt_s" toml:"reply_exempt_s"`
	// FillerGraceMs: how long a dispatched turn may run before the
	// talk loop speaks filler for THIS employee (ms; 0 = immediate).
	FillerGraceMs *int `json:"filler_grace_ms" toml:"filler_grace_ms"`
	// SilencePrompt: this employee's dedicated dead-air nudge line
	// (row non-empty wins; empty string = inherit the global line).
	SilencePrompt string `json:"silence_prompt" toml:"silence_prompt"`
	// SilencePromptLines / FragmentClarifyLines / Farewell: per-row lane
	// pools (C5, plan 20261113-filler-clips leaf 05). A non-empty row
	// list wins over the row scalar, the global list, and the global
	// scalar (ladder: row list > row scalar > global list > global
	// scalar > default); nil/empty inherits — the non-empty-takes-
	// precedence posture C5 freezes, resolved in voice.VoiceLanes.
	SilencePromptLines   []string `json:"silence_prompt_lines" toml:"silence_prompt_lines"`
	FragmentClarifyLines []string `json:"fragment_clarify_lines" toml:"fragment_clarify_lines"`
	Farewell             []string `json:"farewell" toml:"farewell"`
	// SilencePromptSeconds / SilenceHangupAfterSeconds: the nudge (S)
	// and post-nudge hangup (H) windows for this employee.
	SilencePromptSeconds      *int `json:"silence_prompt_seconds" toml:"silence_prompt_seconds"`
	SilenceHangupAfterSeconds *int `json:"silence_hangup_after_seconds" toml:"silence_hangup_after_seconds"`
	// BargeInRms: the local-leg open-frame RMS threshold for this
	// employee's calls (row override of voice.local.barge_in_rms).
	BargeInRms *int `json:"barge_in_rms" toml:"barge_in_rms"`
	// BackchannelSoften: per-row override of voice.backchannel_soften
	// (#130 leaf 02 consumes the resolved value via voice.BackchannelSoftenFor).
	BackchannelSoften *bool `json:"backchannel_soften" toml:"backchannel_soften"`
	// ---- Per-employee omni controls (plan 20261128-voice-omni-leg,
	// C-O2/A3; tri-state pointers, the TurnConfirmMs *int precedent) ----
	// OmniInjectMode: this employee's C-O1 inject mode (row non-empty
	// wins over the global voice.omni_inject_mode; resolved by
	// voice.ResolveOmni / voice.ResolveOmniMode).
	OmniInjectMode string `json:"omni_inject_mode" toml:"omni_inject_mode"`
	// OmniProvider / OmniModel / OmniVoice: per-row hosted-leg selectors
	// (row > global, the tts_voice chain).
	OmniProvider string `json:"omni_provider" toml:"omni_provider"`
	OmniModel    string `json:"omni_model"    toml:"omni_model"`
	OmniVoice    string `json:"omni_voice"    toml:"omni_voice"`
	// OmniSystemInstruction: per-row hosted system-instruction override
	// (row non-empty > global voice.omni_system_instruction; the
	// omni_voice chain, resolved by voice.ResolveOmni).
	OmniSystemInstruction string `json:"omni_system_instruction" toml:"omni_system_instruction"`
	// OmniRouter: per-row C-O7 router policy ("" inherits the global;
	// a set value must be one of native|director|auto — validated at
	// the load boundary).
	OmniRouter string `json:"omni_router" toml:"omni_router"`
	// OmniRouterTimeoutMs: per-row classifier budget (tri-state: nil
	// inherits the global; an explicit 0 is a real value).
	OmniRouterTimeoutMs *int `json:"omni_router_timeout_ms" toml:"omni_router_timeout_ms"`
	// VoiceAudioRetention: this employee's C-O10 retention override —
	// the REAL per-employee override lane (the planned AGENT.md
	// frontmatter lane was never implemented: the agent frontmatter
	// parser has no voice_audio_retention key, filed-deferred): ""
	// (inherit voice.hosted.record_audio) | "on"
	// (retain this employee's hosted audio) | "off" (suppress it).
	// Non-empty values must be on|off — validated at the load boundary
	// (ValidateVoiceOmni); resolved by voice.ResolveAudioRetention
	// (the ResolveProfile row-precedence shape).
	VoiceAudioRetention string `json:"voice_audio_retention" toml:"voice_audio_retention"`
	// Haru is this employee's haru-leg tri-state override (plan
	// 20261129-haru-voice-leg CH1): nil = inherit voice.haru.enabled;
	// true/false = this employee's override. Pointer because JSON5
	// cannot distinguish "absent" from false on a plain bool
	// (FreshSession precedent, schema.go EmployeeLegConfig).
	Haru *bool `json:"haru" toml:"haru"`
	// OpeningLines is this employee's opening-lane pool (plan
	// 20261130-voice-opening-prewarm CP2): a non-empty row list wins
	// over voice.opening.lines for the "" fallback key (C5 ladder rule:
	// a list counts as set only when non-empty, so an empty/absent row
	// never masks the global pool). Class pools still come from
	// voice.opening.branches — CP2 has no per-row branches key.
	OpeningLines []string `json:"opening_lines" toml:"opening_lines"`
	// Opening is the tri-state opening-lane switch (CP2): nil = inherit
	// voice.opening.enabled; true/false = this employee's override.
	// Pointer because JSON5 cannot distinguish "absent" from false on a
	// plain bool (the FreshSession/Haru precedent). No default is ever
	// materialized on nil.
	Opening *bool `json:"opening" toml:"opening"`
}

// ContactConfig configures the employee contact chain ([contact],
// contact-channels plan leaf 01 T5). DefaultChannels is the employee
// default fallback chain applied when a contact record has no policy;
// HopDelayMS paces the wait before each fallback channel attempt.
//
//gendoc:section contact
//gendoc:desc Employee contact chain: default channel fallback order and the per-hop delay.
//gendoc:example [contact] default_channels = ["telnyx_voice", "signal_voice", "signal_msg", "telnyx_sms"], hop_delay_ms = 5000
type ContactConfig struct {
	// DefaultChannels is the ordered employee default chain (record
	// policy empty = this list at chain time).
	DefaultChannels []string `json:"default_channels" toml:"default_channels"`
	// HopDelayMS is the wait before each fallback channel attempt
	// (the chain's pacing; 0 means no inter-channel delay).
	HopDelayMS int `json:"hop_delay_ms" toml:"hop_delay_ms"`
}

// LedgerConfig configures the employee ledger ops subsystem ([ledger],
// plan 20261109-employee-ledger leaf 04-ops/01). It gates the scheduled
// integrity pass over the ledger store (internal/daemon/ledger_integrity.go):
// the job runs ledger.VerifyState on IntervalHours and, only when
// AutoRepair is true, follows a divergent report with RepairState.
//
//gendoc:section ledger
//gendoc:desc Employee ledger integrity job: auto_repair opt-in and the verify interval in hours.
//gendoc:example [ledger] auto_repair = true, interval_hours = 24
type LedgerConfig struct {
	// AutoRepair opts in to automatic RepairState when the integrity
	// pass finds divergence. Default FALSE (opt-in per
	// docs/agents/opt-in-defaults.md): a divergent report logs ERROR
	// and leaves the store untouched unless this is explicitly true.
	AutoRepair bool `json:"auto_repair" toml:"auto_repair"`
	// IntervalHours is how often the ledger-integrity scheduler job
	// fires. Default 168 (weekly) — set in DefaultConfig and clamped
	// at the load boundary by NormalizeLedgerDefaults. A non-positive
	// value falls back to the default.
	IntervalHours int `json:"interval_hours" toml:"interval_hours"`
}

// DefaultLedgerIntervalHours is the [ledger] verify interval default
// (168h = weekly; plan 20261109-employee-ledger leaf 04-ops/01).
const DefaultLedgerIntervalHours = 168

// NormalizeLedgerDefaults clamps invalid [ledger] values to defaults at
// the load boundary so every consumer sees final values: a non-positive
// interval_hours falls back to DefaultLedgerIntervalHours. AutoRepair's
// zero value (false) is the shipped default — no clamping.
func NormalizeLedgerDefaults(c *LedgerConfig) {
	if c.IntervalHours <= 0 {
		c.IntervalHours = DefaultLedgerIntervalHours
	}
}

// AwarenessConfig is the [awareness] table (plan 20261110-situational D1):
// the employee situational-awareness feed (moment block: local time,
// weather risk alerts, day-state + tone). Enabled defaults FALSE — opt-in
// per docs/agents/opt-in-defaults.md, so a daemon that never opts in
// renders byte-identical prompts. RefreshMinutes is the scheduler cadence
// for the weather-refresh/daystate-warm jobs.
//
//gendoc:section awareness
//gendoc:desc Employee situational-awareness feed (moment block): opt-in enable flag and scheduler refresh cadence in minutes.
//gendoc:example [awareness] enabled = true, refresh_minutes = 30
type AwarenessConfig struct {
	Enabled        bool `json:"enabled"         toml:"enabled"`
	RefreshMinutes int  `json:"refresh_minutes" toml:"refresh_minutes"`
}

// DefaultAwarenessRefreshMinutes is the [awareness] refresh cadence
// default (30 minutes; matches the weather cache TTL so a refresh never
// outlives its cached Outlook — plan 20261110-situational leaf 01/01).
const DefaultAwarenessRefreshMinutes = 30

// NormalizeAwarenessDefaults clamps invalid [awareness] values at the load
// boundary so every consumer sees final values: a non-positive
// refresh_minutes (0 means unset; negative is invalid) falls back to
// DefaultAwarenessRefreshMinutes. Enabled is NEVER forced — explicit
// true/false and the omitted-key default (false) are both honored
// (mirrors the LedgerConfig AutoRepair posture).
func NormalizeAwarenessDefaults(c *AwarenessConfig) {
	if c.RefreshMinutes <= 0 {
		c.RefreshMinutes = DefaultAwarenessRefreshMinutes
	}
}

// LocalConfig holds the local voice leg sub-block (voice.local, local-leg
// plan CL4). The local leg is opt-in: Enabled must be true before any local
// session opens. Empty provider/model/voice fields fall back to the global
// voice.* values at selection time; BargeInRms 3000 comes from
// DefaultConfig.
type LocalConfig struct {
	Enabled     bool   `json:"enabled"      toml:"enabled"`
	STTProvider string `json:"stt_provider" toml:"stt_provider"`
	TTSProvider string `json:"tts_provider" toml:"tts_provider"`
	TTSModel    string `json:"tts_model"    toml:"tts_model"`
	TTSVoice    string `json:"tts_voice"    toml:"tts_voice"`
	BargeInRms  int    `json:"barge_in_rms" toml:"barge_in_rms"`
	Name        string `json:"name"         toml:"name"`
	// RecordAudio keeps the local CLI's default-on call recording
	// (C-O10/A6, plan 20261128-voice-omni-leg). DEFAULT TRUE: it
	// preserves the shipped default-on recording of commit 85bf112bb
	// byte-identically (docs/workflows/voice.md recording section).
	// An explicit false suppresses the default dir; the CLI's
	// `--record DIR` / `--no-record` flags keep precedence over this
	// config (flag > config-off > default-on) — record > default >
	// off, resolvedRecordDir.
	RecordAudio bool `json:"record_audio" toml:"record_audio"`
}

// PiperTTSConfig holds Piper TTS engine settings.
type PiperTTSConfig struct {
	BinPath    string `json:"bin_path"   toml:"bin_path"`
	ModelPath  string `json:"model_path" toml:"model_path"`
	ConfigPath string `json:"config_path" toml:"config_path"`
	Speaker    string `json:"speaker"    toml:"speaker"` // for multi-speaker models
}

// TTSPlaybackConfig holds audio playback settings.
type TTSPlaybackConfig struct {
	Volume      float64 `json:"volume"       toml:"volume"`       // 0.0 to 1.0
	Rate        float64 `json:"rate"         toml:"rate"`         // 0.5 to 2.0
	AudioDevice string  `json:"audio_device" toml:"audio_device"` // empty = system default
}

// TTSBehaviorConfig holds TTS behavior settings.
type TTSBehaviorConfig struct {
	ReadOwnMessages   bool `json:"read_own_messages"   toml:"read_own_messages"`
	InterruptOnNewMsg bool `json:"interrupt_on_new_msg" toml:"interrupt_on_new_msg"`
	QueueMessages     bool `json:"queue_messages"      toml:"queue_messages"`
	MaxQueueSize      int  `json:"max_queue_size"      toml:"max_queue_size"`
}

// HooksConfig holds configuration for all agent hooks.
type HooksConfig struct {
	FileWatcher FileWatcherHookConfig `json:"file_watcher" toml:"file_watcher"`
	// HTTP holds zero or more HTTP hook configurations. Each entry is
	// wired as a session-start/session-end hook at daemon startup.
	HTTP []HTTPHookConfig `json:"http,omitempty" toml:"http,omitempty"`
}

// FileWatcherHookConfig controls the file watcher hook that monitors the
// filesystem for file changes and invokes a callback when matching files
// are created, modified, renamed, or deleted.
type FileWatcherHookConfig struct {
	// Enabled turns the file watcher hook on or off.
	Enabled bool `json:"enabled" toml:"enabled"`
	// Pattern is a filepath.Match-style glob applied to file names.
	// Empty string matches all files.
	Pattern    string        `json:"pattern" toml:"pattern"`
	Debounce   time.Duration `json:"debounce" toml:"debounce"`
	Ignore     []string      `json:"ignore" toml:"ignore"`
	WatchedDir string        `json:"watched_dir" toml:"watched_dir"`

	// Async, when true, runs the file-changed callback in a background
	// goroutine so the watcher never blocks on callback I/O.
	Async bool `json:"async,omitempty"`

	// AsyncRewake, when true (Async must also be true), publishes a
	// hook.async_rewake bus signal after the async callback finishes so
	// the agent loop can wake up and react to the file change. Since the
	// loop keeps its own watcher, its consumer treats the signal (whose
	// session_id is typically empty) as a broadcast to itself.
	AsyncRewake bool `json:"async_rewake,omitempty"`
}

// HTTPHookConfig mirrors agent.HTTPHookConfig for JSON-based config loading.
// On daemon startup the entries are converted to agent.HTTPHookConfig values
// and wired as session lifecycle hooks. Keeping a parallel struct avoids an
// import cycle between internal/config and internal/agent.
type HTTPHookConfig struct {
	URL     string            `json:"url"`
	Method  string            `json:"method"`
	Headers map[string]string `json:"headers"`
	Timeout time.Duration     `json:"timeout"`

	// RetryCount controls per-execution retry behavior with a three-way
	// contract. It is a pointer so the JSON surface can distinguish an
	// absent key from an explicit 0:
	//
	//   omitted (nil) → default of 3 retries (matches Job MaxRetries in
	//     internal/queue/job.go and retry_recovery.go)
	//   0             → zero retries: exactly one attempt, no backoff
	//   -1            → unlimited retries (the loop only bails via
	//     context cancellation or a non-retryable error)
	//   n             → n retries (n+1 total attempts)
	//
	// Previously a plain int without a toml tag: TOML loads could not bind
	// `retry_count` at all (go-toml matches by tag; the field-name fallback
	// cannot bridge the underscore), so only JSON5 users could set it — and
	// an explicit 0 was silently remapped to 3 by the hook constructor.
	RetryCount *int `json:"retry_count,omitempty" toml:"retry_count"`

	// AllowedURLs are regex patterns the hook URL must match before any
	// request is sent (H9, bughunt 2026-09-03: the only production
	// NewHTTPHook call passed a nil allowlist, so every configured hook
	// failed "not in allowlist" before reaching the wire). When empty, the
	// daemon wiring auto-allows the hook's OWN url — the operator already
	// pinned the exact destination in config, which is the tighter of the
	// two safe defaults.
	AllowedURLs []string `json:"allowed_urls,omitempty"`

	// Async runs the HTTP request in a background goroutine.
	Async bool `json:"async,omitempty"`
	// AsyncRewake publishes a hook.async_rewake bus signal after successful
	// async completion. The agent loop subscribes to this topic and injects
	// a wake into the conversation whose ID matches the payload's
	// session_id (session hooks stamp it from the lifecycle state).
	AsyncRewake bool `json:"async_rewake,omitempty"`
}

// ValidateAll validates all config sections and returns the first error encountered.
// This should be called at daemon startup to fail fast on invalid configuration.
func (c *Config) ValidateAll() error {
	// Validate backup config
	if err := c.Backup.Validate(); err != nil {
		return fmt.Errorf("backup config: %w", err)
	}

	// Validate peer sync config
	if err := c.PeerSync.Validate(); err != nil {
		return fmt.Errorf("peer sync config: %w", err)
	}

	// Validate config sync config
	if err := c.ConfigSync.Validate(); err != nil {
		return fmt.Errorf("config sync config: %w", err)
	}

	// SECURITY FIX: Validate security config
	if err := c.Security.Validate(); err != nil {
		return fmt.Errorf("security config: %w", err)
	}

	// Validate employees config when enabled
	if c.Employees.Enabled {
		if err := c.Employees.Validate(); err != nil {
			return fmt.Errorf("employees config: %w", err)
		}
	}

	// Validate kanban enum fields (wip_mode warn|block per C9/C10).
	// Unconditional so a typo trips at load even while the subsystem is
	// disabled; the default "warn" always passes, keeping valid configs
	// byte-identical.
	if err := c.Kanban.Validate(); err != nil {
		return fmt.Errorf("kanban config: %w", err)
	}

	// Validate plans config
	if err := c.Plans.Validate(); err != nil {
		return fmt.Errorf("plans config: %w", err)
	}

	// Validate root [tools] registry-timeout knobs (HI-3, leaf 03).
	// Unconditional: the default block (120, empty map) always passes,
	// so valid configs stay byte-identical.
	if err := c.Tools.Validate(); err != nil {
		return fmt.Errorf("tools config: %w", err)
	}

	// Validate [agent.tools] schema mode (loop-economics leaf 02).
	if err := c.Agent.Tools.Validate(); err != nil {
		return fmt.Errorf("agent config: %w", err)
	}

	// Validate [eval] config (harness-eval leaf 15).
	if err := c.Eval.Validate(); err != nil {
		return fmt.Errorf("eval config: %w", err)
	}

	if err := c.ACP.Validate(); err != nil {
		return fmt.Errorf("acp config: %w", err)
	}

	// Validate [daemon.output_filters] expected_language (bughunt wave
	// M5): an unknown code is a startup error, never a filter that
	// rejects every output.
	if err := c.Daemon.OutputFilters.Validate(); err != nil {
		return fmt.Errorf("daemon config: %w", err)
	}

	// Normalize memory.tiers at the daemon's pre-start boundary (leaf
	// 03-tierpolicy-daemon T1): NormalizeMemoryTiersDefaults is
	// idempotent, so repeat validation is silent and the tiers adapter
	// the engine consumes always sees resolved knobs even when the
	// config arrived through a path that skipped load-boundary
	// normalization.
	NormalizeMemoryTiersDefaults(&c.Memory.Tiers)

	// Clamp the Rumble legacy-server GPU fraction into the documented
	// 0.20-0.25 safe range (bughunt 2026-11-19 M18/H1). Same idempotent
	// pre-start-boundary precedent as the memory.tiers normalize above:
	// every daemon boot/reload validation pass re-clamps, so an operator
	// who copies these knobs into a manual vLLM invocation never starts
	// from an unsafe value. Zero-value block keeps the frozen defaults.
	NormalizeVoiceRumbleDefaults(&c.Voice.RumbleRuntime)

	return nil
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

// SignalConfig configures the signal-cli sidecar ([signal], contract C3
// of the contact-channels plan, owner leaf 10): one supervised
// signal-cli json-rpc child per Signal account, serving calls and
// messages over a unix socket. Opt-in — disabled by default; when
// disabled no subprocess is ever spawned. The daemon NEVER handles
// Signal account credentials: signal-cli holds its own linked-device
// state, and the supervisor only spawns the binary with the configured
// account handle. SocketPath supports the ${VAR} env indirection the
// JSON5 loader applies; the default resolves under $MEEPT_HOME
// (config.MeeptPath("signal", "signal.sock")).
//
//gendoc:section signal
//gendoc:desc signal-cli sidecar: supervised json-rpc child for Signal calls and messages (opt-in; disabled by default).
//gendoc:example [signal] enabled = true, binary = "signal-cli", account = "+15550001234", idle_stop_seconds = 300
type SignalConfig struct {
	// Enabled turns the sidecar on (default: false, opt-in). Disabled
	// means: never spawn signal-cli, never bind the socket.
	Enabled bool `json:"enabled" toml:"enabled"`
	// Binary is the signal-cli executable (PATH-resolved).
	Binary string `json:"binary" toml:"binary"`
	// Account is the Signal account handle the child serves (-u);
	// signal-cli's own linked-device state holds the credentials.
	Account string `json:"account" toml:"account"`
	// SocketPath is the json-rpc unix socket the child binds. Empty
	// resolves to $MEEPT_HOME/signal/signal.sock at wiring time.
	SocketPath string `json:"socket_path" toml:"socket_path"`
	// IdleStopSeconds stops the child after this many seconds without
	// a client; signal-cli is expensive to keep warm. 0 disables idle
	// stop (child stays up while enabled).
	IdleStopSeconds int `json:"idle_stop_seconds" toml:"idle_stop_seconds"`
	// RestartBackoffMs is the base crash-restart backoff (0 = default
	// 1000ms); exponential, capped by RestartMaxBackoffMs.
	RestartBackoffMs int `json:"restart_backoff_ms" toml:"restart_backoff_ms"`
	// RestartMaxBackoffMs caps the restart backoff (0 = default
	// 30000ms).
	RestartMaxBackoffMs int `json:"restart_max_backoff_ms" toml:"restart_max_backoff_ms"`
	// MsgPerMinute throttles OUTBOUND signal messages (the signal_msg
	// contact channel's token bucket, leaf 11b). 0 = default 3.
	MsgPerMinute int `json:"msg_per_minute" toml:"msg_per_minute"`
	// AllowedUUIDs is the outbound/inbound Signal UUID allowlist both
	// signal channels consume (mirror of voice.allowed_numbers
	// posture). Empty = deny all (fail-closed; the wiring leaf decides
	// the disabled-posture default).
	AllowedUUIDs []string `json:"allowed_uuids" toml:"allowed_uuids"`
}
