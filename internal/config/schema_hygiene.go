package config

import (
	"fmt"
)

// HygieneConfig is the [hygiene] block (plan 20261221-worktree-hygiene,
// contract C1): the daemon-level worktree/scratch-root posture that the
// closeout gate and the scratch resolution chain (internal/agent
// sessionExtraRoots) consume. Lives in its own file rather than schema.go
// so it cannot collide with concurrent sibling WIP hunks in that shared
// file (otlp_traces.go precedent); same package, same tag conventions.
//
// Defaults (DefaultHygieneConfig, seeded in DefaultConfig):
//   - WorktreeRoot ""       = per-project <project>/.git-worktrees (the
//     existing CreateWorktree behavior — kept)
//   - ScratchRoots empty    = the session scratch root only. The session
//     scratch dir is always admitted and is NOT listed here; this list
//     is the EXTRA daemon-level roots. Tilde-prefixed entries are
//     ~-expanded at load (expandConfigPaths, the fs_roots tilde posture).
//   - BigScratchRoot ""     = no big-scratch root admitted
//   - CloseoutGate "warn"   = the gate observes, never blocks. WIRED
//     (issue #318): `meept worktree audit` reads it as the DEFAULT posture
//     when --mode is absent (cmd/meept/worktree.go), so the dumb
//     bare-`meept worktree audit` hook is config-driven; --mode is the
//     explicit override.
//   - PruneMergedWorktrees false
//   - ScratchMaxAgeDays 14  = ADVISORY / future-consumer (issue #318
//     disposition): validated and defaulted here, but its production
//     reader is the upcoming option-C hygiene worker
//     (plans/20261221-worktree-hygiene-worker-design.md). Until that
//     worker lands, changing this value has no runtime effect.
type HygieneConfig struct {
	WorktreeRoot         string   `json:"worktree_root"          json5:"worktree_root"          toml:"worktree_root"`
	ScratchRoots         []string `json:"scratch_roots"          json5:"scratch_roots"          toml:"scratch_roots"`
	BigScratchRoot       string   `json:"big_scratch_root"       json5:"big_scratch_root"       toml:"big_scratch_root"`
	CloseoutGate         string   `json:"closeout_gate"          json5:"closeout_gate"          toml:"closeout_gate"`
	PruneMergedWorktrees bool     `json:"prune_merged_worktrees" json5:"prune_merged_worktrees" toml:"prune_merged_worktrees"`
	ScratchMaxAgeDays    int      `json:"scratch_max_age_days"   json5:"scratch_max_age_days"   toml:"scratch_max_age_days"`
}

// DefaultHygieneConfig returns the shipped [hygiene] defaults (contract
// C1): the default block is inert — "warn" closeout gate observes without
// blocking, no extra scratch roots, 14-day scratch age — so an older
// installed home without the block behaves identically.
func DefaultHygieneConfig() HygieneConfig {
	return HygieneConfig{
		WorktreeRoot:         "",
		ScratchRoots:         nil,
		BigScratchRoot:       "",
		CloseoutGate:         "warn",
		PruneMergedWorktrees: false,
		ScratchMaxAgeDays:    14,
	}
}

// Validate rejects impossible [hygiene] values with NAMED errors (contract
// C1): closeout_gate must be one of off|warn|push — anything else fails
// config load naming the key and the offending value — and
// scratch_max_age_days must be >= 0. Called at the load boundary
// (finalizeLoadedConfig + LoadJSON5Config) and from ValidateAll at daemon
// boot, so a typo is a load/boot error, never a silently-ignored knob.
// The default block ("warn", 14) always passes, keeping valid configs
// byte-identical. Tilde-prefixed roots are ~-expanded by expandConfigPaths
// before consumers see them; per the fs_roots tilde posture this Validate
// does not reject non-tilde relative spellings (the resolution chain owns
// the fallback semantics).
func (c HygieneConfig) Validate() error {
	switch c.CloseoutGate {
	case "off", "warn", "push":
		// valid — keep
	default:
		return fmt.Errorf("hygiene.closeout_gate must be one of off|warn|push, got %q", c.CloseoutGate)
	}
	if c.ScratchMaxAgeDays < 0 {
		return fmt.Errorf("hygiene.scratch_max_age_days must be >= 0, got %d", c.ScratchMaxAgeDays)
	}
	return nil
}
