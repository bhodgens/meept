# Fork Threads + Thread Subsystem Removal - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none
- **Children:** 4 branch orchestrators + 1 top-level leaf (05-docs-gates.md)
- **Scope:** Fix every fork gap found in the 2026-12-29 fork audit, replace the session 'thread' UI surface with a `fork thread` action, fully remove the thread subsystem, keep branches for a later review issue.

**Owner rulings baked into this tree (2026-12-29):**

- **R1a:** FULL DELETE of threads: UI, router, RPC/HTTP/CLI, service, config knob, `session_threads` table (SQLite migration drops it), `threads`/`active_thread_id` JSON fields, docs regen.
- **R2a:** A fork inherits ALL bindings: `project_id`, `project_path`, `worktree_id`, `worktree_path`, `owner_id`, `employee_id`, `goal_id`, `no_fence`.
- **R3a:** GUI `fork thread` lives in the message bubble menu (fork at that message) AND the session row menu (fork at the session leaf). Name prompt prefilled `fork of <name>`. Unpersisted live bubbles have the action disabled.
- **R4a:** Status bar shows `fork of <parent name>` for sessions with `parent_kind == "fork"`; the old thread label slot is removed.
- **R5a:** TUI adds `/fork` (fork current session at leaf) and `/fork <message-id> [name]` plus a command palette entry.
- **R6c:** Add `meept session fork <message-id> [--session] [--name]`; DELETE `meept branch fork` now. `meept branch list|navigate|tree` stays (branches review later).
- **R7a:** Add the viewer/ownership check to fork on BOTH HTTP and RPC (single-user mode is a no-op).
- **R8a:** Test scope: one Go e2e suite `e2e/suites/session-fork`, Flutter widget tests for the fork menu and thread-UI absence, Go unit test updates for thread removal.

## Goal

The 2026-12-29 fork audit found six gaps in session fork: SQLite fork drops message `parts`; forks have no bindings (no working dir, no owner); the HTTP and RPC fork paths have no viewer check; the TUI has an unused `ForkSession` client; the GUI has no fork action; there is no e2e suite. Separately, the thread subsystem ("topic partition inside a session") has an inert config knob, unwired summaries, unpersisted router threads, and no e2e coverage.

This tree closes every gap and retires the thread subsystem in favor of the fork model: a "fork thread" is a fork at a message (prefix copied into a new session), and the old thread UI surface is deleted.

## Architecture

Four serial stages because the work shares hot files:

- **S1 (branch 01-fork-core):** Go store / service / HTTP / RPC fork fixes. Owns `internal/session/store_sqlite.go`, `internal/session/session.go`, `internal/services/session_service.go`, `internal/comm/http/api_handlers.go` fork handler.
- **S2 (branch 02-fork-surfaces + branch 04-gui-fork, concurrent, file-disjoint):** CLI + TUI + e2e suite (Go) run in parallel with the Flutter GUI work.
- **S3 (branch 03-threads-backend-removal):** delete the Go thread subsystem and drop the table. Runs after S2 because the TUI and GUI must stop calling thread endpoints first.
- **S4 (leaf 05-docs-gates):** docs regen, full gates, branches-review issue draft.

Within each branch, leaves that touch the same file run in ordered groups (see each orchestrator).

## Interface Contracts

### C1: ForkSession store semantics (owner: 01-fork-core/01-fork-store-fidelity.md)

```
// internal/session/store_sqlite.go - SQLiteStore.ForkSession(sourceSessionID string, fromMessageID int64, newName string) (*Session, error)
// Additional columns copied from the source session row into the fork INSERT:
//   project_id, project_path, worktree_id, worktree_path, owner_id, employee_id, goal_id, no_fence
// Message copy additionally carries the `parts` column (source_messages -> fork messages)
// across the recursive-CTE SELECT and the INSERT (columns: ..., parts, ...).
// internal/session/session.go - MemoryStore.ForkSession: same 8 binding fields copied.
```

### C2: Fork authorization (owner: 01-fork-core/02-fork-auth.md)

