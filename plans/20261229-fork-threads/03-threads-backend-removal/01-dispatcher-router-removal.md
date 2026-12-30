# Dispatcher + Router Removal - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The failing gate tests ALREADY EXIST -
> make them pass; do NOT delete, skip, weaken, or rewrite any gate test.
> Do NOT commit - the orchestrator handles all git operations after review.
> Do NOT use read_file on existing source files - explore with search_files
> or terminal cat. After writing a file, do NOT read it back - write once
> and stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Delete ThreadRouter + TopicDetector and remove thread resolution from agent dispatch/queue paths.
- **Dependencies:** 00T-threads-removal-gates.md
- **Estimated Context:** 70K
- **Budget:** wall 25m | tool calls 130 | thinking full
- **Budget exceptions:** `go test ./internal/agent/...` (~8m) - bounded sweep.
- **Concurrency Group:** B
- **Audit references:** ruling 1a (threads full delete)

## Goal

Remove the agent-side thread machinery so dispatch and queue resolution use
plain session/conversation lookups: delete `thread_router.go` and
`topic_detector.go`, drop the dispatcher `threadRouter` field and all
resolution/CrossThreadContext blocks, and replace `ResolveThreadConversationID`
call sites inside internal/agent with direct GetByConversationID/Get lookups.
Leave the `session.ResolveThreadConversationID` symbol itself for leaf 03 to
delete (no call sites may remain in internal/agent after this leaf).

## Context

- Dispatcher thread blocks: ClassifyAndRoute resolves `threadRouter.GetThreadConversationID` (dispatcher.go:1045-1075); RouteToAgent resolves again at 3570-3600 plus dispatch-trace/identity canonicalization at 3670-3680 and 4207-4218.
- `ThreadRouter` fields/setters live in dispatcher.go (search `threadRouter`, `SetThreadRouter`).
- Other agent call sites: dispatcher_scope.go:38, final resolve; queue_resolve.go:30-47 (unwrap helper), 89-138; loop_turn_model.go:90.
- Tests to delete/update: internal/agent/thread_router_test.go, thread_router_session_test.go, dispatcher_digest_thread_test.go, dispatcher_plan_slash_thread_test.go, dispatcher_continuation_test.go (thread case ~266), plus any test asserting CrossThreadContext.

## Verified Anchors

- [internal/agent/thread_router.go:1-248] - ThreadRouter (delete file)
- [internal/agent/topic_detector.go:1-186] - TopicDetector (delete file)
- [internal/agent/dispatcher.go:1045-1075] - thread resolve in ClassifyAndRoute
- [internal/agent/dispatcher.go:3570-3600] - thread resolve in RouteToAgent
- [internal/agent/dispatcher.go:3670-3680] - session conversation resolution (thread unwrap)
- [internal/agent/dispatcher.go:4207-4218] - identity canonicalization (thread unwrap)
- [internal/agent/dispatcher_scope.go:30-50] - resolve helper use
- [internal/agent/queue_resolve.go:30-47] - unwrapThreadConversationID / UnwrapThreadConversationID
- [internal/agent/queue_resolve.go:89-138] - resolve via ResolveThreadConversationID
- [internal/agent/loop_turn_model.go:78-95] - resolve via ResolveThreadConversationID
- [internal/daemon/components_boot_multagent.go:703-713] - ThreadRouter wiring (delete block; wiring may be edited here or in leaf 04 - see Notes)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Dispatcher has no thread router; `SetThreadRouter` removed (or becomes no-op removal).
- No `UnwrapThreadConversationID` / `unwrapThreadConversationID` exported helpers.
- `session.ResolveThreadConversationID` has ZERO callers in internal/agent after this leaf (still defined until leaf 03).

### What This Leaf Consumes

- C6 Threads removal end state (parent orchestrator)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Delete router + detector | Delete internal/agent/thread_router.go, internal/agent/topic_detector.go; remove dispatcher threadRouter field + SetThreadRouter + resolve blocks | `go build ./internal/agent/` | compile fails if refs remain | builds | Given package build; Then no ThreadRouter/TopicDetector symbols |
| T2 | Replace agent resolve call sites | Modify internal/agent/dispatcher.go (3670-3680, 4207-4218), dispatcher_scope.go, queue_resolve.go, loop_turn_model.go | `go build ./internal/agent/` | n/a | builds; functions use GetByConversationID then Get | Given conversation id that is a session conv id -> session found; unknown -> nil (legacy fallback preserved) |
| T3 | Delete thread resolve helper | Modify internal/agent/queue_resolve.go (remove unwrap helpers + their callers) | `rg -n "UnwrapThreadConversationID|unwrapThreadConversationID" internal` | helper remains | zero matches | Given grep; Then no unwrap helper |
| T4 | Delete/replace thread tests | Delete thread_router_test.go, thread_router_session_test.go, dispatcher_digest_thread_test.go, dispatcher_plan_slash_thread_test.go; edit dispatcher_continuation_test.go thread case | `go test ./internal/agent/... -run 'Dispatcher|Queue' -count=1` | tests reference deleted symbols | tests pass | Given agent package tests; Then build + pass |
| T5 | Remove CrossThreadContext outcome | Modify dispatcher.go deferred stamp (1072-1074) + DispatchResult field if only thread-used | `rg -n "CrossThreadContext" internal cmd` | field remains unused | field removed or zero-uses verified | Given grep; Then no CrossThreadContext in agent |

## Self-Verification Checklist

- [ ] All tasks implemented and tests passing
- [ ] C6 satisfied for agent package (grep zero for thread symbols)
- [ ] `go build ./...` (whole repo; daemon wiring may fail until leaf 04 if SetThreadRouter removed - coordinate: keep SetThreadRouter method deleted and leaf 04 removes the daemon wire block; if building whole repo fails, note it as expected cross-leaf dependency)
- [ ] No scope creep; gofmt clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every path (deleted + modified)
2. **Verify command + output:** last 20 lines of `go test ./internal/agent/... -run 'Dispatcher|Queue' -count=1`
3. **Deviations:** none / list

## Review Checklist (For Agent Review)

- [ ] No thread symbols remain in internal/agent (rg zero)
- [ ] Conversation key for a turn = session conversation id (not a derived thread id)
- [ ] queue_resolve still resolves conversation/session ids identically for non-thread ids
- [ ] Gate tests untouched; gofmt clean; no debug artifacts

Output: APPROVED or specific gaps.

## Notes

- daemon/components_boot_multagent.go:706-713 calls `c.Dispatcher.SetThreadRouter(threadRouter)`. Removing `SetThreadRouter` breaks that file until leaf 04 deletes the block; either leave an empty `SetThreadRouter` method for one leaf OR accept the cross-leaf compile dependency (orchestrator: prefer deleting the daemon block in THIS leaf if the dispatcher setter is removed - coordinate with leaf 04 which owns daemon thread_rpc.go, not components_boot_multagent.go). Pin in dispatch context: this leaf owns components_boot_multagent.go:703-713 too.
