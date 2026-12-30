# Fork Store Fidelity - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The failing gate tests ALREADY EXIST -
> make them pass; do NOT delete, skip, weaken, or rewrite any gate test.
> Do NOT commit - the orchestrator handles all git operations after review.
> Do NOT use read_file on existing source files - explore with search_files
> or terminal cat. After writing a file, do NOT read it back - write once
> and stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Copy message `parts` and the 8 session bindings in ForkSession (SQLite + Memory).
- **Dependencies:** 00T-fork-core-tests.md
- **Estimated Context:** 60K
- **Budget:** wall 25m | tool calls 110 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B
- **Audit references:** 2026-12-29 fork audit gaps G1, G2

## Goal

Fix two data-loss bugs in session fork and bring the Memory store to parity:
1. `SQLiteStore.ForkSession` drops the `parts` column when copying messages.
2. `SQLiteStore.ForkSession` creates the child row with empty bindings; both stores must inherit the 8 binding fields.

## Context

- Fork SQL path: recursive CTE collects ancestors, remaps parent ids, copies tool calls, sets leaf.
- Column list of `session_messages`: id, session_id, role, content, reasoning, timestamp, parent_id, entry_type, branch_id, model, agent_id, name, tool_call_id, parts, metadata.
- `Session` struct fields: ProjectID, ProjectPath, WorktreeID, WorktreePath, OwnerID, EmployeeID, GoalID, NoFence.

## Verified Anchors

- [internal/session/store_sqlite.go:3059-3348] - `SQLiteStore.ForkSession`
- [internal/session/store_sqlite.go:3105-3114] - fork session INSERT (bindings zeroed/omitted)
- [internal/session/store_sqlite.go:3122-3135] - recursive CTE SELECT list (no parts)
- [internal/session/store_sqlite.go:3156-3168] - row scan struct
- [internal/session/store_sqlite.go:3182-3188] - message INSERT column list
- [internal/session/store_sqlite.go:3235-3237] - INSERT Exec args
- [internal/session/session.go:1695-1818] - `MemoryStore.ForkSession` (Parts copied at ~1783; bindings missing)
- [internal/session/store_sqlite.go:1996-2005] - GetMessages SELECT includes parts (shape reference)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Fork copies `parts` on every copied message.
- Fork copies the 8 bindings on the child session.

### What This Leaf Consumes

- C1 ForkSession store semantics (parent orchestrator)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add `parts` to SQLite fork copy | Modify internal/session/store_sqlite.go (CTE SELECT, scan struct, scan call, INSERT columns, Exec args) | `go test ./internal/session/ -run TestSQLiteStore_ForkSession_CopiesParts -count=1` | parts missing after fork | test passes | Given a source message with parts; When forked; Then fork message has identical parts |
| T2 | Copy 8 bindings in SQLite fork | Modify internal/session/store_sqlite.go INSERT + newSession literal | `go test ./internal/session/ -run TestSQLiteStore_ForkSession_InheritsBindings -count=1` | bindings zero | test passes | Given a session with all 8 binding fields set; When forked; Then fork carries all 8 |
| T3 | Copy 8 bindings in MemoryStore fork | Modify internal/session/session.go newSession literal in ForkSession | `go test ./internal/session/ -run TestMemoryStore_ForkSession_InheritsBindings -count=1` | memory fork drops bindings | test passes | same as T2 for MemoryStore |
| T4 | Keep origin/lineage/tool-call behavior intact | (same files) | `go test ./internal/session/ -run 'ForkSession' -count=1` | regression | all fork tests pass | existing fork tests stay green |

## Self-Verification Checklist

- [ ] All tasks implemented and gate tests passing
- [ ] C1 satisfied exactly (8 bindings + parts)
- [ ] Existing fork/lineage/origin tests stay green
- [ ] No scope creep (do not touch auth or surfaces)
- [ ] gofmt clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** internal/session/store_sqlite.go, internal/session/session.go
2. **Verify command + output:** last 20 lines of `go test ./internal/session/ -run ForkSession -count=1`
3. **Deviations:** none / list

## Review Checklist (For Agent Review)

- [ ] parts present in CTE, scan, INSERT, Exec args (all four places)
- [ ] All 8 binding columns copied (SQLite INSERT + newSession; MemoryStore newSession)
- [ ] Gate tests untouched and GREEN
- [ ] No debug artifacts, no line-number corruption

Output: APPROVED or specific gaps.

## Notes

- SQLite sessions table columns for bindings exist (scanSessionRow reads projectID, projectPath, worktreeID, worktreePath, ownerID, goalID, employeeID, noFence).
- `Goal.GoalID` on a fork is intended (owner ruling 2a): forks join goal/plan rollups.
