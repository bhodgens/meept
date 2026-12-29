# 01 Timestamps + Session Names Consistency - Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this branch node.
> Dispatch leaf implementers, review in-session, re-dispatch gaps, track completion.
> Do NOT implement code yourself. Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../../master.md
- **Children:** 4 leaf documents (00T gate + 3 implementation)
- **Scope:** One canonical timestamp system (single constant, UTC everywhere, backfills) and one session-create/title model.

## Goal

Make meept's time and name handling consistent. Today two identical layout constants exist (session/recency.go:26 and migrate/timepad.go:18), message timestamps are written without .UTC(), last_user_message_at and designation columns use different shapes, last_activity ignores chat activity, and two competing name fields exist (displayed title = description, fallback name; auto-namer overwrites name unconditionally while user rename writes description). This branch delivers GC1 and GC2 from master: migrate.IsoTime becomes the single layout/writer source, all canonical timestamp columns are UTC-normalized and backfilled, last_activity advances on message save, and session creation/title assignment goes through one atomic helper with a single title model on every surface.

## Architecture

`internal/migrate/timepad.go` owns the ONLY timestamp layout constant (`IsoTimeLayout`) and helpers (`IsoTime`, `ParseIsoTime`). `internal/session/recency.go` keeps thin package-local wrappers over migrate.IsoTime so existing call sites compile; its duplicate constant is deleted. Two documented canonical forms: fixed-width UTC (`IsoTime`) for lexically-ordered session/thread columns; RFC3339 seconds UTC for message/event stamps. One store helper stamps session rows; `SaveMessages`/`SaveMessagesWithToolCalls` bump `sessions.last_activity` in the same transaction (max of existing and newest message timestamp). `CreateSession(CreateParams)` replaces the scattered create + post-create SetOrigin sequence. Title rule: Description is the only displayed title; Name is a stable label/slug; auto-namer never touches Name; `description_user_set=1` protects user titles.

## Interface Contracts

### C-A1: Canonical timestamps (from master GC1)

```
// internal/migrate/timepad.go
const IsoTimeLayout = "2006-01-02T15:04:05.000000000Z07:00"
func IsoTime(t time.Time) string               // t.UTC().Format(IsoTimeLayout)
func IsoTimeNow() string                       // IsoTime(time.Now())
func ParseIsoTime(s string) (time.Time, error) // accepts IsoTimeLayout, RFC3339, RFC3339Nano (legacy leniency)
// internal/session: recencyTime/nowRecency/parseRecencyTime wrap migrate helpers; sessionRecencyLayout removed.
// Canonical shapes:
//  - sessions.created_at, last_activity, last_user_message_at; session_threads.created_at, last_activity;
//    designation_* : migrate.IsoTime (fixed-width, UTC)
//  - session_messages.timestamp : RFC3339 seconds UTC (time.RFC3339)
// Owner: 01-session-timestamp-writers.md
// Consumers: 02-cross-store-timestamps.md, all later branches
```

### C-A2: Session create + title model (from master GC2)

