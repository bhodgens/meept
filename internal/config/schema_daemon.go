package config

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/bhodgens/meept/internal/langcode"
)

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
	// over <data_dir>/turnjournal.db: an append-only step ledger so a
	// daemon killed mid-turn resumes at the NEXT step instead of
	// re-running the job from step 1. Default TRUE since 2026-12-21
	// (owner ruling, issue #259 seed 3b): the checkpoint spike
	// (plans/20261218-review-hardening/14-checkpoint-spike-results.md,
	// verdict ADOPT-EXISTING) rejected the flag-off posture - with the
	// journal off, boot does a legacy full re-run from step 0
	// (TestFlagOffLegacyRerun), the exact experience the journal exists
	// to prevent. Known residual: multi-round turns carry a checkpoint
	// gap after their first close row (issue #257, open). An explicit
	// turn_journal_enabled=false in user config still disables it
	// (JSON5 unmarshal overwrites the seeded default; the
	// load-completes-over-defaults precedent).
	// (internal/agent/turnjournal, docs/plans/20261031-turn-journal):
	// an append-only step ledger over <DataDir>/turnjournal.db so a
	// daemon killed mid-turn resumes at the NEXT STEP instead of
	// re-running the job from step 1. Wiring landed in leaves 02/03 of
	// that tree. When the store fails to open the daemon refuses boot
	// unless daemon.allow_in_memory opts in (#268); the opt-in keeps the
	// legacy step pipeline but LOUD (ERROR + DegradedPersistence).
	TurnJournalEnabled bool `json:"turn_journal_enabled"   toml:"turn_journal_enabled"`
	// AllowInMemory is the operator opt-in for the in-memory/durable-store
	// fallbacks (HI-2, review-hardening finding B; extended to all four
	// silent-fallback sites by #268). When the SQLite session store
	// (sessions.db), the park store (parks.db), or the turn journal
	// (turnjournal.db, ships enabled via daemon.turn_journal_enabled)
	// fails to open at boot, the daemon REFUSES to start by default
	// (false): serving chat on stores that silently forget parked turns,
	// gate checkpoints, or journaled steps is worse than not starting,
	// and the old Warn-and-continue paths made the data loss invisible.
	// With allow_in_memory=true the daemon boots degraded instead — it
	// logs ERROR naming the failed path, sets
	// Components.DegradedPersistence, and every status surface (RPC
	// "status"/"daemon.status", GET /api/v1/status) carries
	// "persistence":"degraded" so clients can see the loss of
	// durability. Two best-effort sites degrade loudly WITHOUT this
	// flag: the cluster dual store (gossip/ local.db+gossip.db) and the
	// agent-state persister (metrics.db/agent_states) log ERROR and set
	// the same DegradedPersistence status instead of a silent Warn.
	// Shipped default FALSE is deliberate (opt-in rule,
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
	RateLimitRPM   int      `json:"rate_limit_rpm"  toml:"rate_limit_rpm"`    // Per-identity rate limit (0 = default 1200 req/min, <0 = disables the limiter)
	RateLimitBurst int      `json:"rate_limit_burst" toml:"rate_limit_burst"` // Per-identity burst size (0 = default 200)
	//
	// RateLimitRPM is the HTTP API's per-identity request budget: 0 (or unset)
	// means the default 1200 req/min, and a NEGATIVE value DISABLES the limiter.
	// Buckets are keyed on a truncated sha256 of the bearer token when one is
	// present (two GUI windows or one NAT no longer share a bucket), else on the
	// client IP. LOOPBACK callers are exempt entirely — a same-host process
	// already owns the socket, and auth still applies — and health endpoints are
	// never limited. Brute force is held off by a per-IP failed-auth throttle
	// (>10 auth rejections in 60 s -> 429 with Retry-After), not by starving
	// real clients.
	// TrustXForwardedFor keys the per-IP rate limiter on X-Forwarded-For /
	// X-Real-IP. Only true when the listener sits behind a trusted proxy that
	// rewrites those headers; default false keys on RemoteAddr so a remote
	// client cannot rotate limiter buckets by spoofing XFF.
	TrustXForwardedFor bool `json:"trust_xff"        toml:"trust_xff"`
	// AllowRemotePairing opts non-loopback callers into the pairing routes:
	// the first-run /api/v1/pair/status + /api/v1/pair/exchange handshake and
	// the /api/v1/setup/pair/code + /api/v1/setup/pair/exchange device pairing
	// routes used by multi-user (auth store) installs. Default false keeps the
	// historical loopback-only gate; when true a phone on the LAN may pair
	// using the one-time pairing code and receives cert_sha256 to pin the
	// server certificate (multi-user exchange mints a revocable device key in
	// the auth store). Both surfaces share the same allow-request predicate.
	// Only enable when deliberately pairing an off-host client.
	AllowRemotePairing bool `json:"allow_remote_pairing" toml:"allow_remote_pairing"`
	// AllowRemoteConfig opts non-loopback callers that carry a validated
	// credential context (an API key accepted by the auth middleware) into the
	// admin config routes: GET/POST /api/v1/config/main and POST /api/v1/themes.
	// Default false keeps the historical loopback-only gate; when true a paired
	// remote client may read and write the daemon config files. Loopback
	// clients are always admitted. With auth disabled there is no validated
	// credential context, so remote callers stay forbidden (fail closed). Note
	// that GET /api/v1/config/main returns meept.json5 verbatim, including
	// transport.api_keys and provider credentials; only enable for a trusted
	// off-host client.
	AllowRemoteConfig bool `json:"allow_remote_config" toml:"allow_remote_config"`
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
