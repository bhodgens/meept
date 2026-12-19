# TUI View-Restore Tests - Implementation Leaf (TEST GATE)

> **For the implementing agent:** You are the implementer for this leaf.
> Write tests ONLY. No implementation. Tests must fail RED for
> missing-implementation reasons (undefined symbols, missing behavior) -
> never for syntax errors. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. After writing a file, do NOT
> read it back - write once and stop. Report what you built, files touched,
> and any deviations.

## Meta

- **Parent:** ../master.md
- **Scope:** Full failing test suite for TUI view persistence + restore (features F1, F2).
- **Dependencies:** none
- **Estimated Context:** 45K
- **Budget:** wall 20m | tool calls 60 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A
- **Audit references:** none

## Goal

Pin the TUI half of the view-restore contract (master.md contracts C1, C2)
with Go tests in package `tui`. These tests exist BEFORE the
implementation; the 01-tui-view-restore implementer makes them pass and
must not modify them.

## Context

The TUI (internal/tui) is a bubbletea app. `App.currentView` (ViewType,
app.go:112) holds the active view. client.json5 is read via
`LoadClientConfigPath` (config.go:273) and written via the
`persistVerbosity` pattern (config.go:390: read file, hujson.Standardize,
unmarshal to map[string]any, mutate, MarshalIndent, write via temp+rename
or os.WriteFile - follow the existing helper exactly).

New symbols the tests exercise (defined in the implementation leaf,
internal/tui/view_restore.go):
- `ViewName(v ViewType) string`
- `ViewFromName(name string) (ViewType, bool)`
- `persistUILastView(path, viewName string) error`
- `(a *App) setView(v ViewType) tea.Cmd`
- `(a *App) restoredStartupView() ViewType` - reads clientConfig.UI.LastView.Tui (see schema note), returns ViewChat when unknown/empty

Schema note: the implementation leaf adds a `UI` section to `ClientConfig`
(internal/tui/config.go): `UI UIConfig \`json:"ui"\`` with
`UIConfig{ Restore map[string]bool \`json:"restore"\`; LastView map[string]string \`json:"last_view"\` }`.
Tests may construct ClientConfig literals with these fields - that is part
of the pinned contract (master C1).

## Verified Anchors

- internal/tui/app.go:44-62 - ViewType enum and constants - mapping source
- internal/tui/app.go:365 - currentView initialized to ViewChat in NewApp
- internal/tui/config.go:390-435 - persistVerbosity read-mutate-write pattern to copy
- internal/tui/config.go:15-25 - ClientConfig struct to extend
- internal/tui/config_test.go / config_persist_test.go - existing config test patterns

## Interface Contracts (From Parent)

### What This Leaf Exposes

Test functions only (test files, no production code):

```
TestViewNameRoundTrip        // every ViewType maps and maps back
TestViewFromNameUnknown      // unknown/empty name -> ok=false
TestPersistUILastView        // writes ui.last_view.tui, preserves sibling keys
TestPersistUILastViewNewFile // creates minimal valid file when missing
TestTUI-PersistOnSwitch      // setView updates currentView + file content
TestTUI-RestoreAgentsView    // NewApp with saved "agents" starts on ViewAgents
TestTUI-RestoreDisabled      // ui.restore.tui=false -> ViewChat
TestTUI-RestoreUnknownFallsBack // garbage saved name -> ViewChat
```

### What This Leaf Consumes

- C1 wire schema (master): `ui.restore.{tui,flutter}`, `ui.last_view.{tui,flutter}`, absent = enabled
- C2 signatures (master): the four functions listed in Context

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Write mapping + persist unit tests | Create: internal/tui/view_restore_test.go | `go test ./internal/tui/ -run 'TestViewName|TestViewFromName|TestPersistUILastView' -count=1` | ViewName/ViewFromName/persistUILastView undefined | compile+pass after impl | Given a temp-dir client.json5 containing `{"ui":{"last_view":{"flutter":"/agents"}}}`; When persistUILastView(tmp, "agents"); Then file has `ui.last_view.tui == "agents"` AND `ui.last_view.flutter` still `"/agents"` |
| T2 | Write App-level switch/restore behavior tests | Modify: internal/tui/view_restore_test.go (append) | `go test ./internal/tui/ -run 'TestTUI-' -count=1` | setView/restoredStartupView undefined; restore behavior absent | pass after impl | Given NewApp over a config with `ui.last_view.tui="agents"`; Then ActiveView()==ViewAgents. Given `ui.restore.tui=false` + saved "agents"; Then ActiveView()==ViewChat. Given saved "bogus"; Then ActiveView()==ViewChat. Given app running; When setView(ViewTasks); Then ActiveView()==ViewTasks and file updated |

Test style: follow existing internal/tui tests (t.TempDir(), plain
testing, no testify). For App-level tests use `NewApp(socketPath, cwd)`
with a config file placed where LoadClientConfigPath finds it, or a
package-private constructor seam if NewApp's signature resists - document
any seam choice in the completion report; the implementer must honor it.

## Self-Verification Checklist

- [ ] All tests written; `go vet ./internal/tui/` passes (compile-clean)
- [ ] Every test fails RED for a missing-symbol reason (run once, capture output)
- [ ] No production code added or modified (git diff shows only *_test.go)
- [ ] No gate-test weakening (these ARE the gate tests)
- [ ] Contracts C1/C2 shapes used exactly (ui.last_view.tui etc.)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [every created/modified path]
2. **Verify command + output:** [the RED run output, last 20 lines]
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Tests-only diff (no production code)
- [ ] Coverage matches master Test Gate rows F1, F2
- [ ] RED failure reasons are missing-implementation, not syntax
- [ ] Contract shapes exact (JSON keys, ViewType names)

Output: APPROVED or specific gaps with file + line references.

## Notes

- persistVerbosity (config.go:390) writes via MarshalIndent + os.WriteFile;
  tests should not assume atomic-rename specifics, only final file content.
- Do not test the goroutine timing of async persist; setView may persist
  synchronously in tests via a seam or the test may poll briefly - keep it
  deterministic (the implementer may make persist synchronous when a
  clientConfigPath is a test temp dir; that is allowed by contract C2 as
  long as production behavior stays async-or-fast).
