# Leaf 17: Contextcheck Trial - Implementation Leaf

> **For the implementing agent:** Tooling trial. Enable contextcheck
> per-package on a scoped list, fix or triage findings, report. Do NOT
> commit. No read_file — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Finding O2 — .golangci.yml:45 disables contextcheck repo-wide
  ("near-100% false-positive rate"); trial proves per-package enablement
  is viable where ctx hygiene matters.
- **Dependencies:** 16 (REVIEWED — transport is the prime candidate)
- **Estimated Context:** 40K
- **Budget:** wall 15m | tool calls 50 | thinking low
- **Concurrency Group:** H
- **Budget exceptions:** golangci-lint runs (~2-5m each) — declared sweep

## Goal

1. Trial scope: internal/transport, internal/rpc, internal/queue,
   internal/mcp (four ctx-critical packages).
2. Per-package enable: .golangci.yml supports
   `issues.exclude-rules` inversions OR run a scoped config file
   (`.golangci-contextcheck.yml` with ONLY contextcheck for those paths;
   Makefile target `lint-context`). Pick the mechanism the repo's lint
   setup supports with least disruption (read .golangci.yml structure).
3. Triage: for each finding — false positive (document why, exclusion
   comment) or real (fix in the SAME leaf if <=10 lines, else list as
   follow-up).
4. Report: finding count, FP rate per package (the disabled-reason claim
   tested with data), fixes applied, recommendation for broader enablement.

## Verified Anchors

- .golangci.yml:45 — the disable comment

## Interface Contracts (From Parent)

### What This Leaf Exposes

- lint config + Makefile target + trial data.

### What This Leaf Consumes

- leaf 16's ctx-aware transport

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | scoped run + triage | .golangci*.yml, Makefile | `make lint-context` (or the chosen invocation) | n/a | runs + report | |

## Self-Verification Checklist

- [ ] Repo-wide lint unchanged-green (trial is additive)
- [ ] Every FP claim has the linter output quoted

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **FP-rate table** + fixes list
3. **Recommendation:** [per-package enable set]

## Review Checklist (For Review Agent)

- [ ] Data, not vibes; default lint path unaffected
- [ ] APPROVED or gaps
