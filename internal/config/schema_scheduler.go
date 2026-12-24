package config

import (
	"time"
)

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

	// DeliveryFloorSeconds is the C4 delivery floor in seconds ([scheduler]
	// delivery_floor_seconds, master A1 R15): after an accepted target-kind
	// delivery the job refuses further deliveries until now+floor passes
	// (cross-restart backstop to the in-memory overlap guard). Zero/absent =
	// scheduler.DefaultDeliveryFloorSeconds (60); the effective floor is
	// always clamped to at least 1s. A per-job JobConfig.FloorSeconds > 0
	// overrides this knob.
	DeliveryFloorSeconds int `json:"delivery_floor_seconds" toml:"delivery_floor_seconds"`

	// DefaultPermission is the C6 [scheduler] default_permission knob
	// (master A1 R13): applied by the AGENT HANDLER at delivery time when
	// a scheduler chat.request carries no posture. Never retro-applied —
	// persisted JobConfig rows stay untouched, and deliver()'s unset path
	// stays byte-identical (D2). Valid values are ""/full/
	// workspace-write/read-only; any other value is ignored (no-knob).
	// Plain string, no parsing hazards (A3-11 lesson). Interactive turns
	// are never affected: the knob only reads out for scheduler-stamped
	// deliveries.
	DefaultPermission string `json:"default_permission" toml:"default_permission"`
}

// EffectiveDefaultPermission resolves the default_permission knob to a
// valid posture string, following EffectiveOneShotWindow's zero-value
// pattern: unset/empty/unrecognised = "" (no knob = today's behavior).
func (c SchedulerConfig) EffectiveDefaultPermission() string {
	switch c.DefaultPermission {
	case "full", "workspace-write", "read-only":
		return c.DefaultPermission
	}
	return ""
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
