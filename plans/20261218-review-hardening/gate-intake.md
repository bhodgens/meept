# Gate G-INTK: Intake Seam Tests - Test Leaf

> **For the implementing agent:** TESTS ONLY. RED for missing-implementation
> reasons. Do NOT commit. No read_file — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Failing tests for HI-6: exported Poller seam + webhook intake
  source feeding the existing projector.
- **Dependencies:** none
- **Estimated Context:** 25K
- **Budget:** wall 12m | tool calls 40 | thinking low
- **Concurrency Group:** W0

## Goal

Pin that non-GitHub objective intake can reach the same plan projection
path as the GitHub poller.

## Verified Anchors

- internal/intake/github.go:3-28 — "GitHubPoller is the first Poller
  implementation" (interface exists informally; promote it)
- internal/intake/projector.go:107,144 — NewProjector /
  EnsureProjectionWithSteps (the shared target)
- internal/intake existing tests: project_test.go, poller_test.go (style)

## Interface Contracts (From Parent)

### What This Leaf Exposes

Tests: `TestPollerSeam_Webhook`, `TestPollerSeam_Registry`.

### What This Leaf Consumes

- [HI-6] exported `Poller` interface in internal/intake/poller.go, config
  `intake.sources`, HTTP route POST /api/v1/intake/events

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | webhook event -> projector creates plan phase tree same as github ticket shape | Create: internal/intake/webhook_gate_test.go | `go test ./internal/intake -run TestPollerSeam_Webhook -count=1` | no webhook source | later | Given posted objective JSON; Then projection rows exist |
| T2 | sources registry: two pollers (github + webhook) coexist, watermark/idempotent re-post handled once | Create: internal/intake/registry_gate_test.go | `go test ./internal/intake -run TestPollerSeam_Registry -count=1` | config absent | later | Given duplicate event id; Then single projection |

## Self-Verification Checklist

- [ ] Two pinned names; *_test.go only; no real HTTP — call handler funcs
- [ ] Idempotency assertion present (event id dedupe)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** FAIL lines
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Tests target EnsureProjectionWithSteps reuse, not a parallel path
- [ ] APPROVED or gaps
