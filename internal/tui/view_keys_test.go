package tui

// TUI shell gate — plans/20261219-gui-rail-shell/05-tui/00T-tui-gate.md (2).
//
// 2026-12-31 contract delta (plans/20261231-rail-shell-theme-parity, master
// C5): the rail shrinks from seven rows to six — the separate sessions
// section is retired, the chat row (key c) carries the label "sessions", and
// the sessions key is unbound.
//
// Pins TUI-C2: the six rail sections in shared order, with keys read from
// clientConfig.Keybindings.CommandPalette (never a literal), the owner remap
// (projects -> p, view_plans -> l, view_overwatch -> o), the collision rule,
// the palette-only views, and the key reference surface.
//
// RED state today: leaf 05-02 has not landed, so `ViewOverwatch` (the
// CommandPaletteKeys field and the ViewType constant) is missing and
// `railSection`/`railSections` do not exist; this file fails at COMPILE.
// Leaf 05-02 (overwatch view + key parity) implements them and lifts the tag.
//
// Gate assumptions recorded in the leaf report:
//   * `railSections(cfg)` is the config-driven rail model: ordered (action,
//     key) pairs. Action ids are the TUI-C2 config names (view_chat ...).
//   * the key reference surface is the command palette (`ctrl+x`), the one
//     key list the TUI already builds from config; it must list all six
//     rail sections plus the palette-only views.

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// railOrder is TUI-C2's shared section order (same order as the GUI rail),
// minus the retired sessions section (C5: six rows).
var railActions = []string{
	"view_chat",
	"view_plans",
	"view_tasks",
	"view_agents",
	"view_overwatch",
	"view_queue",
}

// TestTUIViewKeys pins the defaults and proves the rail is config-driven.
func TestTUIViewKeys(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		sections := railSections(DefaultClientConfig())
		if len(sections) != 6 {
			t.Fatalf("rail sections = %d, want 6 (C5: chat plans tasks agents overwatch queue)", len(sections))
		}

		wantKeys := []string{"s", "l", "t", "e", "o", "q"}
		for i, s := range sections {
			if s.Action != railActions[i] {
				t.Errorf("rail[%d].Action = %q, want %q (order: chat plans tasks agents overwatch queue)", i, s.Action, railActions[i])
			}
			if s.Key != wantKeys[i] {
				t.Errorf("rail[%d] (%s) key = %q, want %q", i, s.Action, s.Key, wantKeys[i])
			}
		}
	})

	t.Run("view enum order", func(t *testing.T) {
		// TUI-C2: ViewOverwatch is added after ViewAgents, keeping the
		// palette-only views (ViewActivity, ViewKanban) last.
		if !(ViewAgents < ViewOverwatch && ViewOverwatch < ViewActivity) {
			t.Errorf("ViewOverwatch must sit after ViewAgents and before ViewActivity in ViewType (TUI-C2)")
		}
	})

	t.Run("custom bindings drive the rail", func(t *testing.T) {
		cfg := DefaultClientConfig()
		cp := &cfg.Keybindings.CommandPalette
		cp.ViewChat = "1"
		cp.ViewPlans = "2"
		cp.ViewTasks = "3"
		cp.ViewAgents = "4"
		cp.ViewOverwatch = "5"
		cp.ViewQueue = "6"

		sections := railSections(cfg)
		if len(sections) != 6 {
			t.Fatalf("rail sections = %d, want 6", len(sections))
		}
		want := []string{"1", "2", "3", "4", "5", "6"}
		for i, s := range sections {
			if s.Key != want[i] {
				t.Errorf("rail[%d] (%s) key = %q, want %q read from clientConfig; a hard-coded rail cannot follow a custom binding", i, s.Action, s.Key, want[i])
			}
		}
	})
}

// TestTUIKeyRemap pins the owner remap literally, so a later edit cannot
// silently undo the swap (TUI-C2: projects moved from o to p so overwatch
// could take o; plans moved from p to l, which was free).
func TestTUIKeyRemap(t *testing.T) {
	cp := DefaultClientConfig().Keybindings.CommandPalette

	if cp.Projects != "p" {
		t.Errorf("projects key = %q, want \"p\" (TUI-C2 owner remap)", cp.Projects)
	}
	if cp.ViewPlans != "l" {
		t.Errorf("view_plans key = %q, want \"l\" (TUI-C2: 'l' reads as plan)", cp.ViewPlans)
	}
	if cp.ViewOverwatch != "o" {
		t.Errorf("view_overwatch key = %q, want \"o\" (TUI-C2: new binding)", cp.ViewOverwatch)
	}
	// 2026-12-31 owner directive: ctrl+x s = sessions, ctrl+x c =
	// collections (the "c" chat key moved to the collections lane).
	if cp.ViewChat != "s" {
		t.Errorf("view_chat key = %q, want \"s\" (2026-12-31 directive: ctrl+x s opens sessions)", cp.ViewChat)
	}
	if cp.ViewCollections != "c" {
		t.Errorf("view_collections key = %q, want \"c\" (2026-12-31 directive: ctrl+x c opens collections)", cp.ViewCollections)
	}
}