```
// internal/services/session_service.go
func (s *SessionService) ForkSessionViewable(ctx context.Context, req ForkSessionRequest, viewer *session.Viewer) (*session.Session, error)
//   same validation as ForkSession; refusal (wrapError ErrNotFound) when !viewerMatches(store.Get(req.SessionID), viewer)
// internal/comm/http/api_handlers.go handleSessionFork:
//   if !s.sessionReadableByViewer(r.Context(), id) { s.writeError(w, http.StatusNotFound, "session not found: "+id); return }
// internal/session/session.go handleForkMsg: viewer arrives in the session.fork PAYLOAD as viewer_user_id
//   (explicit; bus carries no identity, internal/session cannot import internal/rpc). Empty = allowed.
//   Refusal error text contains "session not found". [AMENDED 2026-12-30 - see 02-fork-auth.md Addendum]
// HTTP refusal fires BEFORE the service call and covers unknown ids too (same 404 body).
```

### C3: CLI vocabulary (owner: 02-fork-surfaces/01-cli-session-fork.md)

```
meept session fork <message-id> [--session <session-id>] [--name <name>]   // primary, calls RPC session.fork
// cmd/meept/branch.go: newBranchForkCmd and its AddCommand line are DELETED;
// branch list/navigate/tree stay untouched.
```

### C4: TUI fork grammar (owner: 02-fork-surfaces/02-tui-fork-and-thread-ui-removal.md)

```
/fork                       // fork current session at its leaf message (leaf_message_id via session.get or the loaded session)
/fork <message-id> [name]   // fork at that message
// palette entry: "fork session"
// deleted: thread indicator widget, thread switching, session.thread.list call
```

### C5: GUI fork action + lineage label (owner: 04-gui-fork/02-fork-thread-actions.md)

```
// ui/flutter_ui/lib/services/sdk_client.dart
Future<Session> forkSession(String sessionId, int fromMessageId, {String? name})
// POST /api/v1/sessions/$sessionId/fork  body {"from_message_id": fromMessageId, "name": name ?? ""}
// Bubble menu: enabled only when int.tryParse(message.id) != null
// Row menu: from_message_id = session.leafMessageId (session row carries leaf_message_id)
// Name dialog default: "fork of <session.title>"; after fork: open the new session and refresh the list
// Status bar: when session.parentKind == "fork", render "fork of <parentTitle>" (parent resolved from the loaded session list)
```

### C6: Threads removal end state (owner: 03-threads-backend-removal/*)

```
// No Go symbol, RPC topic, HTTP route, CLI command, config key, or JSON field for threads remains.
// Fresh DB has no session_threads table (migration drops it if present).
// Session JSON: no "threads", no "active_thread_id".
// GET/POST/PUT/DELETE /api/v1/sessions/{id}/threads* -> 404. session.thread.* RPC -> unknown-method error.
// meept thread -> unknown command. config session.threads_enabled -> removed from schema and defaults.
// Conversation key for every turn is the session's own conversation id (no topic routing).
```

### C7: Branch handover doc (owner: 05-docs-gates.md)

```
plans/20261229-fork-threads-branches-issue.md   // sibling file OUTSIDE the tree dir (check_plan_tree rule)
// paste-ready `gh issue create` command: branches concept/code review; anchors:
// internal/session/branch.go, cmd/meept/branch.go, session_messages.parent_id/branch_id, session.leaf_message_id
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01 | 01-fork-core/orchestrator.md | branch | none | 90K | S1-A |
| 02 | 02-fork-surfaces/orchestrator.md | branch | 01 | 100K | S2-A |
| 03 | 03-threads-backend-removal/orchestrator.md | branch | 02, 04 | 120K | S3-A |
| 04 | 04-gui-fork/orchestrator.md | branch | 01 | 95K | S2-B (parallel with 02) |
| 05 | 05-docs-gates.md | leaf | 01, 02, 03, 04 | 60K | S4-A |

## Dispatch Protocol

For each stage, in dependency order. Full recipe: skill `hierarchical-plan-execution`.

### Phase 0: Test Gate (per code branch, before ANY implementation dispatch)

Dispatch the branch's `00T-` leaf first: tests only, fail RED for missing-implementation reasons (or, for removal, RED absence-gate assertions + compile). Validate in-session against the Test Gate matrix; apply the delta protocol; commit gate tests; set children to TESTS_VALIDATED. Then implementation may dispatch.

### Phase 1: Dispatch Concurrency Group

- **S1:** branch 01 (leaves 01 then 02, serial on shared files).
- **S2:** dispatch branch 02 (leaves 01 then 02) and branch 04 (leaves 01 then 02) concurrently in one `delegate_task` call where file-disjoint.
- **S3:** branch 03 leaves in order 01, 02, 03, 04.
- **S4:** leaf 05.

Context includes: full leaf text + contracts C1-C7 + coding conventions + source anchors.

### Phase 2: Review and Commit Each Child

Review in-session (main model, never a delegated reviewer). Check leaf spec, contracts, Review Checklist; run verify commands. Pass: commit + status REVIEWED. Gaps: re-dispatch with findings, max 3 cycles.

### Phase 3: Integration Review

After all children REVIEWED: run the full gate set in Integration Test Plan; verify contracts; commit; set COMPLETE.

## Review Checklist

- [ ] All tasks from the leaf document are implemented
- [ ] Interface contracts satisfied
- [ ] Gate tests pass GREEN; `git diff` shows no gate-test modification
- [ ] Tests written and passing
- [ ] Code follows project conventions (gofmt / dart format)
- [ ] No scope creep; no debug artifacts; no TODOs/placeholders
- [ ] No line-number corruption (`     N|` prefixes)

## Coding Conventions

- **Go:** gofmt; wrap errors with `%w`; lowercase unexported names; table-driven tests; no new deps.
- **Dart/Flutter:** `dart format`; riverpod providers; AppPalette colors (no hardcoded hex); existing dialog patterns (`showRenameSessionDialog`).
- **Tests:** Go unit tests beside the code; e2e tests under `e2e/suites/session-fork/` with `//go:build e2e`; Flutter tests under `ui/flutter_ui/test/`.
- **Docs:** hand-written docs edited only where they mention threads; regenerate generated docs (`make docs-generate`, `go run ./cmd/llmdoc -output docs/generated/llms-readme-full.txt`).

