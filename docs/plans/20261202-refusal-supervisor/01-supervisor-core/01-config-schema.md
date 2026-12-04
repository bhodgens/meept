# Supervisor Config Schema — Implementation Leaf

> **For the implementing agent:** Make the committed gate tests' T1-T2
> rows pass. Do NOT weaken gate tests. Do NOT commit. Write once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** C-RS1 per amendment A1 (owner rulings D1-D4, 2026-12-02):
  the `refusal_supervisor` config block (schema, defaults, validation),
  the models.json5 `supervisor_model` slot (beside `refusal_model`),
  and the `AgentSpec.SupervisorModel` / `AgentSpec.SupervisorRetryBudget`
  fields with the spec.go declaration style. MECHANICAL LEAF: minimal
  deliberation; do not re-derive pinned contracts.
- **Dependencies:** none (parallel-safe with the research gate —
  touches no judge text)
- **Estimated Context:** 55K
- **Budget:** wall 25m | tool calls 80 | thinking low
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Land the additive config surface. With the block absent or zero-valued,
every existing config load and turn behaves byte-identically. The
sanitize fields validate the moment `sanitize_retry` is configured.

## Context

- [internal/config/schema.go:3024] - ClassifierModel declaration
  (snake_case tag + dense why-comment style to mirror)
- [internal/config/schema.go:4754] - defaults block
  (`ClassifierModel: ""` pattern)
- [internal/config/config.go:601-603] - refusal_model global slot
  declaration: the models.json5 slot `supervisor_model` lands BESIDE it
  (same struct tree, A1/D2)
- [internal/agent/spec.go:134-138] - RefusalModel spec field: the exact
  yaml/json omitempty + comment pattern for the new spec fields
- [internal/config/schema.go validation region] - mirror validation:
  unknown enum value => config error at load (VoiceConfig omni_router
  validation shape)

## Verified Anchors

- [internal/config/schema.go:3024] - ClassifierModel `classifier_model`
- [internal/config/config.go:603] - RefusalModel `refusal_model`
- [internal/agent/spec.go:138] - RefusalModel spec field

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/config: RefusalSupervisorConfig per C-RS1 (Enabled bool,
// TimeoutMs int, RetryBudget int, Actions []string, SanitizeModel string,
// SanitizeTarget string), defaults: enabled=false, timeout_ms=1500,
// retry_budget=1, actions=["disclose"], sanitize_target="fallback".
// models.json5 slot: SupervisorModel string `json:"supervisor_model"`
// beside refusal_model (config.go:603 region); "" = classifier lane.
// internal/agent: AgentSpec.SupervisorModel string (json/yaml omitempty)
// + AgentSpec.SupervisorRetryBudget int (omitempty; 0 = inherit global),
// spec.go:138 comment pattern.
```

### What This Leaf Consumes

- None (leaf sits at the base of the dependency chain).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add RefusalSupervisorConfig struct (all six A1 fields) + zero-value defaults + the models.json5 supervisor_model slot beside refusal_model | Modify: internal/config/schema.go, internal/config/config.go | `go build ./internal/config/` | build passes (additive) but gate T1 RED on missing fields | gate T1 GREEN | Given empty config file; Then defaults enabled=false/timeout 1500/retry_budget 1/actions [disclose]/sanitize_target "fallback" resolve |
| T2 | Validation: unknown actions value => config error naming the field; sanitize_retry in Actions with empty sanitize_model => config error naming sanitize_model (A1/D3); unknown sanitize_target value => config error; empty actions with enabled=true => error | Modify: internal/config/schema.go validation region | `go test ./internal/config/ -run TestSupervisorConfig -count=1` | validation absent | gate T2 GREEN | Given actions ["banana"]; Then load errors naming `refusal_supervisor.actions`; Given actions ["sanitize_retry"] + empty sanitize_model; Then load errors naming `sanitize_model` |
| T3 | AgentSpec.SupervisorModel + AgentSpec.SupervisorRetryBudget fields, spec.go comment pattern, frontmatter keys `supervisor_model` / `supervisor_retry_budget` | Modify: internal/agent/spec.go | `go build ./internal/agent/` | gate compile OK, precedence tests later (branch 03 + 01/03) | fields exist, builds | Given spec with supervisor_model=b, supervisor_retry_budget=2; Then fields carry the values |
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

- [ ] Defaults match C-RS1 exactly (1500, 1, ["disclose"], "fallback")
- [ ] Validation errors name the offending field (incl. the
      sanitize_model requirement)
- [ ] supervisor_model slot sits beside refusal_model in the same
      struct tree
- [ ] spec.go fields mirror RefusalModel comment/omitempty shape
- [ ] No wiring stubs that deadcode gates would flag

## Notes

- TimeoutMs <=0 with Enabled=true: normalize to the 1500 default at
  load (log Debug), not a config error — mirrors quota/timeout field
  norms. RetryBudget <=0 normalizes to 1 the same way.
- SanitizeTarget validation allows ONLY "fallback" | "same" (A1/D3).
- The sanitize model is its OWN definition by owner ruling — never
  silently default SanitizeModel to the judge or serving model; the
  config error forces the operator to choose explicitly.
- Delta 2026-12-03 (orchestrator, gate-wins): T2 empty-actions row
  resolved in the gate's favor — ResolvedActions defaults to
  ["disclose"]; no load error. Leaf text is historical.
