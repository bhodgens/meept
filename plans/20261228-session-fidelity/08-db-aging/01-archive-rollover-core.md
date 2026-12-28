# Archive Rollover Core - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-H1: new internal/session/archive package (Manager, rollover, recovery, vacuum) + exported migrate helper for archives.
- **Dependencies:** 00T validated
- **Estimated Context:** 80K
- **Budget:** wall 35m | tool calls 150 | thinking full
- **Concurrency Group:** A
- **Audit references:** R10

## Goal

Create the archive package and make rollover real: whole-session aggregates move from hot sessions.db into monthly `sessions-YYYYMM.db` files with identical schema, verified counts, crash-safe ledger transitions, recovery, and vacuum. Export a `session.MigrateDB(db, embeddingDim)` helper so archive files are created by the same DDL.

## Context

- Hot store internals: store_sqlite.go (migrate :126-402, mutex :33, vector table :376-380, FTS :332-355, delete :1080-1101, Archive :1736).
- New package needs path_map + allowlist entries in the same commit (new-package commit checklist; orchestrator supplies exact files from skill reference if leaf does not know them - leaf must grep e2e manifest.json for path_map and the allowlist file before committing; do not commit yourself).
- Eligibility requires cross-store checks (parked_turns in parks.db, leases in sessions.db): accept callbacks/interfaces in Manager options rather than importing daemon packages.
- Do NOT edit the facade files (leaf 02). New files only in internal/session/archive plus a small exported migrate helper in internal/session (new file session_migrate_export.go, not store_sqlite.go).

## Verified Anchors

- internal/session/store_sqlite.go:110 DSN, :126-402 migrate, :128-165 sessions, :141-150 messages, :300-313 tool_calls, :332-355 fts, :376-380 vectors, :1736-1762 Archive, :1080-1101 Delete.
- internal/session/child_descriptor.go:30-38; projection_cache_sqlite.go:32-39; thread_store.go; designation_history_sqlite.go:31; store_edges.go:45-52.
- internal/daemon/spill_wiring.go:52-95 (ticker template, reference only).

## Interface Contracts (From Parent)

### What This Leaf Exposes
- C-H1 exact API + archive_meta + ledger schema + states committing|done|thawing (thawed rows deleted).
- session.MigrateDB(db *sql.DB, embeddingDim int) error (new file in internal/session) running the same migrate() DDL.
- Manager options: Options{Now func() time.Time; EmbeddingDim int; LeaseActive func(ctx, sessionID) (bool,error); ParkedTurns func(ctx, sessionID) (bool,error)}.

### What This Leaf Consumes
- master GC10; GC1 timestamps (IsoTime for ledger text timestamps).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add session.MigrateDB export helper + archive file creation/validation (archive_meta; embedding_dim asserted equal to hot) | Modify: Create internal/session/session_migrate_export.go; Create internal/session/archive/archive_file.go | `go test ./internal/session/ ./internal/session/archive/ -run 'TestGateAging|TestArchiveSchemaMatches' -count=1` | undefined/package missing | pass | Given hot dim; When archive created; Then schema identical (table set equal), archive_meta populated, mismatched dim errors |
| T2 | Ledger table/helpers + eligibility scan (rules from C-H1; callbacks for leases/parked turns; child_descriptors check; bucket = month of last_activity UTC) | Modify: internal/session/archive/ledger.go, eligibility.go | `go test ./internal/session/archive/ -run 'TestEligibilityRules' -count=1` | eligibility wrong | pass | Given fixtures per exclusion rule; Then only expected ids eligible |
| T3 | Rollover per session: copy aggregate (explicit columns; vectors + fts/trigram explicit; triggers on messages insert) in archive tx; verify counts + integrity_check; ledger committing; delete hot rows (cascade + explicit vectors/edges/projection); ledger done; DryRun no writes; batch + VacuumHot | Modify: internal/session/archive/rollover.go | `go test ./internal/session/archive/ -run 'TestRolloverMovesAggregate|TestRolloverDryRun' -count=1` | rollover missing | pass | Given eligible session with messages/tool_calls/vectors/threads/projection/edges; When Rollover; Then archive has all rows, hot none, ledger done, counts equal |
| T4 | Recover: committing -> ensure archive has session then delete hot + done; thawing -> complete thaw completion (delegate to provided completion hook or crash-safe recompute); report orphans; VacuumHot | Modify: internal/session/archive/recover.go, manager.go | `go test ./internal/session/archive/ -run 'TestRecover' -count=1` | recovery missing | pass | Given ledger committing with hot rows still present; When Recover; Then hot rows removed once; second run no-op |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] `go test ./internal/session/archive/... -count=1` green; `go build ./...` clean
- [ ] Explicit column lists in copy SQL; no SELECT * across schema drift
- [ ] Path_map + allowlist entries identified and listed in Completion Report (orchestrator commits them with this leaf)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched (incl. path_map/allowlist files needed)
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-H1 exact; crash ledger transitions safe; dry-run mutates nothing
- [ ] Archive schema parity asserted in test; embedding dim guard
- [ ] New package registered (path_map + allowlist) in commit

Output: APPROVED or gaps.

## Notes

Copy order within archive tx: sessions row, messages, tool_calls, messages_fts_trigram explicit (triggers only cover session_messages_fts? ensure explicit insert for both fts tables to be safe), vectors, side tables. Verify counts via SELECT COUNT per table.
