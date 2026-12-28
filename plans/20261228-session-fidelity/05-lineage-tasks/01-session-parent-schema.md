# Session Parent Schema - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-E1: parent columns, SetParent/GetChildren/GetAncestors, fork/delegate stamping, child_descriptors.session_id, fork backfill.
- **Dependencies:** 00T validated
- **Estimated Context:** 70K
- **Budget:** wall 30m | tool calls 110 | thinking full
- **Concurrency Group:** A
- **Audit references:** R8

## Goal

Add durable session lineage: parent_session_id/parent_kind/parent_message_id on sessions, stamped by ForkSession and delegate child creation; add child_descriptors.session_id so delegate children join to their session row; provide cycle-safe ancestor/children queries; backfill unique-name forks.

## Context

- sessions DDL store_sqlite.go:128-136 + additive ALTERs; ForkSession :2557-2600; delegate child ensure delegate.go:377-395 with ids :645-657; child_descriptors schema :30-38.
- This branch runs alone (stage S4): no sibling file conflicts.

## Verified Anchors

- internal/session/store_sqlite.go:128-136, :2557-2600; internal/session/store.go:144-257 Session struct; internal/session/child_descriptor.go:30-38; internal/agent/delegate.go:114-140,377-395,645-657,663,694.
- internal/session/session.go:1417 fork naming; :1363-1476 fork copy.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- columns + SetParent/GetChildren/GetAncestors (C-E1 exact signatures, new internal/session/store_lineage.go).
- child_descriptors.session_id column; delegate Spawn populates.
- Session JSON fields parent_session_id/parent_kind/parent_message_id.

### What This Leaf Consumes
- master GC7; master GC1/GC2 (timestamps/create semantics).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add parent columns + index migration; Session struct/JSON fields; store_lineage.go with SetParent, GetChildren, GetAncestors (cycle-safe) | Modify: internal/session/store_sqlite.go, store.go; Create internal/session/store_lineage.go | `go test ./internal/session/ -run 'TestGateLineage' -count=1` | columns/methods missing | pass | Given chain; Then queries return correct ancestors/children; malformed cycle terminates with error |
| T2 | Stamp fork in ForkSession (parent_session_id=source, kind=fork, parent_message_id=source leaf at fork) ; delegate child creation stamps parent+kind delegate; propagate parent through services fork RPC path | Modify: internal/session/store_sqlite.go, internal/services/session_service.go, internal/agent/delegate.go, internal/session/session.go (delegate ensure helper call) | `go test ./internal/session/ ./internal/agent/ -run 'TestGateLineage|TestForkStampsParent' -count=1` | parent fields empty | pass | Given fork/delegate; Then columns stamped and child_descriptors session_id populated |
| T3 | child_descriptors.session_id additive column + Spawn populates + durable children listing helper | Modify: internal/session/child_descriptor.go, internal/agent/delegate.go | `go test ./internal/session/ -run 'TestChildDescriptorJoin' -count=1` | column missing | pass | Given spawn; Then descriptor row session_id == child session id, joinable |
| T4 | Backfill existing fork links from unique "fork of <name>" names; idempotent; ambiguous skipped with count | Modify: internal/session/store_lineage.go (backfill func), invoke from migrate or boot | `go test ./internal/session/ -run 'TestBackfillForkLinks' -count=1` | backfill missing | pass | Given unique-name fork rows; Then parent set; re-run no-op; ambiguous names untouched |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] `go test ./internal/session/... -count=1` green; `go build ./...` clean
- [ ] Migration idempotent on legacy db

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-E1 exact; cycle-safe; fork and delegate both stamped; child_descriptors joinable
- [ ] Backfill safe (no wrong-parent guesses)

Output: APPROVED or gaps.

## Notes

GetAncestors caps depth (e.g. 64) and errors on cycle. parent_message_id is the source session's leaf_message_id at fork time (0 if none).
