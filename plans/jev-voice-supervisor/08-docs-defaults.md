# Docs + Workflow Update - Implementation Leaf

> **For the implementing agent:** MECHANICAL LEAF: minimal deliberation.
> Docs only. Do NOT commit.

## Meta
- **Parent:** ../master.md
- **Scope:** workflow + reference docs for the decision supervisor; gate refresh.
- **Dependencies:** 07 (final numbers/keys in docs come from calibration)
- **Estimated Context:** 30K
- **Budget:** wall 10m | tool calls 40 | thinking low
- **Budget exceptions:** `go run ./cmd/llmdoc` regen (~2m)
- **Concurrency Group:** G

## Goal
Document what shipped: supervisor modes (text legacy vs decision seam),
policy preamble provenance (owner ruling), threshold + source, the
permissive-by-default statement, voice-stack port table now incl. 8004,
and operator enablement stanza.

## Context
- docs/workflows/haru-leg.md style sibling: docs/workflows/voice.md (supervisor section likely exists — grep supervisor)
- docs/workflows/llm-routing-quality.md decision refs? (grep decision_model — document cross-link if the global slot is covered)
- `go run ./cmd/llmdoc` for llms-readme; `make docs-check && make agents-check`
- 07 findings doc is the number source; 05's stanzas the config source

## Verified Anchors
- grep 'supervisor' in docs/workflows/*.md at exec (anchor lines then)

## Interface Contracts (From Parent)
Exposes: doc updates only. Consumes: 05 stanzas, 07 findings.

## Tasks
| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | supervisor docs section rewrite | Modify: docs/workflows/voice.md (or owning doc found by grep) | make agents-check | — | green | — |
| T2 | voice stack table + 8004 | Modify: docs/workflows/voice.md (endpoints list) | — | — | — | — |
| T3 | regen + gates | go run ./cmd/llmdoc; make docs-check; make agents-check | both rc 0 | stale readme | all green | — |

## Self-Verification Checklist
- [ ] numbers quoted from 07 findings verbatim; no invented stats
- [ ] "permissive by default" owner ruling recorded as dated ruling line
**DO NOT COMMIT.**

## Completion Report Format
1. files 2. gate tails

## Review Checklist (For Review Agent)
- [ ] docs match code shipped in 03-05 (spot-check 3 claims)

Output: APPROVED or gaps.

## Notes
Worktree per master.
