package config

import (
	"log/slog"
	"strings"
	"time"
)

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
