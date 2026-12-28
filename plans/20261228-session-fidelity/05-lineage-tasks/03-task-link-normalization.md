# Task Link Normalization - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-E3: canonical session_tasks links at write time + idempotent migration of legacy conversation-id links.
- **Dependencies:** 01 REVIEWED
- **Estimated Context:** 60K
- **Budget:** wall 25m | tool calls 90 | thinking full
- **Concurrency Group:** B
- **Audit references:** R8

## Goal

session_tasks.session_id must always be the canonical session id. Fix the dispatcher write path (which passes conversationID into task creation -> LinkSession) by resolving conversation id -> session id before linking; migrate existing conversation-id-keyed rows; merge duplicates safely.

## Context

- session_tasks: internal/task/store.go:139-148, LinkSession :559-574, GetTasksForSession :613-640.
- Dual key origin: internal/agent/dispatcher.go:3027,3052 passes sessionID which is conversationID (handler.go:1372). CLI/API pass session id (services/task_service.go:65,268-275).
- Migration runs with task store schema (internal/task migrations.go pattern).

## Verified Anchors

- internal/task/store.go:139-148,559-574,589-640; internal/task/migrations.go:55-83.
- internal/agent/dispatcher.go:3027,3052; internal/agent/handler.go:1372; internal/services/task_service.go:65,268-275.
- internal/session/session.go: GetByConversationID lookup path (use resolver function, do not import session from task if cycle).

## Interface Contracts (From Parent)

### What This Leaf Exposes
- Write path stores canonical session id; resolver injected at dispatcher wiring (func(convOrSessionID) -> sessionID).
- Migration: rewrite session_tasks rows keyed by a conversation_id to that session's id; delete duplicate resulting rows; idempotent.

### What This Leaf Consumes
- C-E3; master GC7. Sibling leaf 02 owns task wire/RPC; do not edit internal/comm/http or internal/rpc.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Dispatcher link path resolves conversation id -> session id before LinkSession (resolver injected from daemon wiring; no session-package import cycle) | Modify: internal/agent/dispatcher.go, internal/daemon wiring file, internal/services/task_service.go if needed | `go test ./internal/task/ ./internal/agent/ -run 'TestGateLink' -count=1` | conv id stored | pass | Given chat-created task; Then session_tasks has session id; unresolved id stored as given |
| T2 | Migration rewriting legacy conv-keyed session_tasks rows; dedupe; idempotent; count logged | Modify: internal/task/store.go or migrations.go | `go test ./internal/task/ -run 'TestTaskLinkMigration|TestTaskLinkDedupe' -count=1` | migration absent | pass | Given legacy rows; Then rewritten; duplicate pairs merged to one; re-run no-op |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] `go test ./internal/task/... -count=1` green
- [ ] Migration safe with existing unique/PK constraint on (session_id, task_id)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-E3 exact; no dropped links; migration dedupe-safe and idempotent
- [ ] No edits to task wire/RPC/HTTP

Output: APPROVED or gaps.

## Notes

Resolve via a small interface injected into the dispatcher (`type conversationResolver interface{ SessionIDForConversation(ctx, convID string) (string, error) }`) implemented by the session store in daemon wiring.
