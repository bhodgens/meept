# Program Tracking and Ledger - Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this docs-only branch.
> Your job: (1) dispatch the doc leaves, (2) review their content against real
> branch evidence, (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code. Full operational detail: skill
> `hierarchical-plan-execution`.

## Meta

- **Role:** Branch (docs-only)
- **Parent:** ../master.md
- **Children:** 2 documents (01-implementation-record,
  02-rollout-gates-exit-criteria)
- **Scope:** Maintain the implementation record, the rollout gates for strict
  decode and the measurable exit-criteria ledger for the whole program.
- **GitHub child:** #554 (Part of #549).

## Goal

One authoritative record of what landed, what was measured, what was reverted,
and whether the program's exit criteria are MET. Exit criteria may not be
renegotiated after seeing results: the ledger's targets are copied verbatim from
master.md `## Exit Criteria`, and `current` is filled only from a real run of the
listed command (otherwise `UNMEASURED`).

## Architecture

`01-implementation-record.md` holds dated rows per merged leaf (branch, leaf,
commit SHA, gate outcome) and a recorded-negatives section.
`02-rollout-gates-exit-criteria.md` holds the per-seam strict-decode rollout
state (Lenient/Warn/Strict), the promotion gate, the C6 ledger table, and the
close-out verdicts. Both are updated per merged branch, in the same commit as
the branch integration (B5-1).

## Interface Contracts

Master contracts consumed: **C6** exit-criteria ledger format (../master.md);
**C2** seam ids; **C1** modes.

Branch-internal contract:

### B5-1: Record rows and ledger updates (Owner: 05/01, 05/02)

```
Implementation record row:
  | date | branch | leaf | commit SHA | verify command | gate outcome (GREEN/UNMEASURED/BLOCKED) |
Recorded negative row:
  | date | branch | what was tried | measured result | decision | revisit condition |
Ledger row: exactly C6 columns; verdict in {MET, UNMET, UNMEASURED};
current is a number + run id/date, or the literal UNMEASURED.
Strict-decode rollout row: | seam | current mode | promoted on (date/run) | gate evidence |
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01 | 01-implementation-record.md | leaf (docs) | 01-04 branch reports | 35K | A |
| 02 | 02-rollout-gates-exit-criteria.md | leaf (docs) | 01 rows; 04/01 report | 40K | B (after 01) |

## Dispatch Protocol

Docs-only tree: dispatch leaf 01 when the first branches report; dispatch leaf
02 after 01, then re-dispatch 02 at close-out. Each brief: "Do NOT commit. Do
NOT run git add. Edit only the named file; cite evidence paths and commit SHAs;
never invent a number."

### Phase 0: Test Gate

N/A - docs-only branch. Substitute verification: every cited path exists
(`test -f`), every cited commit SHA resolves (`git cat-file -t`), every issue
number resolves (`gh issue view`), and every number matches its source file.

### Phase 1: Dispatch

One leaf per call, in order 01 -> 02.

### Phase 2: Review and Commit Each Child

Review in-session: cross-reference every path/number/issue to its source; reject
any `current` value without a command+date; then commit + REVIEWED.

### Phase 3: Integration Review

At program close-out: ledger has a verdict for every master Exit Criteria row;
close-out section lists CLOSED / KEEP-OPEN / STANDING for branches 01-05.

## Review Checklist

- [ ] Every row cites a source path, commit SHA or run id
- [ ] `current` values are numbers from real runs (or `UNMEASURED`)
- [ ] Targets copied verbatim from master Exit Criteria (no renegotiation)
- [ ] Issue numbers match #549-#554; no invented numbers
- [ ] Only the leaf's own file edited

Output: APPROVED or specific gaps with file:line.

## Coding Conventions

- Markdown tables with the frozen headers; ISO dates `YYYY-MM-DD`; commit SHAs
  short (7 chars) as `git log --format=%h` prints them.
- No prose renegotiating targets; a reverted seam goes to Recorded negatives.
- Cross-references as relative paths from the plan dir or repo-relative paths.

## Requirement Traceability

Owns master row R9 (implementation record, rollout gates, measurable exit
criteria).

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 01-implementation-record | REVIEWED | 1 | commit 808c678d6; record.md created: 23 landed rows + 9 recorded negatives; 24 SHAs resolve; verify commands quoted verbatim from leaf docs; issue refs #606-#608 resolve |
| 02-rollout-gates-exit-criteria | REVIEWED | 1 | commit follows; ledger.md: 10-seam strict-decode rollout (all Warn, 0 promoted), C6 ledger 8/8 rows verbatim from master (MET 6, UNMET 1, UNMEASURED 1), close-out verdicts (01 CLOSED, 02 KEEP-OPEN, 03 CLOSED #608, 04 KEEP-OPEN #607, 05 STANDING); record.md close-out table reconciled |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: not applicable (docs-only branch); docs leaves may dispatch any time
after their evidence exists.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 01-implementation-record | 15m | 40 | low | none |
| 02-rollout-gates-exit-criteria | 20m | 50 | low | none |

Dispatch policy: one leaf per `delegate_task` call; `low` briefs open with
"MECHANICAL LEAF: minimal deliberation; do not re-derive pinned contracts."
Children run under the no-progress stall watchdog, not a wall-clock cap.

## Integration Test Plan

1. `test -f docs/plans/20261230-ci-typed-proof-program/05-program-tracking/01-implementation-record.md`
   and the ledger file exist with their frozen headers.
2. Every path cited in both docs resolves; every SHA is a commit; every issue
   number in #549-#554 resolves via `gh issue view`.
3. Ledger row count equals the master Exit Criteria row count.

## Test Gate

N/A - docs-only branch. Substitute verification: cross-reference resolution
(paths exist, SHAs resolve, numbers match their source files), run by the
control agent at review.

| # | Feature (from plan) | Source | Unit tests | E2E tests | Status |
|---|---------------------|--------|-----------|-----------|--------|
| F1 | implementation record with negatives | 05/01 | cross-reference check | n/a (docs) | PENDING |
| F2 | rollout gates + C6 ledger | 05/02 | ledger row-count + source check | n/a (docs) | PENDING |

Statuses: PENDING | DELTA (mismatch, resolution in progress) | VALIDATED

Delta log: none yet.

## Open Questions

- Q1 (05/02): if a branch closes with no measurement (e.g. runner decision
  UNMEASURED), the row verdict is `UNMEASURED`, never `MET` by assumption.
- Q2 (05/01): close-out verdicts are written by this branch's orchestrator at
  program end, not per leaf.

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as dated
addenda. Never edit a dispatched leaf document mid-execution.

## Notes

- These two leaves are updated repeatedly over the program's life; the frozen
  doc rule applies to the leaf DOCUMENTS (specs), not to the record files they
  own (which are living docs).
- Evidence sources: `docs/ci/ci-timing.md`, `docs/ci/shape-test-census.json`,
  `docs/ci/typed-decode-cost.md`, `docs/ci/runner-decision.md`, branch reports.
