# Per-Employee Supervisor + Doctor Check — Implementation Leaf

> **For the implementing agent:** Make the committed gate tests' T1-T2
> rows pass. Do NOT weaken gate tests. Do NOT commit. Write once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Supervisor ref resolution per agent (spec > global > off,
  model_alias shadowing semantics) + `meept doctor`
  supervisor-reachability check (warn-only, offline-safe).
- **Dependencies:** 02/02 REVIEWED (events exist); 01/01 config fields
- **Estimated Context:** 70K
- **Budget:** wall 25m | tool calls 90 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C (parallel with 02 — disjoint files)

## Goal

Each employee resolves its own supervisor model with the SAME
precedence shape the refusal fallback uses, and `meept doctor` can
verify supervisor reachability without ever failing the doctor run.

## Context

- [internal/agent/spec.go:134-138] - RefusalModel field: the exact
  two-level precedence + comment shape to mirror
- [internal/agent/registry.go:309-314] - RegistryConfig.GlobalRefusalModel:
  the propagation pattern for a GlobalSupervisorModel slot
- [internal/agent/registry.go:712-719] - modelRefForAgent model_alias
  branch: shadowing semantics (no HasAlias pre-check; resolver errors visibly)
- [internal/agent/loop_refusal.go:55-66] - refusalFallbackRef: the
  precedence function to mirror for supervisorRef
- [cmd/meept/doctor.go:893-906] - alias-reachability: warn-only,
  registered=nil offline predicate shape
- [internal/llm/alias_audit.go] - AuditAliasReachability: the audit
  whose posture the doctor check mirrors

## Verified Anchors

- [cmd/meept/doctor.go:906] - `name: "alias-reachability"` check literal
- [internal/agent/loop_refusal.go:59] - refusalFallbackRef signature shape

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/agent (registry.go + new supervisor_fleet.go):
// RegistryConfig.GlobalSupervisorModel string — wired like
//   GlobalRefusalModel (registry.go:430 construction + :989 clone propagation).
// func supervisorRefForSpec(spec *AgentSpec, global string) string
//   — spec.SupervisorModel > global > ""; no HasAlias pre-check.
// cmd/meept (doctor.go): check "supervisor-reachability" — resolves the
//   effective slot (D2: whichever Model/global field landed), checks
//   reachability via the alias audit predicate, reports [warn] only.
```

### What This Leaf Consumes

- [C-RS1] AgentSpec.SupervisorModel + RefusalSupervisorConfig.Model (01/01)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|--------|----------------|------------|------------|-----------------|
| T1 | RegistryConfig.GlobalSupervisorModel + wiring (construction + ConfigSnapshot clone propagation, mirroring :430/:989) | Modify: internal/agent/registry.go | `go test ./internal/agent/ -run TestSupervisorFleetPrecedence -count=1` | slot absent | gate T1 GREEN | Given global slot set; Then clones inherit it |
| T2 | supervisorRefForSpec precedence fn; wire into the judge-lane resolution (01/02's Model resolution consults per-agent spec first) | Create: internal/agent/supervisor_fleet.go; Modify: supervisor_judge.go resolution call | `go test ./internal/agent/ -run TestSupervisorFleetPrecedence -count=1` | fn absent | gate T1 all tiers GREEN | Given spec override; Then it wins; Given both empty; Then supervisor off for this agent |
| T3 | Doctor check "supervisor-reachability": resolve effective slot (models.json5 `supervisor_model` per A1/D2; empty = classifier lane — the warn line NAMES which); unreachable/absent => `[warn]` line; never `[fail]`; registered=nil offline-safe | Modify: cmd/meept/doctor.go | `go test ./cmd/meept/ -run TestDoctorSupervisor -count=1` | check absent | gate T2 GREEN | Given no daemon; Then warn line, clean exit |
| T4 | Doc updates: feature doc gains the precedence + doctor sections (docs/workflows/refusal-supervisor.md — created by 01/02; this leaf EXTENDS it) | Modify: docs/workflows/refusal-supervisor.md | `grep -c "supervisor_model" docs/workflows/refusal-supervisor.md` >= 2 | section absent | doc section present | Given reader; Then precedence table + doctor usage documented |

## Self-Verification Checklist

- [ ] Precedence mirrors refusalFallbackRef comment-for-comment
- [ ] Doctor check names the D2 slot explicitly in its output line
- [ ] No new config keys invented (C-RS1 only)
- [ ] Feature-doc update landed in the same change (coding-practices rule)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. gate tail; 3. deviations.

## Review Checklist (For Review Agent)

- [ ] Clone propagation test covers ConfigSnapshot path (not just
      construction)
- [ ] Doctor output line lowercase-style consistent with existing checks
- [ ] Judge-lane resolution call site consults supervisorRefForSpec
      (not a duplicated inline precedence)

## Notes

- If D2 lands a dedicated models.json5 slot, the doctor check resolves
  THAT slot; the field name in the output line must match whatever
  landed — resolve by the actual config symbol, never a hardcoded
  string.
