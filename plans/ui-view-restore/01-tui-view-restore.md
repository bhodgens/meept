# TUI View Restore - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> The gate tests from 00T-tui-tests ALREADY EXIST and are committed - your
> job is to make them pass. Do NOT delete, skip, weaken, or rewrite any
> gate test (report suspected-wrong gate tests to the orchestrator
> instead). Do NOT commit - the orchestrator handles all git operations
> after review. Do NOT use read_file on existing source files - explore
> with search_files or terminal cat. After writing a file, do NOT read it
> back - write once and stop. Report what you built, files touched, and any
> deviations.

## Meta

- **Parent:** ../master.md
- **Scope:** TUI persists its view on every switch to client.json5 and restores it at startup, gated by ui.restore.tui.
- **Dependencies:** 00T-tui-tests (gate tests committed)
- **Estimated Context:** 65K
- **Budget:** wall 30m | tool calls 120 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B
- **Audit references:** none

## Goal

Every TUI view switch writes `ui.last_view.tui` into the resolved
client.json5 (async, non-fatal). At startup, when `ui.restore.tui` is not
false, the TUI opens on the saved view instead of ViewChat. Unknown saved
names fall back to ViewChat. The Flutter key (`ui.last_view.flutter`) and
other config sections must survive every write.

## Context

The TUI is a bubbletea app in internal/tui. View switches are raw
assignments `a.currentView = ViewX` scattered across app.go (see anchors).
A proven persist pattern exists: persistVerbosity (config.go:390) -
read file, hujson.Standardize, unmarshal to map[string]any, mutate one
key, MarshalIndent, write back. Generalize that into
`persistClientKey(path, section, key, value)` and build
`persistUILastView` on top of it (or refactor persistVerbosity onto the
shared helper - refactor is optional; if done, existing
config_persist_test.go must stay green).

Client config struct: ClientConfig (config.go:15) gains a `UI` section per
the pinned shape in 00T-tui-tests Context (UIConfig{Restore
map[string]bool, LastView map[string]string}, json tags `restore`,
`last_view`). Absent map keys mean enabled/default - use safe lookups
(`cfg.UI.Restore["tui"]` false-value semantics: absent = true, so gate is
`if !cfg.UI.Restore["tui"]` returning early only on explicit false).

## Verified Anchors

