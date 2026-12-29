# Session Collections - Backend Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 4 leaves (1 test-gate leaf + 3 implementation leaves)
- **Scope:** Collections data model + store methods (`internal/session`), aging policy knobs + archive eligibility/rollover/prune (`internal/config`, `internal/session/archive`, `internal/daemon`), and the RPC/HTTP surfaces (`internal/session`, `internal/comm/http`).

## Goal

Make collections a durable, owner-scoped store concept with identical SQLite and in-memory semantics, make `[session.aging]` able to keep collection members hot (never archive / `keep_hot_days` override), roll a collection as one unit to one archive bucket, and prune instead of archive - then expose all of it over RPC (`session.collection.*`) and HTTP (`/api/v1/session-collections`). Automated end-to-end proofs live in the hermetic e2e tier (`e2e/suites/session-collections/`).

## Architecture

- `01-collections-store` adds `internal/session/collections.go`, `internal/session/collections_memory.go`, two additive tables in `SQLiteStore.migrate()` (`internal/session/store_sqlite.go:127`), 8 methods on `Store` (`internal/session/store.go:252`) and their implementations plus the `DeleteSession` membership hook (SQLite `Delete` store_sqlite.go:1307; MemoryStore `Delete` session.go:941).
- `02-aging-policy` extends `AgingConfig` (`internal/config/schema_workflow.go:589`) and `archive.Options` (`internal/session/archive/manager.go:37`), implements the C3 eligibility rules (`internal/session/archive/eligibility.go:26,95`), the roll-together unit rollover and the prune path (`internal/session/archive/rollover.go:59`, `internal/session/archive/archive_file.go:31`), and wires options at daemon boot (`internal/daemon/components_boot_session.go:110-122`).
- `03-collections-surfaces` registers the 7 RPC topics in the session handler (`internal/session/session.go:2283,2299,2486`) with handlers in a new `internal/session/collections_handler.go`, and the HTTP routes + handlers (`internal/comm/http/server.go:1844-1888`, new `internal/comm/http/collections_handlers.go`).
- File ownership keeps the branch parallel-safe: `01` owns store files + `collections*.go`; `02` owns config/archive/daemon files; `03` owns `internal/session/session.go` and `internal/comm/http/`. `02` and `03` run concurrently after `01`; neither edits the other's files.

## Interface Contracts

Consumed from master (full definitions live there - this branch does not restate them):

- **C1 Collections data model** - owner `01-collections-store.md`; consumers `02-aging-policy.md` (reads `session_collection_members` table), `03-collections-surfaces.md` (store methods), UI leaves via RPC.
- **C2 Aging config** - owner `02-aging-policy.md`; consumers `03-collections-surfaces.md` is unaffected; Flutter settings leaf reads keys.
- **C3 Archive policy + daemon wiring** - owner `02-aging-policy.md`; consumer: daemon boot path.
- **C4 RPC + HTTP contract** - owner `03-collections-surfaces.md`; consumers `02-ui/*`.
- **C6 Tests** - both gate leaves.

Branch-local ownership map (the enforcement of contract boundaries):

