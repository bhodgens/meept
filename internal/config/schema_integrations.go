package config

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/bhodgens/meept/internal/secrets"
)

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
