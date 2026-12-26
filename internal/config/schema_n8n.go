package config

import "time"

// N8nConfig configures the n8n skill-to-workflow promotion subsystem
// (plan 20261224-n8n-promotion, contract C9). The subsystem is OPT-IN —
// Enabled defaults FALSE and ships dark (docs/agents/opt-in-defaults.md):
// a disabled or absent block means no client, no sweepers, no drift loop,
// and the evolver promote_workflow approval bridge fails the plan with a
// visible "n8n not configured" reason instead of applying anything.
//
// PromoterToken is NEVER secret material: it names a secrets source,
// resolved at wiring time exactly like [github].token_secret — an
// existing file path (after ~ / MEEPT_HOME expansion, read as a
// whitespace-trimmed token file, owner-only perms required) or otherwise
// a named secret in the [secrets] broker. The token value never lives in
// this config and is never logged.
//
// The daemon-side client rides n8n's built-in instance MCP server
// (master.md §Architecture); BaseURL is the instance root, the client
// appends /mcp-server/http itself.
//
//gendoc:section n8n
//gendoc:desc n8n workflow-promotion actuator: opt-in client base URL, secrets-broker token selector, preview/drift sweep intervals, and the C6 policy scan config ([n8n.promotion]).
//gendoc:example [n8n] enabled = true, base_url = "http://n8n:5678", promoter_token = "n8n-promoter-pat", preview_interval = "5m"
type N8nConfig struct {
	// Enabled turns on the promotion subsystem: client + probe loop,
	// preview sweeper, drift loop, bridge publish branch, n8n.* RPC/CLI
	// verbs (default false, opt-in).
	Enabled bool `json:"enabled" toml:"enabled"`

	// BaseURL is the n8n instance root (e.g. "http://10.9.8.47:5678").
	// Required when Enabled — an enabled block without a base_url wires
	// nothing (the daemon logs the refusal once at boot).
	BaseURL string `json:"base_url" toml:"base_url"`

	// PromoterToken is the token SELECTOR (file path or [secrets]
	// broker name), not the token. See the type comment.
	PromoterToken string `json:"promoter_token" toml:"promoter_token"`

	// PreviewInterval is the pending-promotion preview sweep cadence
	// (C9 default 5m; <=0 resolves to the default at the load boundary).
	PreviewInterval time.Duration `json:"preview_interval" toml:"preview_interval"`

	// DriftInterval is the promoted-workflow drift check cadence
	// (C9 default 24h; <=0 resolves to the default).
	DriftInterval time.Duration `json:"drift_interval" toml:"drift_interval"`

	// Promotion holds the C6 scanner policy for the [n8n.promotion]
	// subblock.
	Promotion N8nPromotionConfig `json:"promotion" toml:"promotion"`
}

// N8nPromotionConfig mirrors promotion.ScanConfig (master.md C6) field for
// field; zero values select the scanner's own defaults (DefaultBlockedNodes,
// DefaultMinInterval 300s, DefaultMaxNodes 40).
type N8nPromotionConfig struct {
	// AllowedHosts is the case-insensitive host allowlist every
	// httpRequest node URL must satisfy (host_not_allowed / dynamic_url
	// block rules). The special token "meept-daemon" is expanded to the
	// daemon callback host by the wiring before Scan runs.
	AllowedHosts []string `json:"allowed_hosts" toml:"allowed_hosts"`

	// BlockedNodes overrides the C6 deny-list; empty = scanner defaults.
	BlockedNodes []string `json:"blocked_nodes" toml:"blocked_nodes"`

	// MinInterval is the minimum schedule trigger spacing
	// (schedule_too_frequent block rule). <=0 -> 300s default.
	MinInterval time.Duration `json:"min_interval" toml:"min_interval"`

	// MaxNodes bounds the too_many_nodes warn rule. <=0 -> 40 default.
	MaxNodes int `json:"max_nodes" toml:"max_nodes"`
}

// C9 interval defaults.
const (
	DefaultN8nPreviewInterval = 5 * time.Minute
	DefaultN8nDriftInterval   = 24 * time.Hour
)

// NormalizeN8nDefaults clamps non-positive n8n interval knobs at the load
// boundary (C9 defaults; the NormalizePlansDefaults clamp posture). The
// Enabled flag is never forced. Behavior when disabled is unchanged by the
// clamps: no wiring path reads the intervals unless Enabled.
func NormalizeN8nDefaults(n *N8nConfig) {
	if n.PreviewInterval <= 0 {
		n.PreviewInterval = DefaultN8nPreviewInterval
	}
	if n.DriftInterval <= 0 {
		n.DriftInterval = DefaultN8nDriftInterval
	}
}
