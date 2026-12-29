# Backend Test Gate (collections store + aging policy + RPC/HTTP) - Test-Gate Leaf

> **DISPATCH INSTRUCTION:** You are the implementer for this test-gate leaf. Write TESTS ONLY - no
> production code, no implementation. Every test must fail RED because the implementation is missing
> (compile-RED on undefined symbols is acceptable and expected). Do NOT delete, skip, or weaken
> tests. Do NOT commit. Do NOT run git add. Do NOT use read_file on existing source files - explore
> with search_files or terminal cat. After writing a file, do NOT read it back; write once and stop.
> Report files touched, verify output, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Create the hermetic e2e suite `e2e/suites/session-collections/` pinning C1 (collections store, SQLite + MemoryStore), C2/C3/R5-R7 (aging config, eligibility, roll-together, prune), C4 (RPC + HTTP surfaces), and register it in `e2e/manifest.json`.
- **Dependencies:** none (dispatched first in Phase 0a)
- **Estimated Context:** 90K
- **Budget:** wall 15m | tool calls 60 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** G0a

## Goal

One hermetic Go e2e suite (`e2e/suites/session-collections/`, `//go:build e2e`, package
`session_collections_test`) that pins the backend feature before any implementation leaf runs. The
suite lives in the e2e tier per repo policy (`docs/workflows/e2e-testing.md:268`
NO-NEW-UNIT-TESTS): it MAY import `internal/session`, `internal/session/archive`, and
`internal/config` directly for store/policy arms, and drives a real harness daemon for RPC/HTTP arms.

## Context

- Repo policy: `docs/workflows/e2e-testing.md:19` "Writing a suite" - suites live in
  `e2e/suites/<name>/` with `//go:build e2e`; `:55` manifest format; `:268` NO-NEW-UNIT-TESTS.
- Harness: `harness.Start(t)` returns `*Stack` with `StateDir` (daemon data dir; sessions DB is
  `filepath.Join(s.StateDir, "sessions.db")`), `SocketPath`, `HTTPBaseURL()`, `CreateSession(t,name,cwd)`.
  RPC: `harness.DialRPC(t, s.SocketPath)` then `rpc.CallResult(method, params) map[string]any`.
- Store test pattern to copy: `internal/session/archive/rollover_gate_test.go` (fixture opens a
  throwaway `SQLiteStore` with the real DDL; timestamps use `migrate.IsoTime`). Do NOT create a new
  `_test.go` under `internal/` - only under `e2e/suites/session-collections/`.
- Manifest pins: `e2e/suites/manifest/manifest_completeness_test.go` asserts every suite is reachable
  from `path_map`, every `path_map` key names a declared suite, every scenario's `paths` match a key,
  and `diff` is `S|M|L`. `generated` must be bumped to the authoring date (2026-12-29).

## Verified Anchors

- internal/session/store.go:252 - `type Store interface` (methods pinned by C1).
- internal/session/session.go:557 - `type MemoryStore struct`; :941 - `func (s *MemoryStore) Delete(id string) bool`.
- internal/session/store_sqlite.go:127 - `func (s *SQLiteStore) migrate() error`; :1307 - `Delete`.
- internal/session/archive/manager.go:37 - `Options`; :68 - `RolloverReport`; :99 - `NewManagerWithOptions`.
- internal/session/archive/eligibility.go:26 - `Eligible`; :95 - `ineligibleReason`; :104 current month bucket return.
- internal/session/archive/rollover.go:59 - `Rollover`; :162 `loadCandidates`; :456 `deleteHotAndMarkDone`; :482 `deleteAggregateTx`.
- internal/session/archive/archive_file.go:31 - `archiveFileName(lastActivity time.Time) string`.
- internal/config/schema_workflow.go:589 `AgingConfig`; :617 `NormalizeSessionAgingDefaults`; :634 `ValidateSessionAging`.
- internal/daemon/components_boot_session.go:110-122 - archive options wiring.
- internal/comm/http/server.go:1844-1888 - session route registration block.
- e2e/harness/daemon.go:86 `type Stack struct` (:93-96 MeeptHome/StateDir/SocketPath); :250 `Start`; :1073 `HTTPBaseURL`; :1137 `CreateSession`.
- e2e/harness/clients.go:306 - `DialRPC`.

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Suite directory `e2e/suites/session-collections/` with `collections_store_test.go`,
  `aging_policy_test.go`, `rpc_http_test.go` (shared helpers may live in `helpers_test.go` in the
  same package).
