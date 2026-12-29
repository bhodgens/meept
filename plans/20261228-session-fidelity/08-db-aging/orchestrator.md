# 08 sessions.db Time-Series Aging - Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this branch node.
> Dispatch leaf implementers, review in-session, re-dispatch gaps, track completion.
> Do NOT implement code yourself. Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../../master.md
- **Children:** 4 leaf documents (00T gate + 3 implementation)
- **Scope:** Time-series aging of sessions.db: monthly archive files, crash-safe rollover, ArchivedStore facade (session.Store), thaw with message-id remap, search fan-out opt-in, daemon config/ticker/CLI/RPC, backup inclusion.

## Goal

sessions.db is one unbounded SQLite file: all messages, tool calls, FTS, and vectors live in it, with no retention or rollover. This branch implements the owner-approved design (D5): hot sessions.db keeps recent data; sessions older than grace thresholds move as whole session aggregates into monthly archive files `sessions-YYYYMM.db` under `<data_dir>/archive` (or `session.aging.archive_dir`). A facade implements `session.Store` over hot + archives with lazy read-only archive handles, idempotent crash recovery via a ledger, auto-thaw on message access (configurable), hot-only search by default with opt-in archive fan-out, and full daemon integration (config, ticker, CLI, RPC, backup, embedder).

## Architecture

- Archive format: identical schema to hot (created by the same `migrate()` DDL with the configured embedding dim), plus `archive_meta(key,value)`: embedding_dim, format_version, created_at, source. Bucket = month of session last_activity (UTC). Archives are immutable except during rollover copy, thaw move-back, and recovery; opened read-only by readers.
- Hot ledger: `session_rollover_ledger(session_id PK, archive_file, state committing|done|thawing|recovering?, message_id_map_json, created_at, updated_at)` — states pinned: committing -> done (rollover); thawing -> done-removed? Pinned states: `committing` (copied+committed, hot rows pending delete), `done` (hot deleted), `thawing` (copied back to hot, archive rows pending delete), `thawed` (archive rows deleted; row kept or deleted? ledger row deleted on thawed completion). Keep ledger only for archive-resident sessions: on thaw completion delete ledger row. Recovery completes pending deletes in both directions.
- New package `internal/session/archive` (requires path_map + allowlist entries in the same commit per new-package commit checklist): Manager (eligibility, rollover, recover, vacuum) and ArchivedStore implementing `session.Store` by delegating hot methods to `*SQLiteStore` and dispatching id-addressed reads to the archive containing the session.
- Message ids are per-file AUTOINCREMENT rowids: moving whole sessions never rewrites ids; thawing back into hot MUST remap message ids in one hot transaction (parent_id, leaf_message_id, tool_calls.message_id, vectors.message_id, FTS rowids) using an id map stored in the ledger for recovery.
- Search: default hot-only; opt-in fan-out (`include_archives=true`) iterates archives sequentially/bounded, merges normalized ranks.
- Daemon: facade constructed in components_boot_session.go, concrete *SQLiteStore asserts replaced with capability interfaces, maintenance ticker from the spill-sweep template, config section `[session.aging]`, CLI `meept session rollover`, RPC `session.rollover`, backup path inclusion, embedding worker hot-only.

Waves are serial: 01 creates the package + Manager; 02 builds the facade on the Manager types; 03 wires the daemon and surfaces.

## Interface Contracts

### C-H1: Archive format + rollover Manager (master GC10; owner 01-archive-rollover-core.md)

```
// internal/session/archive (new package)
type RolloverOptions struct { DryRun bool; SessionIDs []string } // empty SessionIDs = eligible scan
type RolloverReport struct {
    Rolled    []string          `json:"rolled"`     // session ids moved (or would move on DryRun)
    Skipped   []string          `json:"skipped"`
    Archives  map[string]int    `json:"archives"`   // file -> sessions in it after run
    Bytes     int64             `json:"bytes_archived"`
}
type RecoverReport struct { CompletedRollovers []string; CompletedThaws []string; OrphanArchiveSessions []string }
func NewManager(hot *session.SQLiteStore, archiveDir string) (*Manager, error)
func (m *Manager) Eligible(ctx context.Context, opts RolloverOptions) ([]string, error)
func (m *Manager) Rollover(ctx context.Context, opts RolloverOptions) (*RolloverReport, error)
func (m *Manager) Recover(ctx context.Context) (*RecoverReport, error)
func (m *Manager) VacuumHot(ctx context.Context) error   // VACUUM + wal_checkpoint(TRUNCATE)
// archive_meta keys: embedding_dim, format_version, created_at, source
// eligibility: (archived=1 AND last_activity < now-grace_days) OR (last_activity < now-cold_grace_days);
//   excluded: current month bucket, attached_clients != '[]', foreground=1, live turn/compaction lease,
//   child_descriptors rows parented by session, parked_turns rows referencing session (checked via hot helpers/callbacks).
// aggregate copied per session: sessions, session_messages, session_tool_calls, session_messages_fts (+shadow via triggers),
//   session_messages_fts_trigram, session_message_vectors, session_threads, designation_history,
//   session_projection_cache, session_message_edges. Verified per-table counts + PRAGMA integrity_check on archive.
// Delete from hot: DELETE FROM sessions (cascade) + explicit vectors/edges/projection rows; ledger transitions.
```

