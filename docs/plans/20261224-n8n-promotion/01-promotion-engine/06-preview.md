# Preview Sweeper (stage machine none->tested) - Implementation Leaf

> **For the implementing agent:** Implement against stage_test.go gate
> (preview half). Do NOT commit.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** `internal/integrations/n8n/promotion/preview.go` +
  `stage.go` (C4 transitions, shared with 07 via stage.go ownership split:
  THIS leaf creates stage.go).
- **Dependencies:** 01-client, 02-fake, 03-breaker, 05-registry, 08-proposal-type
- **Estimated Context:** 55K
- **Budget:** wall 30m | tool calls 100 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

The pre-affirmation worker. Periodic sweep over pending `promote_workflow`
evolver plans, driving each to stage=tested and rewriting the plan file so
the human sees: SDK code fence, autoAssignedCredentials, scanner findings
(warn-level + blocked list rendered), dry-run node results trace, and the
pinned versionId. One pass per plan per tick; crash-safe via Meta markers.

## Context

- C4 transitions + name-based adoption on crashed-created stage.
- Plan discovery: the evolver plan sink store (plans-evolver.db / sink
  manager — see internal/daemon/evolver_approval_bridge.go resolution
  order); filter status=pending_approval + provenance evolver +
  meta action=promote_workflow + promo-stage not terminal.
- Update the plan via the plan package's round-trip-preserving writer
  (ExtraMeta) — NEVER hand-edit around it (pitfall D precedent).
- Preview pipeline per plan:
  1. stage=none: CreateFromCode(name=meept-promotion/<proposal-id>,
     skillsUsed=["meept-evolver"]) -> record wfid+versionid -> created.
     Transient error (incl. breaker_open): leave none, retry next tick.
     Terminal error: stage=failed + promo-error=create + error text in
     plan Notes; done.
  2. stage=created: PreparePinData -> generate pin data (deterministic
     fixture builder from the schemas: type-correct zero values; a
     planned pinData in the proposal body overrides) -> TestWorkflow ->
     tested + promo-execid + trace rendered into plan Description
     (bounded: last 20 node lines).
  3. Re-run of a created stage whose wfid already exists: SearchWorkflows
     by name, adopt id (never create twice — trap: crashed create).
- Sweeper loop: `NewPreviewSweeper(client, plans, interval)` + Start(ctx)
  / Stop; single-flight per tick (no overlapping passes).

## Verified Anchors

- ../../master.md C4 (Meta keys verbatim; "promo-" prefix only)
- internal/skills/lifecycle/evolver_plan.go - CreatePlan provenance format
- internal/plan - ExtraMeta writer (grep ParsedMetaKV)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
func NewPreviewSweeper(c N8nClient, pr PlanSource, cfg PreviewConfig) *PreviewSweeper
func (s *PreviewSweeper) Start(ctx context.Context)
func (s *PreviewSweeper) RunOnce(ctx context.Context) (int, error) // plans advanced
// package-internal shared with 07: readStage(planMeta)/writeStage helpers in stage.go
```

### What This Leaf Consumes

- [C1][C3][C4][C7][C8]

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | stage.go | Create: promotion/stage.go | `go test ./internal/integrations/n8n/promotion/ -run Stage` | undefined | C4 matrix green incl. adoption case | per gate |
| T2 | sweeper pass | Create: preview.go | `... -run Preview` | missing | fake-driven: none->created->tested happy path, plan file shows all 4 disclosure sections | Given pending plan+fake; When RunOnce x2; Then stage=tested, workflow unpublished |
| T3 | fail-open pass | Modify: preview.go | `... -run PreviewDown` | missing | SetDown(true) -> RunOnce returns nil, zero Meta churn, single episode log | R1 |
| T4 | terminal error surfacing | Modify: preview.go | `... -run PreviewFail` | missing | validation-400 injection -> stage=failed, promo-error=create, human-readable reason in plan, NOT retried next tick | R2 |

## Self-Verification Checklist

- [ ] breaker_open treated transient (retry-next-tick), never terminal
- [ ] plan writes go through the round-trip writer (test: Meta survives an ApprovePlan-style status update — copy pattern from writer_extra_meta_test.go)
- [ ] RunOnce concurrent-safe + no overlap
**DO NOT COMMIT.**

## Completion Report Format

1. Files touched 2. Verify output 3. Deviations

## Review Checklist (For Review Agent)

- [ ] duplicate-create impossible after crash (adoption path tested)
- [ ] trace bounded (no unbounded pinData in plan files)
- [ ] no writes to plans lacking promote provenance (census guard)

## Notes

- PinData generator: keep deterministic (no time/random) so plan diffs
  across ticks are stable; seed from schemas only.
