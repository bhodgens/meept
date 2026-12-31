# Implementation Record - Implementation Leaf (Docs)

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit. Do NOT run git add. Use
> search_files / terminal cat to read evidence (do not use read_file on source
> files). Write the record file once per pass and stop. Cite real paths, SHAs
> and run ids; never invent a number.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Maintain `record.md` beside this leaf: dated per-leaf rows for every
  merged leaf in branches 01-04, plus a recorded-negatives section. Updated per
  merged branch.
- **Dependencies:** branch reports from 01-04 (append as they land)
- **Estimated Context:** 35K
- **Budget:** wall [15m] | tool calls [40] | thinking [low]
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

One living record of what landed and what failed, so the next session does not
re-derive it from chat or issue threads. This leaf defines the record file and
its row formats (B5-1); the file is updated per merged branch.

## Context

- Record file: `docs/plans/20261230-ci-typed-proof-program/05-program-tracking/record.md`.
- Row sources: branch completion reports (commit SHA via
  `git log --oneline -n 5`, verify commands and outcomes).
- GitHub anchors: epic #549, branches #550-#554.

## Verified Anchors

- `docs/plans/20261230-ci-typed-proof-program/master.md` - Exit Criteria + child list.
- `docs/plans/20261230-ci-typed-proof-program/05-program-tracking/orchestrator.md` - B5-1 row formats.
- `gh issue view 549` - epic anchor.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```markdown
# CI Typed-Proof Program - Implementation Record

## Landed leaves
| date | branch | leaf | commit SHA | verify command | gate outcome |
|------|--------|------|-----------|----------------|--------------|

## Recorded negatives
| date | branch | what was tried | measured result | decision | revisit condition |
|------|--------|----------------|-----------------|----------|-------------------|

## Close-out verdicts (branch 05/02 fills at program end)
```

### What This Leaf Consumes

- [B5-1] row formats.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Seed the record file with frozen headers | Create/Modify: `05-program-tracking/record.md` | `test -f docs/plans/20261230-ci-typed-proof-program/05-program-tracking/record.md` | n/a | file exists with the three headers | Given the template; When seeded; Then empty tables present (no placeholder numbers) |
| T2 | Append rows for every merged leaf as branches land | Modify: `05-program-tracking/record.md` | `grep -c '^| 2026-' docs/plans/20261230-ci-typed-proof-program/05-program-tracking/record.md` | n/a | rows present for merged leaves; SHAs resolve (`git cat-file -t <sha>`) | Given a branch report; When appended; Then each SHA resolves to a commit and the verify command is quoted verbatim |
| T3 | Record negatives | (same file) | review | n/a | a row exists for every recorded negative from branch reports (e.g. zero retirable census rows, UNMET benchmark, NO-GO runner decision, skipped setter test retirement) | Given "zero retirable rows" case; When recorded; Then revisit condition is concrete (e.g. re-measure after branch 01 pins land) |

## Self-Verification Checklist

- [ ] `record.md` exists with the frozen headers
- [ ] Every SHA resolves; every path cited exists; no placeholder values
- [ ] Negatives recorded with a revisit condition
- [ ] Only `record.md` edited (plus this leaf when orchestrator asks for an addendum)
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** `record.md`
2. **Verify command + output:** row count + SHA resolution
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Headers match B5-1 exactly
- [ ] SHAs/paths/commands verify; no invented numbers
- [ ] Negatives have revisit conditions
- [ ] No commit / git add run by the leaf

Output: APPROVED or specific gaps with file:line.

## Notes

- If branch reports are not yet available, seed the file only (T1) and report
  "record seeded; rows pending branch reports".