## Requirement Traceability

| Req | Source (user words) | Plan element | Verified by |
|-----|---------------------|--------------|-------------|
| R1 | "fix all the gaps" | 01/01 parts+bindings, 01/02 auth, 02/01 CLI, 02/02 TUI, 04/02 GUI, 02/00T e2e | e2e suite + unit tests |
| R2 | "replace the session 'thread' UI surface with a 'fork thread' option" | 04/01 remove thread UI; 04/02 fork thread actions; 02/02 TUI | Flutter widget tests; TUI command test |
| R3 | "we'll fully depricate 'threads'" | 03 branch (all leaves); 04/01; 02/02 | absence gates in 03/00T + `make docs-check` |
| R4 | "retain branches for further review later (create a gh ...)" | 05-docs-gates (sibling issue draft) | `plans/20261229-fork-threads-branches-issue.md` exists; branches code untouched |
| R5 | ruling 2a: inherit all bindings | 01/01 | TestSQLiteStore_ForkSession_InheritsBindings |
| R6 | ruling 3a: bubble+row fork, name prompt, disable unpersisted | 04/02 | Flutter widget tests |
| R7 | ruling 4a: status bar `fork of <parent>` | 04/02 | status_bar widget test |
| R8 | ruling 5a: TUI `/fork` forms | 02/02 | TUI command test |
| R9 | ruling 6c: `meept session fork`, delete `branch fork` | 02/01 | CLI unit tests |
| R10 | ruling 7a: viewer check HTTP+RPC | 01/02 | HTTP + RPC auth tests |
| R11 | ruling 8a: Go e2e + Flutter widget + unit | 02/00T, 04/00T, 03/00T | gate leaves |
| R12 | ruling 1a: full delete incl. table, JSON fields, RPC/HTTP/CLI, config, docs | 03/01-04 | absence gates + docs-check |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 01-fork-core | COMPLETE | 1 | Stage S1 complete 2026-12-30: commits 11d43243f (plan), e3ecc1ca3 (code). |
| 02-fork-surfaces | COMPLETE | 1 | S2 complete 2026-12-30: commits 3760aa122 (e2e gates), db32312fb (CLI), e5df77fa1 (TUI). |
| 03-threads-backend-removal | COMPLETE | 1 | S3 complete 2026-12-30: all 4 removal leaves + 6 absence gates GREEN; go build GREEN; deadcode gate PASS; C6 grep zero. |
| 04-gui-fork | COMPLETE | 1 | S2 complete 2026-12-30: commits 3760aa122 (gates), 6cf77d3b8 (remove thread UI), 36a6e64d7 (fork actions). |
| 05-docs-gates | COMPLETE | 1 | Reviewed 2026-12-30: live thread docs scrubbed + docs/concepts/threads.md deleted; generated docs regenerated (make docs-generate, llmdoc, make graphs); docs-check + graphs-check GREEN; go build GREEN; 6 absence gates + e2e session-fork GREEN; stale TUI branch-help wording fixed. |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 01-fork-core/00T-fork-core-tests | 15m | 50 | full | none |
| 01-fork-core/01-fork-store-fidelity | 25m | 110 | full | none |
| 01-fork-core/02-fork-auth | 20m | 80 | full | none |
| 02-fork-surfaces/00T-e2e-fork-suite | 25m | 110 | full | `go test -tags e2e ./e2e/suites/session-fork/` (~5m) |
| 02-fork-surfaces/01-cli-session-fork | 15m | 60 | low | none |
| 02-fork-surfaces/02-tui-fork-and-thread-ui-removal | 25m | 120 | full | none |
| 03-threads-backend-removal/00T-threads-removal-gates | 20m | 80 | full | none |
| 03-threads-backend-removal/01-dispatcher-router-removal | 25m | 130 | full | `go test ./internal/agent/...` (~8m) |
| 03-threads-backend-removal/02-chat-identity-thread-removal | 20m | 100 | full | none |
| 03-threads-backend-removal/03-session-thread-subsystem-removal | 25m | 130 | full | `go test ./internal/session/...` (~6m) |
| 03-threads-backend-removal/04-rpc-http-cli-config-removal | 25m | 110 | full | none |
| 04-gui-fork/00T-gui-fork-tests | 20m | 70 | full | `flutter test` (~5m) |
| 04-gui-fork/01-remove-thread-ui | 20m | 80 | low | none |
| 04-gui-fork/02-fork-thread-actions | 25m | 120 | full | none |
| 05-docs-gates | 25m | 100 | low | `make test -p 2` (~20m), `make docs-check` (~3m) |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to the concurrency cap over file-disjoint leaves; thinking `low` briefs open with "MECHANICAL LEAF: minimal deliberation; do not re-derive pinned contracts."

