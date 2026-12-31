# Rollout Gates and Exit-Criteria Ledger - Implementation Leaf (Docs)

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit. Do NOT run git add. Use
> search_files / terminal cat to read evidence. Cite real commands, run ids and
> dates; `current` is `UNMEASURED` until a real run exists. Never invent numbers.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Maintain `ledger.md` beside this leaf: per-seam strict-decode
  rollout state, the C6 exit-criteria ledger, and close-out verdicts for
  branches 01-05.
- **Dependencies:** 05/01-implementation-record rows; `docs/ci/ci-timing.md`,
  `docs/ci/shape-test-census.json`, `docs/ci/typed-decode-cost.md`,
  `docs/ci/runner-decision.md`
- **Estimated Context:** 40K
- **Budget:** wall [20m] | tool calls [50] | thinking [low]
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

Exit criteria are a contract: targets are copied verbatim from master.md
`## Exit Criteria` and are never renegotiated after measurement. The ledger
records, per metric, baseline / target / current / command / verdict, and the
rollout gates record the strict-decode promotion state per seam.

## Context

- Ledger file: `docs/plans/20261230-ci-typed-proof-program/05-program-tracking/ledger.md`.
- C6 columns: `metric | baseline | target | current | command | verdict`,
  verdict ∈ {MET, UNMET, UNMEASURED}.
- Seam ids (master C2): rpc.epistemic, rpc.reasoning, rpc.kanban, rpc.skills,
  rpc.dev, rpc.attention, rpc.queue, http.api, http.server, config.load.
- Promotion gate (from 01/02 ledger requirement): a seam may move Warn -> Strict
  only after one full `main` run with zero unknown-field warnings from in-repo
  callers, OR an explicit allow-list for external peers; `config.load` never
  promotes to Strict (tolerant by design, issue #195).
- Budget rule (04/03): typed decode ≤5% regression on the hot path, else seams
  stay `Warn`.

## Verified Anchors

- `docs/plans/20261230-ci-typed-proof-program/master.md` - Exit Criteria table (targets copied verbatim).
- `docs/plans/20261230-ci-typed-proof-program/master.md` C2 - seam ids and default mode.
- `docs/ci/ci-timing.md` - timing numbers + run ids.
- `docs/ci/shape-test-census.json` - census counts.
- `docs/ci/typed-decode-cost.md` - benchmark numbers + budget verdict.
- `docs/ci/runner-decision.md` - GO/NO-GO table.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```markdown
# CI Typed-Proof Program - Rollout Gates and Exit-Criteria Ledger

## Strict-decode rollout state
| seam | current mode | promoted on | gate evidence |

## Exit-criteria ledger
| metric | baseline | target | current | command | verdict |

## Close-out verdicts
| branch | verdict (CLOSED/KEEP-OPEN/STANDING) | blocking item |
```

### What This Leaf Consumes

- [C6] ledger columns and verdicts.
- [C2] seam ids.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Seed ledger with rollout state + all master exit-criteria rows | Create/Modify: `05-program-tracking/ledger.md` | `grep -c '^|' docs/plans/20261230-ci-typed-proof-program/05-program-tracking/ledger.md` | n/a | every master Exit Criteria row present with target copied verbatim; all seams listed with `current mode` = Warn (or `not yet converted`) | Given master Exit Criteria; When seeded; Then row count matches and no target is paraphrased |
| T2 | Fill `current` from real evidence only | (same file) | per row, run the listed `command` and paste the number + date/run id | n/a | every filled row has a command output or reads UNMEASURED | Given `docs/ci/ci-timing.md` exists with run id; Then the timing row's current cites that run id; Given a missing measurement; Then current = `UNMEASURED` and verdict = `UNMEASURED` |
| T3 | Close-out verdicts | (same file) | review against `05-program-tracking/record.md` | n/a | one row per branch 01-05 with CLOSED / KEEP-OPEN / STANDING and the blocking item | Given branch 03 closed with zero retirable rows; Then verdict CLOSED with a note referencing the recorded negative |

## Self-Verification Checklist

- [ ] Ledger row count equals master Exit Criteria row count
- [ ] Targets copied verbatim; verdicts in {MET, UNMET, UNMEASURED}
- [ ] No `current` value without a command + date/run id
- [ ] Rollout state covers all 10 C2 seams; config.load marked never-Strict
- [ ] Only `ledger.md` edited
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** `ledger.md`
2. **Verify command + output:** row counts; verdict tallies (MET/UNMET/UNMEASURED)
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Targets match master verbatim (diff the strings)
- [ ] Every current value traceable to a command/run/date; no estimates
- [ ] Promotion rows have gate evidence; no seam promoted without it
- [ ] Close-out verdicts cover branches 01-05
- [ ] No commit / git add run by the leaf

Output: APPROVED or specific gaps with file:line.

## Notes

- If a target is provably wrong (e.g. measured baseline differs), the fix is a
  dated addendum to master.md approved by the orchestrator — never a silent edit
  in the ledger; the ledger copies master as-is.
