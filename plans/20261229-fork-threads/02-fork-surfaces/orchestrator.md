# Fork Surfaces (CLI + TUI + e2e) - Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 3 leaves (1 test-gate + 2 implementation)
- **Scope:** Add `meept session fork`, remove `meept branch fork`, add TUI `/fork`, remove the TUI thread surface, add the Go e2e suite `session-fork`.

## Goal

Expose fork on the CLI and TUI with the new vocabulary, delete the TUI thread UI, and pin the whole fork contract in one Go e2e suite. Runs in stage S2, concurrent with 04-gui-fork (file-disjoint: Go/TUI/e2e vs Flutter).

## Architecture

CLI: `cmd/meept/session.go` gains a `fork` subcommand (calls RPC `session.fork`), `cmd/meept/branch.go` loses `fork` (branch list/navigate/tree stay). TUI: `internal/tui/command_handler.go` gains `/fork`, `internal/tui/palette.go` gains the entry, thread indicator and thread-switch code are deleted from `internal/tui/` (app.go, thread_indicator.go, models/thread_indicator.go, models/chat.go). E2E: new `e2e/suites/session-fork/` Go suite + `e2e/manifest.json` entries (path_map, suites, scenarios).

## Interface Contracts

### C3: CLI vocabulary

```
meept session fork <message-id> [--session <session-id>] [--name <name>]
// session defaults to most recent (resolveMostRecentSessionID helper in cmd/meept)
// cmd/meept/branch.go: fork subcommand deleted; newBranchForkCmd/runBranchFork removed
```

### C4: TUI fork grammar

```
/fork                     // fork current session at leaf
/fork <message-id> [name] // fork at that message
// palette entry "fork session"
// thread indicator + thread switching + session.thread.list call deleted
```

### C5: e2e suite

```
e2e/suites/session-fork/session_fork_test.go  // package sessionfork, //go:build e2e
// Tests: TestForkParts, TestForkBindings, TestForkAuth, TestForkLineage, TestForkCLI (or RPC path if CLI binary unavailable in harness),
// session-fork manifest: path_map entry + suites entry {name, dir, status:"implemented"} + scenarios entries
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-e2e-fork-suite.md | leaf (gate) | 01-fork-core | 60K | A |
| 01 | 01-cli-session-fork.md | leaf | 00T | 45K | B |
| 02 | 02-tui-fork-and-thread-ui-removal.md | leaf | 01 | 60K | C |

## Dispatch Protocol

### Phase 0: Test Gate

Dispatch `00T-e2e-fork-suite.md` first. The suite is the gate: it must fail RED (endpoints exist but behavior gaps + CLI/TUI absent as applicable). Validate in-session against the Test Gate matrix; commit; mark TESTS_VALIDATED.

### Phase 1: 01-cli-session-fork

Dispatch with C3. Files: cmd/meept/session.go, cmd/meept/branch.go, cmd/meept tests.

### Phase 2: Review 01, then 02-tui-fork-and-thread-ui-removal

02 edits internal/tui; review 01 in-session first.

### Phase 3: Review 02 + Integration Review

Run e2e suite + CLI/TUI unit tests; commit; report COMPLETE to parent.

## Review Checklist

- [ ] All tasks from each leaf implemented
- [ ] Contracts C3, C4, C5 satisfied
- [ ] Gate tests pass GREEN; gate-test diff empty
- [ ] TUI thread surface fully absent (grep)
- [ ] gofmt clean

## Coding Conventions

- Go: gofmt; cobra command style matches sibling subcommands; tests use the `xxxConnectDaemon` dial-seam pattern for CLI.
- TUI: slash command cases in command_handler.go executeBuiltin switch; palette entries in palette.go; tea.Cmd asynchronous RPC.
- E2E: harness.RPCClient pattern (see e2e/suites/session-import/session_import_test.go:20-57); //go:build e2e header.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|--------------|-------------|
| R2 | "replace the session 'thread' UI surface with a 'fork thread' option" | 02 (TUI side) | TUI tests |
| R3 | "fully depricate 'threads'" | 02 TUI thread removal | grep + tests |
| R8 | ruling 5a | 02 TUI /fork | TUI command test |
| R9 | ruling 6c | 01 CLI | CLI tests |
| R11 | ruling 8a | 00T e2e suite | session-fork suite |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-e2e-fork-suite | REVIEWED | 1 | Gate validated 2026-12-30: suite GREEN (17.6s, 5 tests), manifest registered. |
| 01-cli-session-fork | REVIEWED | 1 | Committed db32312fb. |
| 02-tui-fork-and-thread-ui-removal | REVIEWED | 1 | Reviewed + committed e5df77fa1: /fork (leaf + message-id + help/autocomplete), thread indicator/switching/types removed; grep zero; TUI + sharedclient tests GREEN (42s); go build ./... OK. |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-e2e-fork-suite | 25m | 110 | full | `go test -tags e2e ./e2e/suites/session-fork/` (~5m) |
| 01-cli-session-fork | 15m | 60 | low | none |
| 02-tui-fork-and-thread-ui-removal | 25m | 120 | full | none |

Dispatch policy: serial in this branch (01 and 02 both touch cmd/tui tests and manifest); e2e gate first.

## Integration Test Plan

1. `go test -tags e2e ./e2e/suites/session-fork/`
2. `go test ./cmd/meept/ -run Fork -count=1`
3. `go test ./internal/tui/... -count=1`
4. `go build ./...`
5. `rg -n "thread_indicator|ThreadIndicator|session\\.thread\\.list" internal/tui` -> zero matches.

## Test Gate

Test leaves: 00T-e2e-fork-suite.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F1 | Fork copies parts | 00T | n/a | TestForkParts | PENDING |
| F2 | Fork inherits bindings | 00T | n/a | TestForkBindings | PENDING |
| F3 | Fork auth 404/refusal | 00T | n/a | TestForkAuth | PENDING |
| F4 | Lineage fields | 00T | n/a | TestForkLineage | PENDING |
| F5 | CLI session fork; branch fork gone | 01 | TestNewSessionForkCmd*, TestBranchForkRemoved | n/a | PENDING |
| F6 | TUI /fork + thread removal | 02 | TestCommandHandler_Fork*, TestThreadIndicatorRemoved | n/a | PENDING |

## Notes

- Check the e2e harness for how a CLI path is exercised (some suites shell the built binary via harness helpers; if no helper exists, use RPC `session.fork` for TestForkCLI and pin CLI via unit test in 01).
- `e2e/manifest.json` edits: add `"e2e/suites/session-fork": ["session-fork"]` to path_map, a suites entry, and scenario entries mirroring sibling suites (see manifest lines near 2184 and 8820).
- Docs: `docs/workflows/e2e-testing.md` documents manifest format; no doc change needed for a new suite.
