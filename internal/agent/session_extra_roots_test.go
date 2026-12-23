//go:build gate_pending

package agent

// 20261221-worktree-hygiene TEST-GATE 00T (C2 scratch resolution chain).
// RED by design: sessionExtraRoots does not exist at HEAD (fence_stage.go
// still arms only the single sessionScratchRoot), so compiling under
// `-tags gate_pending` fails on undefined symbols, never on syntax.
// Excluded behind gate_pending (hygiene-config gate precedent,
// internal/config/hygiene_config_test.go; theme-variants before that); the
// implementing leaf (02-scratch-policy/04-jail-root-wiring T1) lifts the tag.
//
// Pinned contract [C2], exact signature:
//
//	func sessionExtraRoots(hygiene *config.HygieneConfig, sessionID,
//		projectPath, projectScratchOverride string) []string
//
// Ordered, deduped, all-absolute writable-root chain:
//  1. <MEEPT_HOME>/scratch/<sanitized sessionID> — the existing
//     sessionScratchAllowSet rule; an invalid or empty sessionID arms NO
//     session scratch entry (refusal, not substitution)
//  2. hygiene.ScratchRoots entries, in order, deduped against everything
//     earlier
//  3. hygiene.BigScratchRoot when non-empty
//  4. repo scratch: projectScratchOverride when non-empty, else
//     filepath.Join(projectPath, ".scratch"); empty projectPath AND empty
//     override arms NO repo scratch entry
//
// Entries arrive pre-expanded from config (expandConfigPaths), but the
// resolver handles a defensive "~" prefix: a tilde entry comes back
// absolute (home-joined), never "~"-prefixed. The function never returns
// duplicates and never mutates its inputs.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/config"
)

// gateExtraHome isolates MEEPT_HOME so the session scratch arm lands under a
// throwaway directory, and returns <home>/scratch/<sid> — the expected first
// chain entry for a valid sid.
func gateExtraHome(t *testing.T, sid string) (home, sessionScratch string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	sessionScratch = filepath.Join(home, "scratch", sid)
	return home, sessionScratch
}

// gateAssertRoots asserts got == want exactly (order included) and that got
// carries no duplicates.
func gateAssertRoots(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("sessionExtraRoots = %v (%d entries), want %v (%d entries)", got, len(got), want, len(want))
	}
	seen := map[string]bool{}
	for i, g := range got {
		if g != want[i] {
			t.Errorf("sessionExtraRoots[%d] = %q, want %q (full: %v)", i, g, want[i], got)
		}
		if seen[g] {
			t.Errorf("sessionExtraRoots contains duplicate %q (full: %v)", g, got)
		}
		seen[g] = true
		if !filepath.IsAbs(g) {
			t.Errorf("sessionExtraRoots[%d] = %q is not absolute", i, g)
		}
	}
}

