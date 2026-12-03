# Supervisor Config Schema — Implementation Leaf

> **For the implementing agent:** Make the committed gate tests' T1-T2
> rows pass. Do NOT weaken gate tests. Do NOT commit. Write once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** C-RS1: the `refusal_supervisor` config block (schema,
  defaults, validation) + the `AgentSpec.SupervisorModel` field with
  the spec.go declaration style. MECHANICAL LEAF: minimal deliberation;
  do not re-derive pinned contracts.
- **Dependencies:** none (parallel-safe with the research gate —
  touches no judge text)
- **Estimated Context:** 50K
- **Budget:** wall 25m | tool calls 80 | thinking low
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Land the additive config surface. With the block absent or zero-valued,
every existing config load and turn behaves byte-identically.

## Context

- [internal/config/schema.go:3024] - ClassifierModel declaration
  (snake_case tag + dense why-comment style to mirror)
- [internal/config/schema.go:4754] - defaults block
  (`ClassifierModel: ""` pattern)
- [internal/config/config.go:601-603] - refusal_model global slot
  declaration (nearest semantic sibling)
- [internal/agent/spec.go:134-138] - RefusalModel spec field: the exact
  yaml/json omitempty + comment pattern for SupervisorModel
- [internal/config/schema.go validation region] - mirror validation:
  unknown enum value => config error at load (grep
  "unknown.*value.*config error" precedent, VoiceConfig omni_router
  validation shape)

## Verified Anchors

- [internal/config/schema.go:3024] - ClassifierModel `classifier_model`
- [internal/config/config.go:603] - RefusalModel `refusal_model`
- [internal/agent/spec.go:138] - RefusalModel spec field

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/config: RefusalSupervisorConfig per C-RS1 (Enabled bool,
// Model string, TimeoutMs int, Actions []string) + wiring into the
// existing config struct tree where refusal_model lives (config.go:601
// region), defaults: enabled=false, timeout_ms=1500, actions=["disclose"].
// internal/agent: AgentSpec.SupervisorModel string (json/yaml omitempty,
// spec.go:138 comment pattern).
```

### What This Leaf Consumes

- None (leaf sits at the base of the dependency chain).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add RefusalSupervisorConfig struct + zero-value defaults in the config tree | Modify: internal/config/schema.go, internal/config/config.go | `go build ./internal/config/` | build passes (additive) but gate T1 RED on missing fields | gate T1 GREEN | Given empty config file; Then defaults enabled=false/timeout 1500/actions [disclose] resolve |
| T2 | Validation: unknown actions value => config error naming the field; empty actions with enabled=true => error (a supervisor that can never act is misconfig) | Modify: internal/config/schema.go validation region | `go test ./internal/config/ -run TestSupervisorConfig -count=1` | validation absent | gate T2 GREEN | Given actions ["banana"]; Then load errors naming `refusal_supervisor.actions` |
| T3 | AgentSpec.SupervisorModel field, spec.go comment pattern, frontmatter key `supervisor_model` | Modify: internal/agent/spec.go | `go build ./internal/agent/` | gate compile OK, precedence tests later (branch 03) | field exists, builds | Given spec with supervisor_model; Then field carries the value |
| T4 | ConfigSnapshot/registry propagation path stubbed ONLY if a seam already exists (refusal_model precedent registry.go:309-314); if branch 03 owns the wiring, land the field + a doc-comment pointer, nothing more | Modify: internal/agent/registry.go (comment-only if needed) | `go vet ./internal/agent/` | n/a | no dead code (U1000 clean) | Given no wiring yet; Then vet clean, no unused symbols |

## Self-Verification Checklist

- [ ] All files at exact paths; zero-value config byte-identical loads
- [ ] snake_case JSON5 keys + why-comments at declaration
- [ ] No unused symbols (pre-commit U1000 gate stays green)
- [ ] Gate tests untouched

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. verify output tail; 3. deviations.

## Review Checklist (For Review Agent)

- [ ] Defaults match C-RS1 exactly (1500, ["disclose"])
- [ ] Validation errors name the offending field
- [ ] spec.go field mirrors RefusalModel comment/omitempty shape
- [ ] No wiring stubs that deadcode gates would flag

## Notes

- TimeoutMs <=0 with Enabled=true: normalize to the 1500 default at
  load (log Debug), not a config error — mirrors quota/timeout field
  norms.
