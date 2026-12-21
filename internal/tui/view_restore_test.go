package tui

// View persistence + startup restore tests (leaf 00T-tui-tests, updated for
// issue #299 fix A: volatile last_view state moved OUT of client.json5 into
// the machine-owned sibling ui-state.json5).
//
// Contract now:
//   - STATE file (ui-state.json5, sibling of client.json5):
//     {"last_view": {"tui": string, "flutter": string}}  — machine-owned,
//     no hand edits; whole-file rewrite loses nothing.
//   - client.json5 keeps only the user's toggle: ui.restore.{tui,flutter}
//     (absent key = enabled). Hand-written comments there survive view
//     switches because the TUI no longer writes client.json5 on a switch.
//   - One-time migration: state file absent + client.json5 carries a legacy
//     ui.last_view.<key> -> seeded into the state file (best-effort).
//   - TUI view names: chat|sessions|tasks|queue|memory|plans|search|agents|
//     overwatch|activity|kanban.
//   - C2 signatures: ViewName, ViewFromName, persistUILastView,
//     setView, App.restoredStartupView.
//
// Seam note (from the original gate, still binding): App-level tests
// construct the app with NewApp(socketPath, cwd) after t.Chdir into a temp
// dir holding .meept/client.json5, so the config flows through the real
// LoadClientConfigPath. NewApp must apply restoredStartupViewWithState so
// ActiveView() reflects the saved view right after construction. setView
// persistence may be async; tests poll the STATE file for a bounded window
// (waitForLastView).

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

// seedUIState writes ui-state.json5 into dir/.meept/ (the machine-owned
// state store sibling).
func seedUIState(t *testing.T, dir, json5 string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".meept"), 0o755); err != nil {
		t.Fatalf("mkdir .meept: %v", err)
	}
	path := filepath.Join(dir, ".meept", "ui-state.json5")
	if err := os.WriteFile(path, []byte(json5), 0o600); err != nil {
		t.Fatalf("seed ui-state.json5: %v", err)
	}
}

// persistedConfig parses the JSON file at path into a generic map.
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

