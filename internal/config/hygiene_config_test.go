package config

// 20261221-worktree-hygiene TEST-GATE 00T (C1 hygiene config block). RED by
// design: HygieneConfig and the cfg.Hygiene block do not exist at HEAD, so
// compiling under `-tags gate_pending` fails on undefined symbols, never on
// syntax. Excluded behind gate_pending (theme-variants precedent; sibling
// cmd/meept/worktree_prune_test.go in this campaign); the implementing leaf
// lifts the tag.
//
// Pinned contract [C1]: new config block `hygiene` in internal/config with
// struct HygieneConfig { WorktreeRoot string; ScratchRoots []string;
// BigScratchRoot string; CloseoutGate string; PruneMergedWorktrees bool;
// ScratchMaxAgeDays int }. Defaults: CloseoutGate="warn", BigScratchRoot="",
// ScratchMaxAgeDays=14, ScratchRoots empty, WorktreeRoot="".
// Validation: CloseoutGate must be off|warn|push (anything else = named
// error at load); ScratchMaxAgeDays >= 0; scratch roots may be
// tilde-prefixed (expanded at load).
//
// Fixtures: JSON5 bodies written to t.TempDir() and loaded through the real
// Load path so defaults/validation/expansion are exercised at the load
// boundary. Nothing touches the real ~/.meept.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// gateHygieneLoad loads the given JSON5 body via Load (temp file only).
func gateHygieneLoad(t *testing.T, body string) *Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "meept.json5")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return cfg
}

// TestHygieneConfigDefaults pins the [C1] default posture exactly.
// Given default config; When loaded; Then CloseoutGate=="warn",
// BigScratchRoot=="", ScratchMaxAgeDays==14, ScratchRoots empty,
// WorktreeRoot=="" (PruneMergedWorktrees zero-false).
func TestHygieneConfigDefaults(t *testing.T) {
	cfg := gateHygieneLoad(t, "{}")
	h := cfg.Hygiene

	if h.CloseoutGate != "warn" {
		t.Errorf("CloseoutGate = %q, want %q", h.CloseoutGate, "warn")
	}
	if h.BigScratchRoot != "" {
		t.Errorf("BigScratchRoot = %q, want empty", h.BigScratchRoot)
	}
	if h.ScratchMaxAgeDays != 14 {
		t.Errorf("ScratchMaxAgeDays = %d, want 14", h.ScratchMaxAgeDays)
	}
	if len(h.ScratchRoots) != 0 {
		t.Errorf("ScratchRoots = %v, want empty", h.ScratchRoots)
	}
	if h.WorktreeRoot != "" {
		t.Errorf("WorktreeRoot = %q, want empty", h.WorktreeRoot)
	}
	if h.PruneMergedWorktrees {
		t.Errorf("PruneMergedWorktrees = true, want zero-false default")
	}
}

