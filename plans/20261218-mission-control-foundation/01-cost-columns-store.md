# Leaf 01: llm_calls Cost Columns - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks below using TDD. The
> gate tests (gate-metrics-cost.md, committed by the orchestrator)
> ALREADY EXIST — your job is to make them pass. Do NOT delete, skip,
> weaken, or rewrite any gate test. Do NOT commit. Do NOT use read_file on
> existing source files — explore with search_files or terminal cat.
> Write once and stop. Report files touched and deviations.

## Meta

- **Parent:** ../master.md
- **Scope:** C1 only — migrate + record shape for cost/task/goal on llm_calls.
- **Dependencies:** T-G1 (TESTS_VALIDATED)
- **Estimated Context:** 45K
- **Budget:** wall 20m | tool calls 80 | thinking low — mechanical migration to C1
- **Concurrency Group:** A

## Goal

Add `cost_usd REAL NOT NULL DEFAULT 0`, `task_id TEXT NOT NULL DEFAULT ''`,
`goal_id TEXT NOT NULL DEFAULT ''` to llm_calls via a new sequential
migration in the metrics storeMigrations registry, add the two indexes, and
extend `LLMCallRecord` with `CostUSD`, `TaskID`, `GoalID`. Writers that
populate them come in leaf 02 — here the INSERT/scan paths carry the new
fields (defaults for old call sites during this leaf are acceptable only
if leaf 02 removes them in the same tree; note any such default in report).

## Context

- internal/metrics/store.go — llm_calls CREATE TABLE (:270-292),
  storeMigrations registry (:429+; migration version numbers are
  sequential — append, never renumber), RecordLLMCall (:909)
- internal/migrate/migrate.go — Registry, IndexExists helper
  (`migrate.IndexExists(db, name)` used in the guard pattern)
- SQLite cannot ALTER into existing constraints; llm_calls is a plain table
  so ALTER TABLE ADD COLUMN works (no rebuild needed)

## Verified Anchors

- internal/metrics/store.go:270-292 — llm_calls CREATE TABLE
- internal/metrics/store.go:909 — RecordLLMCall signature
- internal/metrics/store.go:429+ — storeMigrations NewRegistry("metrics", ...)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- [C1] exactly as master: three columns + `LLMCallRecord{CostUSD float64;
  TaskID string; GoalID string}` + indexes idx_llm_calls_goal,
  idx_llm_calls_task.

### What This Leaf Consumes

- internal/migrate registry APIs (existing).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | New migration step: three ADD COLUMN + two CREATE INDEX guards | Modify: internal/metrics/store.go | `go test ./internal/metrics -run 'TestLLMCallsSchema_HasCostTaskGoal' -count=1` | column absent | gate GREEN | Given fresh + pre-existing DB; When Apply; Then columns/indexes exist, old rows get defaults |
| T2 | LLMCallRecord fields + INSERT/row-scan updated | same + where scan funcs live | `go test ./internal/metrics -run 'TestRecordLLMCall_PersistsCostTaskGoal|TestLLMCalls' -count=1` | fields absent | round-trip | Given record w/ values; When RecordLLMCall + SQL read; Then stored |
| T3 | Existing package tests unaffected | — | `go test ./internal/metrics -count=1` | regressions | all green | Given migration on old DB fixture; When reopen; Then no error, ErrDownLevel never triggered |

## Self-Verification Checklist

- [ ] Gate tests GREEN, unmodified (`git diff` shows no *_gate_test.go edits)
- [ ] Migration appended with next version number, transaction-safe SQL
- [ ] `make fmt && make lint` clean on touched files
- [ ] No placeholder TODOs

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** last 20 lines
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Column types/defaults match C1 verbatim
- [ ] Migration version sequential, no renumbering
- [ ] APPROVED or gaps

Output: APPROVED or specific gaps with file + line references.
