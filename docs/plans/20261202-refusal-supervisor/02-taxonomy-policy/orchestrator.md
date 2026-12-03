# Taxonomy + Policy Engine — Branch Orchestrator

> **For the executing agent:** Branch orchestrator. Dispatch, review
> in-session, commit. Do NOT implement. Parent: ../master.md.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 3 leaves (00T, 01, 02)
- **Scope:** Verdict category semantics into a policy table (C-RS3) and
  the action executors + observability (C-RS5): disclose suffix,
  one_hop delegation to handleRefusal, surface, additive
  `supervisor_category` bus payload. Issue #214 Phase 2.

## Goal

Turn the branch-01 verdict into a governed action: the policy table
maps category -> allowed actions, only owner-opted actions fire, the
default shipment (`["disclose"]`) can only annotate, and every action
is observable on the existing escalation topic.

## Architecture

Policy resolution is a pure function over (category, confidence,
configured actions) -> action — table-driven, no model calls. Action
executors: disclose appends the code-owned suffix (C-RS5); one_hop
DELEGATES to the existing handleRefusal path (loop_refusal.go:77) by
arming its override — never re-implementing the hop policy; surface is
today's give-up (return the reply unchanged, category logged). All
executors run inside the branch-01 hook return path.

## Interface Contracts

Consumes: C-RS2 (verdict accessors from 01/03), C-RS1 (Actions). Exposes:
C-RS3 (policy table), C-RS5 (event payload key + disclosure shapes).

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-gate-tests.md | leaf (test gate) | 01 REVIEWED (config) | 50K | B |
| 01 | 01-policy-table.md | leaf | 01/03 (verdict accessors) | 65K | B (file-disjoint from 02) |
| 02 | 02-actions-observability.md | leaf | 01 REVIEWED; hot-file solo | 85K (A1: + sanitize executor T6) | B-seq (after 01) |

## Dispatch Protocol

### Phase 0: Test Gate

Dispatch 00T after 01/01 lands (config fields exist). Tests only, RED
for missing policy/action symbols. Validate in-session; delta
protocol; commit; TESTS_VALIDATED.

### Phase 1: Implementation

01 and 02 both may write internal/agent supervisor files — treat as
hot-file serialized: 01 dispatches, REVIEWED, then 02. No parallel.

### Phase 2: Review and Commit Each Child

`go test ./internal/agent/ -run 'SupervisorPolicy|SupervisorAction'
-count=1` after each; gate diff empty; default-actions-only disclose
assertion is blocking (R3: no surprise mutations).

### Phase 3: Integration Review

Verdict soft_decline + default config => disclose suffix only, reply
otherwise unchanged, zero extra model calls; one_hop opted-in =>
handleRefusal armed exactly once + epoch bump + escalated event with
supervisor_category; surface => unchanged reply. Report COMPLETE.

## Review Checklist

- [ ] C-RS3 table exact: category -> allowed-action sets; unknown
      category => not_refusal-equivalent (fail-safe)
- [ ] Default config can ONLY disclose/annotate — no reply mutation
      beyond the suffix
- [ ] one_hop delegates to handleRefusal (no duplicate hop policy, no
      second budget)
- [ ] Event payload additive-only; no new topic; disclosure
      code-appended, never model-generated
- [ ] Gate diff empty; no artifacts; hot-file serialization respected

## Coding Conventions

Master conventions; plus: the policy table is a map literal at package
scope with a comment per row (why this category earns this action);
executors return (reply string, action SupervisorAction, err error)
with err reserved for internal faults (fail-safe: log + disclose).

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|-------------|-------------|
| R2 | taxonomy distinguishes boundaries vs safety limits | 01 table + C-RS2 definitions | 00T category rows |
| R3 | action variety, individually opt-in; sanitize_retry SHIPS per A1/D3 (dedicated SanitizeModel, sanitize_target fallback|same, budget-consuming) | 01 table + C-RS1 fields + 02/02 executor | 02/00T policy matrix + sanitize rows; 04 S8 |
| R5/C-RS5 | observability on existing topic | 02 event + disclosure | 00T payload rows |
| R1 | soft-decline produces a governed, visible outcome | 02 disclose executor | 00T disclose row |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gate-tests | PENDING | 0 | |
| 01-policy-table | PENDING | 0 | |
| 02-actions-observability | PENDING | 0 | solo hot-file wave |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T | 15m | 50 | full | none |
| 01 | 20m | 70 | full | none |
| 02 | 25m | 100 | full | none |

Dispatch policy: per master; serialized within branch (shared
supervisor files).

## Integration Test Plan

`go test ./internal/agent/ -run 'Supervisor' -count=1` GREEN full;
existing loop_refusal tests untouched green (one_hop delegation must
not double-count hops); escalated-event payload golden with and
without supervisor involvement.

## Test Gate

Test leaf: 00T-gate-tests.md — dispatched in Phase 0.

| # | Feature (from plan) | Source (leaf/spec section) | Unit tests | E2E tests | Status |
|---|---------------------|----------------------------|-----------|-----------|--------|
| F1 | category -> allowed-action table, fail-safe unknown | 01 T1 | 00T T1 | 04 taxonomy | PENDING |
| F2 | confidence threshold: below => not_refusal-equivalent | 01 T2 | 00T T2 | n/a (pure fn) | PENDING |
| F3 | disclose executor: suffix exact, reply otherwise unchanged | 02 T1 | 00T T3 | 04 disclose | PENDING |
| F4 | one_hop delegates: single hop consumed, epoch bumped, event payload key | 02 T2-T4 | 00T T4 | 04 one-hop | PENDING |
| F5 | surface executor: reply unchanged, category logged | 02 T5 | 00T T5 | n/a (no-op) | PENDING |
| F6 | actions: disclose default, one_hop reuse, surface, sanitize_retry (A1/D3); additive event key | 02 T1-T6 | 00T T3-T7 | 04 action matrix + S8 | PENDING |
| F7 | default config ["disclose"] cannot reach one_hop/surface/sanitize executors | 01 T3 | 00T T6 | 04 default-only | PENDING |

Delta log: (empty — entries added at branch review).

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda.

## Open Questions

- D3 (sanitize_retry): excluded from the shipped table; the table's
  structure must allow a future row without a migration (map literal).

## Notes

- one_hop delegation needs the refusalOverrideApplier seam already
  wired by handleRefusal — verify the applier is non-nil in the
  supervisor path or degrade to disclose with a Warn (fail-open).

## Amendment A1 (2026-12-02, owner rulings D1-D4 — pre-dispatch, no leaf frozen)

- D3: sanitize_retry SHIPS (partial_boundary-only). Dedicated
  `sanitize_model` REQUIRED when configured (config error otherwise);
  `sanitize_target`: "fallback" (default — sanitized work re-dispatches
  to the refusal-fallback model chain) | "same" (same serving model).
  Consumes the supervisor retry budget (D1). 01 gains the sanitize
  gate rows (T7) + a sanitize executor leaf task (02 T6); the default
  clamp extends to sanitize (01 T3). Not-sanitizable => disclose + Warn.
- D1: retry budget per-agent configurable, default 1 (fields in 01/01,
  counter in 01/03).
- D2: models.json5 `supervisor_model` slot lands beside refusal_model
  (01/01); empty = classifier lane; 03/01 doctor names this slot.
