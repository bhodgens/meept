package tui

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"
	"github.com/tailscale/hujson"
)

// View persistence + startup restore (leaf 01-tui-view-restore; issue #299
// fix A moved the volatile last_view state out of client.json5).
//
// Wire schema: the machine-owned STATE file (ui-state.json5, next to
// client.json5) carries the volatile saved views:
//
//	{"last_view": {"tui": string, "flutter": string}}
//
// The hand-edited client.json5 keeps only the user's toggle:
//
//	{"ui": {"restore": {"tui": bool, "flutter": bool}}}
//
// A missing ui.restore key means enabled; a missing last_view key in the
// state file means the client falls back to its default view. The state
// file is machine-owned by contract: no comments, no hand edits — so the
// whole-file rewrite loses nothing (issue #299 defect 1) and the TUI's
// direct writes no longer race the daemon's client.json5 PATCHes (issue
// #299 defect 2).

// viewNames maps each ViewType to its wire name. The vocabulary is the
// lowercase ViewType identifier set (contract C2); keep it in sync with the
// ViewType constants in app.go.
var viewNames = map[ViewType]string{
	ViewChat:      "chat",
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

// ViewName returns the wire name for v ("chat", "agents", ...). Unknown
// ViewTypes return the empty string.
func ViewName(v ViewType) string {
	return viewNames[v]
}

// ViewFromName resolves a wire name to a ViewType via exact match. Unknown
// or empty names return ok=false; callers fall back to ViewChat.
func ViewFromName(name string) (ViewType, bool) {
	for vt, wire := range viewNames {
		if wire == name {
			return vt, true
		}
	}
	return ViewChat, false
}

// uiStatePath derives the machine-owned state file path from the resolved
// client.json5 path (same directory, sibling file). An empty clientPath
// yields an empty state path — callers treat that as "no store".
func uiStatePath(clientPath string) string {
	if clientPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(clientPath), "ui-state.json5")
}