| File / path | Owner leaf | Other leaves |
|---|---|---|
| internal/session/collections.go, collections_memory.go, store.go, store_sqlite.go, MemoryStore.Delete hook | 01-collections-store.md | do not edit (03 may call the methods) |
| internal/session/session.go (MemoryStore.Delete one-line hook only) | 01-collections-store.md | 03 adds only the handler map + dispatch switch entries; 02 never touches it |
| internal/config/schema_workflow.go, internal/config/schema_defaults.go, internal/session/archive/*.go, internal/daemon/components_boot_session.go | 02-aging-policy.md | do not edit |
| internal/session/session.go (map + switch), internal/session/collections_handler.go, internal/comm/http/collections_handlers.go, internal/comm/http/server.go | 03-collections-surfaces.md | do not edit |
| e2e/suites/session-collections/**, e2e/manifest.json | 00T-backend-tests.md (gate) | never edit |

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | [00T-backend-tests.md](00T-backend-tests.md) | gate leaf | none | 90K | G0a |
| 01 | [01-collections-store.md](01-collections-store.md) | leaf | backend gate validated | 85K | A |
| 02 | [02-aging-policy.md](02-aging-policy.md) | leaf | 01 REVIEWED | 85K | B |
| 03 | [03-collections-surfaces.md](03-collections-surfaces.md) | leaf | 01 REVIEWED | 80K | B |

Same-letter children (02, 03) are file-disjoint and dispatch together in one `delegate_task` call.

## Dispatch Protocol

### Phase 0: Test Gate

Dispatch `00T-backend-tests.md`: tests ONLY, must fail RED for missing-implementation reasons. It owns
the `e2e/manifest.json` edits for the backend suite. Validate in-session (main model) against the Test
Gate matrix; apply the delta protocol (LESSER artifact converges upward); commit gate tests; set the
three implementation children to TESTS_VALIDATED.

### Phase 1: Group A - 01-collections-store.md

Single dispatch. Brief carries: leaf path, C1 + C6, worktree absolute path, "Do NOT commit. Do NOT run
git add." Review in-session; commit the leaf's files; record REVIEWED.

### Phase 2: Group B - 02-aging-policy.md + 03-collections-surfaces.md (parallel)

One `delegate_task` call with two tasks; each brief names the file-ownership table above and states
"do not edit any file owned by the sibling leaf" (02: config/archive/daemon; 03: session.go handler
map + switch, collections_handler.go, comm/http). Review each in-session; commit each separately with
`git add <exact files>`; record REVIEWED.

### Phase 3: Integration review

Verify C1 methods are used correctly by C3 (member lookup SQL) and C4 (handlers); run the branch
Integration Test Plan; confirm no gate file changed; run `go build ./...` and `make agents-check`;
commit integration fixes; mark children COMPLETE and report to master.

If review finds gaps: re-dispatch the failing leaf with specific findings (max 3 cycles), set its
status back to IN_PROGRESS with a note, then re-review.

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document are implemented
- [ ] C1-C4 signatures, types, routes and paths match master exactly
- [ ] Gate tests (`e2e/suites/session-collections/**`, `e2e/manifest.json`) untouched by impl leaves
- [ ] `go build ./...` clean; `gofmt -l` empty on touched packages
- [ ] SQL is explicit-column, additive in `migrate()`, timestamps via `migrate.IsoTime`
- [ ] Branch-local file ownership respected (no sibling-owned file edited)
- [ ] No new package; no automations membership; no debug artifacts or line-number corruption

Output: APPROVED or a list of specific gaps with file:line.

## Coding Conventions

- **Language:** Go (go.mod toolchain; do not pin GOTOOLCHAIN).
- **Naming:** exactly as pinned in C1-C4.
- **Imports:** goimports grouping; no unused imports.
- **Errors:** sentinel vars (`ErrCollectionNameTaken`, `ErrCollectionNotFound`) + `fmt.Errorf("...: %w", err)`; `errors.Is` at the HTTP boundary.
- **SQL:** explicit column lists; additive DDL in `migrate()`; `migrate.IsoTime` for text timestamps; never `SELECT *` across schema drift.
- **Testing:** hermetic e2e tier only; `//go:build e2e`; `go test -tags e2e -count=1 -p 2 ./e2e/suites/session-collections/...`; regression sweep `go test -p 2 -short ./internal/session/... ./internal/config/... ./internal/comm/http/...`.
- **Formatting:** `gofmt -w` on changed files; `make agents-check` before integration commit.

## Requirement Traceability

| Req | Source (user words, verbatim when possible) | Plan element (leaf/task/contract) | Verified by |
|-----|---------------------------------------------|-----------------------------------|-------------|
| R1 | 'arbitrary session groups for a discreet but arbitrary set of sessions that have some relational significance to a user (for later retention)' — named 'collection'. | C1; 01-collections-store.md T1-T3 | e2e/suites/session-collections collections_store_test.go |
| R4 | 'keep hot and rolls together: these should be global daemon settings, not a per-session artifact' — [session.aging] gains keep_hot_days (default 90), never_archive_hot (default true), roll_together (default true), prune_instead_of_archive (default false, in rollover defaults). | C2; 02-aging-policy.md T1 | aging_policy_test.go config arm |
| R5 | keep hot semantic (owner pick 1b): never_archive_hot on => collection members are never archived or pruned; when unchecked keep_hot_days is an OVERRIDE for collection members: member eligible at last_activity + keep_hot_days; archived grace and cold grace do NOT apply to members. Non-members unchanged. Existing exclusions (attached clients, foreground, live lease, parked turns, child descriptors, current UTC month bucket) stay. keep hot toggle off => members follow default rules. | C3; 02-aging-policy.md T2 | aging_policy_test.go eligibility arm |
| R6 | roll_together on (default): all members of a collection move into ONE archive file bucketed by the month of the most recently active member; a collection rolls as a unit only when every member is eligible this run (otherwise the whole collection is skipped). roll_together off: each member rolls by its own last_activity month. | C3; 02-aging-policy.md T3 | aging_policy_test.go roll-together arm |
| R7 | prune_instead_of_archive on: eligible sessions are deleted instead of moved to archive files (no archive file written); RolloverReport gains Pruned []string; keep hot still blocks prune for collection members. | C3; 02-aging-policy.md T4 | aging_policy_test.go prune arm |
| R8 (backend part) | RPC session.collection.{list,get,create,update,delete,add_member,remove_member}; HTTP /api/v1/session-collections CRUD + members; no new package; docs update for owning pkg docs | C4; 03-collections-surfaces.md T1-T3; docs/workflows/archive.md edit in 02-aging-policy.md T5 | rpc_http_test.go; doc grep |
| R9 | DEFERRED: automations as collection members (mockup showed an automations tab). Model v1 = session ids only. Traceability row must say DEFERRED with follow-up GitHub issue note. | DEFERRED - follow-up GitHub issue filed by master orchestrator; no backend leaf implements automations membership | grep: no automations member column/table |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-backend-tests | TESTS_VALIDATED | 1 | RED confirmed; addendum: CollectionMember gains CollectionID `json:"collection_id"` (gate-pinned). Build-tag pattern: 3 gate test files = `e2e && collections_pending`; stub gate_pending_test.go keeps pkg loadable; lift tag at backend integration |
| 01-collections-store | COMPLETE | 1 | C1 implemented; committed 8b33a5ea7; gate arm GREEN |
| 02-aging-policy | COMPLETE | 1 | committed 916ee78e7; gate arm GREEN |
| 03-collections-surfaces | COMPLETE | 1 | committed 5b998a4ae; gate arm GREEN; added internal/rpc/proxy.go registrations + sessionErrorProxy |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS | IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until 00T-backend-tests reaches TESTS_VALIDATED; 02 and 03 stay PENDING until 01-collections-store is REVIEWED.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-backend-tests | 15m | 60 | full | none |
| 01-collections-store | 25m | 120 | full | none |
| 02-aging-policy | 30m | 140 | full | `go test -tags e2e -count=1 -p 2 ./e2e/suites/session-collections/...` (~2-4m) |
| 03-collections-surfaces | 25m | 120 | full | none |

Dispatch policy: one `delegate_task` call per wave (group B = 2 file-disjoint tasks); children run under a no-progress stall watchdog, not a wall-clock cap, so the declared bounded e2e sweep is progress. Stall-steer at ~1.5x declared wall; audit tool calls at 2x.

## Integration Test Plan

1. `go build ./...` - clean.
2. `gofmt -l internal/session internal/config internal/daemon internal/comm/http` - no output.
3. `go test -tags e2e -count=1 -p 2 ./e2e/suites/session-collections/...` - PASS.
4. `go test -p 2 -short ./internal/session/... ./internal/config/... ./internal/comm/http/... ./internal/daemon/... -count=1` - existing suites green.
5. `git diff <backend-gate-commit> -- e2e/suites/session-collections e2e/manifest.json` - empty.
6. `make agents-check` - passes with no new routing row.
7. Doc presence: `grep -n "keep_hot_days\|never_archive_hot\|roll_together\|prune_instead_of_archive\|session-collections" docs/workflows/archive.md` - all present.

## Test Gate

Test leaf: `00T-backend-tests.md` (G0a) - dispatched in Phase 0, validated by the control agent (orchestrator, in-session).

| # | Feature (from plan) | Source (leaf/spec section) | Unit tests | E2E tests | Status |
|---|---------------------|----------------------------|-----------|-----------|--------|
| F1 | Collection CRUD + store semantics (C1) | 01-collections-store.md T1-T3 | n/a (no new unit files) | e2e/suites/session-collections/collections_store_test.go | PENDING |
| F2 | MemoryStore parity + DeleteSession membership cleanup (C1) | 01-collections-store.md T2 | n/a | collections_store_test.go (memory arm) | PENDING |
| F3 | Aging config knobs + defaults + validation (C2) | 02-aging-policy.md T1 | n/a | aging_policy_test.go (config arm) | PENDING |
| F4 | never_archive_hot + keep_hot_days override eligibility (C3/R5) | 02-aging-policy.md T2 | n/a | aging_policy_test.go | PENDING |
| F5 | roll_together unit rolling + bucket override (C3/R6) | 02-aging-policy.md T3 | n/a | aging_policy_test.go | PENDING |
| F6 | prune_instead_of_archive + RolloverReport.Pruned (C3/R7) | 02-aging-policy.md T4 | n/a | aging_policy_test.go | PENDING |
| F7 | RPC session.collection.* topics + error mapping (C4) | 03-collections-surfaces.md T1 | n/a | rpc_http_test.go | PENDING |
| F8 | HTTP /api/v1/session-collections CRUD + members (C4) | 03-collections-surfaces.md T2 | n/a | rpc_http_test.go | PENDING |

Statuses: PENDING | DELTA (mismatch, resolution in progress) | VALIDATED

Delta log: none yet.

## Open Questions

- **Q1:** R8/C5 mention a "config get/set RPC" that verified anchors show does not exist in the daemon; the GUI config surface is HTTP GET/POST /api/v1/config/main. Backend leaves add no RPC pair - the card (UI branch leaf 03) uses the existing HTTP surface. See master Open Questions Q1.
- **Q2:** automations membership is DEFERRED (R9) - no backend leaf adds an automations table or column.

## Notes

- `archive.Manager` options are effective booleans; `AgingConfig` uses `*bool` so nil = true (default). The daemon converts with `EffectiveNeverArchiveHot()` / `EffectiveRollTogether()` at `components_boot_session.go:110-133`.
- All audit anchors in the leaf documents were verified at authoring time (2026-12-28) against the
  worktree; they may drift by a few lines only if another session touched the files (none expected).