// TestSessionExtraRootsOrderAndDedupe pins the [C2] resolution order and the
// never-duplicate rule. Given hygiene roots [a, b] plus a big root, no
// override; When resolved; Then [scratch/<id>, a, b, big, <project>/.scratch]
// in exactly that order, deduped (a repeated in config and duplicated as the
// big root still appears once).
func TestSessionExtraRootsOrderAndDedupe(t *testing.T) {
	sid := "gate-sess-1"
	_, sessionScratch := gateExtraHome(t, sid)

	rootA := filepath.Join(t.TempDir(), "scratch-a")
	rootB := filepath.Join(t.TempDir(), "scratch-b")
	bigRoot := filepath.Join(t.TempDir(), "big")
	projectPath := filepath.Join(t.TempDir(), "repo")

	t.Run("full ordered chain, no override", func(t *testing.T) {
		hyg := &config.HygieneConfig{
			ScratchRoots:   []string{rootA, rootB, rootA}, // rootA repeated in-config
			BigScratchRoot: rootA,                         // and duplicated as the big root
		}
		got := sessionExtraRoots(hyg, sid, projectPath, "")
		want := []string{
			sessionScratch,
			rootA,
			rootB,
			filepath.Join(projectPath, ".scratch"),
		}
		gateAssertRoots(t, got, want)
	})

	t.Run("big root distinct from config roots", func(t *testing.T) {
		hyg := &config.HygieneConfig{
			ScratchRoots:   []string{rootA, rootB},
			BigScratchRoot: bigRoot,
		}
		got := sessionExtraRoots(hyg, sid, projectPath, "")
		want := []string{
			sessionScratch,
			rootA,
			rootB,
			bigRoot,
			filepath.Join(projectPath, ".scratch"),
		}
		gateAssertRoots(t, got, want)
	})

	t.Run("config root duplicating the session scratch dedupes to first position", func(t *testing.T) {
		hyg := &config.HygieneConfig{
			ScratchRoots: []string{sessionScratch, rootB},
		}
		got := sessionExtraRoots(hyg, sid, projectPath, "")
		want := []string{
			sessionScratch, // once, first
			rootB,
			filepath.Join(projectPath, ".scratch"),
		}
		gateAssertRoots(t, got, want)
	})

	t.Run("invalid sessionID arms no session scratch entry", func(t *testing.T) {
		hyg := &config.HygieneConfig{ScratchRoots: []string{rootA}}
		got := sessionExtraRoots(hyg, "../evil", projectPath, "")
		want := []string{
			rootA,
			filepath.Join(projectPath, ".scratch"),
		}
		gateAssertRoots(t, got, want)
	})

	t.Run("empty sessionID arms no session scratch entry", func(t *testing.T) {
		hyg := &config.HygieneConfig{}
		got := sessionExtraRoots(hyg, "   ", projectPath, "")
		want := []string{
			filepath.Join(projectPath, ".scratch"),
		}
		gateAssertRoots(t, got, want)
	})

	t.Run("empty projectPath and no override arms no repo scratch entry", func(t *testing.T) {
		hyg := &config.HygieneConfig{}
		got := sessionExtraRoots(hyg, sid, "", "")
		want := []string{sessionScratch}
		gateAssertRoots(t, got, want)
	})

	t.Run("nil hygiene yields session scratch plus derived repo scratch", func(t *testing.T) {
		got := sessionExtraRoots(nil, sid, projectPath, "")
		want := []string{
			sessionScratch,
			filepath.Join(projectPath, ".scratch"),
		}
		gateAssertRoots(t, got, want)
	})

	t.Run("defensive tilde entry comes back absolute under home", func(t *testing.T) {
		home, _ := gateExtraHome(t, sid)
		hyg := &config.HygieneConfig{ScratchRoots: []string{"~/gate-extra"}}
		got := sessionExtraRoots(hyg, sid, "", "")
		homeDir, err := os.UserHomeDir()
		if err != nil {
			t.Fatalf("os.UserHomeDir: %v", err)
		}
		want := []string{
			sessionScratch,
			filepath.Join(homeDir, "gate-extra"),
		}
		gateAssertRoots(t, got, want)
		if filepath.IsAbs(home) && len(got) > 1 && got[1] == "~/gate-extra" {
			t.Errorf("tilde entry survived unexpanded: %q", got[1])
		}
	})
}

// TestSessionExtraRootsOverrideReplaces pins the override precedence: a
// non-empty projectScratchOverride REPLACES the derived <project>/.scratch
// entry — the derived path is absent and the override is present (absolute)
// in the repo-scratch position (last).
func TestSessionExtraRootsOverrideReplaces(t *testing.T) {
	sid := "gate-sess-2"
	_, sessionScratch := gateExtraHome(t, sid)

	rootA := filepath.Join(t.TempDir(), "scratch-a")
	projectPath := filepath.Join(t.TempDir(), "repo")
	override := filepath.Join(t.TempDir(), "override-scratch")

	t.Run("override present, derived repo scratch absent", func(t *testing.T) {
		hyg := &config.HygieneConfig{ScratchRoots: []string{rootA}}
		got := sessionExtraRoots(hyg, sid, projectPath, override)
		want := []string{
			sessionScratch,
			rootA,
			override,
		}
		gateAssertRoots(t, got, want)
		for _, g := range got {
			if g == filepath.Join(projectPath, ".scratch") {
				t.Errorf("derived repo scratch %q must be absent when an override is set (got %v)", g, got)
			}
		}
	})

	t.Run("empty override falls back to derived repo scratch", func(t *testing.T) {
		hyg := &config.HygieneConfig{}
		got := sessionExtraRoots(hyg, sid, projectPath, "")
		want := []string{
			sessionScratch,
			filepath.Join(projectPath, ".scratch"),
		}
		gateAssertRoots(t, got, want)
	})

	t.Run("override duplicating a config root still dedupes", func(t *testing.T) {
		hyg := &config.HygieneConfig{ScratchRoots: []string{rootA}}
		got := sessionExtraRoots(hyg, sid, projectPath, rootA)
		want := []string{
			sessionScratch,
			rootA, // once
		}
		gateAssertRoots(t, got, want)
	})
}
