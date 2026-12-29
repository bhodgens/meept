# Collections Data Model + Store - Implementation Leaf

> **DISPATCH INSTRUCTION:** You are the implementer for this leaf. The branch test gate ALREADY
> EXISTS and is committed (`e2e/suites/session-collections/collections_store_test.go`): your job is to
> make it pass GREEN. Implement ALL tasks below. Do NOT delete, skip, weaken or rewrite any gate
> test - report a suspected-wrong gate test to the orchestrator instead. Do NOT commit. Do NOT run
> git add. Do NOT use read_file on existing source files - explore with search_files or terminal cat.
> After writing a file, do NOT read it back; write once and stop. Report what you built, files
> touched, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement contract C1: `internal/session/collections.go` types + errors, additive `session_collections` / `session_collection_members` DDL in `SQLiteStore.migrate()`, the 8 `Store` interface methods, SQLite + MemoryStore implementations, and membership cleanup on session delete.
- **Dependencies:** backend gate `00T-backend-tests.md` validated (gate tests committed)
- **Estimated Context:** 85K
- **Budget:** wall 25m | tool calls 120 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Give `internal/session` a durable, owner-scoped collection model readable and writable through the
existing `Store` interface with identical behavior on `SQLiteStore` and `MemoryStore`, without adding
a package and without touching sessions' existing columns.

## Context

- `Store` interface: `internal/session/store.go:252` (add 8 methods near the end of the interface).
- SQLite DDL: `internal/session/store_sqlite.go:127` `func (s *SQLiteStore) migrate() error` - every
  table is created idempotently (`CREATE TABLE IF NOT EXISTS`) inside this function.
- SQLite `Delete`: `internal/session/store_sqlite.go:1307`.
- MemoryStore lives in `internal/session/session.go:557`; its `Delete` is at
  `internal/session/session.go:941`. Put NEW MemoryStore methods in a NEW file
  `internal/session/collections_memory.go` (same package) so `session.go` keeps only a one-line hook
  in `Delete` - leaf 03 owns the rest of `session.go`.
- `migrate.IsoTime(t time.Time) string` is the repo timestamp vocabulary (`internal/migrate`).
- `pkg/id.Generate(prefix string) string` returns `prefix + 16 hex` (`pkg/id/id.go:18`).
- The repo rule "never use time.Now().UnixNano() or math/rand for IDs" applies - use
  `id.Generate("coll-")`.
- No new package: do NOT add an `AGENTS.md` routing row and do NOT edit `e2e/manifest.json`.

## Verified Anchors

- internal/session/store.go:252 - `type Store interface`; :274 `ListFiltered(originAny []string) ([]*Session, error)`.
- internal/session/store_sqlite.go:127 - `migrate()`; :1307 - `func (s *SQLiteStore) Delete(id string) bool`.
- internal/session/session.go:557 - `type MemoryStore struct`; :941 - `func (s *MemoryStore) Delete(id string) bool`.
- internal/migrate - `IsoTime` (fixed-width UTC text timestamps).
- pkg/id/id.go:18 - `func Generate(prefix string) string`.
- internal/session/AGENTS.md - lifecycle hook + teardown rules (delete path fires hooks after unlock; do not add I/O under the store mutex beyond the delete tx).

## Interface Contracts (From Parent)

### What This Leaf Exposes

- C1 exactly as pinned in master: `Collection`, `CollectionMember`, `CollectionCreateParams`,
  `CollectionUpdateParams`, `ErrCollectionNameTaken`, `ErrCollectionNotFound`, Store methods
  `CreateCollection`, `UpdateCollection`, `DeleteCollection`, `GetCollection`,
  `ListCollections(ctx, ownerID string)`, `AddCollectionMember`, `RemoveCollectionMember`,
  `CollectionIDsForSession`, `ListCollectionMembers`.
- New files `internal/session/collections.go`, `internal/session/collections_sqlite.go`,
  `internal/session/collections_memory.go`.

### What This Leaf Consumes

