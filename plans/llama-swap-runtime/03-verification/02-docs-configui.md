# Docs, ConfigUI, and Shipped Config - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The branch's gate tests already
> exist - make them pass; do NOT delete, skip, weaken, or rewrite any gate
> test. Do NOT commit. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. Write once, do not read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** docs/workflows/llama-swap.md (C8), configui fields for the
  llama_swap block, shipped models.json5 `llama_swap` block, generated
  docs refresh.
- **Dependencies:** none (file-disjoint from 01-e2e-suite)
- **Estimated Context:** 45K
- **Concurrency Group:** B
- **Audit references:** master.md R1, R6; orchestrator F14; C8

## Goal

An operator can discover, configure, and troubleshoot llama-swap mode:
workflow doc, config UI fields, and the shipped default-on config entry.

## Context

- `docs/workflows/runtime-hang-watchdog.md` - tone/structure reference.
- `internal/configui/sections_models.go` + sections_shadow.go - field
  helpers (NewTextField/NewSelectField patterns, adapter key paths).
- `config/models.json5` - shipped config; lifecycle blocks stay
  UNCHANGED (they feed the generator).
- Generated docs: `make docs-generate` refreshes config reference; check
  docs/reference/generated/config.md picks up llama_swap.

## Verified Anchors

- [internal/configui/sections_models.go] - models section fields
- [config/models.json5:226-370] - lifecycle blocks (do not edit these)
- [docs/workflows/] - page inventory for placement

## Interface Contracts (From Parent)

- C8 doc section list (see ../orchestrator.md).
- Shipped block (orchestrator Notes): `"llama_swap": {"enabled": true,
  "port": 8090, "global_ttl_seconds": 600}` at the models.json5 level.

### What This Leaf Exposes

- docs/workflows/llama-swap.md
- configui fields (keys `llamaswap.enabled`, `llamaswap.port`,
  `llamaswap.global_ttl_seconds`)
- config/models.json5 llama_swap block
- Regenerated docs/reference/generated/config.md (via make docs-generate)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------|
| T1 | Workflow doc per C8: plain-language definition of llama-swap (one sentence), activation rule, config keys table, generated-YAML ownership warning, ttl semantics, operator commands, failure modes (proxy down -> alias rotation per internal/llm/AGENTS.md), sweep widening note | Create: docs/workflows/llama-swap.md | gate T4 doc-check greps | file missing | GREEN | - |
| T2 | Configui fields: add the three fields to the models section following existing helpers; lowercase labels; Set/Get round-trip works | Modify: internal/configui/sections_models.go | `go test ./internal/configui/ -run LlamaSwap` | fields missing | GREEN | per gate T4 |
| T3 | Shipped config: add the llama_swap block to config/models.json5 top level; JSON5 syntax valid; lifecycle blocks untouched | Modify: config/models.json5 | `node -e` or existing JSON5 validator / `make sync-config` dry check | block missing | valid + parsed | Given file; When parse; Then block present, lifecycle intact |
| T4 | Regenerate reference docs: run make docs-generate (or the repo's equivalent) and confirm llama_swap appears in docs/reference/generated/config.md; run make agents-check (docs pointer table) | Modify: docs/reference/generated/config.md (generated) | `make docs-generate && grep -c llama_swap docs/reference/generated/config.md` | - | count > 0; agents-check green | - |

## Self-Verification Checklist

- [ ] Doc passes ASD-STE style review (short sentences, no jargon
      undefined, no marketing words)
- [ ] configui round-trip tests GREEN, gate unmodified
- [ ] models.json5 parse-validated; lifecycle diffs empty
- [ ] `make agents-check` green; generated docs refreshed

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** [last 20 lines]
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] C8 sections all present
- [ ] Labels lowercase; field keys match schema
- [ ] Shipped block exact values (8090/600/enabled)
- [ ] Lifecycle blocks byte-unchanged (git diff scoped)