## Integration Test Plan

1. `go build ./...`
2. `go test ./internal/session/... ./internal/services/... ./internal/comm/http/... ./internal/agent/...`
3. `go test -tags e2e ./e2e/suites/session-fork/`
4. `cd ui/flutter_ui && flutter test`
5. Absence gates: `rg -n "session\.thread|ThreadRouter|topic_detector|thread_selector|thread_service|ThreadsEnabled|session_threads" internal cmd ui/flutter_ui/lib` returns only the allowed branches-review anchors (zero matches expected).
6. `make docs-check` and `go run ./cmd/llmdoc -output docs/generated/llms-readme-full.txt` (clean diff after regen).

## Test Gate

Test leaves: 01-fork-core/00T-fork-core-tests.md, 02-fork-surfaces/00T-e2e-fork-suite.md, 03-threads-backend-removal/00T-threads-removal-gates.md, 04-gui-fork/00T-gui-fork-tests.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F1 | Fork copies parts | 01/01 T1 | TestSQLiteStore_ForkSession_CopiesParts | session-fork TestForkParts | PENDING |
| F2 | Fork inherits all 8 bindings | 01/01 T2 | TestSQLiteStore_ForkSession_InheritsBindings, TestMemoryStore_ForkSession_InheritsBindings | session-fork TestForkBindings | PENDING |
| F3 | Fork auth check HTTP+RPC | 01/02 T1,T2 | http fork viewer tests, session fork viewer test | session-fork TestForkAuth | PENDING |
| F4 | CLI session fork; branch fork gone | 02/01 T1,T2 | cmd/meept session_fork test | session-fork CLI path | PENDING |
| F5 | TUI /fork + thread UI removed | 02/02 T1,T2 | internal/tui command test | n/a (TUI unit) | PENDING |
| F6 | Threads backend removed | 03 branch | 00T-threads-removal-gates | absence gates | PENDING |
| F7 | GUI fork thread + lineage label; thread UI gone | 04/01, 04/02 | Flutter widget tests | gui-flows (dart e2e, optional) | PENDING |
| F8 | Docs + issue handover | 05 | docs-check | n/a | PENDING |

## Notes

- The branches review issue draft lives at `plans/20261229-fork-threads-branches-issue.md` (sibling, outside this tree dir).
- Stage ordering is mandatory: 01 -> {02, 04} -> 03 -> 05. Files shared across stages: `internal/session/session.go`, `internal/session/store_sqlite.go`, `ui/flutter_ui/lib/widgets/status_bar.dart`, `e2e/manifest.json`.
- Owner standing rules: implementation leaves never commit; orchestrator reviews in-session; discovered issues are reported in the leaf report.
