# Leaf 14: Mid-Mission Checkpoint Spike - Design Leaf

> **For the implementing agent:** RESEARCH + DESIGN ONLY. No production
> code except throwaway probes under the scratch dir (SCRATCH HARD RULE:
> /Volumes/tmp only, declare CARGO/GO env if needed). Produce a decision
> document. Do NOT commit. No read_file — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Finding L — no generic mid-mission checkpoint/resume beyond
  park + task-state persistence.
- **Dependencies:** none
- **Estimated Context:** 55K
- **Budget:** wall 30m | tool calls 90 | thinking full
- **Concurrency Group:** F

## Goal

Answer: does meept need a new checkpoint primitive, or is the existing
turn journal + park + plan-resume already the checkpoint system under
another name? The audit found: turnjournal rehydrate requeues open runs
with PlanResume skipping completed steps (replay.go), park store survives
restart, queue dead-letter recovery. That IS step-granular resumption.
The gap the brief names ("generic mid-mission step checkpoint") may be
cosmetic (vocabulary) or real (no snapshot of in-flight turn working
state: partial context, half-applied effects).

Deliverable: plans/20261218-review-hardening-spike-checkpoint.md OUTSIDE
the tree dir (companion-doc rule — but note it in this leaf's report for
the orchestrator to place) containing:
1. Inventory: what survives restart TODAY, at what granularity (turn,
   step, phase, mission), each with file:line + the test that proves it.
2. Failure matrix: kill daemon at N points in a live mission (documented
   via the existing scratch rig pattern); classify what is lost.
3. Verdict: ADOPT-EXISTING (journal+park = the checkpoint system; write
   the docs row + name the concept) or BUILD (design sketch: snapshot
   point, schema, wiring seams) or REJECT-WITH-REASONS.
4. If BUILD: complexity rating + 2-3 leaf seed contracts for a follow-on
   tree (do not implement).

## Verified Anchors

- internal/agent/turnjournal/rehydrate.go:40 + replay.go PlanResume
- internal/agent/park_store_sqlite.go:126 (re-arm), daemon.go:2767-2820
  boot recovery stages

## Interface Contracts (From Parent)

### What This Leaf Exposes

- The verdict document path (orchestrator commits it OUTSIDE the tree dir).

### What This Leaf Consumes

- live daemon scratch rig per hierarchical-plan-execution (declare scratch
  ports; clean up)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | inventory + file:line table | (report) | n/a | n/a | doc complete | |
| T2 | kill-point matrix (3 kills minimum) | (report) | scratch rig runs documented | n/a | evidence logged | |
| T3 | verdict + follow-on seeds if BUILD | doc | orchestrator review | n/a | decision crisp | |

## Self-Verification Checklist

- [ ] Every claim backed by file:line or a run log; zero speculation
- [ ] Scratch cleaned; repo untouched (git status empty except the doc —
      orchestrator places it)
- [ ] Verdict is ONE of ADOPT/BUILD/REJECT, not "it depends"

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Verdict:** [ADOPT/BUILD/REJECT + one line]
2. **Matrix summary:** lost-state classes
3. **Doc path:** where the orchestrator should file the design doc

## Review Checklist (For Review Agent)

- [ ] Kill-point evidence real (logs quoted)
- [ ] APPROVED or gaps
