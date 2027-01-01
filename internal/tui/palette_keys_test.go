package tui

// palette_keys_test.go — pins the 2026-12-31 owner directive for the ctrl+x
// command palette: `ctrl+x s` opens the sessions home, `ctrl+x c` opens the
// sessions home with the left column in its collections lane, and the
// palette's configured keys are unique (the duplicate-key guard that would
// have caught the old 'c' collision, mirroring the GUI's keyIndex test).

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// paletteKeyConflicts returns the duplicate/empty-key problems for the palette
// built from cfg. Kept config-parameterised so tests can run the guard over a
// fully populated / remapped config (C-05), not only DefaultClientConfig.
func paletteKeyConflicts(cfg *ClientConfig) []string {
	// Labels allowed to render with an empty key (none today: every row is
	// driven by a config field). Add a label here ONLY with a comment
	// explaining why a keyless row is intentional.
	keylessAllowed := map[string]bool{}

	var errs []string
	m := CommandPaletteModal(DefaultStyles(), cfg)
	if len(m.items) == 0 {
		return []string{"command palette has no items"}
	}
	seen := make(map[string]string, len(m.items))
	for _, it := range m.items {
		key := strings.ToLower(it.Key)
		if key == "" {
			if !keylessAllowed[it.Label] {
				errs = append(errs, fmt.Sprintf("palette row %q has an empty key; configure it or allow-list the label", it.Label))
			}
			continue
		}
		if prev, dup := seen[key]; dup {
			errs = append(errs, fmt.Sprintf("palette key %q is bound by two rows: %q and %q — first match wins in Modal.HandleKey, so the later row is dead", it.Key, prev, it.Label))
			continue
		}
		seen[key] = it.Label
	}
	return errs
}

// TestPaletteKeysUnique mirrors ui/flutter_ui/test/widgets/
// command_palette_test.dart's duplicate-key guard: no two palette rows may
// share a key, and every row must carry a non-empty key unless its label is
// explicitly allow-listed as keyless.
func TestPaletteKeysUnique(t *testing.T) {
	if errs := paletteKeyConflicts(DefaultClientConfig()); len(errs) > 0 {
		for _, e := range errs {
			t.Error(e)
		}
	}
}

// TestPaletteKeysPopulatedConfig runs the uniqueness guard over a config with
// EVERY CommandPaletteKeys field explicitly populated to a distinct key (C-05):
// the default config alone cannot catch a hardcoded literal shadowing a
// configured binding.
func TestPaletteKeysPopulatedConfig(t *testing.T) {
	cfg := DefaultClientConfig()
	cp := &cfg.Keybindings.CommandPalette
	assignments := []struct {
		field string
		dst   *string
		key   string
	}{
		{"view_chat", &cp.ViewChat, "1"},
		{"view_collections", &cp.ViewCollections, "2"},
		{"view_users", &cp.ViewUsers, "3"},
		{"view_intake", &cp.ViewIntake, "4"},
		{"view_find", &cp.ViewFind, "5"},
		{"view_tasks", &cp.ViewTasks, "6"},
		{"view_queue", &cp.ViewQueue, "7"},
		{"view_memory", &cp.ViewMemory, "8"},
		{"view_plans", &cp.ViewPlans, "9"},
		{"view_agents", &cp.ViewAgents, "0"},
		{"view_overwatch", &cp.ViewOverwatch, "k"},
		{"view_search", &cp.ViewSearch, "j"},
		{"view_activity", &cp.ViewActivity, "x"},
		{"view_kanban", &cp.ViewKanban, "y"},
		{"new_session", &cp.NewSession, "z"},
		{"rename_session", &cp.RenameSession, "w"},
		{"projects", &cp.Projects, "d"},
		{"memory_review", &cp.MemoryReview, "g"},
	}
	used := make(map[string]string, len(assignments))
	for _, a := range assignments {
		if a.key == "" {
			t.Fatalf("test setup: empty key for %s", a.field)
		}
		if prev, dup := used[a.key]; dup {
			t.Fatalf("test setup: duplicate key %q for %s and %s", a.key, prev, a.field)
		}
		used[a.key] = a.field
		*a.dst = a.key
	}

	if errs := paletteKeyConflicts(cfg); len(errs) > 0 {
		t.Fatalf("fully populated config has palette key conflicts: %v", errs)
	}
	m := CommandPaletteModal(DefaultStyles(), cfg)
	found := make(map[string]bool, len(m.items))
	for _, it := range m.items {
		found[it.Key] = true
	}
	for _, a := range assignments {
		if !found[a.key] {
			t.Errorf("keybindings.command_palette.%s = %q has no palette row — the configured binding is shadowed/unreachable", a.field, a.key)
		}
	}
}