// persistClientKey reads the JSON5 file at path, standardizes it, applies
// mutate to the parsed root, and writes the file back atomically. All
// sibling keys and unrelated sections survive the round-trip; comments are
// dropped by the standardize step (same tradeoff as persistVerbosity).
// A missing file bootstraps a minimal one.
func persistClientKey(path string, mutate func(root map[string]any)) error {
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read client config: %w", err)
	}
	if os.IsNotExist(err) {
		existing = []byte("{}")
	}

	stdJSON, err := hujson.Standardize(existing)
	if err != nil {
		return fmt.Errorf("parse client.json5: %w", err)
	}

	var root map[string]any
	if err := json.Unmarshal(stdJSON, &root); err != nil {
		return fmt.Errorf("unmarshal client.json5: %w", err)
	}
	if root == nil {
		root = map[string]any{}
	}

	mutate(root)

	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal client config: %w", err)
	}
	out = append(out, '\n')

	tmpPath := path + ".tmp"
	//nolint:gosec // user config file; restrictive perms intended
	if err := os.WriteFile(tmpPath, out, 0o600); err != nil {
		return fmt.Errorf("write temp: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

// persistUILastView writes last_view.<clientKey>=viewName into the
// machine-owned ui-state.json5 derived from clientPath, preserving sibling
// keys (the flutter key). Creates the file when missing. Failure is
// non-fatal — callers should log and continue.
func persistUILastView(clientPath, viewName string) error {
	statePath := uiStatePath(clientPath)
	if statePath == "" {
		return fmt.Errorf("no client config path; no ui-state store")
	}
	return persistClientKey(statePath, func(root map[string]any) {
		lv, _ := root["last_view"].(map[string]any)
		if lv == nil {
			lv = map[string]any{}
		}
		lv["tui"] = viewName
		root["last_view"] = lv
	})
}

// loadUILastView reads last_view.<clientKey> from the machine-owned
// ui-state.json5. Missing file/section/key returns ok=false (default view).
// One-time migration: when the state file is absent but client.json5 still
// carries a ui.last_view.<clientKey> (pre-#299 shape), seed the state file
// from it so a single upgrade keeps the user's saved view.
func loadUILastView(clientPath, clientKey string) (string, bool) {
	statePath := uiStatePath(clientPath)
	if statePath == "" {
		return "", false
	}
	data, err := os.ReadFile(statePath)
	if os.IsNotExist(err) {
		return migrateUILastView(clientPath, statePath, clientKey)
	}
	if err != nil {
		return "", false
	}
	stdJSON, err := hujson.Standardize(data)
	if err != nil {
		return "", false
	}
	var root map[string]any
	if err := json.Unmarshal(stdJSON, &root); err != nil {
		return "", false
	}
	lv, _ := root["last_view"].(map[string]any)
	if v, ok := lv[clientKey].(string); ok && v != "" {
		return v, true
	}
	return "", false
}

// migrateUILastView seeds ui-state.json5 from a legacy client.json5
// ui.last_view section (issue #299 fix A, one-time migration). Read-only
// against client.json5: the legacy key stays (harmless leftover), the state
// file carries the value forward. Returns ok=false on any failure —
// migration is best-effort, never blocks startup.
func migrateUILastView(clientPath, statePath, clientKey string) (string, bool) {
	data, err := os.ReadFile(clientPath)
	if err != nil {
		return "", false
	}
	stdJSON, err := hujson.Standardize(data)
	if err != nil {
		return "", false
	}
	var root map[string]any
	if err := json.Unmarshal(stdJSON, &root); err != nil {
		return "", false
	}
	ui, _ := root["ui"].(map[string]any)
	lv, _ := ui["last_view"].(map[string]any)
	legacy, ok := lv[clientKey].(string)
	if !ok || legacy == "" {
		return "", false
	}
	if err := persistClientKey(statePath, func(state map[string]any) {
		state["last_view"] = map[string]any{clientKey: legacy}
	}); err != nil {
		slog.Warn("ui-state migrate: write failed", "err", err, "path", statePath)
		return "", false
	}
	return legacy, true
}

// restoredStartupViewWithState is the full startup restore: gate (from the
// client config) + saved view (from the ui-state store). The gate half
// reads ui.restore.tui from the resolved client.json5; the saved view
// lives in the machine-owned ui-state.json5 (loaded via the same resolved
// path). Missing state, unknown names, and disabled restore all fall back
// to ViewChat. Restore changes only the VIEW, never the session — an
// explicit SetTargetSession target still wins independently.
func restoredStartupViewWithState(clientConfig *ClientConfig, clientPath string) ViewType {
	if clientConfig != nil {
		if v, ok := clientConfig.UI.Restore["tui"]; ok && !v {
			return ViewChat
		}
	}
	if name, ok := loadUILastView(clientPath, "tui"); ok {
		if v, ok := ViewFromName(name); ok {
			return v
		}
	}
	return ViewChat
}

// restoredStartupView is the App-level wrapper used by NewApp.
func (a *App) restoredStartupView() ViewType {
	return restoredStartupViewWithState(a.clientConfig, a.clientConfigPath)
}

// setView switches the active view and persists ui.last_view.tui to the
// machine-owned ui-state.json5 asynchronously (fire-and-forget; failures
// are logged and non-fatal — never block the key handler on disk I/O). It
// always returns the new view's init command.
//
// The persist is COALESCED, not per-switch: see persistViewCoalesced.
func (a *App) setView(v ViewType) tea.Cmd {
	prev := a.currentView
	prevPanelW := a.panelViewWidth()
	a.currentView = v
	// A section change clears the context panel's focus, scroll and
	// changes-tab interaction and selects the new section's tab (D-02/D-13).
	if prev != v {
		a.panelOnSectionChange(prev, v)
	}
	// Switching to another view drops session-column focus; a switch that
	// lands back on chat (a column click loads a session in chat) keeps it.
	if v != ViewChat && a.appFocus == FocusColumn {
		a.appFocus = FocusChat
		a.columnModel().SetFocused(false)
	}
	if path := a.clientConfigPath; path != "" {
		a.viewPersistMu.Lock()
		a.viewPersistWant = v
		a.viewPersistMu.Unlock()
		go a.persistViewCoalesced(path)
	}
	initCmd := a.initCurrentView()
	// A section with a panel (or none, ViewSearch) changes the main pane's
	// width; re-run the size pass so every sub-model matches the region it
	// now renders in (D-02).
	if a.panelViewWidth() != prevPanelW {
		resize := func() tea.Msg {
			return tea.WindowSizeMsg{Width: a.width, Height: a.height}
		}
		return tea.Batch(initCmd, resize)
	}
	return initCmd
}

// persistViewCoalesced serializes the state-file write and always lands
// the LATEST requested view, so a slow earlier write can never clobber a
// newer switch. Callers hold nothing; the mutex is taken here and held
// across the read-modify-write, which is what makes concurrent switches
// safe (bughunt 2026-12-19 F1).
func (a *App) persistViewCoalesced(path string) {
	a.viewPersistMu.Lock()
	defer a.viewPersistMu.Unlock()
	for {
		want := a.viewPersistWant
		if a.viewPersistOK && a.viewPersistLast == want {
			return // already persisted this view
		}
		if err := persistUILastView(path, ViewName(want)); err != nil {
			slog.Warn("ui last_view persist: write failed", "err", err, "path", path)
			return
		}
		a.viewPersistLast = want
		a.viewPersistOK = true
		// A newer switch during the write changed the want; loop and land
		// it too, still holding the lock, before any other writer runs.
	}
}
