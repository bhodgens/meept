# Fleet + User Surfaces — Branch Orchestrator

> **For the executing agent:** Branch orchestrator. Dispatch, review
> in-session, commit. Do NOT implement. Parent: ../master.md.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 4 leaves (00T, 01, 02, 03)
- **Scope:** Per-employee `supervisor_model` resolution + `meept doctor`
  reachability check (R4/R10), TUI + Flutter supervisor status parity
  (R9), and the advisory post-verification result-check hook (R5/D4).
  Issue #214 Phase 3.

## Goal

The supervisor stops being a global-only knob: employees override the
judge model, operators can verify supervisor reachability at doctor
time, both UIs surface supervisor activity with parity, and an
advisory result-check complements the frozen verification chain
without joining it.

## Architecture

Per-employee resolution mirrors the refusal fallback's two-level shape
(spec.RefusalModel > global slot; internal/agent/spec.go:138,
config.go:603) with model_alias shadowing semantics
(registry.go:712). Doctor check mirrors alias-reachability
(cmd/meept/doctor.go:893): warn-only, static predicate offline. UI:
supervisor events already ride `agent.model_escalated` =>
WS `agent_progress`; TUI + Flutter each add ONE status element fed by
that payload (parity rule: same element, same keys, lowercase text,
clickable). Result-check: an advisory hook AFTER the frozen output-
filter chain (docs/workflows/output-filters.md) that LOGS divergences;
it gates nothing, retries nothing.

## Interface Contracts

Consumes: C-RS1 (SupervisorModel field from 01/01), C-RS5 (event
payload from 02/02). Exposes: the doctor check name, the resolved
supervisor ref per agent, the TUI/GUI payload-key contract.

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-gate-tests.md | leaf (test gate) | 01/01 config | 50K | C |
| 01 | 01-per-employee-doctor.md | leaf | 02/02 REVIEWED | 70K | C (disjoint from 02) |
| 02 | 02-ui-parity.md | leaf | 02/02 REVIEWED | 75K | C (disjoint from 01) |
| 03 | 03-result-check.md | leaf | 01 + 02 REVIEWED | 65K | C-seq |

## Dispatch Protocol

### Phase 0: Test Gate

Dispatch 00T after config fields land. Tests only, RED. Validate;
delta protocol; commit; TESTS_VALIDATED.

### Phase 1: Implementation

01 and 02 parallel (disjoint files: registry/doctor vs tui/flutter).
03 last (advisory hook consumes 01's resolver).

### Phase 2: Review and Commit Each Child

Targeted packages after each (`go test ./internal/agent/
-run 'Supervisor' -count=1`, TUI/Flutter suites per leaf brief); gate
diff empty; doctor check warn-only assertion blocking (never fail).

### Phase 3: Integration Review

Per-employee override wins over global; doctor lists supervisor
status without failing on absence; TUI and Flutter both render a
supervisor status element from the same payload keys; result-check
logs without gating. Report COMPLETE.

## Review Checklist

- [ ] Precedence exact: spec > global > off (mirror refusal fallback)
- [ ] Doctor: warn-only, offline-safe (registered=nil shape), names
      the D2 slot
- [ ] TUI + Flutter same payload keys, lowercase text, clickable
      (bubblezone / tap target)
- [ ] Result-check: AFTER the frozen chain, log-only, zero gating,
      zero retries, budget-bounded (1 call/step max)
- [ ] Gate diff empty; no artifacts

## Coding Conventions

Master conventions; plus: UI text lowercase (both surfaces); Flutter
shared code guards dart:io with kIsWeb; TUI element sized via
internal/tui/tableutil.Size.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|-------------|-------------|
| R4 | per-employee fleet | 01 resolution | 00T precedence rows |
| R10 | doctor reachability warn-only | 01 doctor task | 00T doctor row |
| R9 | TUI/Flutter parity | 02 elements | 00T parity rows |
| R5 | advisory result-check, never a sixth gate | 03 hook | 00T ordering rows |
| D4 | merge-vs-beside owner question | 03 authored beside; addendum if merged | master Open Questions |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gate-tests | PENDING | 0 | |
| 01-per-employee-doctor | PENDING | 0 | parallel with 02 |
| 02-ui-parity | PENDING | 0 | parallel with 01 |
| 03-result-check | PENDING | 0 | consumes 01 resolver |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T | 15m | 50 | full | none |
| 01 | 25m | 90 | full | none |
| 02 | 25m | 90 | full | none |
| 03 | 20m | 70 | full | none |

Dispatch policy: per master.

## Integration Test Plan

`go test ./internal/agent/ ./cmd/meept/ -run 'Supervisor|Doctor'
-count=1`; TUI/Flutter suites per leaf briefs; parity proof: same
escalation payload rendered by both UIs (TUI golden + Flutter widget
test on the same fixture map).

## Test Gate

Test leaf: 00T-gate-tests.md — dispatched in Phase 0.

| # | Feature (from plan) | Source (leaf/spec section) | Unit tests | E2E tests | Status |
|---|---------------------|----------------------------|-----------|-----------|--------|
| F1 | supervisor_model precedence spec > global > off | 01 T1-T2 | 00T T1 | 04 per-employee case | PENDING |
| F2 | doctor supervisor-reachability warn-only | 01 T3-T4 | 00T T2 | n/a (doctor CLI unit) | PENDING |
| F3 | TUI status element from C-RS5 payload | 02 T1-T2 | 00T T3 | 04 surface case | PENDING |
| F4 | Flutter status element, kIsWeb-guarded | 02 T3-T4 | 00T T4 | 04 surface case | PENDING |
| F5 | advisory result-check post-chain, log-only | 03 T1-T3 | 00T T5 | n/a (log assertion) | PENDING |

Delta log: (empty — entries added at branch review).

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda.

## Open Questions

None — D4 RESOLVED by amendment A1 (2026-12-02): result-check stays
ADVISORY-BESIDE the frozen verification chain (the recommended option).
Promotion to a gating role requires a future amendment with
judge-divergence data. 03/03 dispatches as authored.

## Notes

- Flutter work follows docs/workflows/flutter_gui.md parity process;
  TUI follows docs/workflows/tui.md.

## Amendment A1 (2026-12-02, owner rulings D1-D4 — pre-dispatch, no leaf frozen)

- D2: the models.json5 `supervisor_model` slot is the canonical judge
  slot; 01's doctor check resolves and NAMES `supervisor_model` (empty
  = classifier lane, and the doctor line says so).
- D1: per-agent `supervisor_retry_budget` frontmatter joins the
  precedence table in 01 (spec > global default 1); 03/03's result-check
  budget stays independent of it.
- D4: advisory-beside confirmed; 03/03 unchanged in scope.
