# Turn Leases + Compaction Lock - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-G2: session_turn_leases table + store API + turn/compaction integration + lease_expired takeover.
- **Dependencies:** 01 REVIEWED
- **Estimated Context:** 70K
- **Budget:** wall 30m | tool calls 120 | thinking full
- **Concurrency Group:** B
- **Audit references:** R9

## Goal

Add durable cross-process leases so two clients cannot run a turn (or compaction) on the same session at once, crashes release on expiry, and lease takeover marks end_reason=lease_expired for diagnostics.

## Context

- In-process serialization today: per-session loop managers keyed cacheKey(sessionID, agentID) (internal/agent/reply_hygiene.go:61; handler.go:4181); sessions.attached_clients exists (store_sqlite.go:134).
- Compaction path: internal/agent (compress trigger) and session.CompactSession service (session_service.go:686-690).

## Verified Anchors

- internal/session/store_sqlite.go:33 mutex, :128-165 sessions; internal/session/store.go Session.
- internal/agent/reply_hygiene.go:61; internal/agent/handler.go:4181; internal/services/session_service.go:611-690.
- internal/session/session.go:1924-1953 RPC subscriptions (turn dispatch entry).

## Interface Contracts (From Parent)

### What This Leaf Exposes
- Table + AcquireLease/RenewLease/LeaseHeldBy in NEW internal/session/store_leases.go; ErrLeaseHeld type.
- Lease holder format "<pid>:<instance>"; default TTL 5m; renewal per iteration (agent loop heartbeat) or every 60s.

### What This Leaf Consumes
- C-G1 end_reason (set lease_expired on expired takeover? rule below); master GC1 (timestamps integers epoch).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Table DDL + AcquireLease (atomic takeover of expired), RenewLease, ReleaseLease (release func idempotent), LeaseHeldBy, ErrLeaseHeld | Modify: Create internal/session/store_leases.go; modify store_sqlite.go migrate() to call ensureLeasesSchema | `go test ./internal/session/ -run 'TestGateLease' -count=1` | API/table missing | pass | Given lease held; Then second acquire ErrLeaseHeld with holder/expiry; Given expiry passed; Then acquire succeeds and previous holder's release is a no-op |
| T2 | Turn integration: acquire turn lease at chat turn dispatch keyed by session id (holder from process identity), renew during iterations, defer release; on acquire failure surface a clean "session busy" error to the caller | Modify: internal/agent/handler.go, loop_reasoning_cycle.go (renew), internal/session/session.go RPC error mapping | `go test ./internal/agent/ ./internal/session/ -run 'TestGateLease|TestLeaseTurn' -count=1` | lease not used | pass | Given two handlers same session; Then second gets busy error; after release/takeover works |
| T3 | Compaction integration: CompactSession/compaction trigger acquires kind=compaction; refuses while a turn lease is active on session; lease takeover after expiry sets end_reason=lease_expired when a turn was interrupted (recorder in lease rediscovery helper) | Modify: internal/services/session_service.go, internal/agent compaction call site, store_leases.go (takeover helper) | `go test ./internal/services/ ./internal/session/ -run 'TestLeaseCompaction|TestLeaseExpiredEndReason' -count=1` | compaction races turn | pass | Given active turn lease; When compaction requests lease; Then refused; Given expired turn lease reclaimed; Then prior session end_reason=lease_expired |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] Acquire/Release atomic under concurrent goroutines (test with -race run documented)
- [ ] Release func idempotent; stale holder cannot release new holder's lease
- [ ] No deadlock when panic occurs mid-turn (defer release)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-G2 exact; stolen-expired semantics; holder checks on release/renew
- [ ] Integration paths covered (turn, compaction)
- [ ] No edits to store_export.go (leaf 05)

Output: APPROVED or gaps.

## Notes

Leases use INTEGER epoch seconds via existing timestamp columns in this table (not the IsoTime text layout) because ttl math is integer arithmetic; document in table comment.
