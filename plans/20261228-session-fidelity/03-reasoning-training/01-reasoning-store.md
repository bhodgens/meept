# Reasoning Store - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-C1: session_messages.reasoning column + Message.Reasoning + persistence/read/fork wiring inside internal/session.
- **Dependencies:** 00T validated
- **Estimated Context:** 55K
- **Budget:** wall 25m | tool calls 90 | thinking full
- **Concurrency Group:** A
- **Audit references:** R3

## Goal

Add a nullable reasoning slot to session messages that stores the model's reasoning text for assistant rows, survives save/read/fork/compaction, and never leaks into provider-bound history (llm.StripThinking unchanged).

## Context

- All session SQL in internal/session/store_sqlite.go; Message struct in internal/session/store.go:12-38.
- Branch 02 runs concurrently in S2 and owns session.go + store_project_git.go; you own store_sqlite.go and store.go. Do NOT edit other files.

## Verified Anchors

- internal/session/store.go:12-38 Message struct; :47-53 MessageToolCall; :107-283 Store interface.
- internal/session/store_sqlite.go:126-402 migrate; :141-148 session_messages DDL; :1321,1469,2855 inserts; :1499-1508 metadata; :2756-2767 fork copy.
- internal/session/session.go:2535-2598 messages.get wire mapping (read-only reference, do not edit).

## Interface Contracts (From Parent)

### What This Leaf Exposes
- session_messages.reasoning TEXT NOT NULL DEFAULT '' (additive migration).
- Message.Reasoning string `json:"reasoning,omitempty"`; persisted and returned in message reads; copied by fork/compaction.

### What This Leaf Consumes
- master GC3; C-C1.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add reasoning column migration + Message field + all INSERT statements + read mapping + fork/compaction copy | Modify: internal/session/store.go, store_sqlite.go | `go test ./internal/session/ -run 'TestGateReasoning' -count=1` | column/field undefined | pass | Given assistant message with Reasoning; When SaveMessages/SaveMessagesWithToolCalls/fork/compaction; Then reasoning stored and returned by GetMessages/GetMessagePath |
| T2 | Keep provider history stripped: verify llm.StripThinking path untouched and add a regression test that a stored-reasoning row reloaded into conversation history is still stripped on send | Modify: internal/session/store_sqlite.go (tests in internal/session) | `go test ./internal/session/ -run 'TestReasoningStripped' -count=1` | reasoning leaks into rendered history | pass | Given reloaded history with reasoning; When rendered for provider; Then no reasoning field/content present |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] `go test ./internal/session/... -count=1` green (excluding tests owned by branch 02 if any)
- [ ] Migration additive + idempotent on existing db
- [ ] git diff shows only store.go + store_sqlite.go (+ test files)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-C1 exact; column present in fresh and legacy migration
- [ ] Every insert/select path includes reasoning (grep proves no dropped path)
- [ ] No edits outside owned files

Output: APPROVED or gaps.

## Notes

Reasoning is plain text as persisted by Hermes-equivalent; provider-native structured blocks are not required for v1 of this column (shadow export carries text).
