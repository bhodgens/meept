# 00T Session Lineage Gate Tests - Test Leaf

> **You are the test implementer.** Write tests ONLY, no implementation. Tests must fail RED for missing-implementation reasons. Do NOT commit. Do NOT use read_file on existing source; use search_files or terminal cat.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Unit gate tests for branch 05 features F6a-F6d.
- **Dependencies:** none
- **Estimated Context:** 40K
- **Budget:** wall 20m | tool calls 70 | thinking full
- **Concurrency Group:** Gate
- **Audit references:** R8

## Goal

Author RED tests for session parent links, lineage queries/RPC/wire, canonical task links, and lineage surfaces.

## Context

- Targets: internal/session (store_lineage.go new, store_sqlite.go, session.go, child_descriptor.go), internal/rpc, internal/task/store.go, internal/agent/dispatcher*, cmd/meept, internal/tui, ui/flutter_ui.

## Verified Anchors

- internal/session/store_sqlite.go:2557-2600 ForkSession (name fork only); :141-150 session_messages; :128-139 sessions DDL.
- internal/session/child_descriptor.go:30-38 child_descriptors (no session id); internal/agent/delegate.go:377-395,645-657 child ids; :663,694 descriptor.
- internal/task/store.go:139-148 session_tasks; :559-574 LinkSession; :589-640 GetLinkedSessions/GetTasksForSession; internal/agent/dispatcher.go:3027,3052 sessionID arg; internal/agent/handler.go:1372 conv id.
- internal/rpc/proxy.go:217-238 registration; internal/task/registry.go:1278 task linked_sessions wire; step.go:569-570 session_id/conversation_id.
- ui/flutter_ui/lib/features/home/session_detail_dialog.dart:10-13,161-175; drawer_tasks_tab.dart:120-160.

## Interface Contracts (From Parent)

### What This Leaf Exposes
Tests for C-E1..C-E4 shapes in ../orchestrator.md.

### What This Leaf Consumes
C-E1..C-E4.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Parent columns + stamping tests | Create: internal/session/lineage_gate_test.go | `go test ./internal/session/ -run 'TestGateLineage' -count=1` | columns/methods missing | pass | Given fork; Then parent_session_id + kind fork + parent_message_id set; Given delegate spawn; Then parent+kind delegate and child_descriptors.session_id joins child session |
| T2 | Lineage query + backfill tests | Modify: internal/session/lineage_gate_test.go | same | cycle-safe walk missing/backfill missing | pass | Given chain S->F->G; Then ancestors/children correct; cycle does not hang; legacy "fork of X" unique-name backfill works |
| T3 | Canonical task link + migration tests | Create: internal/task/link_gate_test.go | `go test ./internal/task/ -run 'TestGateLink' -count=1` | conv id stored / migration absent | pass | Given dispatcher path with conv id; Then stored session id; legacy conv-keyed rows migrate; duplicates merge |
| T4 | RPC/wire/surfaces tests | Create: internal/rpc/lineage_gate_test.go; internal/comm/http task list gate test; TUI/CLI tests; Flutter widget tests | `go test ./internal/rpc/ ./internal/comm/http/ -run 'TestGateLineage' -count=1` && flutter test targeted | handlers missing | pass | Given session.lineage request; Then ancestors/children SessionRef arrays; include_lineage param filters; CLI/GUI render |

## Self-Verification Checklist

- [ ] Gate tests written; RED output captured
- [ ] No source modified

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + RED output
3. Deviations

## Review Checklist (For Review Agent)

- [ ] F6a-F6d covered 1:1 with exact names/keys
- [ ] Tests use temp stores/fixtures, no live daemon

Output: APPROVED or gaps.

## Notes

For Flutter tests follow existing drawer_tasks_tab_test patterns with fake providers.