### C-H2: ArchivedStore facade (GC10; owner 02-archived-store-facade.md)

```
// internal/session/archive: type ArchivedStore struct{ hot *session.SQLiteStore; mgr *Manager; locator *Locator; ... }
// implements session.Store (internal/session/store.go:107-283). Hot-delegated methods call hot directly.
// id-addressed reads: if session in locator -> open archive read-only (?mode=ro, LRU handles, timeout) and run read query there;
//   ErrArchivedReadOnly for write methods targeting an archived session.
// Locator: built at boot from ledger(done) + archive sessions tables; in-memory map sessionID -> archive path; mutex-guarded.
// func (s *ArchivedStore) Thaw(ctx, sessionID string) error  // idempotent; ledgers state=thawing; copies aggregate back
//   remapping message ids in one hot tx; verify; delete archive rows; delete ledger row.
// func (s *ArchivedStore) DB() *sql.DB   // hot DB for projection cache consumer (capability)
// Archive-aware list/search methods (exposed via optional interface):
//   ListWithArchives(ctx, SessionFilter) ([]session.Session, error)          // union hot + archive metadata, same sort order
//   SearchMessagesWithArchives(ctx, query, limit, sessionID string) ([]MessageSearchHit, error)
//   SearchMessagesSubstringWithArchives(ctx, query, limit, sessionID string) ([]MessageSearchHit, error)
// Auto-thaw: reads that need message rows/steps (GetMessages, GetMessagePath, GetToolCallsForMessages, message reads) on an
//   archived id: if cfg auto_thaw true -> Thaw then read hot; else ErrArchivedReadOnly. Metadata reads (Get/List) never thaw.
```

### C-H3: Daemon integration (GC10; owner 03-aging-daemon-integration.md)

