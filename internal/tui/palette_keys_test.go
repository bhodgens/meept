package tui

// palette_keys_test.go — pins the 2026-12-31 owner directive for the ctrl+x
// command palette: `ctrl+x s` opens the sessions home, `ctrl+x c` opens the
// sessions home with the left column in its collections lane, and the
// palette's configured keys are unique (the duplicate-key guard that would
// have caught the old 'c' collision, mirroring the GUI's keyIndex test).

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// TestPaletteKeysUnique mirrors ui/flutter_ui/test/widgets/
// command_palette_test.dart's duplicate-key guard: no two palette rows may
// share a key, and every row must carry a non-empty key unless its label is
// explicitly allow-listed as keyless.
func TestPaletteKeysUnique(t *testing.T) {
	// Labels allowed to render with an empty key (none today: every row is
	// either configured or a hardcoded literal key). Add a label here ONLY
	// with a comment explaining why a keyless row is intentional.
	keylessAllowed := map[string]bool{}

	m := CommandPaletteModal(DefaultStyles(), DefaultClientConfig())
	if len(m.items) == 0 {
		t.Fatal("command palette has no items")
	}
	seen := make(map[string]string, len(m.items))
	for _, it := range m.items {
		key := strings.ToLower(it.Key)
		if key == "" {
			if !keylessAllowed[it.Label] {
				t.Errorf("palette row %q has an empty key; configure it or allow-list the label", it.Label)
			}
			continue
		}
		if prev, dup := seen[key]; dup {
			t.Errorf("palette key %q is bound by two rows: %q and %q — first match wins in Modal.HandleKey, so the later row is dead", it.Key, prev, it.Label)
			continue
		}
		seen[key] = it.Label
	}
}

// TestPaletteKeysMapToDispatchActions catches a config field that is set to a
// key but never read by CommandPaletteModal (or vice versa): every configured
// key must appear on some palette row.
func TestPaletteKeysMapToDispatchActions(t *testing.T) {
	cfg := DefaultClientConfig()
	keys := cfg.Keybindings.CommandPalette
	m := CommandPaletteModal(DefaultStyles(), cfg)

	used := make(map[string]string, len(m.items))
	for _, it := range m.items {
		used[it.Key] = it.Label
	}
	fields := map[string]string{
		"view_chat":        keys.ViewChat,
		"view_collections": keys.ViewCollections,
		"view_tasks":       keys.ViewTasks,
		"view_queue":       keys.ViewQueue,
		"view_memory":      keys.ViewMemory,
		"view_plans":       keys.ViewPlans,
		"view_agents":      keys.ViewAgents,
		"view_overwatch":   keys.ViewOverwatch,
		"view_search":      keys.ViewSearch,
		"view_activity":    keys.ViewActivity,
		"view_kanban":      keys.ViewKanban,
		"new_session":      keys.NewSession,
		"rename_session":   keys.RenameSession,
		"projects":         keys.Projects,
		"memory_review":    keys.MemoryReview,
	}
	for field, key := range fields {
		if key == "" {
			t.Errorf("keybindings.command_palette.%s defaults to an empty key", field)
			continue
		}
		if _, ok := used[key]; !ok {
			t.Errorf("keybindings.command_palette.%s = %q has no palette row — the binding is unreachable", field, key)
		}
	}
}

// pressPaletteKey opens the palette on a fresh test app and sends one key,
// returning the resulting app.
func pressPaletteKey(t *testing.T, key string) *App {
	t.Helper()
	app := createTestApp()
	app.activeModal = ModalCommandPalette
	app.commandPalette.Show()
	msg := tea.KeyPressMsg{Code: rune(key[0]), Text: key}
	newModel, _ := app.Update(msg)
	return newModel.(*App)
}

// TestPaletteSessionsOpensSessionsHome: ctrl+x s lands on the sessions home
// (ViewChat) and leaves the column in its default sessions lane.
func TestPaletteSessionsOpensSessionsHome(t *testing.T) {
	app := pressPaletteKey(t, "s")
	if app.currentView != ViewChat {
		t.Errorf("ctrl+x s: view = %v, want ViewChat (sessions home)", app.currentView)
	}
	if app.activeModal != ModalNone {
		t.Error("ctrl+x s: palette should close after the key selects a row")
	}
	if lane := app.columnModel().Lane(); lane != "sessions" {
		t.Errorf("ctrl+x s: column lane = %q, want sessions", lane)
	}
}

// TestPaletteCollectionsOpensCollectionsLane: ctrl+x c lands on the sessions
// home with the left column switched to the collections lane, from any
// starting section.
func TestPaletteCollectionsOpensCollectionsLane(t *testing.T) {
	app := createTestApp()
	app.currentView = ViewPlans // start elsewhere so the switch is observable
	app.activeModal = ModalCommandPalette
	app.commandPalette.Show()
	newModel, _ := app.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	app = newModel.(*App)

	if app.currentView != ViewChat {
		t.Errorf("ctrl+x c: view = %v, want ViewChat (sessions home)", app.currentView)
	}
	if app.activeModal != ModalNone {
		t.Error("ctrl+x c: palette should close after the key selects a row")
	}
	if lane := app.columnModel().Lane(); lane != "collections" {
		t.Errorf("ctrl+x c: column lane = %q, want collections", lane)
	}

	// Repeating the command keeps the lane on collections (idempotent).
	app.activeModal = ModalCommandPalette
	app.commandPalette.Show()
	newModel, _ = app.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	if lane := newModel.(*App).columnModel().Lane(); lane != "collections" {
		t.Errorf("ctrl+x c twice: column lane = %q, want collections (idempotent)", lane)
	}
}

// TestPaletteNoOtherActionOnC pins that 'c' resolves to exactly one row
// (collections) — the collision the old chat row created.
func TestPaletteNoOtherActionOnC(t *testing.T) {
	m := CommandPaletteModal(DefaultStyles(), DefaultClientConfig())
	matches := 0
	for _, it := range m.items {
		if strings.EqualFold(it.Key, "c") {
			matches++
			if it.Label != "collections" {
				t.Errorf("palette key 'c' belongs to %q, want collections", it.Label)
			}
		}
	}
	if matches != 1 {
		t.Errorf("palette rows bound to 'c' = %d, want exactly 1 (collections)", matches)
	}
}
