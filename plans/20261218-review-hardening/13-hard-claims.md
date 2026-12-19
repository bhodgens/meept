# Leaf 13: Hard Claim Mode - Implementation Leaf

> **For the implementing agent:** Implement with TDD against gate G-RTS F11.
> Do NOT commit. No read_file — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** HI-5 — queue.hard_claims scheduling partition.
- **Dependencies:** G-RTS (TESTS_VALIDATED)
- **Estimated Context:** 45K
- **Budget:** wall 20m | tool calls 80 | thinking full — claim SQL edges
- **Concurrency Group:** E

## Goal

internal/queue: config `queue.hard_claims` bool default false (= today,
soft preference). True: ClaimNextForAgent serves jobs WHERE AgentID =
claiming agent OR AgentID = '' (wildcards open); pinned-to-other-agent jobs
invisible to that claim; existing attempt-token/lease guarantees unchanged.
Empty-agent claimant (generic worker) in hard mode: gets ONLY wildcard
jobs. Update job.go:125-131 doc to state both modes. Starvation guard:
slog + metric queue.hardclaim_pinned_waiting when a pinned job waits >
threshold (reuse dead-letter aging window config if one exists — grep).

## Verified Anchors

- internal/queue/queue.go:395 ClaimNextForAgent; store.go claim SQL;
  job.go:127-131 soft doc; claim_paging/store_race tests (style + pins)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- [HI-5] queue.hard_claims + metric name

### What This Leaf Consumes

- existing claim atomics

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | claim SQL branches + doc | internal/queue/{queue,store}.go, job.go doc, schema.go | `go test ./internal/queue -run 'TestHardClaim|TestMarkProcessingVsRequeue|TestClaim' -count=1` | was RED | GREEN | race pins stay green |

## Self-Verification Checklist

- [ ] soft mode byte-identical (pin test)
- [ ] no bypass via legacy claim path (grep other claim entry points)
- [ ] fmt/lint

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** tail
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Hard mode cannot strand wildcard jobs behind pinned backlog
- [ ] APPROVED or gaps
