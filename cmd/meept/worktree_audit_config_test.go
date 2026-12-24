package main

// Issue #318 pins: with hygiene.closeout_gate=push in the isolated
// MEEPT_HOME config and NO --mode flag, a merged-present fixture exits 1
// (config-driven default posture, keeping the hook dumb); an explicit
// --mode off overrides the config (flag wins); no config file at all
// degrades to warn (exit 0).

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// gate318WriteConfig writes a hygiene block into the isolated MEEPT_HOME
// prepared by gateIsolateHome, in the machine-emitted top-level-bare-key
// shape the sanitized load path exists for.
func gate318WriteConfig(t *testing.T, home, body string) {
	t.Helper()
	cfg := "hygiene: {\n  " + body + "\n}\n"
	if err := os.WriteFile(filepath.Join(home, "meept.json5"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestWorktreeAuditConfigDefaultPosture pins the config-driven default:
// bare `meept worktree audit` (no --mode) reads hygiene.closeout_gate.
func TestWorktreeAuditConfigDefaultPosture(t *testing.T) {
	t.Run("config_push_exits_one_on_merged_present", func(t *testing.T) {
		home := gateIsolateHome(t)
		gate318WriteConfig(t, home, "closeout_gate: \"push\"")

		repo := gateInitRepo(t)
		wt := gateAddWorktree(t, repo, "cfg-push")
		gateMakeMerged(t, repo, wt, "cfg-push")

		var stdout bytes.Buffer
		// No --mode flag: the default posture must come from config.
		if code := runWorktreeAudit([]string{"audit", "--repo", repo}, &stdout, gateNoLive); code != 1 {
			t.Fatalf("audit with config closeout_gate=push, no --mode, merged-present fixture: exit = %d, want 1; stdout=%q", code, stdout.String())
		}
	})

	t.Run("explicit_mode_off_overrides_config_push", func(t *testing.T) {
		home := gateIsolateHome(t)
		gate318WriteConfig(t, home, "closeout_gate: \"push\"")

		repo := gateInitRepo(t)
		wt := gateAddWorktree(t, repo, "cfg-off")
		gateMakeMerged(t, repo, wt, "cfg-off")

		var stdout bytes.Buffer
		if code := runWorktreeAudit([]string{"audit", "--repo", repo, "--mode", "off"}, &stdout, gateNoLive); code != 0 {
			t.Fatalf("audit --mode off with config closeout_gate=push: exit = %d, want 0 (flag overrides config)", code)
		}
	})

	t.Run("no_config_degrades_to_warn", func(t *testing.T) {
		_ = gateIsolateHome(t) // empty home: no config file at all

		repo := gateInitRepo(t)
		wt := gateAddWorktree(t, repo, "cfg-warn")
		gateMakeMerged(t, repo, wt, "cfg-warn")

		var stdout bytes.Buffer
		if code := runWorktreeAudit([]string{"audit", "--repo", repo}, &stdout, gateNoLive); code != 0 {
			t.Fatalf("audit with no config (default warn): exit = %d, want 0; stdout=%q", code, stdout.String())
		}
		if !bytes.Contains(stdout.Bytes(), []byte("merged-present")) {
			t.Fatalf("warn posture must still print violations, got %q", stdout.String())
		}
	})
}
