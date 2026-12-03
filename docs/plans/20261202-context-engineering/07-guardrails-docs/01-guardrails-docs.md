# Guardrails + Docs Rollup — Implementation Leaf

> **For the implementing agent:** implement ALL tasks below using TDD.
> Gate tests exist (flagoff_test.go: TestMemoryBudgetRespected — a GREEN
> tripwire; keep it green). Do NOT edit gate tests. Do NOT commit. Do NOT
> use read_file on existing source files — search_files or terminal cat.
> Write once, never read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Stale-doc fixes, guardrail guidance docs, memory-budget
  tripwire verification, tree docs rollup.
- **Dependencies:** branches 02-06 COMPLETE
- **Estimated Context:** 50K
- **Budget:** wall 20m | calls 70 | thinking low
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

MECHANICAL LEAF: minimal deliberation; implement to the pinned list;
verify with the named commands; report. Fix the two stale surfaces the
inventory flagged, add the M7 guardrail guidance to the prompt-assembly
docs, verify the memory-budget tripwire, and roll up the tree's doc
coverage with a report-to-tree map.

## Context

- Stale surface 1: docs/reference/agent-loop-tools.md — token-budget
  section claims compaction mode "skips TruncateByTokens entirely";
  loop.go:6073 calls it unconditionally. Rewrite the section: per-iteration
  window always applies; compaction (firewall-utilization-triggered) adds
  summarization; progressive (when enabled) replaces the utilization
  trigger; append-only mode changes the render path (freeze + append).
- Stale surface 2: internal/services/session_service.go:546 — comment says
  "normally compaction happens automatically via maybeCompact";
  maybeCompact has zero matches in the tree. Rewrite the comment:
  session-tree compaction rows are written by the progressive-compaction
  persistence sink (branch 04) when enabled; the HTTP endpoint remains a
  manual trigger.
- M7 guidance target: the prompt-assembly docs (status-bar/prompt
  assembly workflow doc — grep docs/workflows/ for the prompt doc) gain
  a "context economics" subsection: never inject large retrieved code
  payloads into prompts (+33-42% cost, no resolution gain); prefer
  ~1.2K-token location lists; when the task shape allows, append
  retrieval rankings to the agent's ANSWER, not the prompt.
- Memory tripwire: MaxMemoryContextTokens = 2000
  (internal/agent/conversation.go:33-34) — the gate test asserts the
  constant and the enforcement path exists (EnforceMemoryItemBudget from
  the context-reduction plan — grep it). GREEN already; run it.
- Rollup: every branch wrote doc sections (02/03/04/05/06 leaves T5s).
  Verify each exists; fix broken cross-refs; add a map table to
  CONTEXT_ENGINEERING_REPORT.md (append-only section: report M0-M7 ->
  tree branch -> landed surface), keeping the report's existing content
  untouched otherwise.

## Verified Anchors

- docs/reference/agent-loop-tools.md:379-401 region — the stale
  token-budget section (grep "TruncateByTokens" in the file)
- internal/services/session_service.go:546 — maybeCompact comment
- internal/agent/conversation.go:33-34 — MaxMemoryContextTokens = 2000
- CONTEXT_ENGINEERING_REPORT.md — repo root (append map section)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Docs + one comment fix. No API changes.

### What This Leaf Consumes

- All prior branches' doc sections (read-only rollup).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Fix agent-loop-tools.md token-budget section per Goal (accurate modes; mention append-only + progressive + masking as the enabled-by-config surfaces) | Modify: docs/reference/agent-loop-tools.md | grep pass: no "skips TruncateByTokens" claim remains; section reads correctly | n/a | docs fixed |
| T2 | Fix session_service.go:546 comment (code comment only; behavior untouched) | Modify: internal/services/session_service.go (comment lines only) | `go build ./internal/services/` (comment-only diff — `git diff --stat` proves one file, zero logic lines) | n/a | builds; diff is comment-only |
| T3 | Prompt-assembly docs: context-economics subsection per Goal | Modify: docs/workflows/<prompt doc>.md (grep at dispatch) | visual | n/a | docs updated |
| T4 | Run + record the memory tripwire: `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run TestMemoryBudgetRespected -count=1` — must be GREEN; if RED, STOP and report (that is a regression another branch landed) | none | the command | tripwire RED = STOP | GREEN recorded |
| T5 | Rollup: verify every branch doc section exists (02: append-only+lanes, 03: masking+digest, 04: progressive+persistence, 05: selection+ring, 06: kv tier); fix dead cross-refs; append the M0-M7 -> branch -> surface map table to CONTEXT_ENGINEERING_REPORT.md | Modify: CONTEXT_ENGINEERING_REPORT.md, docs as needed | link/grep pass | n/a | map table present |

## Self-Verification Checklist

- [ ] T2 diff is comment-only (prove with git diff --stat + read)
- [ ] Tripwire GREEN recorded in the report
- [ ] No gate edits; no behavior changes anywhere in this leaf
- [ ] All doc links resolve; map table complete (M0-M7 all rows)

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Tripwire output; 3. Deviations; 4. The map table.

## Review Checklist (For Review Agent)

- [ ] agent-loop-tools.md now matches actual code paths (spot-check
      against loop.go current state)
- [ ] session_service.go comment names the real writer (progressive sink)
- [ ] Report untouched except the appended map section
- [ ] Hyphens not em-dashes in all new doc text

Output: APPROVED or specific gaps.

## Notes

- Do NOT renumber or restructure the report — append-only. The report is
  the assessment record; the tree is the implementation record.
