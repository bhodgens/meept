package tui

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"

	tea "charm.land/bubbletea/v2"
	"github.com/tailscale/hujson"
)

// View persistence + startup restore (leaf 01-tui-view-restore).
//
// Wire schema (master contract C1): client.json5 section
//
//	{"ui": {"restore": {"tui": bool, "flutter": bool},
//	        "last_view": {"tui": string, "flutter": string}}}
//
// A missing ui.restore key means enabled; a missing ui.last_view key means
// the client falls back to its default view.

// viewNames maps each ViewType to its wire name. The vocabulary is the
// lowercase ViewType identifier set (contract C2); keep it in sync with the
// ViewType constants in app.go.
var viewNames = map[ViewType]string{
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

// persistClientKey reads the client.json5 at path (JSON5), standardizes it,
// applies mutate to the parsed root, and writes the file back atomically.
// All sibling keys and unrelated sections survive the round-trip; comments
// are dropped by the standardize step (same tradeoff as persistVerbosity).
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

// persistUILastView writes ui.last_view.<clientKey>=viewName into the
// client.json5 at path, preserving every sibling key and section. Creates
// the file when missing. Failure is non-fatal — callers should log and
// continue.
func persistUILastView(path, viewName string) error {
	return persistClientKey(path, func(root map[string]any) {
		ui, _ := root["ui"].(map[string]any)
		if ui == nil {
			ui = map[string]any{}
		}
		lv, _ := ui["last_view"].(map[string]any)
		if lv == nil {
			lv = map[string]any{}
		}
		lv["tui"] = viewName
		ui["last_view"] = lv
		root["ui"] = ui
	})
}

// restoredStartupView computes the view the TUI opens on from the loaded
// client config. It restores the saved ui.last_view.tui when
// ui.restore.tui is not explicitly false; missing config, unknown names,
// and disabled restore all fall back to ViewChat. Restore changes only the
// VIEW, never the session — an explicit SetTargetSession target still wins
// independently.
func restoredStartupView(clientConfig *ClientConfig) ViewType {
	if clientConfig == nil {
		return ViewChat
	}
	// Absent ui.restore key = enabled (contract C1); only an explicit
	// false disables restore.
	if v, ok := clientConfig.UI.Restore["tui"]; ok && !v {
		return ViewChat
	}
	if v, ok := ViewFromName(clientConfig.UI.LastView["tui"]); ok {
		return v
	}
	return ViewChat
}

// restoredStartupView is the App-level wrapper used by NewApp.
func (a *App) restoredStartupView() ViewType {
	return restoredStartupView(a.clientConfig)
}

// setView switches the active view and persists ui.last_view.tui to the
// resolved client.json5 asynchronously (fire-and-forget; failures are
// logged and non-fatal — never block the key handler on disk I/O). It
// always returns the new view's init command.
//
// The persist is COALESCED, not per-switch: see persistViewCoalesced.
func (a *App) setView(v ViewType) tea.Cmd {
	a.currentView = v
	if path := a.clientConfigPath; path != "" {
		a.viewPersistMu.Lock()
		a.viewPersistWant = v
		a.viewPersistMu.Unlock()
		go a.persistViewCoalesced(path)
	}
	return a.initCurrentView()
}

// persistViewCoalesced serializes the client-config write and always lands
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
