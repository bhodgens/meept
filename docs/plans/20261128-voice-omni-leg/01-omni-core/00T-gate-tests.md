# 00T — Omni Core Gate Tests (test gate)

> **For the implementing agent:** Write TESTS ONLY. No production files.
> Tests must compile-fail or assertion-RED for missing-implementation
> reasons against the contract in ../master.md C-O1. **Do NOT commit** —
> no `git commit`, no `git add`.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Unit gate for internal/voice/omni registry/types and the
  daemon posture admission of omni keys selectors.
- **Dependencies:** none (C-O1 is our-defined; no vendor fields involved)
- **Estimated Context:** 40K
- **Concurrency Group:** A

## Goal

Pin C-O1 and the R4 posture behavior BEFORE implementation exists.
Fake adapters only — zero network, zero vendor imports.

## Context

- [internal/daemon/voice_keys.go] - keysWire emit; posture test doubles
  already exist in internal/llm/posture.go + its tests (reuse them).
- [internal/llm/posture.go:112-156] - postureFilter semantics to mirror.

## Verified Anchors

- [internal/llm/posture.go:147] - `AllowsSensitive()` - the exact predicate
- [internal/daemon/voice_keys.go:40] - keysWire struct - where omni fields land

## Interface Contracts (From Parent)

### What This Leaf Exposes

Committed RED→GREEN gate suite: `internal/voice/omni/omni_gate_test.go`,
`internal/daemon/voice_keys_omni_posture_gate_test.go`.

### What This Leaf Consumes

- [C-O1 omni.Session/Adapter/registry] - exact signatures from
  ../master.md §C-O1 (no restatement needed; master is the source).
- [C-O2 keys fields] - `omni_key,omni_vendor,omni_model,omni_base_url,omni_inject_mode,omni_voice_id,omni_system_instruction`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Table: Register+Lookup round-trip; duplicate Register panics; Lookup unknown ⇒ false | Test: internal/voice/omni/omni_gate_test.go | `go test ./internal/voice/omni/ -run TestRegistry -count=1` | package absent / symbols undefined | PASS with dummy in-test adapter | Given a dummy Adapter named "dummy"; When Register then Lookup; Then same instance returned |
| T2 | Import-whitelist: package omni imports only stdlib | Test: internal/voice/omni/imports_gate_test.go (parse go files' import blocks with go/parser — no build-tag hacks) | `go test ./internal/voice/omni/ -run TestNoVendorImports -count=1` | file fails to build until package exists | PASS | Given any .md-documented rule R1; When scanning omni package imports; Then no path contains "/vendor", "coder/websocket", "google", "internal/llm", "internal/config" |
| T3 | InjectMode string values pin ("paraphrase"/"verbatim" — C-O2/C-O3 json values) | Test: internal/voice/omni/omni_gate_test.go | same | undefined constants | PASS | Given C-O1; When string() of each InjectMode; Then exact lowercase wire values |
| T4 | Posture admission: sensitive turn + non-cleared omni model ⇒ keysWire omni fields ALL zero; cleared ⇒ populated; no-posture-config ⇒ legacy default behavior (all-Private per internal/llm/posture.go:47 — mirror its existing tests) | Test: internal/daemon/voice_keys_omni_posture_gate_test.go | `go test ./internal/daemon/ -run VoiceKeysOmniPosture -count=1` | omni fields undefined on keysWire (add-only test expectations against contract; may compile-fail until 03/01 lands keys — see Notes) | PASS | Given employee_leg omni config + sensitive turn; When emit; Then omni_vendor == "" and cascade selectors intact |

**Notes for T4:** the keysWire omni fields are introduced by 03-child/01;
if that lands after this gate, keep T4 in a file guarded
`//go:build omni_gate_pending` OR coordinate branch order (root dispatches
03/01 before enabling T4). Recommended default: T4 lives in
internal/daemon as an ordinary test expecting the fields; this branch's
leaf 02 implements the emit-side selection logic on a LOCAL struct mirror
is NOT allowed — instead leaf 02 owns adding the fields to keysWire. The
orchestrator validates this ordering at gate-review time (delta protocol).

## Self-Verification Checklist

- [ ] Tests RED only for missing implementation (undefined symbols), never for test bugs
- [ ] No production files written; no network; no vendor SDK
- [ ] gofmt clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. RED output (last 20 lines); 3. Deviations.

## Review Checklist (For Review Agent)

- [ ] T2 whitelist truly scans the package dir (go/parser, not grep)
- [ ] T4 reuses existing posture doubles, invents no second posture notion
- [ ] Coverage matrix rows F1/F2 each map to ≥1 test name

## Notes

Fake adapter must implement the FULL Session interface — the compile-time
conformance pin (`var _ omni.Session = (*fake)(nil)`) is part of the gate.