```
// internal/session/store.go
type CreateParams struct {
    ID string; Name string; Description string; DescriptionUserSet bool
    Origin Origin; CreatedAt time.Time
    ProjectID, ProjectPath string; DetectionContext DetectionContext; GoalID string
}
func (s *SQLiteStore) CreateSession(ctx context.Context, p CreateParams) (Session, error)
// One INSERT: id (mint session-<16hex> if empty), conversation_id (mint conv-<16hex> unless ID set and
// CreateConversationID convention applies), name (empty -> "default"), description, description_user_set,
// origin (validated enum; invalid -> error), created_at (CreatedAt or now, migrate.IsoTime),
// last_activity = created_at, project_id/path, detection_context JSON, goal_id.
// Title rule: displayed title = Description, else Name, else "Untitled".
// Auto-namer (session.generate_description / session.refresh_title) writes Description ONLY when
// description_user_set = 0; never writes Name. User rename writes Description + sets description_user_set=1.
// Name is set only at create and by internal labels (voice:<employee>, delegate: <agent>, fork of <source>).
// Owner: 03-session-create-title.md
// Consumers: 02-project-git (DetectionContext population), later branches creating sessions
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-timestamp-name-tests.md | leaf (test gate) | none | 35K | Gate |
| 01 | 01-session-timestamp-writers.md | leaf | 00T validated | 65K | A |
| 02 | 02-cross-store-timestamps.md | leaf | 00T validated | 55K | A |
| 03 | 03-session-create-title.md | leaf | 01, 02 REVIEWED | 75K | B |

Wave A leaves are file-disjoint (01 owns internal/session store+recency files; 02 owns internal/migrate, internal/memory, internal/queue, internal/metrics). Leaf 03 runs after 01 because both edit store_sqlite.go (serialized by group).

## Dispatch Protocol

### Phase 0: Test Gate

Dispatch 00T-timestamp-name-tests.md: tests only, RED for missing implementation. Validate in-session against the Test Gate matrix; delta protocol (lesser updates to greater); commit; set others PENDING -> TESTS_VALIDATED.

### Phase 1: Group A (01 ∥ 02)

One delegate_task wave with two tasks. Context: full leaf text + C-A1 + master GC1 + coding conventions + no-commit/no-git-add/no-read_file rules + discovered-issue reporting. Stay-out: 01 must not edit internal/migrate/timepad.go; 02 must not edit internal/session/*.

### Phase 2: Group B (03)

After 01 and 02 REVIEWED. One task. Context adds C-A2 + GC2 + list of create call sites from the leaf anchors.

### Phase 3: Review and Commit

In-session review per leaf; run leaf verify commands; confirm gate tests unmodified; stage exact files; commit "feat(session): ...". Update tracking table. Integration: run branch Integration Test Plan, then report COMPLETE to master.

## Review Checklist

- [ ] All leaf tasks implemented; verify commands green
- [ ] C-A1/C-A2 signatures exact
- [ ] Backfills run once and are idempotent (legacy message offsets normalized; last_user_message_at + designation padded)
- [ ] No direct `time.Now()` or ad-hoc layouts left in internal/session write paths (`search_files` proves it)
- [ ] Every create surface uses CreateSession (search proves old Create/SetOrigin sequence is gone)
- [ ] Auto-namer cannot overwrite a user-set description or Name
- [ ] Gate tests untouched; no debug artifacts; no line-number corruption

## Coding Conventions

- Go 1.27+ per go.mod; gofmt and go vet clean.
- Do not change JSON field names on Session/Message wire without contract.
- Tests table-driven beside source; time tests pass explicit frozen `time.Time` values (no sleeps).
- One shared time helper; never inline layout strings.
- Docs: regenerate generated docs if exported runtime signatures in documented packages change (`make docs-generate` then `make docs-check`).

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|-------------|-------------|
| R1 | "timestamps and session names. These need to be consistent" | leaves 01-03 | 00T gate |
| R12 | defaults accepted (single constant migrate.IsoTime; description single title) | C-A1, C-A2 | 00T gate |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|--------------|
| 00T-timestamp-name-tests.md | COMPLETE | 1 | landed in 5826eb68c |
| 01-session-timestamp-writers.md | COMPLETE | 1 | landed in 5826eb68c |
| 02-cross-store-timestamps.md | COMPLETE | 1 | landed in 5826eb68c |
| 03-session-create-title.md | COMPLETE | 1 | landed in 5826eb68c |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-timestamp-name-tests | 20m | 70 | full | none |
| 01-session-timestamp-writers | 30m | 110 | full | internal/session suite (~3m) |
| 02-cross-store-timestamps | 25m | 90 | full | queue/metrics suites (~3m) |
| 03-session-create-title | 30m | 120 | full | none |

Dispatch policy: one wave per group; serialized after gate as above; children under the no-progress stall watchdog.

## Integration Test Plan

1. `go build ./... && go vet ./...` clean.
2. `go test ./internal/session/... ./internal/migrate/... ./internal/queue/... ./internal/metrics/... -count=1` green.
3. Fresh scratch MEEPT_HOME: boot, create session via RPC with name/description/origin, confirm created_at/last_activity fixed-width UTC and origin set in one write (no second UPDATE).
4. Save messages with an offset-bearing timestamp caller: stored value is UTC RFC3339; session last_activity advanced.
5. Re-open a legacy scratch DB containing second-precision session timestamps and offset message timestamps: migration pads/normalizes; ORDER BY last_activity still correct.

## Test Gate

Test leaf: 00T-timestamp-name-tests.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F1 | Single layout constant + UTC normalization + backfill | C-A1 | TestIsoTimeRoundTrip, TestBackfillLegacyTimestamps, TestSaveMessagesUTC | n/a | VALIDATED |
| F2 | last_activity advances on message save; ordering | C-A1 | TestSaveMessagesBumpsLastActivity, TestListOrderedByActivity | n/a | VALIDATED |
| F3 | Atomic CreateSession + origin validation + default name | C-A2 | TestCreateSessionAtomic, TestCreateSessionDefaults | e2e session-origin suite extension | VALIDATED |
| F4 | Title model: auto-namer respects user_set; Name untouched | C-A2 | TestTitleAutoRespectsUserSet, TestRenameWritesDescription | n/a | VALIDATED |
| F5 | Cross-store timestamp comparisons (queue claim, metrics retention) | C-A1 | TestQueueClaimPrecision, TestMetricsRetentionCompare | n/a | VALIDATED |

Statuses: PENDING | DELTA | VALIDATED. Delta log: (empty at authoring).

## Open Questions

- None blocking. Name becomes a stable label; owner may later add a `title_source` enum, explicitly deferred by D4.

## Frozen Documents

Leaf documents freeze at dispatch; corrections ride dispatch context as dated addenda.
