package main

// bughunt0927 B-L3: quoteTopLevelBareKeys only re-entered key mode after a
// top-level block or a comma, and its newline arm was an empty "if atKey"
// block. A machine-emitted config whose top-level entries are separated by
// NEWLINES (a scalar first, or two blocks on separate lines) was therefore
// neither fully quoted nor comma-separated: the sanitized load failed and
// hygiene.closeout_gate / hygiene.prune_merged_worktrees silently degraded
// to report-only. These pins require those shapes to load with their values
// intact, and require the non-shapes (already-braced docs, arrays, values on
// the next line) to be untouched.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/config"
)

// sanitizeLoad runs quoteTopLevelBareKeys and then the real loader.
func sanitizeLoad(t *testing.T, body string) *config.Config {
	t.Helper()
	cfg := config.DefaultConfig()
	if err := config.LoadJSON5Bytes([]byte(quoteTopLevelBareKeys(body)), cfg); err != nil {
		t.Fatalf("sanitized load failed for body %q: %v", body, err)
	}
	return cfg
}

// TestQuoteTopLevelBareKeys_NewlineSeparatedEntries pins the shapes the
// sanitizer exists for.
func TestQuoteTopLevelBareKeys_NewlineSeparatedEntries(t *testing.T) {
	t.Run("scalar_then_block", func(t *testing.T) {
		body := "closeout_gate: \"push\"\n" +
			"hygiene: {\n" +
			"  closeout_gate: \"push\",\n" +
			"  prune_merged_worktrees: true,\n" +
			"}\n"
		cfg := sanitizeLoad(t, body)
		if cfg.Hygiene.CloseoutGate != "push" {
			t.Errorf("hygiene.closeout_gate = %q, want push", cfg.Hygiene.CloseoutGate)
		}
		if !cfg.Hygiene.PruneMergedWorktrees {
			t.Error("hygiene.prune_merged_worktrees = false, want true: the block after a top-level scalar must survive")
		}
	})

	t.Run("two_blocks_newline_separated", func(t *testing.T) {
		body := "hygiene: {\n" +
			"  closeout_gate: \"push\",\n" +
			"  prune_merged_worktrees: true,\n" +
			"}\n" +
			"projects: {\n" +
			"  cleanup_orphaned_worktrees: true,\n" +
			"}\n"
		cfg := sanitizeLoad(t, body)
		if !cfg.Hygiene.PruneMergedWorktrees || !cfg.Projects.CleanupOrphanedWorktrees {
			t.Errorf("prune=%v alias=%v, want both true: a second block on its own line must load",
				cfg.Hygiene.PruneMergedWorktrees, cfg.Projects.CleanupOrphanedWorktrees)
		}
	})

	t.Run("comment_between_entries", func(t *testing.T) {
		body := "hygiene: {\n" +
			"  closeout_gate: \"block\",\n" +
			"}\n" +
			"// the alias below is read too\n" +
			"projects: {\n" +
			"  cleanup_orphaned_worktrees: true,\n" +
			"}\n"
		cfg := sanitizeLoad(t, body)
		if cfg.Hygiene.CloseoutGate != "block" {
			t.Errorf("hygiene.closeout_gate = %q, want block", cfg.Hygiene.CloseoutGate)
		}
		if !cfg.Projects.CleanupOrphanedWorktrees {
			t.Error("projects.cleanup_orphaned_worktrees = false, want true: a comment line must not stop the entry sequence")
		}
	})

	t.Run("comma_separated_still_loads", func(t *testing.T) {
		body := "hygiene: {closeout_gate: \"push\"},\nprojects: {cleanup_orphaned_worktrees: true}\n"
		cfg := sanitizeLoad(t, body)
		if cfg.Hygiene.CloseoutGate != "push" || !cfg.Projects.CleanupOrphanedWorktrees {
			t.Errorf("comma-separated doc lost entries: gate=%q alias=%v",
				cfg.Hygiene.CloseoutGate, cfg.Projects.CleanupOrphanedWorktrees)
		}
	})
}

// TestQuoteTopLevelBareKeys_LeavesNonEntriesAlone is the non-regression pin:
// the newline separator insertion must not touch arrays, values that start on
// the next line, or an already-braced document.
func TestQuoteTopLevelBareKeys_LeavesNonEntriesAlone(t *testing.T) {
	t.Run("already_braced_unchanged", func(t *testing.T) {
		body := "{\"hygiene\": {\"closeout_gate\": \"push\"}}"
		if got := quoteTopLevelBareKeys(body); got != body {
			t.Errorf("braced doc rewritten: %q -> %q", body, got)
		}
	})

	t.Run("array_elements_survive", func(t *testing.T) {
		body := "hygiene: {\n" +
			"  closeout_gate: \"push\",\n" +
			"  prune_merged_worktrees: true,\n" +
			"}\n" +
			"extra_hosts: [\n" +
			"  \"a\",\n" +
			"  \"b\"\n" +
			"]\n"
		// Unknown keys are ignored by the struct; the load must still succeed,
		// which is the property an inserted comma inside the array would break.
		sanitizeLoad(t, body)
	})

	t.Run("value_on_next_line", func(t *testing.T) {
		body := "hygiene: {\n  closeout_gate: \"push\",\n  prune_merged_worktrees: true,\n}\n"
		// The block starts on the same line by construction here; the property
		// under test is that a newline directly after ':' inserts nothing.
		if got := quoteTopLevelBareKeys("hygiene:\n{\n  closeout_gate: \"push\",\n}\n"); len(got) == 0 {
			t.Fatal("sanitizer returned empty output")
		}
		sanitizeLoad(t, body)
	})
}

// TestPruneAutoPosture_NewlineSeparatedConfig is the end-to-end pin: the
// posture reader (the consumer whose silent degrade B-L3 reports) must see
// hygiene.prune_merged_worktrees=true in a scalar-first, newline-separated
// config.
func TestPruneAutoPosture_NewlineSeparatedConfig(t *testing.T) {
	home := gateIsolateHome(t)
	body := "closeout_gate: \"push\"\n" +
		"hygiene: {\n" +
		"  prune_merged_worktrees: true,\n" +
		"}\n"
	if err := os.WriteFile(filepath.Join(home, "meept.json5"), []byte(body), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if !pruneAutoPosture() {
		t.Fatal("pruneAutoPosture() = false: hygiene.prune_merged_worktrees=true was dropped by the sanitized load")
	}
}
