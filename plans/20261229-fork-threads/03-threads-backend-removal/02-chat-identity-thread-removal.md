# Chat Identity + RPC Thread Removal - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The failing gate tests ALREADY EXIST -
> make them pass; do NOT delete, skip, weaken, or rewrite any gate test.
> Do NOT commit - the orchestrator handles all git operations after review.
> Do NOT use read_file on existing source files - explore with search_files
> or terminal cat. After writing a file, do NOT read it back - write once
> and stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Remove thread-scoped session identity handling from the chat handler, chat_submit RPC, and rpc/daemon resolution helpers.
- **Dependencies:** 01-dispatcher-router-removal.md
- **Estimated Context:** 65K
- **Budget:** wall 20m | tool calls 100 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C
- **Audit references:** ruling 1a

## Goal

Remove the `thread_session_id` field, the `-thread-` collapse logic, and the remaining
`ResolveThreadConversationID` call sites in chat/RPC/daemon code so every request
identity is a plain session primary id or conversation id.

## Context

- handler.go: request struct carries `ThreadSessionID` (661-669); the identity resolution block at 1388-1431 handles thread-scoped ids; `leaseSessionID` (280-298), `resolveInterviewAnswerScope` (4734-4754), and a call at 4990 use ResolveThreadConversationID.
- rpc/chat_submit.go: collapses thread ids into `thread_session_id` payload key (293-312) and resolves session ids at 178-191.
- rpc/queue.go: queue key resolution uses the thread-aware resolver (64-77, 197-247; UnwrapThreadConversationID at 247).
- rpc/dispatch_trace.go: thread-aware lookup at 23-100 (ResolveThreadConversationID at 88).
- daemon/components_surfaces.go: thread-scoped hints at 507-512, 550-551.

## Verified Anchors

- [internal/agent/handler.go:661-669] - ThreadSessionID field
- [internal/agent/handler.go:1388-1431] - thread-scoped identity block
- [internal/agent/handler.go:280-298] - leaseSessionID
- [internal/agent/handler.go:4734-4754] - resolveInterviewAnswerScope
- [internal/agent/handler.go:4990] - ResolveThreadConversationID call
- [internal/rpc/chat_submit.go:293-312] - thread_session_id stamping
- [internal/rpc/chat_submit.go:178-191] - session resolve
- [internal/rpc/queue.go:64-77,197-247] - queue key resolution + unwrap
- [internal/rpc/dispatch_trace.go:23-100] - dual-key thread-aware lookup
- [internal/daemon/components_surfaces.go:507-512,550-551] - thread hints
- [internal/rpc/chat_submit_thread_pair_test.go] - test to update/delete

## Interface Contracts (From Parent)

### What This Leaf Exposes

- No `thread_session_id` handling anywhere; chat request struct has no ThreadSessionID field.
- rpc/queue.go and dispatch_trace.go resolve via GetByConversationID then Get only.
- ZERO `session.ResolveThreadConversationID` call sites remain outside internal/session (leaf 03 deletes the symbol).

### What This Leaf Consumes

- C6 Threads removal end state (parent orchestrator)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Remove ThreadSessionID identity block | Modify internal/agent/handler.go (field, 1388-1431, resolve helpers at 280-298, 4734-4754, 4990) | `go test ./internal/agent/... -run 'HandleRequest|Lease|Interview' -count=1` | thread fields referenced | tests pass | Given session_id only; Then conversationID resolves to session conversation id; unknown passes through |
| T2 | Remove thread collapse in chat_submit | Modify internal/rpc/chat_submit.go | `go test ./internal/rpc/... -run ChatSubmit -count=1` | 178-191 + 297-312 reference thread symbols | tests pass | Given chat.submit payload; Then no thread_session_id key; session_id resolves normally |
| T3 | Remove thread-aware rpc resolution | Modify internal/rpc/queue.go, internal/rpc/dispatch_trace.go | `go test ./internal/rpc/... -count=1` | resolver/Unwrap referenced | tests pass | Given conversation id; Then lookup misses then Get fallback; no unwrap |
| T4 | Remove daemon thread hints | Modify internal/daemon/components_surfaces.go (507-512, 550-551) | `go build ./internal/daemon/` | resolve referenced | builds | Given session id resolution; Then direct lookup only |
| T5 | Delete/update thread tests | Delete internal/rpc/chat_submit_thread_pair_test.go; edit handler_test.go thread cases | `go test ./internal/rpc/... ./internal/agent/... -count=1` | tests reference deleted fields | tests pass | Given package tests; Then pass |

## Self-Verification Checklist

- [ ] All tasks implemented and tests passing
- [ ] `rg -n "ThreadSessionID|thread_session_id|ResolveThreadConversationID|ThreadIDSeparator" internal cmd --glob '!internal/session/**' --glob '!*_test.go'` -> zero
- [ ] `go build ./...` (note: session.ResolveThreadConversationID still exists until leaf 03; that is expected)
- [ ] No scope creep; gofmt clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every path
2. **Verify command + output:** last 20 lines `go test ./internal/rpc/... ./internal/agent/... -count=1`
3. **Deviations:** none / list

## Review Checklist (For Agent Review)

- [ ] No session-level behavior regression for normal ids
- [ ] rpc/queue.go key resolution still handles primary id + conv id identically for non-thread ids
- [ ] Tests removed only when they covered deleted thread behavior
- [ ] Gate tests untouched; gofmt clean; no debug artifacts

Output: APPROVED or specific gaps.

## Notes

- `rpc/queue.go:247` uses `agent.UnwrapThreadConversationID`; leaf 01 deletes that helper, so this call must go here.
- Be careful with the queue ambiguity error text that mentions thread ids (rpc/queue.go:26-28): update or delete the guidance so no thread references remain.