// TestPaletteRemapDoesNotShadow pins the C-05 shadowing fix: the u/i/f rows are
// config fields, so remapping a field onto the old literal key no longer gets
// silently shadowed by a hardcoded row, and a true collision is caught by the
// uniqueness guard.
func TestPaletteRemapDoesNotShadow(t *testing.T) {
	t.Run("remap onto old literal is not shadowed", func(t *testing.T) {
		cfg := DefaultClientConfig()
		cp := &cfg.Keybindings.CommandPalette
		cp.ViewUsers = "w" // move users off its old literal
		cp.ViewTasks = "u" // reuse the vacated literal

		if errs := paletteKeyConflicts(cfg); len(errs) > 0 {
			t.Fatalf("remap must remain conflict-free: %v", errs)
		}
		m := CommandPaletteModal(DefaultStyles(), cfg)
		byKey := make(map[string]string, len(m.items))
		for _, it := range m.items {
			byKey[it.Key] = it.Label
		}
		if byKey["u"] != "tasks" {
			t.Errorf("palette key 'u' -> %q, want tasks (configured remap must own the key)", byKey["u"])
		}
		if byKey["w"] != "users" {
			t.Errorf("palette key 'w' -> %q, want users (users must follow view_users)", byKey["w"])
		}
	})

	t.Run("true collision is detected", func(t *testing.T) {
		cfg := DefaultClientConfig()
		cp := &cfg.Keybindings.CommandPalette
		cp.ViewTasks = "i" // collides with the default view_intake key

		if errs := paletteKeyConflicts(cfg); len(errs) == 0 {
			t.Fatal("remapping view_tasks onto 'i' must be reported as a palette key collision")
		}
	})
}

// TestPaletteDefaultHardcodedRowsNowConfigurable pins that the former literal
// rows default to the same keys the manifest advertises (u/i/f).
func TestPaletteDefaultHardcodedRowsNowConfigurable(t *testing.T) {
	cp := DefaultClientConfig().Keybindings.CommandPalette
	if cp.ViewUsers != "u" {
		t.Errorf("view_users default = %q, want \"u\"", cp.ViewUsers)
	}
	if cp.ViewIntake != "i" {
		t.Errorf("view_intake default = %q, want \"i\"", cp.ViewIntake)
	}
	if cp.ViewFind != "f" {
		t.Errorf("view_find default = %q, want \"f\"", cp.ViewFind)
	}
}

// TestPaletteRemappedNewFieldsDispatch drives the new configurable rows
// through App.Update: the configured key dispatches its action and the old
// literal no longer does (C-05 map-to-dispatch coverage).
func TestPaletteRemappedNewFieldsDispatch(t *testing.T) {
	// users: remapped to "w"
	t.Run("view_users", func(t *testing.T) {
		app := createTestApp()
		app.usersModal = NewUsersModal(DefaultStyles())
		app.clientConfig.Keybindings.CommandPalette.ViewUsers = "w"
		app.commandPalette = CommandPaletteModal(app.styles, app.clientConfig)
		app.activeModal = ModalCommandPalette
		app.commandPalette.Show()

		newModel, _ := app.Update(tea.KeyPressMsg{Code: 'w', Text: "w"})
		newApp := newModel.(*App)
		if newApp.activeModal != ModalUsers {
			t.Errorf("remapped view_users key 'w': activeModal = %v, want ModalUsers", newApp.activeModal)
		}
	})

	// find: remapped to "g"
	t.Run("view_find", func(t *testing.T) {
		app := createTestApp()
		app.fuzzyFinder = NewFuzzyFinderModal(DefaultStyles(), app.rpc)
		app.clientConfig.Keybindings.CommandPalette.ViewFind = "g"
		app.commandPalette = CommandPaletteModal(app.styles, app.clientConfig)
		app.activeModal = ModalCommandPalette
		app.commandPalette.Show()

		newModel, _ := app.Update(tea.KeyPressMsg{Code: 'g', Text: "g"})
		newApp := newModel.(*App)
		if newApp.activeModal != ModalFuzzyFinder {
			t.Errorf("remapped view_find key 'g': activeModal = %v, want ModalFuzzyFinder", newApp.activeModal)
		}
	})

	// intake: remapped to "d" — the old "i" literal must no longer run it.
	t.Run("view_intake", func(t *testing.T) {
		app := createTestApp()
		app.commandHandler = NewCommandHandler(app.rpc)
		app.clientConfig.Keybindings.CommandPalette.ViewIntake = "d"
		app.commandPalette = CommandPaletteModal(app.styles, app.clientConfig)
		app.activeModal = ModalCommandPalette
		app.commandPalette.Show()

		newModel, cmd := app.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
		newApp := newModel.(*App)
		if cmd == nil {
			t.Error("remapped view_intake key 'd' returned no command; the /intake dispatch did not run")
		}
		if newApp.activeModal != ModalNone {
			t.Errorf("after remapped view_intake key 'd': activeModal = %v, want ModalNone", newApp.activeModal)
		}

		// The vacated literal 'i' no longer matches any row, so it must
		// leave the palette open and dispatch nothing.
		oldApp := createTestApp()
		oldApp.commandHandler = NewCommandHandler(oldApp.rpc)
		oldApp.clientConfig.Keybindings.CommandPalette.ViewIntake = "d"
		oldApp.commandPalette = CommandPaletteModal(oldApp.styles, oldApp.clientConfig)
		oldApp.activeModal = ModalCommandPalette
		oldApp.commandPalette.Show()
		oldModel, oldCmd := oldApp.Update(tea.KeyPressMsg{Code: 'i', Text: "i"})
		if oldModel.(*App).activeModal != ModalCommandPalette {
			t.Error("old intake literal 'i' must not trigger any palette action once view_intake is remapped")
		}
		if oldCmd != nil {
			t.Error("old intake literal 'i' must not dispatch a command after remapping view_intake")
		}
	})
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
	// C-05: every palette row is now driven by CommandPaletteKeys — the
	// former hardcoded "u" / "i" / "f" literals are configurable too.
	fields := map[string]string{
		"view_chat":        keys.ViewChat,
		"view_collections": keys.ViewCollections,
		"view_users":       keys.ViewUsers,
		"view_intake":      keys.ViewIntake,
		"view_find":        keys.ViewFind,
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
