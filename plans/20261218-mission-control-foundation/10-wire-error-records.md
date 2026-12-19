# Leaf 10: Wire RecordError Retry Taxonomy - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate test
> from 00T-gate-wiring exists — make F8 (error-records half) green. Do NOT
> weaken gate tests. Do NOT commit. Explore with search_files/terminal cat.
> Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** C5 item 3 — production writes to error_records (Store.RecordError,
  internal/metrics/store.go:1141, today test-only callers).
- **Dependencies:** T-G4, 02 (both touch internal/llm; 10 runs after 02 REVIEWED)
- **Estimated Context:** 40K
- **Budget:** wall 20m | tool calls 60 | thinking low — call-site insertion
- **Concurrency Group:** D2

## Goal

Give `Store.RecordError` production callers in the llm failure path so the
retry_attempts taxonomy the table was built for actually fills. Insertion
point: where the llm client/failover already classifies errors via errcls
(IsRateLimit/IsRetryable) and the Budget/failure_policy decides retry — one
call per classified transient failure that triggers a retry (NOT per
request; not on success). RecordError's unused ctx param: rename `_` to
`ctx` and honor cancellation in the Exec (schema allows; keep signature
`RecordError(ctx context.Context, record ErrorRecord) error` unchanged).

## Context

- internal/metrics/store.go:1140-1141 — RecordError + ErrorRecord shape
  (read the struct; populate provider/retry_attempts fields it declares —
  do not invent columns)
- internal/llm/failure_policy.go — RetryAt/ShouldGiveUp decision site;
  client.go retry loops consume it
- recordUsageStore (client.go:2988) already sees every error — but error
  rows there are terminal; the error_records write belongs where a RETRY is
  decided, so grep the retry-decision call once, don't shotgun

## Verified Anchors

- internal/metrics/store.go:1141 — RecordError (zero production callers)
- internal/llm/failure_policy.go — BackoffPlan/ShouldGiveUp

## Interface Contracts (From Parent)

### What This Leaf Exposes

- [C5] "llm retry/failover paths call Store.RecordError"; ctx honored.

### What This Leaf Consumes

- existing Store injection in the llm client (recordUsageStore proves the
  store handle exists)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | one RecordError call at the retry-decision site | Modify: internal/llm (client or failure_policy consumer) | `go test ./internal/llm -run TestRecordError_Wired -count=1` | table empty today | gate GREEN | Given 429-then-success fake; When retries run; Then one row per retry w/ attempts count |
| T2 | ctx param honored + nil-store guard | internal/metrics/store.go | `go test ./internal/metrics -run TestRecordError -count=1` | — | green | Given no metrics store configured; When retry; Then no panic |

## Self-Verification Checklist

- [ ] Writes only on retry-triggering failures (success and terminal errors
      unaffected)
- [ ] Gate F8 green; no new metrics columns (error_records unchanged)
- [ ] fmt/lint clean; llm + metrics package tests green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** last 20 lines
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] No double-write with llm_calls error rows (different tables, verify
      intent documented)
- [ ] APPROVED or gaps

Output: APPROVED or specific gaps with file + line references.
