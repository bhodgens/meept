# Archived Store Facade - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-H2: ArchivedStore implementing session.Store over hot + archives, locator, read-only archive handles, ErrArchivedReadOnly, Thaw with message-id remap, archive-aware list/search.
- **Dependencies:** 01 REVIEWED
- **Estimated Context:** 85K
- **Budget:** wall 35m | tool calls 150 | thinking full
- **Concurrency Group:** B
- **Audit references:** R10

## Goal

Provide one `session.Store` implementation that serves hot data from `*SQLiteStore` and archive-resident sessions from read-only archive files, with auto-thaw for message reads (configurable), crash-safe Thaw with message-id remap, and archive-aware list/search methods. Every existing consumer keeps working unchanged.

## Context

- session.Store interface: internal/session/store.go:107-283 (~50 methods). Hot store mutex model single-writer (store_sqlite.go:33).
- Archive Manager API + ledger from leaf 01 (C-H1). Message ids per-file AUTOINCREMENT: thaw must remap in one hot tx (parent_id, leaf_message_id, tool_calls.message_id, vectors.message_id, FTS rowid = message id).
- Reads use a read-only archive connection (`?mode=ro`, busy timeout); LRU bounded (e.g. 4 open handles), closed on Close().

## Verified Anchors

- internal/session/store.go:107-283 Store interface, :47-53 MessageToolCall; store_sqlite.go:2353 GetMessagePath, :3048-3120 GetToolCalls*, :3217-3245 SearchMessages, :3283-3292 semantic, :2082 SetLeafMessageID, :1933 DB().
- internal/session/archive/* (leaf 01).

## Interface Contracts (From Parent)

### What This Leaf Exposes
- ArchivedStore implements session.Store; DB() *sql.DB (hot); Thaw(ctx,id) error; ErrArchivedReadOnly sentinel; ListWithArchives/SearchMessagesWithArchives/SearchMessagesSubstringWithArchives (C-H2 exact signatures).
- Auto-thaw gating by config field passed to constructor: Options{AutoThaw bool; SearchArchives bool}.

### What This Leaf Consumes
- C-H1 Manager/Locator/ledger; master GC10.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | ArchivedStore skeleton implementing session.Store: hot delegation for every method; Locator built from ledger(done) + archive sessions scan; archive handle cache read-only; Close() | Modify: Create internal/session/archive/facade.go, locator.go, handle_cache.go | `go test ./internal/session/archive/ -run 'TestGateAging|TestFacadeReadsArchive' -count=1` | facade missing/incomplete interface | pass | Given archived id; Then Get returns metadata from archive; hot ids delegate; compile-time interface assertion var _ session.Store = (*ArchivedStore)(nil) |
| T2 | Read dispatch + auto-thaw: message-reading methods route to archive; auto_thaw true -> Thaw then hot read; false -> ErrArchivedReadOnly; write methods targeting archived id -> ErrArchivedReadOnly; Get/List no thaw | Modify: internal/session/archive/facade.go | `go test ./internal/session/archive/ -run 'TestFacadeWriteReadOnly|TestAutoThawToggle' -count=1` | dispatch wrong | pass | Given archived session; Then GetMessages thaws (or errors per flag); UpdateActivity/SetName etc. return ErrArchivedReadOnly |
| T3 | Thaw with message-id remap: ledger thawing; copy aggregate into hot in one tx assigning new message ids (map source->new stored in ledger before/with insert); rewrite parent_id/leaf_message_id/tool_calls.message_id/vectors/FTS rowids; verify; delete archive rows; delete ledger row; idempotent; recovery hook for interrupted thaw | Modify: internal/session/archive/thaw.go, recover hook in manager | `go test ./internal/session/archive/ -run 'TestThawRemapsMessageIDs|TestRecoverThawing' -count=1` | thaw absent | pass | Given archived session with tree/tools/vectors; When Thaw; Then hot contains identical content with valid remapped tree, archive rows gone, ledger clean; interrupted thaw recovered |
| T4 | Archive-aware list/search: ListWithArchives (union hot + archive metadata, preserve sort archived ASC,last_activity DESC + limit), SearchMessagesWithArchives (fan-out, merge normalized ranks), SearchMessagesSubstringWithArchives; default hot-only when includeArchives false | Modify: internal/session/archive/facade_search.go | `go test ./internal/session/archive/ -run 'TestSearchHotOnlyDefault|TestSearchIncludeArchives|TestListWithArchivesOrder' -count=1` | fan-out missing | pass | Given hot+archive hits; Then default excludes archive; flag merges ranked; list union sorted |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] `var _ session.Store = (*ArchivedStore)(nil)` compiles; `go test ./internal/session/archive/... -count=1` green
- [ ] Thaw tx atomicity proven (simulated failure mid-thaw leaves recoverable state)
- [ ] Archive handles never opened read-write outside rollover/thaw/recover

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-H2 exact; interface fully implemented; no method left panic/TODO
- [ ] Auto-thaw/read-only semantics pinned by tests
- [ ] Search fan-out bounded and ranked; no cross-file id leaks

Output: APPROVED or gaps.

## Notes

Hide archive internals behind small helpers; for thaw insert use explicit column lists matching hot schema (including rows whose column set came from branches 01-07: reasoning, entry_type, parent lineage, end_reason).
