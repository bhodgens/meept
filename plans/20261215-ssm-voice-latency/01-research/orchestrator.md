# Phase 0 research branch — orchestrator

> **For the implementing agent:** read your leaf brief only; write only
> your one report file; do NOT commit; do NOT modify source files.

## Meta

- **Parent:** ../master.md
- **Scope:** Three parallel read-only research leaves producing reports
  consumed by the synthesis leaf.
- **Estimated Context:** 60-70K per leaf

## Execution Budgets

| Leaf | wall | tool calls | thinking | gate exceptions |
|------|------|-----------|----------|-----------------|
| 01-code-latency-audit | 25m | 80 | full | none |
| 02-ssm-landscape | 30m | 60 | full | none |
| 03-model-scan | 30m | 60 | full | none |

## Interface Contracts

- Each leaf writes exactly ONE file in this directory: its report
  (`01-code-latency-audit-report.md`, `02-ssm-landscape-report.md`,
  `03-model-scan-report.md`).
- Report contract: every claim carries `file:line` (code leaf) or URL
  (web leaves); estimates labeled `estimate`; vendor numbers labeled
  `vendor-claimed`; unverifiable facts carry `OPEN QUESTION:`; no
  source file modified.

## Dispatch Protocol

1. Dispatch all three leaves in ONE parallel wave (Group A).
2. Digest in-session as they return; spot-verify one claim per report.
3. No leaf depends on another; no serialization.

## Completion Tracking Table

| Doc | Status |
|-----|--------|
| 01-code-latency-audit | COMPLETE (report committed) |
| 02-ssm-landscape | COMPLETE (report committed) |
| 03-model-scan | COMPLETE (report committed) |

## Integration Test Plan

Citation resolution only: every file:line greps; every URL opens; the
orchestrator recomputes one number per report by hand.

## Review Checklist (orchestrator, in-session)

- [ ] Report exists at the exact contract path
- [ ] Spot-verified claims resolve (1 grep / 1 URL per report)
- [ ] No source files modified (`git status --short` clean of leaf edits)

## Coding Conventions

Docs only: plain markdown, no tables wider than 6 columns, `OPEN
QUESTION:` literal for unverifiable facts.

## Child Index

| Doc | Type | Est. context | Dependencies | Group |
|-----|------|--------------|--------------|-------|
| 01-code-latency-audit.md | research leaf (code) | 60K | none | A |
| 02-ssm-landscape.md | research leaf (web) | 70K | none | A |
| 03-model-scan.md | research leaf (web) | 70K | none | A |

## Test Gate

Research branch - no code, no gate tests. Citation-resolution
verification only (Integration Test Plan above).
