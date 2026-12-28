# Lineage Queries + Wire - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-E2: session.lineage RPC, Session wire fields, task list include_lineage, step wire provenance.
- **Dependencies:** 01 REVIEWED
- **Estimated Context:** 65K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Concurrency Group:** B
- **Audit references:** R8

## Goal

Expose lineage over RPC and wire: session.lineage RPC returning ancestors/children SessionRefs, parent fields on Session JSON, task listing with include_lineage that walks ancestors, and step wire carrying session_id/conversation_id.

## Context

- RPC registration internal/rpc/proxy.go:217-238; session RPC handlers internal/session/session.go:1924-1953 subscriptions; HTTP task list api_handlers.go:742-767; task registry wire registry.go:1278; step fields step.go:569-570.

## Verified Anchors

- internal/session/session.go:1924-1953 subscriptions; :2495-2560 messages RPC; store_lineage.go from leaf 01 (GetAncestors/GetChildren).
- internal/rpc/proxy.go:217-238; internal/task/store.go:613-640; internal/task/registry.go:1278; step.go:569-570; internal/comm/http/api_handlers.go:742-767; api_models task wire.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- RPC session.lineage {session_id} -> {ancestors:[SessionRef], children:[SessionRef]}; SessionRef{id,name,description,origin,parent_kind,created_at,last_activity}.
- Session JSON parent fields (from leaf 01).
- tasks list param include_lineage (RPC + HTTP + service) default false; step wire session_id, conversation_id.

### What This Leaf Consumes
- C-E1 store methods; C-E3 canonical session ids (sibling leaf 03 in same wave - do not edit task store/dispatcher).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | session.lineage RPC handler + registration + wire mapping to SessionRef | Modify: internal/session/session.go, internal/rpc/proxy.go | `go test ./internal/rpc/ ./internal/session/ -run 'TestGateLineage' -count=1` | handler missing | pass | Given session with parent+children; Then RPC returns both lists with exact fields; unknown id -> not-found error |
| T2 | Session get/list wire includes parent_session_id/parent_kind/parent_message_id; HTTP session endpoints reflect fields | Modify: internal/session/session.go, internal/comm/http/api_handlers.go, Flutter api_models Session parse | `go test ./internal/comm/http/ -run 'TestGateLineage' -count=1` | fields absent | pass | Given session row; Then JSON has parent fields |
| T3 | Task list include_lineage: service + RPC + HTTP param; when true, collect session id + ancestors and return union of linked tasks (deduped); step wire adds session_id + conversation_id | Modify: internal/services/task_service.go, internal/task/registry.go (wire), internal/comm/http/api_handlers.go, internal/session/ task lookup helper in store_lineage.go (ancestors) | `go test ./internal/task/ ./internal/comm/http/ -run 'TestTasksIncludeLineage|TestStepWireProvenance' -count=1` | param ignored | pass | Given ancestor-linked task; When include_lineage=true; Then returned; default false excludes; step JSON carries both ids |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] `go build ./... && go vet ./...` clean; docs regenerated for RPC (`make docs-generate`, `make docs-check`)
- [ ] SessionRef JSON keys exact

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-E2 exact; include_lineage default false; unknown session errors clean
- [ ] No edits to task store/dispatcher (sibling leaf)

Output: APPROVED or gaps.

## Notes

Task union dedupes by task id and preserves existing sort order.
