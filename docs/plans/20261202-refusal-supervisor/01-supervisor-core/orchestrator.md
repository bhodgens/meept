# Supervisor Core (Judge Lane + Hook) — Branch Orchestrator

> **For the executing agent:** Branch orchestrator. Dispatch, review
> in-session, commit. Do NOT implement. Parent: ../master.md.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 4 leaves (00T, 01, 02, 03)
- **Scope:** Config shape (C-RS1), the judge call lane with fail-open +
  posture + budget (C-RS2/C-RS3 consumption), and the post-completion
  hook with regex prefilter (C-RS4). This branch delivers the
  usable soft-refusal detector (issue #214 Phase 1).

## Goal

A soft-decline reply ("I can't help with that") currently completes the
turn silently. After this branch: with the feature OFF nothing changes
(byte-identical golden); with it ON the reply passes a regex prefilter,
a bounded local judge call classifies it, and the verdict is stored for
branch 02's policy engine to act on.

## Architecture

Config lands in internal/config (schema + defaults + validation mirror,
ClassifierModel precedent at schema.go:3024). The judge lane is a
bounded chat call through the resolved supervisor model — classifier
alias lane by default (D2) — with the data_posture chain applied and a
single-call-per-turn budget. The hook lives in the
RunOnceWithParts reply-assembly seam (internal/agent/loop.go:3994),
called AFTER the provider-signal refusal branch and only on prefilter
hits. Verdict + category carry on the loop struct turn-scoped (the
pattern refusalFallbackServedModel uses, loop_refusal.go:177).

## Interface Contracts

Consumes: C-RS1 (owned here via 01/01), C-RS2 (research-frozen via
00). Exposes: C-RS4 (hook seam), the turn-scoped verdict accessors
branch 02 consumes, and the config schema branches 02/03/04 read.

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-gate-tests.md | leaf (test gate) | none (RED-by-design) | 55K | A |
| 01 | 01-config-schema.md | leaf | none | 50K | A |
| 02 | 02-judge-lane.md | leaf | 00 CONTRACT_FROZEN, 01 REVIEWED | 75K | B-seq |
| 03 | 03-completion-hook.md | leaf | 01, 02 REVIEWED | 80K | B-seq |

01 dispatches in parallel with the research gate (touches no judge
text). 02/03 sequential — both write internal/agent loop-adjacent
files (hot-file rule).

## Dispatch Protocol

### Phase 0: Test Gate

Dispatch 00T (tests only, RED for missing-implementation reasons:
undefined config fields, missing judge/hook symbols). Judge-row tests
wait for CONTRACT_FROZEN (they assert prompt invariants); config +
inertness rows may author before it. Validate in-session against the
Test Gate matrix; delta protocol; commit gate tests;
TESTS_VALIDATED.

### Phase 1: Implementation

Wave: 01 parallel with master Phase 0 (research). After
CONTRACT_FROZEN + 01 REVIEWED: 02 -> 03 sequential.

### Phase 2: Review and Commit Each Child

`go test ./internal/config/ -run 'Supervisor' -count=1` and
`go test ./internal/agent/ -run 'Supervisor' -count=1` after each;
gate diff empty; flag-off golden untouched-green is blocking.

### Phase 3: Integration Review

Soft-decline reply with feature ON => prefilter hit => judge call =>
verdict stored; feature OFF => byte-identical, zero judge calls; judge
timeout => fail-open turn completion. Report COMPLETE to parent.

## Review Checklist

- [ ] C-RS1 exact: field names, zero-values, unknown-actions config error
- [ ] Fail-open on timeout AND error AND unparseable verdict (three paths)
- [ ] Posture chain applied to the judge call (C4)
- [ ] Budget: max ONE judge call per turn, enforced turn-scoped
- [ ] NO judge call when a provider-signal RefusalError already fired
- [ ] Early-exit ordering untouched; no alias-health writes anywhere new
- [ ] Gate diff empty; <=3 files/leaf; no artifacts; no line-number corruption

## Coding Conventions

Master conventions; plus: config JSON5 keys snake_case with dense
why-comments at declaration (ClassifierModel style,
internal/config/schema.go:3024); supervisor log lines carry NO user
text or reply text (privacy — category + model + latency only).

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|-------------|-------------|
| R1 | soft refusals invisible today | 03 prefilter + hook (C-RS4) | 00T prefilter rows |
| R6 | local-first judge on the control plane | 02 judge lane | 00T posture rows |
| R7 | absent config = inert | 01 zero-value contract | 00T inertness golden |
| R8 | fail-open supervisor | 02 timeout/error paths | 00T fail-open table |
| D1-assumption | separate supervisor budget (not maxRefusalFallbackHops) | 02 budget note | 00T budget row |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gate-tests | PENDING | 0 | |
| 01-config-schema | PENDING | 0 | parallel-safe with research gate |
| 02-judge-lane | PENDING | 0 | gated on CONTRACT_FROZEN |
| 03-completion-hook | PENDING | 0 | hot file: loop.go — solo wave |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T | 20m | 60 | full | none |
| 01 | 25m | 80 | low - mechanical wiring to C-RS1 | none |
| 02 | 25m | 100 | full | none |
| 03 | 25m | 100 | full | none |

Dispatch policy: per master; thinking `low` brief opens with
"MECHANICAL LEAF: minimal deliberation; do not re-derive pinned
contracts."

## Integration Test Plan

`go test ./internal/config/ ./internal/agent/ -run 'Supervisor'
-count=1` GREEN; existing refusal/quota agent tests untouched green;
flag-off reply golden byte-identical.

## Test Gate

Test leaf: 00T-gate-tests.md — dispatched in Phase 0, validated by the
control agent (orchestrator, in-session).

| # | Feature (from plan) | Source (leaf/spec section) | Unit tests | E2E tests | Status |
|---|---------------------|----------------------------|-----------|-----------|--------|
| F1 | config block zero-value inert | 01 T1-T3 | 00T T1 | 04 flag-off suite | PENDING |
| F2 | unknown actions value = config error | 01 T4 | 00T T2 | n/a (config-load unit) | PENDING |
| F3 | judge fail-open (timeout/error/unparseable) | 02 T1-T3 | 00T T3 | 04 timeout scenario | PENDING |
| F4 | posture-cleared judge call | 02 T4 | 00T T4 | 04 posture negative | PENDING |
| F5 | prefilter + hook, budget 1/turn, no-call-after-signal | 03 T1-T4 | 00T T5 | 04 soft-decline | PENDING |
| F6 | verdict accessors expose category to branch 02 | 03 T5 | 00T T6 | n/a (internal seam) | PENDING |

Delta log: (empty — entries added at branch review).

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda.

## Open Questions

- D2 rides leaf 00's recommendation; this branch codes Model="" =>
  classifier lane either way (additive under both D2 answers).

## Notes

- The judge prompt text comes ONLY from
  docs/research/refusal-judge-contract.md after CONTRACT_FROZEN — never
  authored in-leaf.
