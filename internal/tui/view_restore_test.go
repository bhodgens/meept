package tui

// 05-navigation TEST-GATE leaf 00T-tui-tests (master contracts C1, C2).
//
// Pins the TUI half of the view-restore contract:
//   - C1 wire schema: client.json5 section
//     {"ui":{"restore":{"tui":bool,"flutter":bool},
//            "last_view":{"tui":string,"flutter":string}}}
//     absent restore key = enabled; TUI view names are
//     chat|sessions|tasks|queue|memory|plans|search|agents|activity|kanban.
//   - C2 signatures (internal/tui/view_restore.go, implementation leaf):
//     ViewName(v ViewType) string; ViewFromName(name string) (ViewType, bool);
//     persistUILastView(path, viewName string) error;
//     (a *App) setView(v ViewType) tea.Cmd;
//     (a *App) restoredStartupView() ViewType.
//
// RED today: every symbol above is undefined (the implementation leaf
// defines them). Tests are written against the pinned contract only and
// must not be modified by the implementer.
//
// Seam note (binding for the implementer): App-level tests construct the
// app with NewApp(socketPath, cwd) after t.Chdir into a temp dir holding
// .meept/client.json5, so the config flows through the real
// LoadClientConfigPath. NewApp must (directly or via Init) apply
// restoredStartupView so ActiveView() reflects the saved view right after
// construction. setView persistence may be async; the tests poll the
// config file for a bounded window (see waitForLastView), which contract
// C2 allows as long as production persist stays async-or-fast.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// seedClientConfig writes a client.json5 into dir/.meept/ and chdirs the
// test into dir so LoadClientConfigPath (called by NewApp) finds it.
func seedClientConfig(t *testing.T, dir, json5 string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".meept"), 0o755); err != nil {
		t.Fatalf("mkdir .meept: %v", err)
	}
	path := filepath.Join(dir, ".meept", "client.json5")
	if err := os.WriteFile(path, []byte(json5), 0o600); err != nil {
		t.Fatalf("seed client.json5: %v", err)
	}
	t.Chdir(dir)
}

// persistedConfig parses the client.json5 at path into a generic map.
func persistedConfig(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatalf("persisted file not valid JSON: %v\n%s", err, raw)
	}
	return root
}

