# Publish Actuator (approval->published) + Retries - Implementation Leaf

> **For the implementing agent:** Implement against stage_test.go gate
> (publish half). Do NOT commit. File-ownership: publish.go + its tests
> ONLY (stage.go exists from 06 — import it, do not edit it; if a stage
> helper must change, STOP and report to orchestrator).

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** `internal/integrations/n8n/promotion/publish.go` (C4
  tested->published), policy enforcement (C6), retry semantics (C7/R2).
- **Dependencies:** 01, 03, 04, 05, 06
- **Estimated Context:** 50K
- **Budget:** wall 30m | tool calls 100 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

ApplyApprovedPlan's promote_workflow branch: scan -> publish PINNED
versionId -> await activation -> registry upsert -> audit line. Plus the
two re-drive entry points the CLI (09) calls: RetryPlan (manual) and
AutoRetryAfterRecovery (one-shot, transient-only, post-breaker-close).

## Context

- Preconditions (hard): promo-stage == tested; versionId present; plan
  approved. Anything else -> refuse with reason, never publish a draft
  the human never saw.
- Policy: re-run Scan on the FETCHED workflow (GetWorkflowDetails full —
  the instance state, not the proposal's remembered code) before publish.
  Any block finding -> stage=failed + promo-error=publish + reason; the
  human's retry re-scans too (config may have changed).
- PublishWorkflow(id, pinnedVersionId). publicationStatus present: poll
  (250ms, cap 10s, then give up -> state unknown-but-published=false,
  retryable). Absent (pre-2.50): re-read workflow, activeVersionId==
  pinnedVersionId.
- On success: Upsert registry (published), Meta promo-stage=published +
  promo-applied marker (mirrors the evolver applied marker — a second
  ApprovePlan must no-op), audit slog EXACT format:
  `applied n8n promotion plan <file> proposal=<id> workflow=<wfid> version=<vid> result=<ok|err>`
- Transient failure AFTER approval: stage stays tested + plan status
  stays approved; return error; bridge records
  approved-unapplied semantics = plan Meta promo-error with class
  transient; do NOT mark failed. The reattempt decision surfaces to the
  user via 09's retry listing — this satisfies R2.
- Auto-retry-once-after-recovery: sweeper (06) exposes an
  OnBreakerClosed hook; publish.go registers `RetryTransientApproved`
  which re-drives tested+transient-error plans EXACTLY ONCE per breaker
  episode (episode id = open-at timestamp), then stops — after that only
  manual retry (user decision).

## Verified Anchors

- ../../master.md C4/C6/C7; mcp-tools-reference publish_workflow notes
  (in_progress polling, review_required reason strings)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
func PublishApproved(ctx context.Context, c N8nClient, reg *Registry,
    pr PlanSource, scan ScanConfig, planPath string) error
func RetryTransientApproved(ctx, c, reg, pr, scan, episodeID string) (int, error)
```

### What This Leaf Consumes

- [C1][C3][C4][C5][C6][C7][C8]; stage.go helpers from 06.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | happy publish | Create: publish.go | `go test ./internal/integrations/n8n/promotion/ -run Publish` | undefined | tested+approved -> published, registry row, audit line exact (slog capture) | R3: ONE approve |
| T2 | pinned-version guard | Modify: publish.go | `... -run PublishPin` | missing | fake: publish call carries versionId == Meta; fake mutated draft in between -> still publishes pinned | |
| T3 | scan refuse | Modify: publish.go | `... -run PublishScan` | missing | injected blocked host on instance copy -> failed + reason + NO publish request (fake counts) | |
| T4 | transient vs terminal after-approval | Modify: publish.go | `... -run PublishFail` | missing | 503 -> stays tested + transient marker + no registry; validation-4xx -> failed, never auto-retried (second sweep run = zero calls) | R2 |
| T5 | auto-retry-once | Modify: publish.go | `... -run AutoRetry` | missing | episode: 1 auto re-drive after close; episode again -> second auto (new episode) OK; terminal never | R1+R2 |
| T6 | idempotency | Modify: publish.go | `... -run PublishIdem` | missing | second PublishApproved on published plan -> no-op, one audit line total | |

## Self-Verification Checklist

- [ ] no edit to stage.go (git status proves file-disjointness vs 06)
- [ ] awaitActivation bounded (no infinite poll)
- [ ] audit format string-copied from this leaf (tests assert exact)
**DO NOT COMMIT.**

## Completion Report Format

1. Files touched 2. Verify output 3. Deviations

## Review Checklist (For Review Agent)

- [ ] scan-on-fetched-workflow (not proposal text) — stale-code publish impossible
- [ ] retry-once bookkeeping survives restart (episode id from Meta, not memory)
- [ ] failure BEFORE vs AFTER approval both land in user-visible states

## Notes

- If n8n returns reason=review_required (Enterprise policy) treat as
  TERMINAL with the doc's explanation text — the fix is an editor action,
  not a retry.