- `e2e/manifest.json` entries: suite `{name: "session-collections", dir:
  "e2e/suites/session-collections", status: "implemented"}`; `path_map` key
  `"e2e/suites/session-collections": ["session-collections"]` plus `session-collections` appended to
  the lists for `"internal/session/"`, `"internal/session/archive/"`, `"internal/comm/http/"`,
  `"internal/config/"`, `"internal/daemon/"`; scenarios `session-collections-01` .. `-06` with
  `diff` in S|M|L and `paths` matching a `path_map` key.

### What This Leaf Consumes

- C1 Collections data model (owner 01-collections-store.md) - `Collection`, `CollectionMember`,
  `CollectionCreateParams`, `CollectionUpdateParams`, `ErrCollectionNameTaken`,
  `ErrCollectionNotFound`, Store methods.
- C2 Aging config (owner 02-aging-policy.md) - `KeepHotDays`, `NeverArchiveHot`, `RollTogether`,
  `PruneInsteadOfArchive`, `EffectiveNeverArchiveHot()`, `EffectiveRollTogether()`.
- C3 Archive policy (owner 02-aging-policy.md) - `archive.Options` additions, `RolloverReport.Pruned`,
  R5/R6/R7 semantics.
- C4 RPC + HTTP contract (owner 03-collections-surfaces.md) - 7 RPC topics, 7 HTTP routes, 404/409.
- C6 Tests.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Pin C1 store semantics for SQLiteStore and MemoryStore | Create: `e2e/suites/session-collections/collections_store_test.go` | `go test -tags e2e -count=1 -p 2 ./e2e/suites/session-collections/ -run TestCollectionsStore` | compile-RED: `session.CreateCollection` etc. undefined | PASS | Given two stores; When create duplicate name -> `ErrCollectionNameTaken`; empty name -> error; add same member twice -> one row, position unchanged; DeleteSession -> membership rows gone, collection remains; DeleteCollection -> member rows gone |
| T2 | Pin C2 config defaults/validation + C3 eligibility/roll-together/prune | Create: `e2e/suites/session-collections/aging_policy_test.go` | `go test -tags e2e -count=1 -p 2 ./e2e/suites/session-collections/ -run TestAgingPolicy` | compile-RED: `KeepHotDays`/`EffectiveNeverArchiveHot`/`Options.KeepHotDays`/`Pruned` undefined | PASS | Given aged sessions in/out of a collection; When NeverArchiveHot -> members ineligible; When false with KeepHotDays=90 -> member deadline is last_activity+90d (no archived/cold grace), exclusions still apply; roll_together -> one archive file keyed by newest member's UTC month, any ineligible member skips whole collection; PruneInsteadOfArchive -> `report.Pruned` holds id, no archive file |
| T3 | Pin C4 RPC + HTTP over a real harness daemon | Create: `e2e/suites/session-collections/rpc_http_test.go` | `go test -tags e2e -count=1 -p 2 ./e2e/suites/session-collections/ -run TestCollectionSurfaces` | RPC method not found / HTTP 404 on all routes | PASS | Given a started harness daemon and two sessions; When RPC `session.collection.create` with session_ids, then HTTP GET list / GET by id / PATCH / POST member / DELETE member / DELETE; Then JSON shapes match C4, duplicate name -> 409, unknown id -> 404, deleting a session over RPC removes it from the collection |
| T4 | Register the suite in the manifest | Modify: `e2e/manifest.json` (suite, path_map, scenarios, `generated` = 2026-12-29) | `go test -tags e2e -count=1 ./e2e/suites/manifest/` | manifest pins fail on unregistered suite/scenario path | PASS | Given the new suite dir; When the manifest suite runs; Then all manifest completeness pins pass |

Given/When/Then: acceptance criteria are spec form; do not assert wording beyond the C1-C4 keys.