- C1 (owner: this leaf).
- C6 Tests - `e2e/suites/session-collections/collections_store_test.go`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Types, errors, validation helpers, DDL, Store interface additions | Create: `internal/session/collections.go`; Modify: `internal/session/store.go` (interface), `internal/session/store_sqlite.go` (`migrate()` around :127) | `go build ./... && go test -tags e2e -count=1 -p 2 ./e2e/suites/session-collections/ -run TestCollectionsStore` | compile-RED: undefined `session.CreateCollection` etc. | methods compile; DDL creates both tables + index; name validation/duplicate error wired | Given an empty aging-observed store; When `CreateCollection` with name "  work  "; Then name == "work"; duplicate -> `ErrCollectionNameTaken`; empty -> error |
| T2 | SQLiteStore implementations + delete membership cleanup | Create: `internal/session/collections_sqlite.go`; Modify: `internal/session/store_sqlite.go` (`Delete` :1307) | `go test -tags e2e -count=1 -p 2 ./e2e/suites/session-collections/ -run TestCollectionsStore` | SQLite arm assertions fail | SQLite arm GREEN | Given SQLite store; When full CRUD + member ops via the 8 methods; Then timestamps are `migrate.IsoTime`, member order is `(position, added_at, session_id)`, DeleteSession drops membership rows only, DeleteCollection cascades |
| T3 | MemoryStore implementations + Delete hook | Create: `internal/session/collections_memory.go`; Modify: `internal/session/session.go` (`Delete` :941 one-line hook) | `go test -tags e2e -count=1 -p 2 ./e2e/suites/session-collections/ -run TestCollectionsStore && go test -p 2 -short ./internal/session/... -count=1` | memory arm assertions fail | both arms GREEN, existing session tests green | Given MemoryStore; When same matrix as T2; Then identical results, Delete drops membership rows only |

Given/When/Then: acceptance criteria per C1; the gate test is the oracle.

**Implementation order (TDD):**
1. Confirm RED: `go test -tags e2e -count=1 -p 2 ./e2e/suites/session-collections/ -run TestCollectionsStore`
   -> expected FAIL: undefined `session.Collection` / `session.CreateCollection` (compile-RED).
2. T1: add types/errors + DDL + interface methods (compile will still fail until both stores implement).
3. T2: SQLite store. Inside `migrate()` add the two `CREATE TABLE IF NOT EXISTS` statements and
   `CREATE INDEX IF NOT EXISTS idx_session_collection_members_session ...`; in `Delete(id)` run
   `DELETE FROM session_collection_members WHERE session_id = ?` in the same transaction (or right
   before the existing delete) - never under a lock outside the existing pattern.
4. T3: MemoryStore in `collections_memory.go` (mutex-guarded maps, deep-copy returned slices so
   callers cannot mutate store state); in `MemoryStore.Delete` call the helper before/after removing
   the session (keep existing hook order).
5. Verify: `go test -tags e2e -count=1 -p 2 ./e2e/suites/session-collections/ -run TestCollectionsStore`.

**SQL rules:** explicit column lists everywhere; `owner_id`/`name` uniqueness enforced by the table
`UNIQUE(owner_id, name)` with the duplicate mapped to `ErrCollectionNameTaken` (use the driver's
constraint error or a pre-check inside the tx, but keep the race-safe constraint as the authority);
unknown id path returns `ErrCollectionNotFound`; empty field defaults applied in Go before INSERT.

## Self-Verification Checklist

- [ ] Gate test `TestCollectionsStore` GREEN; gate file untouched
- [ ] `go build ./...` clean; `gofmt -l internal/session` empty
- [ ] `go test -p 2 -short ./internal/session/... -count=1` green (no regression)
- [ ] C1 signatures/types/JSON tags exact; no new package; no `AGENTS.md` row
- [ ] No `time.Now().UnixNano()` / `math/rand`; ids via `id.Generate("coll-")`; timestamps via `migrate.IsoTime`
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** every NEW problem with evidence

## Review Checklist (For Review Agent)

- [ ] C1 types, errors, method set, JSON keys match master exactly
- [ ] DDL is additive in `migrate()`; index on `session_id` present; no modification of existing columns
- [ ] SQLite and MemoryStore semantics identical (shared helper for validation/ordering)
- [ ] DeleteSession cleanup present in both stores; collections survive session deletion
- [ ] Gate test untouched; no debug artifacts; no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- `ListCollections(ctx, "")` returns ALL owners' collections ordered by `created_at ASC, id ASC`
  (deterministic); owner-scoped list filters `owner_id = ?`.
- Member ordering for `Collection.MemberIDs` is the same as `ListCollectionMembers`.
- Keep `collections.go` free of `database/sql` imports (pure types + validation); SQLite code lives in
  `collections_sqlite.go`.
