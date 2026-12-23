# Hygiene Worker Design (Option C spec) - Docs Leaf

> **For the implementing agent:** This is a DOCS-ONLY leaf. Read the
> current state, write the design doc, verify cross-references resolve.
> Do NOT commit. Write once, never read back.

## Meta

- **Parent:** master.md (root)
- **Scope:** Option C design doc for the dedicated hygiene worker (built in a LATER tree - ruling 2c)
- **Dependencies:** none (parallel anytime)
- **Estimated Context:** 40K
- **Budget:** wall 25m | tool calls 40 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

A complete design specification for the dedicated hygiene worker
subsystem, ready to become its own plan tree: scheduled reconciler that
audits worktrees + scratch, prunes per the C5 predicate, reclaims stale
scratch, reports what it cannot safely delete, and publishes findings to
a surface (bus events + RPC status row + TUI panel row).

## Context

- The research doc's Option C section (plans/20261221-worktree-hygiene-enforcement.md) - the seed
- The A+B contracts this worker builds on: [C4] audit classes, [C5] prune
  predicate, [C1] hygiene config (all in ../master.md)
- internal/selfimprove/controller.go - the closest existing scheduled-controller pattern in the repo (lifecycle, circuit breaker, status publishing)
- scripts/meept-tmp-audit.py - the scratch classification logic to absorb (age/liveness/protected classes)
- internal/daemon/AGENTS.md - daemon child lifecycle rules the worker must obey (supervisor, orphan sweep, signal handling)

## Verified Anchors

- internal/selfimprove/controller.go:44-119 - Controller struct + NewController pattern (grep-confirmed)
- scripts/meept-tmp-audit.py:82-120 - collect() classification (age, liveness, protected) (grep-confirmed)
- internal/daemon/AGENTS.md - child lifecycle invariants (grep-confirmed present)

## Interface Contracts (From Parent)

- Output location: plans/20261221-worktree-hygiene-worker-design.md - a
  SIBLING of the tree directory, NOT inside it (the structural checker
  treats every .md inside the tree dir as a leaf; companion docs live
  outside).
- The design doc must define, as its frozen contracts: worker config
  block shape (extending [C1], no new top-level keys), the reconcile
  cycle (trigger points: interval + post-merge + startup), the safety
  posture (fail-closed destructive subset, report-only ambiguous), the
  status surface (bus topic + RPC + TUI row), and explicit NON-goals
  (never touches non-hygiene state; never deletes outside configured
  roots; never prunes dirty-merged/live-merged ever).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---|---|---|---|---|---|---|
| T1 | Design doc | Create: plans/20261221-worktree-hygiene-worker-design.md | cross-refs resolve (paths/symbols named exist or are explicitly marked as THIS doc's proposals) | - | doc complete | Given the A+B contracts; the design extends them without redefining |

## Self-Verification Checklist

- [ ] Doc is a sibling of the tree dir, not inside it
- [ ] Extends C1/C4/C5 rather than redefining them
- [ ] Fail-closed posture explicit; non-goals section present
- [ ] Every file:line anchor in the doc verified or marked as proposal

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched
2. Cross-ref check output
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Doc location correct (sibling)
- [ ] No contract redefinition drift vs [C1]/[C4]/[C5]
- [ ] Fail-closed + non-goals present
- [ ] Ready to seed its own plan tree

## Notes

Design only. No Go code in this leaf. The worker is a future tree -
ruling 2c.