- internal/tui/app.go:44-62 - ViewType constants (chat, sessions, tasks, queue, memory, plans, search, agents, activity, kanban)
- internal/tui/app.go:112 - `currentView ViewType` field
- internal/tui/app.go:145 - `clientConfigPath` field; set at app.go:311/389
- internal/tui/app.go:365 - `currentView: ViewChat` init in NewApp - replace with restored value
- internal/tui/app.go:510 - verbosity init from clientConfig - pattern for reading UI config at startup
- internal/tui/app.go:2955-2985 - view-switch key handling (keys.ViewMemory etc.) - each sets a.currentView then `cmd := a.initCurrentView()`
- internal/tui/app.go:1119, 1376, 1442, 1482, 1575, 1583 - other a.currentView = X sites (search/sessions/tasks/chat switches)
- internal/tui/app.go:1141-1152 - async persist + slog.Warn pattern (Ctrl+V verbosity)
- internal/tui/config.go:382-435 - persistVerbosity to generalize
- internal/tui/config.go:273 - LoadClientConfigPath (path resolution)
- `SetTargetSession` (app.go:528) - explicit session target must still win; startup restore must not fight it (restore only changes the VIEW, never the session - no conflict, but keep the comment accurate)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// New file: internal/tui/view_restore.go
func ViewName(v ViewType) string                    // "chat", "sessions", "tasks", "queue", "memory", "plans", "search", "agents", "activity", "kanban"
func ViewFromName(name string) (ViewType, bool)     // exact-match; ok=false when unknown/empty
func persistUILastView(path, viewName string) error // ui.last_view.tui = viewName; creates file when missing; preserves all sibling keys
func (a *App) setView(v ViewType) tea.Cmd           // a.currentView = v; async persist when a.clientConfigPath != ""; returns a.initCurrentView()
// Startup (package-private, testable):
func (a *App) restoredStartupView() ViewType        // clientConfig.UI gate + LastView lookup; ViewChat fallback
```

Schema (internal/tui/config.go):
```
UI UIConfig `json:"ui"`
type UIConfig struct {
    Restore  map[string]bool   `json:"restore"`   // absent key = enabled
    LastView map[string]string `json:"last_view"` // absent = default view
}
```

### What This Leaf Consumes

- C1 wire schema (master): exact JSON keys ui.restore / ui.last_view / tui
- C2 (master): this leaf IS the owner of C2
- Gate tests (00T-tui-tests, committed): make them pass without modification

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add UI schema + mapping + persist functions | Modify: internal/tui/config.go (ClientConfig + UIConfig); Create: internal/tui/view_restore.go | `go test ./internal/tui/ -run 'TestViewName\|TestViewFromName\|TestPersistUILastView' -count=1` | gate tests red (symbols undefined) | gate tests green | Given a client.json5 with a flutter last_view key; When persistUILastView runs; Then tui key added, flutter key preserved, file valid JSON |
| T2 | Startup restore in NewApp | Modify: internal/tui/app.go (~line 365: currentView init; ~line 510 region: read UI config) | `go test ./internal/tui/ -run 'TestTUI-Restore' -count=1` | restore tests red | green: saved "agents" -> ViewAgents; disabled -> ViewChat; unknown -> ViewChat | Given clientConfig from LoadClientConfigPath; When NewApp builds; Then currentView = restoredStartupView() instead of hardcoded ViewChat |
| T3 | setView + rewire all switch sites | Modify: internal/tui/app.go (every `a.currentView = ViewX` site; keep ViewChat default and the restored-init) | `go test ./internal/tui/ -count=1 && go build ./...` | switch tests red; grep shows raw assignments | green; grep -n 'currentView =' internal/tui/*.go shows only view_restore.go and the NewApp init | Given app running on any view; When user switches views (any key/command path); Then currentView updates AND ui.last_view.tui persists (async, log-on-failure) |
| T4 | Full package green + vet | none (verification only) | `go vet ./internal/tui/ && go test ./internal/tui/ -count=1` | - | all green including pre-existing suites | Given all prior tasks done; When full suite runs; Then zero failures, zero new vet findings |

Rewiring rule (pitfall-49): the leaf is DONE only when every interactive
view-switch path goes through setView. Do not miss the command-palette or
slash-command view switches - grep the whole package for `currentView =`
and account for each site (assignment in setView, init in NewApp, or
rewired; anything else is an incomplete leaf).

Persist semantics: fire-and-forget goroutine like the Ctrl+V pattern
(app.go:1141-1152); on failure slog.Warn("ui last_view persist: write
failed", "err", ...). Never block the key handler on disk I/O. It is
acceptable for multiple rapid switches to race - last-writer-wins on the
file is fine (each write re-reads current disk state; the UI state itself
is source of truth).

## Self-Verification Checklist

- [ ] All gate tests pass; full `go test ./internal/tui/ -count=1` green
- [ ] Interface contracts satisfied exactly (names, signatures, JSON keys)
- [ ] All files at exact specified paths
- [ ] Every view-switch site rewired (grep proof in report)
- [ ] No gate test modified (git diff on the gate test file is empty)
- [ ] gofmt clean; go vet clean
- [ ] No scope creep - no daemon files touched

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [every created/modified path]
2. **Verify command + output:** [last 20 lines of the full-suite run + the grep proof of rewired sites]
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Gate tests untouched and passing
- [ ] Contracts C2 match exactly (ViewName vocabulary = ViewType names lowercase)
- [ ] All switch sites rewired (independent grep)
- [ ] Persist failures non-fatal, logged, async
- [ ] No debug artifacts, no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- hujson.Standardize is already imported in config.go - reuse.
- The config file may contain comments (JSON5); always round-trip through
  the map-mutation path, never string-replace.
- persistVerbosity refactor optional; keep its behavior identical if
  refactored (existing tests pin it).
- ViewChat must remain the NewApp fallback when NO config file exists at
  all (first run).