**T1 specifics:** cover `CreateCollection` (id minted `coll-` + 16 hex when ID empty, supplied ID
kept, name trimmed, empty/whitespace name error, duplicate `(owner_id,name)` -> `ErrCollectionNameTaken`),
`GetCollection`/`ListCollections("")` (all) vs owner-scoped, `UpdateCollection` (pointer fields; nil
leaves the field; updated_at refreshed, created_at stable), `DeleteCollection` (unknown -> `ErrCollectionNotFound`),
`AddCollectionMember` idempotent + `position` = max+1, `RemoveCollectionMember` idempotent,
`ListCollectionMembers` ordering `(position, added_at, session_id)`, `CollectionIDsForSession`,
`Collection.MemberIDs` order, `DeleteSession` removing membership rows without deleting the collection
(open the SQLite DB after `Delete` and count rows if the store API cannot observe it), and the same
matrix against `session.NewMemoryStore`.

**T2 specifics:** config arm - zero `AgingConfig` normalized by `NormalizeSessionAgingDefaults` yields
`KeepHotDays == 90`, `EffectiveNeverArchiveHot() == true`, `EffectiveRollTogether() == true`,
`PruneInsteadOfArchive == false`; explicit `false` pointers yield `false`; `ValidateSessionAging`
rejects `KeepHotDays < 0` and accepts 0/90. Policy arm - build an `archive.Manager` over a temp
`SQLiteStore` with `Options{Now: fixed clock, GraceDays: 45, ColdGraceDays: 365, ...}` per subtest;
seed sessions via `CreateSession` with explicit `CreatedAt`/last_activity (or SQL UPDATE on
`last_activity` using `migrate.IsoTime`) and collection rows via the C1 store API; assert
`Eligible(ctx, RolloverOptions{})`; assert `Rollover` report shape + archive files under the manager's
archive dir (decode `report.Archives` keys / list dir). Roll-together newest-member bucket: two
members in different months both aged > 365d -> one archive file named for the NEWEST member's UTC
month and `report.Rolled` holds both ids; make one member ineligible (attached client / current month
/ lease callback) -> both skipped and `report.Rolled` empty. `RollTogether: false` -> two archive
files, one per member's month. Prune arm - `PruneInsteadOfArchive: true` with one eligible session:
`report.Pruned` contains its id, `report.Rolled` does not, archive dir has no session file for it,
hot row gone; with `NeverArchiveHot: true` and the session a collection member: `Pruned` empty.

**T3 specifics:** create sessions via `stack.CreateSession(t, "collection-a", stack.ProjectDir)` (or
RPC `session.create`); call RPC via `harness.DialRPC(t, stack.SocketPath).CallResult(...)`; HTTP via
`stack.HTTPBaseURL()` with the harness's TLS-skip client pattern (`e2e/suites/session-storage/conv_only_durability_test.go`
shows the client + auth header setup - copy its HTTP call shape). Assert exact JSON key sets from C4
(`id`, `name`, `description`, `owner_id`, `created_at`, `updated_at`, `member_ids` on Collection;
`collection_id`, `session_id`, `position`, `note`, `added_at`, `added_by` on CollectionMember).

## Self-Verification Checklist

- [ ] Tests only - zero production files touched
- [ ] `go vet -tags e2e ./e2e/suites/session-collections/` compiles (RED must be at test-compile or assertion level, not syntax)
- [ ] `go build ./...` still clean
- [ ] Every test fails RED for a missing-implementation reason (record the first error line per task)
- [ ] Manifest: `go test -tags e2e -count=1 ./e2e/suites/manifest/` passes once entries are added
- [ ] No existing unit test file created or renamed (docs/workflows/e2e-testing.md:268)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** per-task commands; last 20 lines of RED output
3. **Deviations:** none / list with rationale
4. **Discovered issues:** every NEW problem found with evidence

## Review Checklist (For Review Agent)

- [ ] Every matrix row F1-F8 in master ## Test Gate maps to a named test
- [ ] RED failures are missing-implementation, not test bugs
- [ ] Assertions pin exact C1-C4 keys/semantics (no weaker substitutes)
- [ ] Only files under `e2e/suites/session-collections/` and `e2e/manifest.json` created/modified
- [ ] No line-number corruption; no debug artifacts

Output: APPROVED or specific gaps with file + line references.

## Notes

- Keep the aging fixture clock injectable (`Options.Now`) - never wall-clock sleeps.
- The archive package's eligibility rules need `LeaseActive`/`ParkedTurns` nil by default; a subtest
  can pass `LeaseActive` returning true to prove the lease exclusion still wins over keep-hot.
- Do not touch `e2e/manifest.json` entries for other suites except appending `session-collections` to
  the listed path_map arrays.
