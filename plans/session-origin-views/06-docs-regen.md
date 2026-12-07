# Docs + Generated Surfaces - Implementation Leaf

> **For the implementing agent:** MECHANICAL LEAF: minimal deliberation; do
> not re-derive pinned contracts. Do NOT commit. Run generators; fix pointer
> breaks only.

## Meta

- **Parent:** ../master.md
- **Scope:** Regenerate docs gates touched by the feature and update the user-facing workflow docs.
- **Dependencies:** 01-05 REVIEWED
- **Estimated Context:** 25K
- **Budget:** wall 10m | tool calls 40 | thinking low | gate exception: `make docs-generate` (~2m)
- **Concurrency Group:** D

## Goal

CI-hard-gates green on the merged tree: docs-check, agents-check.

## Context

- Root AGENTS.md: exported-surface changes to internal/session /
  internal/services / internal/rpc require regenerated
  `docs/reference/generated/`; `make docs-generate && make docs-check` is a
  hard CI gate; `make agents-check` enforces AGENTS.md invariants.
- Feature docs: `docs/workflows/tui.md` (new `o`/`g` keys), a sessions/origin
  paragraph where session listing is documented (grep docs/workflows for
  'session list' / 'sessions'), plus `docs/workflows/flutter_gui.md` if it
  documents the sessions view.

## Verified Anchors

- `Makefile` docs-generate/docs-check/agents-check targets
- `docs/workflows/tui.md`, `docs/workflows/flutter_gui.md` (exist per root routing table)

## Interface Contracts (From Parent)

### What This Leaf Exposes

Updated docs only; nothing callable.

### What This Leaf Consumes

- Final keybindings/bucket names from 04/05 reports.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | Regenerate + commit-readiness | Modify: `docs/reference/generated/*`, `docs/generated/*` | `make docs-generate && make docs-check` | stale manifest | check green | Given merged code; When docs-check; Then fresh |
| T2 | Workflow doc updates | Modify: `docs/workflows/tui.md` (+ sessions doc found by grep, flutter_gui.md) | `make agents-check` | keys undocumented | documented | Given new keys; When docs read; Then origin/group modes explained |

## Self-Verification Checklist

- [ ] docs-check + agents-check green
- [ ] lowercase UI text convention respected in doc snippets

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched 2. Verify + output 3. Deviations

## Review Checklist (For Review Agent)

- [ ] Generated files are generator output only (no hand edits)
- [ ] agents-check green

Output: APPROVED or gaps with file:line.

## Notes

Worktree path per master.
