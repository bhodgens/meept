# 00T — Fleet + Surfaces Gate Tests (test gate)

> **For the implementing agent:** TESTS ONLY, RED. Production untouched.
> **Do NOT commit** — no `git commit`, no `git add`.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Per-employee precedence, doctor check, TUI/Flutter parity
  surfaces, advisory result-check ordering — internal/agent, cmd/meept,
  internal/tui, ui/flutter_ui (Dart tests), internal/agent (result-check).
- **Dependencies:** 01/01 config fields committed
- **Estimated Context:** 50K
- **Budget:** wall 15m | tool calls 50 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C

## Goal

Freeze R4/R9/R10/R5 surface behavior before implementation.

## Context

- [internal/agent/spec.go:138] - RefusalModel spec field (precedence mirror)
- [cmd/meept/doctor.go:893] - alias-reachability check (warn-only pattern)
- [internal/agent/verification_escalation.go:37] - the topic both UIs consume
- [docs/workflows/output-filters.md] - the FROZEN chain the result-check
  follows (never joins)

## Verified Anchors

- [internal/agent/registry.go:712] - model_alias shadowing precedent
- [internal/agent/loop_refusal.go:245] - disclosure suffix (UI renders it)

## Interface Contracts (From Parent)

### What This Leaf Exposes

`internal/agent/supervisor_fleet_gate_test.go`,
`cmd/meept/supervisor_doctor_gate_test.go`,
`internal/tui/supervisor_gate_test.go`,
`ui/flutter_ui/test/supervisor_gate_test.dart`.

### What This Leaf Consumes

- [C-RS1] SupervisorModel field
- [C-RS5] supervisor_category payload key

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Precedence: spec.SupervisorModel > global Model > off — table over the three tiers incl. empty-spec inheritance | Test: internal/agent/supervisor_fleet_gate_test.go | `go test ./internal/agent/ -run TestSupervisorFleetPrecedence -count=1` | resolver absent | PASS | Given spec=alias-b, global=alias-a; Then b resolves |
| T2 | Doctor check: present+reachable => pass line; absent => warn line; never a [fail]; offline-safe | Test: cmd/meept/supervisor_doctor_gate_test.go | `go test ./cmd/meept/ -run TestDoctorSupervisor -count=1` | check absent | PASS | Given no supervisor configured; Then `[warn]` line, exit still clean |
| T3 | TUI element: escalation payload with supervisor_category renders a status element; lowercase text; clickable (bubblezone id present) | Test: internal/tui/supervisor_gate_test.go | `go test ./internal/tui/ -run TestSupervisorStatus -count=1` | element absent | PASS | Given payload map; Then element text lowercase + zone id set |
| T4 | Flutter element: same payload fixture renders the widget; kIsWeb-guarded imports | Test: ui/flutter_ui/test/supervisor_gate_test.dart | `cd ui/flutter_ui && flutter test test/supervisor_gate_test.dart` | widget absent | PASS | Given same fixture; Then widget shows category text |
| T5 | Result-check ordering: hook fires AFTER adversarial verification completes; verdict = log-only (assert no retry counters touched, no step state change) | Test: internal/agent/supervisor_fleet_gate_test.go | `go test ./internal/agent/ -run TestSupervisorResultCheck -count=1` | hook absent | PASS | Given a completed verified step; Then one advisory log, zero state deltas |

## Self-Verification Checklist

- [ ] RED only on missing surface symbols; existing TUI/Flutter tests untouched
- [ ] Dart test file follows ui/flutter_ui/test/ conventions (existing
      widget tests as the harness pattern)
- [ ] No new bus topic strings

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. RED tail per package; 3. ambiguities.

## Review Checklist (For Review Agent)

- [ ] T2 asserts exit code unaffected by the warn
- [ ] T3/T4 use the SAME fixture map (parity proof at test level)
- [ ] T5 asserts the chain's existing tests still pass unmodified
      (ordering proof is additive)

## Notes

- If Flutter's harness cannot run in this environment, author the Dart
  test per repo conventions and mark T4 SKIP-environment with a dated
  note; the orchestrator validates it on a Flutter-capable host.
