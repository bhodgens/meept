# 00T Timestamp + Session Name Gate Tests - Test Leaf

> **For the implementing agent:** You are the test implementer for this leaf.
> Write tests ONLY, no implementation. Tests must fail RED for
> missing-implementation reasons. Do NOT commit. Do NOT use read_file on
> existing source; explore with search_files or terminal cat.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Full unit gate tests for branch 01 features F1-F5.
- **Dependencies:** none
- **Estimated Context:** 35K
- **Budget:** wall 20m | tool calls 70 | thinking full
- **Concurrency Group:** Gate
- **Audit references:** R1, R12

## Goal

Author RED unit tests for the canonical timestamp system and the atomic session-create/title model. Tests encode the master GC1/GC2 contracts and the branch C-A1/C-A2 signatures. They must compile against the planned API and fail because the implementation is absent or old behavior is still present.

## Context

- Repo: /Users/caimlas/git/meept. Go module github.com/caimlas/meept.
- Existing tests live beside source (`*_test.go`).
- Target files under test: internal/session/recency.go, internal/session/store_sqlite.go, internal/session/store_upsert.go, internal/session/session.go, internal/migrate/timepad.go, internal/queue/store.go, internal/metrics/store.go.

## Verified Anchors

- internal/session/recency.go:26 - sessionRecencyLayout duplicate constant to be removed.
- internal/migrate/timepad.go:18 - IsoTimeLayout / IsoTime source of truth.
- internal/session/store_sqlite.go:1321,1469,2855 - message timestamp writes lacking .UTC().
- internal/session/store_sqlite.go:2335 - last_user_message_at second-precision write.
- internal/session/store_sqlite.go:202 - leaf_message_id; :128-136 sessions DDL.
- internal/session/session.go:148-154 - description_user_set guard; :2704-2713 auto-namer name write.
- internal/queue/store.go:827,1629-1652 - claim-stamp precision mix.
- internal/metrics/store.go:724,798 - metrics_live space layout vs datetime compare.

## Interface Contracts (From Parent)

### What This Leaf Exposes

Tests only. Planned API under test:
```
migrate.IsoTime(t time.Time) string
migrate.ParseIsoTime(s string) (time.Time, error)
session.CreateParams{...}
(*session.SQLiteStore).CreateSession(ctx, CreateParams) (Session, error)
```

### What This Leaf Consumes

- C-A1, C-A2 exact shapes (copy from ../orchestrator.md).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Timestamp round-trip + UTC normalization + ordering tests | Create: internal/session/timestamp_gate_test.go | `go test ./internal/session/ -run 'TestGateTS' -count=1` | compile/assert failure (old layout/behavior) | all TestGateTS* pass | Given a time with non-UTC location; When IsoTime formats it; Then output matches fixed-width UTC and parses back equal; mixed legacy rows still sort by ListFiltered |
| T2 | Message timestamp UTC + last_activity bump tests | Modify: internal/session/timestamp_gate_test.go | same | old code stores offset / does not bump activity | pass | Given SaveMessages with an offset-bearing timestamp; When saved; Then stored timestamp ends in Z UTC and sessions.last_activity equals max(existing,new) |
| T3 | Legacy backfill tests | same | same | no backfill function/migration | pass | Given a scratch DB with old-format rows (second-precision session ts, offset message ts, unpadded designation); When store opens/migrates; Then rows are normalized and re-open is a no-op |
| T4 | CreateSession atomic + origin validation + defaults tests | Create: internal/session/create_gate_test.go | `go test ./internal/session/ -run 'TestGateCreate' -count=1` | CreateSession undefined | pass | Given CreateParams empty name/origin invalid; When CreateSession; Then empty name -> "default", invalid origin -> error, valid -> one INSERT with origin set and created_at honored |
| T5 | Title model tests | Modify: internal/session/create_gate_test.go (or new title_gate_test.go) | `go test ./internal/session/ -run 'TestGateTitle' -count=1` | auto-namer still writes Name / ignores user_set | pass | Given description_user_set=1; When auto-namer runs; Then Description and Name unchanged; Given user_set=0; Then Description updated, Name untouched |
| T6 | Cross-store timestamp compare tests | Create: internal/queue/timestamp_gate_test.go, internal/metrics/timestamp_gate_test.go | `go test ./internal/queue/ ./internal/metrics/ -run 'TestGateTime' -count=1` | mixed precision compare fails | pass | Given RFC3339 and sub-second values in the same column; When claim/retention compare runs; Then order is chronological (parse-based), not string-based |

Tests must compile with the planned symbols where practical; where a signature does not yet exist, write the test against the planned signature and let it fail RED. Do not delete or weaken existing tests.

## Self-Verification Checklist

- [ ] All gate tests written and run; each fails RED for the planned reason (capture output)
- [ ] Tests cover F1-F5 rows of the branch Test Gate matrix
- [ ] No source files modified; no existing tests weakened or deleted
- [ ] No test uses sleeps for time (frozen time values / injected now)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched: list of test files
2. Verify command + output: RED evidence for each gate test
3. Deviations: none / list

## Review Checklist (For Review Agent)

- [ ] Gate tests map 1:1 to branch Test Gate features F1-F5
- [ ] Tests assert the exact contracts (layout string, UTC, atomic origin, title guard)
- [ ] Gate tests would fail on today's code (verified by orchestrator running them)

Output: APPROVED or specific gaps with file + line references.

## Notes

The RED run must be on the pre-implementation tree; the orchestrator records the RED output in the branch tracking notes.
