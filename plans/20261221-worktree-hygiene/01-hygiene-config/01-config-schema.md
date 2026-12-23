# Config Schema (C1) - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks below using TDD.
> The gate tests ALREADY EXIST (committed) - make them pass. Do NOT
> delete, skip, weaken, or rewrite any gate test. Do NOT commit. Do NOT
> use read_file on existing source files - explore with search_files or
> terminal cat. Write files once, never read back.

## Meta

- **Parent:** orchestrator.md (01-hygiene-config)
- **Scope:** the hygiene config block: struct, defaults, validation, docs
- **Dependencies:** 00T-config-gates (TESTS_VALIDATED)
- **Estimated Context:** 55K
- **Budget:** wall 25m | tool calls 80 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B (file-disjoint from 05-audit-cli)

## Goal

`hygiene` is a first-class config block. Loading a config without it
yields the ruled defaults; malformed values fail load with named errors;
docs/agents/configuration.md documents the block in the same commit.

## Context

- internal/config/schema_hygiene.go - new file, the block
- internal/config/schema_defaults.go - defaults live here (the shipped posture)
- internal/config/ - JSON5 config loading; follow the existing promote/validate patterns (grep `promoteTopLevelGroups` for the top-level-promotion precedent)
- docs/agents/configuration.md - the config doc the agents-check gate knows about

## Verified Anchors

- internal/config/schema_selfimprove.go:82-85 - WorktreeDir/MaxWorktrees field+json5 tag style to mirror (grep-confirmed)
- internal/config/schema_defaults.go:731 - WorktreeDir default assignment site (grep-confirmed)
- internal/agent/fence_stage.go:126 - sessionScratchAllowSet (tilde/absolute posture reference)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
internal/config/schema_hygiene.go:
type HygieneConfig struct { ... }   // EXACT [C1] shape from master.md
func DefaultHygieneConfig() HygieneConfig
func (c HygieneConfig) Validate() error   // named errors
```

### What This Leaf Consumes

- [C1] verbatim (json tags, defaults, validation rules from master.md)
- Existing config load/validate pipeline (locate via grep before wiring)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---|---|---|---|---|---|---|
| T1 | HygieneConfig struct + defaults | Create: internal/config/schema_hygiene.go; Modify: internal/config/schema_defaults.go; Modify: the config root struct (locate: grep -n "SelfImprove.*SelfImproveConfig" internal/config/schema.go) | `go test ./internal/config/ -run TestHygieneConfigDefaults` | type missing | defaults test green | Given no hygiene key in config; When load; Then DefaultHygieneConfig values |
| T2 | Validation | Modify: internal/config/schema_hygiene.go | `go test ./internal/config/ -run TestHygieneConfigValidation` | Validate missing | validation test green | Given closeout_gate "bogus"; Then named error. Given negative age; Then named error. Given "~" roots; Then expanded |
| T3 | Config docs | Modify: docs/agents/configuration.md | `make agents-check` | docs missing the block | agents-check green | Given new config keys; When agents-check; Then pointers resolve, doc has the block |

## Self-Verification Checklist

- [ ] Gate tests pass without modification
- [ ] [C1] matched byte-for-byte (json tags)
- [ ] Defaults exactly: warn / unset / 14 / empty roots
- [ ] configuration.md updated, agents-check green
- [ ] go build ./... clean

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched
2. Verify commands + outputs
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Gate tests untouched
- [ ] Struct matches [C1] exactly
- [ ] Docs updated in same change
- [ ] No scope creep

## Notes

Do NOT touch schema_workflow.go in this leaf - that is leaf 02's scope.
If the loader needs a top-level promotion hook, follow the
promoteTopLevelGroups precedent and keep it minimal.
