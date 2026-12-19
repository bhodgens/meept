# Leaf 18: Docs Drift Sweep - Implementation Leaf

> **For the implementing agent:** Docs-only corrections (pitfall-18
> adaptation: verify cross-references instead of tests). Do NOT commit.
> search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Finding P — stale doc claims beyond metrics.md/logging.md
  (foundation leaf 11 owns those two — do NOT touch them; coordinate via
  report if overlap discovered).
- **Dependencies:** none
- **Estimated Context:** 45K
- **Budget:** wall 20m | tool calls 70 | thinking low — mechanical sweep
- **Concurrency Group:** H

## Goal

Known drift anchors from the audit + sweep method:
1. docs/plan-*.md and old design docs referencing the Python
   src/meept layout (audit named 202602-plan-opus46-review.md; grep
   `src/meept` and `\.py` across docs/ to find the set).
2. docs/bugs-and-gaps.md + docs/audit-bugs-gaps-2026-04-25-final-report.md
   — check whether listed gaps are now CLOSED in code (spot-grep each
   major claim; mark resolved inline w/ file:line, keep doc honest).
3. CLAUDE.md/AGENTS.md pointers: verify path tokens still exist (agents-
   check already runs in pre-commit — rely on it, just fix breaks it names).
Method: for every stale claim either (a) correct it with a verified
replacement (grep-proof first — pitfall-21), or (b) add a dated
"as-of-2026-04, superseded by <path>" banner rather than rewriting
history docs wholesale. NO doc deleted.

## Verified Anchors

- docs/audit-bugs-gaps-2026-04-25-final-report.md; docs/bugs-and-gaps.md;
  grep 'src/meept' docs/ (authoring-time confirm hit count, quote in report)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- corrected docs; drift inventory table.

### What This Leaf Consumes

- nothing code-side

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | layout-doc drift banners/fixes | docs/plan-*.md et al | grep 'src/meept' docs/ returns zero unbanner'd hits | — | clean | |
| T2 | gaps-doc currency pass | two audit docs | cross-refs resolve | — | honest | each claim -> code-checked or dated |
| T3 | inventory table | report | — | — | — | |

## Self-Verification Checklist

- [ ] Zero fabricated claims (every new statement grep/file:line backed)
- [ ] metrics.md/logging.md NOT touched (foundation owns)
- [ ] make docs-check passes if it exists (Makefile target)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Inventory:** doc -> verdict (corrected/bannered/verified-current)
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Spot-check 3 corrections against code
- [ ] APPROVED or gaps