// TestHygieneConfigValidation pins the [C1] load-boundary validation:
// off|warn|push are the only legal closeout_gate values (anything else is a
// NAMED error at load), ScratchMaxAgeDays must be >= 0, and tilde-prefixed
// scratch roots are expanded at load so every consumer sees an absolute
// path.
func TestHygieneConfigValidation(t *testing.T) {
	t.Run("bad closeout_gate fails load, named", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "meept.json5")
		body := `{ hygiene: { closeout_gate: "bogus" } }`
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		_, err := Load(path)
		if err == nil {
			t.Fatalf("Load with hygiene.closeout_gate=\"bogus\": want named error, got nil")
		}
		msg := err.Error()
		if !strings.Contains(msg, "closeout_gate") {
			t.Errorf("error %q does not name closeout_gate", msg)
		}
		if !strings.Contains(msg, "bogus") {
			t.Errorf("error %q does not name the offending value \"bogus\"", msg)
		}
	})

	t.Run("negative scratch_max_age_days rejected, named", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "meept.json5")
		body := `{ hygiene: { scratch_max_age_days: -1 } }`
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		_, err := Load(path)
		if err == nil {
			t.Fatalf("Load with hygiene.scratch_max_age_days=-1: want named error, got nil")
		}
		msg := err.Error()
		if !strings.Contains(msg, "scratch_max_age_days") {
			t.Errorf("error %q does not name scratch_max_age_days", msg)
		}
	})

	t.Run("scratch roots tilde-expanded at load", func(t *testing.T) {
		// Pin the environment the assertion depends on: expandPath
		// redirects ~/<DefaultHomeRel> paths to $MEEPT_HOME when set, so
		// an inherited MEEPT_HOME would send the fixture elsewhere and
		// the os.UserHomeDir() prefix assert below would flake. Empty
		// string = unset for expandPath (config.go).
		t.Setenv("MEEPT_HOME", "")
		cfg := gateHygieneLoad(t, `{ hygiene: { scratch_roots: ["~/.meept/scratch2"] } }`)
		if len(cfg.Hygiene.ScratchRoots) != 1 {
			t.Fatalf("ScratchRoots = %v, want 1 entry", cfg.Hygiene.ScratchRoots)
		}
		got := cfg.Hygiene.ScratchRoots[0]
		if strings.HasPrefix(got, "~") {
			t.Errorf("ScratchRoots[0] = %q still tilde-prefixed; not expanded at load", got)
		}
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatalf("os.UserHomeDir: %v", err)
		}
		if !strings.HasPrefix(got, home) {
			t.Errorf("ScratchRoots[0] = %q, want expansion under home %q", got, home)
		}
	})
}

// TestHygieneConfig_LoadTOMLWired pins the legacy TOML load path binding
// for the [hygiene] block (TestEvolverPlanDir_LoadTOMLWired pattern):
// go-toml binds by toml tags, not json tags, so every HygieneConfig field
// must carry one. Before the tags landed, a TOML [hygiene] section bound
// NOTHING — defaults won, Validate passed, and a typo never errored,
// breaking contract C1 ("a typo is a load/boot error").
func TestHygieneConfig_LoadTOMLWired(t *testing.T) {
	t.Run("bogus closeout_gate fails TOML load, named", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "meept.toml")
		body := `[hygiene]
closeout_gate = "bogus"
`
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		_, err := Load(path)
		if err == nil {
			t.Fatalf("TOML Load with hygiene.closeout_gate=\"bogus\": want named error, got nil (toml tag missing? binding dropped?)")
		}
		msg := err.Error()
		if !strings.Contains(msg, "closeout_gate") || !strings.Contains(msg, "bogus") {
			t.Errorf("error %q does not name hygiene.closeout_gate and the offending value", msg)
		}
	})

	t.Run("valid TOML hygiene block binds", func(t *testing.T) {
		t.Setenv("MEEPT_HOME", "") // expandPath tilde posture; see subtest above
		path := filepath.Join(t.TempDir(), "meept.toml")
		body := `[hygiene]
worktree_root = "~/.meept/wt"
scratch_roots = ["/tmp/scratch-a", "/tmp/scratch-b"]
big_scratch_root = "/tmp/big"
closeout_gate = "push"
prune_merged_worktrees = true
scratch_max_age_days = 7
`
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("TOML Load: %v", err)
		}
		h := cfg.Hygiene
		if h.CloseoutGate != "push" {
			t.Errorf("CloseoutGate = %q, want \"push\"", h.CloseoutGate)
		}
		if h.WorktreeRoot == "" || !filepath.IsAbs(h.WorktreeRoot) {
			t.Errorf("WorktreeRoot = %q, want ~-expanded absolute path", h.WorktreeRoot)
		}
		if h.BigScratchRoot != "/tmp/big" {
			t.Errorf("BigScratchRoot = %q, want \"/tmp/big\"", h.BigScratchRoot)
		}
		if len(h.ScratchRoots) != 2 || h.ScratchRoots[0] != "/tmp/scratch-a" {
			t.Errorf("ScratchRoots = %v, want 2 bound entries", h.ScratchRoots)
		}
		if !h.PruneMergedWorktrees {
			t.Errorf("PruneMergedWorktrees = false, want true bound from TOML bool")
		}
		if h.ScratchMaxAgeDays != 7 {
			t.Errorf("ScratchMaxAgeDays = %d, want 7", h.ScratchMaxAgeDays)
		}
	})
}