```
// internal/config/schema_workflow.go SessionConfig gains Aging:
//   enabled=false, grace_days=45, cold_grace_days=365, archive_dir="" (= <data_dir>/archive),
//   search_archives=false, auto_thaw=true, interval_hours=24
// components_boot_session.go: build Manager+ArchivedStore when store opened; Components.SessionStore = facade;
//   replace concrete asserts: components_lifecycle.go:1340, components_boot_session.go:106, attention_rpc.go:314 -> capability interfaces;
//   embedding_worker hot-only skips archived ids.
// maintenance: startSessionAging(ctx) boot Recover() then daily tick when enabled (template internal/daemon/spill_wiring.go:52-95);
//   stopped before SessionStore.Close() (components_lifecycle.go:2054).
// CLI: meept session rollover [--dry-run] [--all] [--json] ; RPC session.rollover {dry_run?, session_ids?, all?} -> RolloverReport.
// HTTP/RPC search + message endpoints accept include_archives bool (default false); search honors config search_archives as default.
// backup: internal/backup/db_paths.go includes archive session files (archive dir glob sessions-*.db).
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-aging-tests.md | leaf (test gate) | none | 45K | Gate |
| 01 | 01-archive-rollover-core.md | leaf | 00T validated | 80K | A |
| 02 | 02-archived-store-facade.md | leaf | 01 REVIEWED | 85K | B |
| 03 | 03-aging-daemon-integration.md | leaf | 02 REVIEWED | 75K | C |

## Dispatch Protocol

### Phase 0: Test Gate
Dispatch 00T-aging-tests.md; validate; commit; TESTS_VALIDATED.

### Phase 1: 01-archive-rollover-core
Contract C-H1; creates internal/session/archive package; orchestrator adds path_map/allowlist entries at commit (new-package commit checklist).

### Phase 2: 02-archived-store-facade
Contract C-H2; consumes C-H1.

### Phase 3: 03-aging-daemon-integration
Contract C-H3; consumes C-H2.

### Phase 4: Review, Commit, Integrate
In-session review; stage exact files; commit; branch Integration Test Plan; docs regen; report COMPLETE.

## Review Checklist

- [ ] All leaf tasks implemented; verify commands green; gate tests untouched
- [ ] C-H1..C-H3 exact; archive schema built by the same store migrate (embedding dim asserted equal)
- [ ] Crash recovery: simulated failure between copy-commit and delete (ledger committing) recovers idempotently; thaw recovery too
- [ ] Message-id remap on thaw correct across parent_id/leaf/tool_calls/vectors/FTS (round-trip test)
- [ ] Archive open is read-only; write methods return ErrArchivedReadOnly; auto_thaw=false path tested
- [ ] Concrete asserts replaced; daemon boots with and without archives; ticker stops cleanly
- [ ] path_map/allowlist for internal/session/archive in the same commit
- [ ] Search default hot-only; opt-in archives; backup includes archive files; docs regenerated

## Coding Conventions

- Go 1.27+; gofmt; go vet clean.
- New package internal/session/archive: package doc comment; no import cycle back into internal/daemon; accepts interfaces/callbacks for parked_turns/lease checks if needed.
- SQL: explicit column lists on copy (do not `SELECT *` across files); one transaction per session copy; two-phase ledger.
- Tests: temp dirs, two stores, crash injection by manual ledger state mutation.
- Verbatim copy of schema: run same migrate() DDL on archive file (export a migrate helper from internal/session for archive use: `session.MigrateDB(db, embeddingDim)`).

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|-------------|-------------|
| R10 | "age out entries into an older session.db file, keeping only the most recent stuff in session.db... time-series" | leaves 01-03 | 00T gate |
| R12 | defaults accepted (monthly archives + facade, archived-only auto-roll with cold ceiling, hot-only search, auto-thaw on open) | C-H1..C-H3 | 00T gate |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|--------------|
| 00T-aging-tests.md | COMPLETE | 1 | landed on plan/session-fidelity |
| 01-archive-rollover-core.md | COMPLETE | 1 | landed on plan/session-fidelity |
| 02-archived-store-facade.md | COMPLETE | 1 | landed on plan/session-fidelity |
| 03-aging-daemon-integration.md | COMPLETE | 1 | landed on plan/session-fidelity |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-aging-tests | 25m | 80 | full | none |
| 01-archive-rollover-core | 35m | 150 | full | internal/session/archive suite (~5m), `make test -p 2` subset (~15m) |
| 02-archived-store-facade | 35m | 150 | full | interface conformance suite (~5m) |
| 03-aging-daemon-integration | 30m | 120 | full | e2e aging suite (~10m) |

Dispatch policy: one wave per phase (serial dependencies); stall-watchdog default; declared suite runs are gate exceptions.

## Integration Test Plan

1. `go build ./... && go vet ./...` clean.
2. `go test ./internal/session/archive/... ./internal/session/... ./internal/backup/... -count=1` green.
3. Rollover fixture: create 2 archived sessions (old) + 1 recent; Rollover(dry-run) reports 2; Rollover moves them to sessions-YYYYMM.db; hot counts drop; archive counts match; `meept session verify --all` on hot clean; reading archived messages auto-thaws with identical content.
4. Crash recovery: rollover session, mutate ledger state=committing and re-insert hot row artificially -> Recover deletes hot row idempotently; thaw interrupted -> Recover completes.
5. Daemon boot with archives present: session list shows archived sessions in order; message get auto-thaws (auto_thaw=true) and refuses cleanly (auto_thaw=false); search default hot-only hides archive hits; include_archives=true returns them.
6. Ticker: enabled with 0 eligible is a no-op; CLI `meept session rollover --dry-run --json` shape matches contract.
7. Backup: GetLocalDBPaths includes archive files; backup run completes with archives present.

## Test Gate

Test leaf: 00T-aging-tests.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F9a | archive file format + eligibility + rollover copy/verify/delete + ledger | C-H1 | TestArchiveSchemaMatches, TestEligibilityRules, TestRolloverMovesAggregate, TestRolloverDryRun | n/a | VALIDATED |
| F9b | crash recovery both directions | C-H1 | TestRecoverCommittingRollover, TestRecoverThawing | n/a | VALIDATED |
| F9c | facade read dispatch + ErrArchivedReadOnly + auto-thaw + remap | C-H2 | TestFacadeReadsArchive, TestFacadeWriteReadOnly, TestThawRemapsMessageIDs, TestAutoThawToggle | n/a | VALIDATED |
| F9d | search fan-out + list union | C-H2 | TestSearchHotOnlyDefault, TestSearchIncludeArchives, TestListWithArchivesOrder | n/a | VALIDATED |
| F9e | config defaults + ticker + CLI/RPC + backup + capability asserts | C-H3 | TestAgingConfigDefaults, TestRolloverCLIJSON, TestBackupIncludesArchives | e2e session-aging suite | VALIDATED |

Statuses: PENDING | DELTA | VALIDATED. Delta log: (empty at authoring).

## Open Questions

- Q1: `session.aging.enabled` default false (opt-in); owner can flip after first live run.
- Q2: Orphan archive sessions (in archive, no ledger row) are reported by Recover and left untouched; no auto-delete.

## Frozen Documents

Leaf documents freeze at dispatch; corrections ride dispatch context as dated addenda.
