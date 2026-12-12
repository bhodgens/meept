# Omni Core Package (Provider-Agnostic Session Interface + Posture Hook) — Branch Orchestrator

> **For the executing agent:** You are the branch orchestrator. Dispatch the
> leaves below, review in-session (main model), commit after review. Do NOT
> implement code yourself. Parent: ../master.md.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 3 leaf documents (00T, 01, 02)
- **Scope:** `internal/voice/omni` stdlib-only package (C-O1 types +
  adapter registry) and the daemon-side data_posture admission of omni
  selectors (R1/R4).

## Goal

Give the tree a vendor-free seam every other branch imports — the seam
must be genuinely PROTOCOL-AGNOSTIC (amendment A1: two vendors now,
Gemini Live + DashScope Qwen-Omni realtime; the event set must NOT
presume Gemini's JSON message names), and make the hosted omni model
obey the SAME posture chain the text lane uses — a sensitive turn must
never dial a non-cleared hosted model. No Gemini or Qwen code lives here.

## Architecture

New package `internal/voice/omni` (chose internal/voice/omni over a
top-level internal/omni: it is voice-side by nature and reuses the
internal/voice ownership conventions; the child imports it like it imports
internal/voice/clipstore today). Registry is process-global init-time.
The posture hook is daemon-side (internal/daemon/voice_keys.go emit path),
reusing internal/llm posture types — the core package itself must NOT
import internal/llm (dependency rule; the hook lives outside the core).

## Interface Contracts

From master: C-O1 (Session/Adapter/registry — owned by leaf 01/01, the
AMENDED protocol-agnostic event set per A1), C-O2 field names (owned here
for the daemon emit side), C-O6. This branch adds no new cross-branch
contracts beyond master's amended set.

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-gate-tests.md | leaf (test gate) | none (C-O1 is our-defined; dispatchable before CONTRACT_FROZEN) | 40K | A |
| 01 | 01-omni-session-interface.md | leaf | 00T TESTS_VALIDATED | 45K | A |
| 02 | 02-posture-routing-hook.md | leaf | 00T TESTS_VALIDATED | 55K | A (file-disjoint from 01) |

## Dispatch Protocol

### Phase 0: Test Gate

Dispatch 00T first (tests only, RED). Validate in-session against the
Test Gate matrix below; delta protocol; commit gate tests; branch →
TESTS_VALIDATED. (This branch's gate does NOT need CONTRACT_FROZEN —
C-O1 shapes are ours.)

### Phase 1: Dispatch Concurrency Group A

01 and 02 simultaneously — file-disjoint (omni package vs
internal/daemon/voice_keys.go + config). Brief each with master contracts,
conventions, no-commit rule, and the voice AGENTS.md old-daemon/old-child
compat rule for 02.

### Phase 2: Review and Commit Each Child

In-session review per master Review Checklist; targeted runs:
`go test ./internal/voice/omni/... ./internal/daemon/ -run 'Omni|Posture' -count=1`.
Commit per leaf; status REVIEWED.

### Phase 3: Integration Review

`go build ./...`; registry compiles with zero vendor imports (01's
whitelist test green); keys emit honors posture (02's goldens). Amend
nothing in master. Set children COMPLETE; report to root.

## Review Checklist

- [ ] All tasks implemented; contracts exact (names, signatures, json keys)
- [ ] omni package imports ONLY stdlib (test-enforced, not grepped)
- [ ] Posture hook fail-closed: posture unknown ⇒ NO omni selectors (cascade)
- [ ] Gate tests GREEN, unmodified by impl leaves
- [ ] Legacy keys line byte-identical when no omni config (golden)
- [ ] No artifacts, no line-number corruption

## Coding Conventions

As master §Coding Conventions; plus: registry panics ONLY at init (dup
name); no goroutines in the core package (adapters own their pumps); doc
comment every exported symbol citing master contract ID.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|-------------|-------------|
| R1 | provider-agnostic core + registry; new adapter slots without touching child pipeline | 01/01 (C-O1, Register/Lookup) | 00T registry + import-whitelist tests |
| R4 | omni leg wired INTO data_posture chain, no new config gate; clearance AT LEG SELECTION (A5/R10) | 01/02 | 00T posture-double table: sensitive+non-cleared ⇒ omni fields zero |
| R6 | (A1) core seam stays protocol-agnostic for the qwen co-target | 01/01 amended C-O1 | 00T conformance pin + 06 dual-double parity |
| R7 | (A2) shared types stdlib-only, adapters child-side placement pinned | 01/01 placement statement + import-cycle check | 00T import-whitelist test |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gate-tests | COMPLETE | 1 | @ b5c01ea24 (branch review @ 01/01+01/02, master.md) |
| 01-omni-session-interface | COMPLETE | 1 | @ 72c59e550 |
| 02-posture-routing-hook | COMPLETE | 1 | @ 824066746 (posture gate 5/5 GREEN); reopened by 2026-12-11 omni audit (H19, M20, M22 — the keys-emit site internal/daemon/voice_keys.go) |

## Integration Test Plan

`go test ./internal/voice/omni/... -count=1` (registry + a dummy in-test
adapter proves a second vendor could register);
`go test ./internal/daemon/ -run VoiceKeysOmniPosture -count=1` proves
sensitive turns omit omni selectors; both wired into 06's e2e.

## Test Gate

Test leaf: 00T-gate-tests.md (Phase 0, validated in-session).

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F1 | C-O1 types/registry | 01/01 | omni.Register/Lookup + interface-conformance + import-whitelist | via 06 | COMPLETE (@ b5c01ea24; live in internal/voice/omni/) |
| F2 | posture admission | 01/02 | voice_keys posture table test | via 06 negative case | COMPLETE (@ 824066746; reopened by 2026-12-11 omni audit H19/M22) |

Delta protocol: lesser artifact updated to reflect greater.

## Frozen Documents

Leaves freeze at dispatch; corrections ride dispatch context as dated addenda.

## Open Questions

- Does 01/02 add EmployeeLegConfig omni fields itself or wait for 04/02 (recorded in tracking notes)?
- Keys-decode tolerance for old child re-verified empirically at 03/00T (assumption in 01/02 Context).

## Notes

- 02 must survive `make agents-check` (no new package at repo root).
- If the research leaf later renames an event kind for 1:1 mapping, that
  is a master amendment + 01 errata addendum, not a silent leaf edit.