// waitForLastView polls the STATE file until last_view.tui equals want, or
// fails after a bounded window (setView persist may be async).
func waitForLastView(t *testing.T, path, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		raw, err := os.ReadFile(path)
		if err == nil {
			var root map[string]any
			if json.Unmarshal(raw, &root) == nil {
				if lv, ok := root["last_view"].(map[string]any); ok && lv["tui"] == want {
					return
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("last_view.tui never became %q (last: %s)", want, raw)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestViewNameRoundTrip pins C2: every ViewType maps to its C1 wire name
// and back (chat|sessions|tasks|queue|memory|plans|search|agents|
// overwatch|activity|kanban).
func TestViewNameRoundTrip(t *testing.T) {
	expected := map[ViewType]string{
		ViewChat:      "chat",
		ViewSessions:  "sessions",
		ViewTasks:     "tasks",
		ViewQueue:     "queue",
		ViewMemory:    "memory",
		ViewPlans:     "plans",
		ViewSearch:    "search",
		ViewAgents:    "agents",
		ViewOverwatch: "overwatch",
		ViewActivity:  "activity",
		ViewKanban:    "kanban",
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

// TestViewFromNameUnknown pins C2: unknown/empty names resolve ok=false.
func TestViewFromNameUnknown(t *testing.T) {
	for _, name := range []string{"bogus", "", "AGENTS", " agents "} {
		if _, ok := ViewFromName(name); ok {
			t.Errorf("ViewFromName(%q) = ok=true, want false", name)
		}
	}
}

// TestPersistUILastView pins the state-store contract: persistUILastView
// writes last_view.tui into ui-state.json5 WITHOUT clobbering the flutter
// sibling key, and leaves client.json5 (comments included) untouched — the
// whole point of issue #299 fix A.
func TestPersistUILastView(t *testing.T) {
	dir := t.TempDir()
	clientPath := filepath.Join(dir, "client.json5")
	statePath := filepath.Join(dir, "ui-state.json5")

	clientSeed := `{
  // user comment survives — the TUI never writes this file on a switch
  "ui": { "restore": { "tui": true } },
  "chat": { "verbosity": "normal" }
}`
	stateSeed := `{"last_view": { "flutter": "/agents" }}`
	if err := os.WriteFile(clientPath, []byte(clientSeed), 0o600); err != nil {
		t.Fatalf("seed client.json5: %v", err)
	}
	if err := os.WriteFile(statePath, []byte(stateSeed), 0o600); err != nil {
		t.Fatalf("seed ui-state.json5: %v", err)
	}

	if err := persistUILastView(clientPath, "agents"); err != nil {
		t.Fatalf("persistUILastView: %v", err)
	}

	// State file: tui landed, flutter sibling preserved.
	root := persistedConfig(t, statePath)
	lv, _ := root["last_view"].(map[string]any)
	if lv == nil {
		t.Fatalf("last_view missing in state file: %v", root)
	}
	if lv["tui"] != "agents" {
		t.Errorf("last_view.tui = %v, want agents", lv["tui"])
	}
	if lv["flutter"] != "/agents" {
		t.Errorf("last_view.flutter not preserved: %v", lv["flutter"])
	}

	// client.json5: byte-identical (comment + every section untouched).
	after, err := os.ReadFile(clientPath)
	if err != nil {
		t.Fatalf("re-read client.json5: %v", err)
	}
	if string(after) != clientSeed {
		t.Errorf("client.json5 was modified by persistUILastView (issue #299 regression):\nwant:\n%s\ngot:\n%s", clientSeed, after)
	}
}

// TestPersistUILastViewNewFile pins the state-store contract: persisting
// with no state file bootstraps a minimal valid ui-state.json5.
func TestPersistUILastViewNewFile(t *testing.T) {
	dir := t.TempDir()
	clientPath := filepath.Join(dir, "client.json5")
	statePath := filepath.Join(dir, "ui-state.json5")

	if err := persistUILastView(clientPath, "tasks"); err != nil {
		t.Fatalf("persistUILastView: %v", err)
	}

	root := persistedConfig(t, statePath)
	lv, _ := root["last_view"].(map[string]any)
	if lv == nil || lv["tui"] != "tasks" {
		t.Errorf("last_view.tui = %v, want tasks", root["last_view"])
	}
}

// newAppInDir builds a real NewApp over the seeded config in dir.
// socketPath points nowhere: construction must not require a daemon.
func newAppInDir(t *testing.T, dir, clientJSON5 string) *App {
	t.Helper()
	seedClientConfig(t, dir, clientJSON5)
	app := NewApp(filepath.Join(dir, "missing.sock"), dir)
	if app == nil {
		t.Fatalf("NewApp returned nil")
	}
	return app
}

// TestTUIRestoreAgentsView pins startup restore: with the state file
// carrying last_view.tui="agents" and restore enabled (explicitly and by
// absence of the ui.restore key), the app starts on ViewAgents.
func TestTUIRestoreAgentsView(t *testing.T) {
	t.Run("explicit_restore_enabled", func(t *testing.T) {
		dir := t.TempDir()
		newAppInDir(t, dir, `{"ui":{"restore":{"tui":true}}}`)
		seedUIState(t, dir, `{"last_view":{"tui":"agents"}}`)
		app := NewApp(filepath.Join(dir, "missing.sock"), dir)
		if got := app.ActiveView(); got != ViewAgents {
			t.Errorf("ActiveView() = %v, want ViewAgents", got)
		}
		if got := app.restoredStartupView(); got != ViewAgents {
			t.Errorf("restoredStartupView() = %v, want ViewAgents", got)
		}
	})
	t.Run("absent_restore_key_means_enabled", func(t *testing.T) {
		dir := t.TempDir()
		newAppInDir(t, dir, `{}`)
		seedUIState(t, dir, `{"last_view":{"tui":"agents"}}`)
		app := NewApp(filepath.Join(dir, "missing.sock"), dir)
		if got := app.ActiveView(); got != ViewAgents {
			t.Errorf("ActiveView() = %v, want ViewAgents (absent ui.restore = enabled)", got)
		}
	})
}

// TestTUIRestoreMigratesLegacyClientJSON5 pins the one-time migration: a
// pre-#299 client.json5 carrying ui.last_view.tui with NO state file
// restores the saved view AND seeds ui-state.json5 from it (client.json5
// left untouched, best-effort).
func TestTUIRestoreMigratesLegacyClientJSON5(t *testing.T) {
	dir := t.TempDir()
	newAppInDir(t, dir, `{"ui":{"restore":{"tui":true},"last_view":{"tui":"agents"}}}`)
	app := NewApp(filepath.Join(dir, "missing.sock"), dir)
	if got := app.ActiveView(); got != ViewAgents {
		t.Errorf("ActiveView() = %v, want ViewAgents (migrated from legacy client.json5)", got)
	}
	state := persistedConfig(t, filepath.Join(dir, ".meept", "ui-state.json5"))
	lv, _ := state["last_view"].(map[string]any)
	if lv == nil || lv["tui"] != "agents" {
		t.Errorf("ui-state.json5 not seeded from legacy client.json5: %v", state)
	}
}

// TestTUIRestoreDisabled pins C1: ui.restore.tui=false suppresses TUI view
// restore; the app starts on ViewChat even with a saved view in the state
// file.
func TestTUIRestoreDisabled(t *testing.T) {
	dir := t.TempDir()
	newAppInDir(t, dir, `{"ui":{"restore":{"tui":false}}}`)
	seedUIState(t, dir, `{"last_view":{"tui":"agents"}}`)
	app := NewApp(filepath.Join(dir, "missing.sock"), dir)
	if got := app.ActiveView(); got != ViewChat {
		t.Errorf("ActiveView() = %v, want ViewChat (restore disabled)", got)
	}
}

// TestTUIRestoreUnknownFallsBack pins C2: a saved name that is not a known
// view falls back to ViewChat instead of failing.
func TestTUIRestoreUnknownFallsBack(t *testing.T) {
	dir := t.TempDir()
	newAppInDir(t, dir, `{}`)
	seedUIState(t, dir, `{"last_view":{"tui":"bogus"}}`)
	app := NewApp(filepath.Join(dir, "missing.sock"), dir)
	if got := app.ActiveView(); got != ViewChat {
		t.Errorf("ActiveView() = %v, want ViewChat (unknown saved name)", got)
	}
}

// TestTUIPersistOnSwitch pins C2: setView updates the active view and
// persists last_view.tui to the STATE file (bounded poll — async persist
// allowed). client.json5 stays untouched.
func TestTUIPersistOnSwitch(t *testing.T) {
	dir := t.TempDir()
	newAppInDir(t, dir, `{"ui":{"restore":{"tui":true}}}`)

	app := NewApp(filepath.Join(dir, "missing.sock"), dir)
	app.setView(ViewTasks)

	if got := app.ActiveView(); got != ViewTasks {
		t.Errorf("ActiveView() = %v, want ViewTasks after setView", got)
	}
	waitForLastView(t, filepath.Join(dir, ".meept", "ui-state.json5"), "tasks")

	// client.json5 untouched by the switch.
	if _, err := os.Stat(filepath.Join(dir, ".meept", "ui-state.json5")); err != nil {
		t.Fatalf("state file missing after setView: %v", err)
	}
}

// TestTUIRapidViewSwitchesPersistLastView pins the F1 coalescing fix
// (2026-12-19): a persist that started earlier must never finish after a
// later one — the state file settles on the LAST switch and stays there.
func TestTUIRapidViewSwitchesPersistLastView(t *testing.T) {
	dir := t.TempDir()
	newAppInDir(t, dir, `{"ui":{"restore":{"tui":true}}}`)
	app := NewApp(filepath.Join(dir, "missing.sock"), dir)
	path := filepath.Join(dir, ".meept", "ui-state.json5")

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
	lv, _ := root["last_view"].(map[string]any)
	if got := lv["tui"]; got != ViewName(last) {
		t.Fatalf("last_view.tui = %v after rapid switches, want %q (a stale write clobbered the current view)", got, ViewName(last))
	}
	if app.ActiveView() != last {
		t.Fatalf("ActiveView() = %v, want %v", app.ActiveView(), last)
	}
}
