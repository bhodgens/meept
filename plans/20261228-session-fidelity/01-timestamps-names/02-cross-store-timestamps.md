# Cross-Store Timestamp Consistency - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Single timestamp helper source + queue/metrics timestamp comparison correctness.
- **Dependencies:** 00T validated
- **Estimated Context:** 55K
- **Budget:** wall 25m | tool calls 90 | thinking full
- **Concurrency Group:** A
- **Audit references:** R1, R12

## Goal

Make internal/migrate the single timestamp source (add ParseIsoTime/IsoTimeNow), remove duplicate writers in memory/queue, and fix the mixed-format comparisons in queue.db (claim stamp precision) and metrics (space-layout live rows + retention delete compares).

## Context

- internal/migrate/timepad.go owns IsoTime already; internal/memory defines its own identical IsoTime; queue mixes second-precision RFC3339 with sub-second stamps in one table; metrics_live uses "2006-01-02 15:04:05" while retention compares against datetime('now') over RFC3339 Z values.
- Sibling leaf 01 owns internal/session/*; do NOT edit internal/session files.

## Verified Anchors

- internal/migrate/timepad.go:18 - IsoTimeLayout/IsoTime.
- internal/memory/* (IsoTime user) - duplicate helper.
- internal/queue/store.go:637,659-660,716 (RFC3339 writes); :827 claim stamp sub-second; :1629-1652,1667-1678 parse-then-compare.
- internal/metrics/store.go:272 (timestamp default), :724,860,881 (space layout), :784 (strftime IS NULL prune), :798 (retention compare).

## Interface Contracts (From Parent)

### What This Leaf Exposes
- migrate.ParseIsoTime(s string) (time.Time, error) - accepts IsoTimeLayout, RFC3339, RFC3339Nano.
- migrate.IsoTimeNow() string.

### What This Leaf Consumes
- C-A1 (../orchestrator.md).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add ParseIsoTime + IsoTimeNow; keep IsoTime as canonical | Modify: internal/migrate/timepad.go | `go test ./internal/migrate/ -count=1` | missing helpers / gate test fails | pass | Given each supported legacy shape; When ParseIsoTime; Then returns UTC time; bad input errors |
| T2 | Replace memory's duplicate IsoTime with migrate.IsoTime | Modify: internal/memory/** (grep `func IsoTime`) | `go test ./internal/memory/ -count=1` | duplicate writer remains / gate fail | pass | Given memory timestamp writes; Then layout comes from migrate.IsoTime only |
| T3 | Fix queue claim/precision comparisons to parse values (no lexical compare across mixed precision); keep stored formats documented | Modify: internal/queue/store.go | `go test ./internal/queue/ -run 'TestGateTime|TestClaim' -count=1` | string compare fails mixed precision | pass | Given mixed-precision stamps in queue rows; When claim/reclaim compares; Then chronological parse-based order is used |
| T4 | Metrics: one UTC layout for metrics_live/events; retention delete compares parse-consistent values | Modify: internal/metrics/store.go | `go test ./internal/metrics/ -run 'TestGateTime|TestRetention' -count=1` | mixed compare deletes wrong rows / live layout inconsistent | pass | Given live rows + retention window; When prune/retention runs; Then rows inside/outside window are classified correctly regardless of precision |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] No duplicate layout literals in memory/queue/metrics (grep proves)
- [ ] `go vet ./...` clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Tasks T1-T4 implemented
- [ ] Parse-based compares where formats can mix; explicit layout constants only via migrate
- [ ] No scope creep into internal/session

Output: APPROVED or specific gaps.

## Notes

Do not change stored column semantics for queue claim stamps; fixing the comparison is the contract, not migrating old rows in this leaf.