// waitForLastView polls the persisted config until ui.last_view.tui equals
// want, or fails after a bounded window (setView persist may be async).
func waitForLastView(t *testing.T, path, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		raw, err := os.ReadFile(path)
		if err == nil {
			var root map[string]any
			if json.Unmarshal(raw, &root) == nil {
				if ui, ok := root["ui"].(map[string]any); ok {
					if lv, ok := ui["last_view"].(map[string]any); ok && lv["tui"] == want {
						return
					}
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("ui.last_view.tui never became %q (last: %s)", want, raw)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestViewNameRoundTrip pins C2: every ViewType maps to its C1 wire name
// and back. The names are the pinned set
// chat|sessions|tasks|queue|memory|plans|search|agents|activity|kanban.
func TestViewNameRoundTrip(t *testing.T) {
	expected := map[ViewType]string{
		ViewChat:     "chat",
		ViewSessions: "sessions",
		ViewTasks:    "tasks",
		ViewQueue:    "queue",
		ViewMemory:   "memory",
		ViewPlans:    "plans",
		ViewSearch:   "search",
		ViewAgents:   "agents",
		ViewActivity: "activity",
		ViewKanban:   "kanban",
	}
	for vt, want := range expected {
		got := ViewName(vt)
		if got != want {
			t.Errorf("ViewName(%d) = %q, want %q", vt, got, want)
			continue
		}
		back, ok := ViewFromName(want)
		if !ok {
			t.Errorf("ViewFromName(%q) = ok=false, want true", want)
			continue
		}
		if back != vt {
			t.Errorf("ViewFromName(%q) = %d, want %d", want, back, vt)
		}
	}
}

// TestViewFromNameUnknown pins C2: unknown and empty names are rejected.
func TestViewFromNameUnknown(t *testing.T) {
	for _, name := range []string{"bogus", "", "Chat", "CHAT", "agents "} {
		if vt, ok := ViewFromName(name); ok {
			t.Errorf("ViewFromName(%q) = (%d, true), want ok=false", name, vt)
		}
	}
}

// TestPersistUILastView pins C1: persistUILastView writes
// ui.last_view.tui without clobbering sibling keys (flutter last_view,
// restore flags, unrelated top-level sections, JSON5 comments).
func TestPersistUILastView(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "client.json5")

	seed := `{
  // user comment
  "ui": {
    "restore": { "tui": true, "flutter": true },
    "last_view": { "flutter": "/agents" }
  },
  "chat": { "verbosity": "normal" }
}`
	if err := os.WriteFile(path, []byte(seed), 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}

	if err := persistUILastView(path, "agents"); err != nil {
		t.Fatalf("persistUILastView: %v", err)
	}

	root := persistedConfig(t, path)
	ui, _ := root["ui"].(map[string]any)
	if ui == nil {
		t.Fatalf("ui section missing after persist: %v", root)
	}
	lv, _ := ui["last_view"].(map[string]any)
	if lv == nil {
		t.Fatalf("ui.last_view missing after persist: %v", ui)
	}
	if lv["tui"] != "agents" {
		t.Errorf("ui.last_view.tui = %v, want agents", lv["tui"])
	}
	if lv["flutter"] != "/agents" {
		t.Errorf("ui.last_view.flutter not preserved: %v", lv["flutter"])
	}
	restore, _ := ui["restore"].(map[string]any)
	if restore == nil || restore["tui"] != true || restore["flutter"] != true {
		t.Errorf("ui.restore not preserved: %v", ui["restore"])
	}
	chat, _ := root["chat"].(map[string]any)
	if chat == nil || chat["verbosity"] != "normal" {
		t.Errorf("chat section not preserved: %v", root["chat"])
	}
}

// TestPersistUILastViewNewFile pins C1: persisting into a missing file
// bootstraps a minimal valid config containing ui.last_view.tui.
func TestPersistUILastViewNewFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "client.json5")

	if err := persistUILastView(path, "tasks"); err != nil {
		t.Fatalf("persistUILastView: %v", err)
	}

	root := persistedConfig(t, path)
	ui, _ := root["ui"].(map[string]any)
	if ui == nil {
		t.Fatalf("ui section missing in created file: %v", root)
	}
	lv, _ := ui["last_view"].(map[string]any)
	if lv == nil || lv["tui"] != "tasks" {
		t.Errorf("ui.last_view.tui = %v, want tasks", ui["last_view"])
	}
}

// newAppInDir builds a real NewApp over the seeded config in dir.
// socketPath points nowhere: construction must not require a daemon.
func newAppInDir(t *testing.T, dir, json5 string) *App {
	t.Helper()
	seedClientConfig(t, dir, json5)
	app := NewApp(filepath.Join(dir, "missing.sock"), dir)
	if app == nil {
		t.Fatalf("NewApp returned nil")
	}
	return app
}

// TestTUI-RestoreAgentsView pins C2/C1: with ui.last_view.tui="agents"
// saved and restore enabled (explicitly and by absence of the key), the
// app starts on ViewAgents.
func TestTUIRestoreAgentsView(t *testing.T) {
	t.Run("explicit_restore_enabled", func(t *testing.T) {
		app := newAppInDir(t, t.TempDir(), `{"ui":{"restore":{"tui":true},"last_view":{"tui":"agents"}}}`)
		if got := app.ActiveView(); got != ViewAgents {
			t.Errorf("ActiveView() = %v, want ViewAgents", got)
		}
		if got := app.restoredStartupView(); got != ViewAgents {
			t.Errorf("restoredStartupView() = %v, want ViewAgents", got)
		}
	})
	t.Run("absent_restore_key_means_enabled", func(t *testing.T) {
		app := newAppInDir(t, t.TempDir(), `{"ui":{"last_view":{"tui":"agents"}}}`)
		if got := app.ActiveView(); got != ViewAgents {
			t.Errorf("ActiveView() = %v, want ViewAgents (absent ui.restore = enabled)", got)
		}
	})
}

// TestTUIRestoreDisabled pins C1: ui.restore.tui=false suppresses TUI
// view restore; the app starts on ViewChat even with a saved view.
func TestTUIRestoreDisabled(t *testing.T) {
	app := newAppInDir(t, t.TempDir(), `{"ui":{"restore":{"tui":false},"last_view":{"tui":"agents"}}}`)
	if got := app.ActiveView(); got != ViewChat {
		t.Errorf("ActiveView() = %v, want ViewChat (restore disabled)", got)
	}
}

// TestTUIRestoreUnknownFallsBack pins C2: a saved name that is not a
// known view falls back to ViewChat instead of failing.
func TestTUIRestoreUnknownFallsBack(t *testing.T) {
	app := newAppInDir(t, t.TempDir(), `{"ui":{"last_view":{"tui":"bogus"}}}`)
	if got := app.ActiveView(); got != ViewChat {
		t.Errorf("ActiveView() = %v, want ViewChat (unknown saved name)", got)
	}
}

// TestTUIPersistOnSwitch pins C2: setView updates the active view and
// persists ui.last_view.tui to the resolved client.json5 (bounded poll —
// async persist allowed by C2).
func TestTUIPersistOnSwitch(t *testing.T) {
	dir := t.TempDir()
	app := newAppInDir(t, dir, `{"ui":{"restore":{"tui":true},"last_view":{"tui":"chat"}}}`)

	app.setView(ViewTasks)

	if got := app.ActiveView(); got != ViewTasks {
		t.Errorf("ActiveView() = %v, want ViewTasks after setView", got)
	}
	waitForLastView(t, filepath.Join(dir, ".meept", "client.json5"), "tasks")
}

// TestTUIRapidViewSwitchesPersistLastView pins the F1 fix (2026-12-19):
// setView used to start one read-modify-write goroutine per switch with no
// lock, so a persist that started earlier could finish after a later one
// and client.json5 would hold an older view than the app shows (restart
// then restores the wrong view). The coalesced writer always lands the
// newest requested view; this test fires a burst of switches and asserts
// the file settles on the LAST one and stays there.
func TestTUIRapidViewSwitchesPersistLastView(t *testing.T) {
	dir := t.TempDir()
	app := newAppInDir(t, dir, `{"ui":{"restore":{"tui":true},"last_view":{"tui":"chat"}}}`)
	path := filepath.Join(dir, ".meept", "client.json5")

	switches := []ViewType{
		ViewAgents, ViewChat, ViewTasks, ViewAgents, ViewQueue,
		ViewChat, ViewPlans, ViewAgents, ViewSessions, ViewTasks,
		ViewAgents, ViewChat, ViewQueue, ViewPlans, ViewAgents,
	}
	for _, v := range switches {
		app.setView(v)
	}
	last := switches[len(switches)-1]
	waitForLastView(t, path, ViewName(last))

	// A stale writer landing late would clobber the final view after the
	// poll above observed it. Settle, then re-assert the file still holds
	// the last view.
	time.Sleep(200 * time.Millisecond)
	root := persistedConfig(t, path)
	ui, _ := root["ui"].(map[string]any)
	lv, _ := ui["last_view"].(map[string]any)
	if got := lv["tui"]; got != ViewName(last) {
		t.Fatalf("ui.last_view.tui = %v after rapid switches, want %q (a stale write clobbered the current view)", got, ViewName(last))
	}
	if app.ActiveView() != last {
		t.Fatalf("ActiveView() = %v, want %v", app.ActiveView(), last)
	}
}
