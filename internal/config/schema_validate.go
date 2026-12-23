package config

import (
	"fmt"
)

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

	// Validate the [hygiene] block (plan 20261221-worktree-hygiene,
	// contract C1) at the daemon's pre-start boundary: closeout_gate
	// enum + scratch_max_age_days. Unconditional — the default block
	// ("warn", 14) always passes, and load-boundary validation already
	// covers file loads, so this is idempotent re-validation for paths
	// that build a Config programmatically.
	if err := c.Hygiene.Validate(); err != nil {
		return fmt.Errorf("hygiene config: %w", err)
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