// TestTUIKeyCollisions pins the collision rule: six rail actions, six
// distinct letters, none of them equal to a palette-only or chrome binding.
func TestTUIKeyCollisions(t *testing.T) {
	reserved := []string{"m", "a", "b", "y", "n", "r", "v", "/"}

	sections := railSections(DefaultClientConfig())
	if len(sections) != 6 {
		t.Fatalf("rail sections = %d, want 6", len(sections))
	}

	seen := make(map[string]string, len(sections))
	for _, s := range sections {
		if utf8.RuneCountInString(s.Key) != 1 {
			t.Errorf("rail action %s key = %q, want a single letter", s.Action, s.Key)
			continue
		}
		if r := []rune(s.Key)[0]; !unicode.IsLetter(r) {
			t.Errorf("rail action %s key = %q, want a letter", s.Action, s.Key)
		}
		if prev, dup := seen[s.Key]; dup {
			t.Errorf("rail keys collide: %s and %s both bind %q", prev, s.Action, s.Key)
		}
		seen[s.Key] = s.Action
		for _, r := range reserved {
			if s.Key == r {
				t.Errorf("rail action %s key %q collides with a reserved binding (TUI-C2: none of m a b y n r v /)", s.Action, s.Key)
			}
		}
	}
	if len(seen) != 6 {
		t.Errorf("distinct rail keys = %d, want 6", len(seen))
	}
}

// TestTUIUnboundViews pins that memory, search, activity and kanban stay
// palette-reachable and get no rail slot (TUI-C2).
func TestTUIUnboundViews(t *testing.T) {
	cfg := DefaultClientConfig()
	cp := cfg.Keybindings.CommandPalette

	if cp.ViewMemory != "m" {
		t.Errorf("view_memory key = %q, want \"m\"", cp.ViewMemory)
	}
	if cp.ViewActivity != "a" {
		t.Errorf("view_activity key = %q, want \"a\"", cp.ViewActivity)
	}
	if cp.ViewKanban != "b" {
		t.Errorf("view_kanban key = %q, want \"b\"", cp.ViewKanban)
	}

	// Reachable from the key reference surface, with the documented letter.
	paletteOnly := []struct {
		label string
		key   string
	}{
		{"memory", "m"},
		{"search", "/"},
		{"activity view", "a"},
		{"kanban board", "b"},
	}
	items := CommandPaletteModal(DefaultStyles(), DefaultClientConfig()).items
	for _, want := range paletteOnly {
		found := false
		for _, item := range items {
			if strings.EqualFold(item.Label, want.label) && item.Key == want.key {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("command palette has no %q entry bound to %q; palette-only views must stay reachable", want.label, want.key)
		}
	}

	// And none of those letters holds a rail slot.
	for _, s := range railSections(cfg) {
		switch s.Key {
		case "m", "a", "b", "/":
			t.Errorf("rail action %s binds %q, which belongs to a palette-only view (TUI-C2)", s.Action, s.Key)
		}
	}
}

// TestTUIHelpListsAllKeys pins that the key reference lists all six section
// keys READ FROM CONFIG (a custom binding set must appear verbatim). The
// palette labels follow the rail labels: the chat rail row is labelled
// "sessions", so its palette row is too (2026-12-31 directive: ctrl+x s).
func TestTUIHelpListsAllKeys(t *testing.T) {
	cfg := DefaultClientConfig()
	cp := &cfg.Keybindings.CommandPalette
	cp.ViewChat = "1"
	cp.ViewPlans = "2"
	cp.ViewTasks = "3"
	cp.ViewAgents = "4"
	cp.ViewOverwatch = "5"
	cp.ViewQueue = "6"

	items := CommandPaletteModal(DefaultStyles(), cfg).items

	// rail action -> the palette row label that must carry its key.
	railLabels := map[string]string{
		"view_chat":      "sessions",
		"view_plans":     "plans",
		"view_tasks":     "tasks",
		"view_agents":    "agents",
		"view_overwatch": "overwatch",
		"view_queue":     "queue",
	}

	for _, s := range railSections(cfg) {
		label, ok := railLabels[s.Action]
		if !ok {
			t.Errorf("no palette label mapping for rail action %s — extend railLabels", s.Action)
			continue
		}
		found := false
		for _, item := range items {
			if item.Key == s.Key && strings.EqualFold(item.Label, label) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("key reference has no row for %s (label %q, key %q): all six section keys must be listed and read from config", s.Action, label, s.Key)
		}
	}
}
