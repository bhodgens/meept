package config

import (
	"fmt"
	"time"
)

// ToolsConfig configures the registry-level tool-execution defaults
// (20261218-review-hardening HI-3). This is the ROOT [tools] section —
// distinct from [agent.tools] (AgentToolsConfig), which governs the agent
// loop's schema/exposure behavior. The daemon reads it at registry
// construction and arms tools.Registry with the resolved budgets, so the
// wrapper bounds every tool call without the agent loop's cooperation.
//
//gendoc:section tools
//gendoc:desc Registry tool-execution defaults: default per-call timeout (seconds) and optional per-tool overrides keyed by tool name.
//gendoc:example [tools] default_timeout_secs = 120, timeouts = { shell = 30 }
type ToolsConfig struct {
	// DefaultTimeoutSecs is the registry-applied per-call timeout for
	// tools that declare no self-timeout (Tool.TimeoutMs() == 0).
	// Default 120. 0 disables the registry wrapper entirely (legacy
	// unbounded delegate); negative is a config error. MCP-proxied
	// tools (dotted server.tool names) are exempt — their CallTool
	// stdio path already holds its own read context.
	DefaultTimeoutSecs int `json:"default_timeout_secs" toml:"default_timeout_secs"`
	// Timeouts is the optional per-tool override map, keyed by exact
	// tool name, in seconds. An override wins over the default for
	// that name and still yields to the tool's own declared
	// TimeoutMs (declare-and-respect). <= 0 values are config errors.
	Timeouts map[string]int `json:"timeouts" toml:"timeouts"`
	// Idempotency gates the tool-call idempotency layer (issue #298
	// first slice): a deterministic key over (tool, scope, normalized
	// args) recorded in <data_dir>/tool_idempotency.db; a retried
	// identical call to a protected tool (file_write, reply_to_user)
	// returns the RECORDED outcome instead of re-executing. Opt-in,
	// default false (docs/agents/opt-in-defaults.md) — flag-off never
	// opens the store and the executor path is byte-identical legacy.
	Idempotency ToolIdempotencyConfig `json:"idempotency" toml:"idempotency"`
}

// ToolIdempotencyConfig configures the tool-call idempotency layer
// ([tools.idempotency], issue #298 first slice).
//
//gendoc:section tools
//gendoc:desc Tool-call idempotency (issue #298): retried identical calls to protected tools replay the recorded outcome.
//gendoc:example [tools.idempotency] enabled = true, lease_seconds = 300
type ToolIdempotencyConfig struct {
	// Enabled arms the layer. Default false: zero behavior change
	// until enabled (opt-in-defaults rule).
	Enabled bool `json:"enabled" toml:"enabled"`
	// LeaseSeconds is the in-flight lease window: a claimed-but-
	// uncompleted key is re-executable only after this many seconds
	// (a crashed mid-execution call must not block retries forever).
	// Default 300 when enabled and unset; <= 0 on an explicit config
	// is a config error only when negative — 0 resolves to the default.
	LeaseSeconds int `json:"lease_seconds" toml:"lease_seconds"`
}

// Validate rejects negative timeout knobs. Called unconditionally from
// ValidateAll: an unset block resolves to the defaults (120, empty map),
// so valid configs stay byte-identical.
func (c ToolsConfig) Validate() error {
	if c.DefaultTimeoutSecs < 0 {
		return fmt.Errorf("tools.default_timeout_secs must be >= 0, got %d", c.DefaultTimeoutSecs)
	}
	for name, secs := range c.Timeouts {
		if secs <= 0 {
			return fmt.Errorf("tools.timeouts[%q] must be > 0, got %d", name, secs)
		}
	}
	if c.Idempotency.LeaseSeconds < 0 {
		return fmt.Errorf("tools.idempotency.lease_seconds must be >= 0, got %d", c.Idempotency.LeaseSeconds)
	}
	return nil
}

// IdempotencyLease returns the resolved lease window as a duration.
// Zero/negative resolves to the 300s default (only honored when the
// layer is enabled).
func (c ToolsConfig) IdempotencyLease() time.Duration {
	if c.Idempotency.LeaseSeconds <= 0 {
		return 300 * time.Second
	}
	return time.Duration(c.Idempotency.LeaseSeconds) * time.Second
}

// DefaultToolTimeout returns the resolved registry budget as a duration.
// <= 0 means "no registry wrapper" (the daemon skips arming).
func (c ToolsConfig) DefaultToolTimeout() time.Duration {
	if c.DefaultTimeoutSecs <= 0 {
		return 0
	}
	return time.Duration(c.DefaultTimeoutSecs) * time.Second
}

// ToolTimeout returns the per-tool override for name, if present.
func (c ToolsConfig) ToolTimeout(name string) (time.Duration, bool) {
	secs, ok := c.Timeouts[name]
	if !ok || secs <= 0 {
		return 0, false
	}
	return time.Duration(secs) * time.Second, true
}
