# Frozen Prompt Lanes — Implementation Leaf

> **For the implementing agent:** implement ALL tasks below using TDD.
> Gate test exists (append_only_test.go: TestLanesFrozenAfterIteration1).
> Do NOT edit gate tests. Do NOT commit. Do NOT use read_file on existing
> source files — search_files or terminal cat. Write once, never read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Lane discipline — under append-only mode, transform, PII,
  and vision-description lanes run ONCE per turn (at freeze) instead of
  every iteration; few-shot already first-iteration-only (verify, don't
  change).
- **Dependencies:** 02-turn-snapshot.md (C3 landed)
- **Estimated Context:** 60K
- **Budget:** wall 25m | calls 100 | thinking full
- **Budget exceptions:** `go test -p 2 ./internal/agent/` ~130s
- **Concurrency Group:** C (after 02 — same file, serialized)

## Goal

Byte-stability requires that the only delta between iteration N and N+1
requests is the appended messages. Three lanes re-run per iteration today
and can mutate rendered bytes mid-turn: the transform-context pipeline
(cloneMessagesForTransform + RunTransformContext fixpoint loop),
PII masking (MaskOutboundScoped), and vision preflight (ImageRef
description in-place mutation). Under append-only mode each lane runs at
freeze (iteration 1) and is skipped afterward. Few-shot injection is
already iteration==1-only — verify and pin, no change.

## Context

- internal/agent/loop.go:6182-6199 region — transform fixpoint loop over
  cloned messages (cloneMessagesForTransform ~:2970). Transforms mutate
  .Content on the clone; under frozen mode the CLONE IS the snapshot
  region — transforms must have run before freezeTurnPrompt, and the
  per-iteration loop is skipped when the snapshot is active.
- internal/agent/loop.go:6211 — PII MaskOutboundScoped.
- internal/agent/loop.go:6218-6227 — vision preflight mutating
  ImageRef.Description in place.
- internal/agent/loop.go:6155 — few-shot injection gated on iteration == 1
  (already correct; pin with the gate test, no code change).
- Security note: the PII lane is a SECURITY transform — skipping it is
  only safe because the snapshot was already masked at freeze. If a
  late-arriving message (iteration 2+) could contain sensitive content,
  the PII lane must STILL run for appended messages only. Implement the
  lane as "full pass at freeze; appended-messages-only pass afterward."

## Verified Anchors

- internal/agent/loop.go:6155 — few-shot iteration==1 gate
- internal/agent/loop.go:6182-6199 — transform fixpoint region
- internal/agent/loop.go:6211 — MaskOutboundScoped call
- internal/agent/loop.go:6218-6227 — vision preflight mutation
- internal/agent/loop.go:2970 — cloneMessagesForTransform

## Interface Contracts (From Parent)

### What This Leaf Exposes

- No new public API. Loop-internal lane gating keyed off the snapshot
  state from C3 (loop fields, package-internal — no new exported symbols).

### What This Leaf Consumes

- C3 snapshot state + freeze hook point (02-turn-snapshot.md).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Transform lane: under append-only, transforms run during freeze (iteration 1) only; iterations 2..N skip the fixpoint loop entirely (appended messages were produced by the model, not by tools that need obfuscation — if a transform type declares it must apply to model output, that transform runs appended-only; grep the registered transforms and list them in the report) | Modify: internal/agent/loop.go (transform region) | `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run TestLanesFrozenAfterIteration1 -count=1` | gate RED | GREEN |
| T2 | PII lane: full pass at freeze; appended-only pass on iterations 2..N (never skipped — security lane) | Modify: internal/agent/loop.go (:6211 region) | same gate test (PII assertion row) | gate RED row | GREEN |
| T3 | Vision lane: preflight once at freeze; skipped afterward | Modify: internal/agent/loop.go (:6218 region) | same gate test (vision row) | gate RED row | GREEN |
| T4 | Verify few-shot stays iteration==1-only under frozen mode (no change expected; add an assertion to the gate? NO — assert in an appended package pin) | Modify: existing internal/agent/*_test.go (append pin) | `go test -p 2 ./internal/agent/ -run TestFewShotStaysFirstIteration -count=1` | pin absent | green |
| T5 | Docs: extend the append-only section from 02 T5 with the lane table (lane | when it runs under append-only) | Modify: docs/workflows/<loop doc>.md | visual | n/a | docs updated |

## Self-Verification Checklist

- [ ] Gate test GREEN; package sweep green; build/vet/gofmt clean
- [ ] PII NEVER skipped — appended-only after freeze (security invariant)
- [ ] Report lists every registered transform and its lane classification
- [ ] Flag-off unchanged; no gate edits; no new test files

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail; 3. Deviations; 4. Transform
   registry table (name, file:line, lane classification).

## Review Checklist (For Review Agent)

- [ ] Transform skip is mode-gated (append-only ON only) — legacy path
      byte-identical
- [ ] PII appended-only pass present (grep the call on the append path)
- [ ] No new exported symbols (deadcode gate)
- [ ] Docs lane table matches the code

Output: APPROVED or specific gaps with file + line references.

## Notes

- If a registered transform cannot be safely classified (e.g. it mutates
  in ways that depend on full-list context), classify it
  "freeze + appended-only full pass" (conservative) and say so in the
  report — never silently skip a security-relevant transform.
- pii_hook_order_test.go is an existing ordering pin — run it; your change
  must not reorder the PII pipeline relative to other transforms.
