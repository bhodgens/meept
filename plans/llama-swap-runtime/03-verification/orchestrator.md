# Verification (e2e suite, docs, shipped config) - Orchestrator

> **For the executing agent:** You are the orchestrator for this branch.
> Dispatch leaf agents, review in-session, re-dispatch on gaps, track
> completion. Do NOT implement code yourself.

## Meta

- **Role:** Branch
- **Parent:** ../../master.md
- **Children:** 3 (00T-tests, 01-e2e-suite, 02-docs-configui)
- **Scope:** Full hermetic e2e suite for the llama-swap runtime, docs,
  configui fields, and the shipped models.json5 `llama_swap` block.

## Goal

Prove the feature end-to-end in the hermetic tier and ship the operator
surface: docs workflow page, configui fields, generated-docs regeneration,
and the shipped config enabling llama-swap with sane ttl.

## Architecture

The e2e suite reuses the fake llama-swap fixture from branch 02's gate
and covers the four acceptance flows: conditional start, dynamic load via
proxy, idle TTL unload, teardown route. Docs follow the repo rule: feature
code changes need `docs/workflows/<pkg>.md`; generated config/tool docs
regenerate via make.

## Interface Contracts

Consumes C1-C7 from master. No new contracts. Exposes:

### C8: docs workflow page

```
docs/workflows/llama-swap.md
// Sections: what llama-swap does (plain definition), when it activates
// (conditional-start rule), config keys (C1), generated YAML ownership
// (banner says generated; hand edits overwritten), ttl semantics,
// operator commands (runtime status/start/stop mapping), failure modes
// (proxy down -> alias rotation), sweep widening note.
// Owner: 02-docs-configui.md
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00 | 00T-tests.md | leaf (gate) | none | 40K | A |
| 01 | 01-e2e-suite.md | leaf | branch 02 COMPLETE | 55K | B |
| 02 | 02-docs-configui.md | leaf | none (after 01 dispatch, disjoint files) | 45K | B |

## Dispatch Protocol

### Phase 0: Test Gate (matrix below; e2e skeleton tests RED)
### Phase 1: Group B (01 + 02 together; file-disjoint: e2e/ + docs/ vs internal/configui + config/models.json5)
### Phase 2: Branch integration
Run the FULL e2e suite (manifest llama-swap cases), `make build`, `make
agents-check` (docs added), `make sync-config` check if config changed.
Report COMPLETE to master.

## Review Checklist

- [ ] Gate tests untouched; all tasks implemented
- [ ] Every master Test Gate row has an e2e or documented n/a
- [ ] Docs page follows ASD-STE style used in docs/workflows/ (short
      sentences, lowercase UI text)
- [ ] configui fields round-trip (Set/Get like existing lifecycle fields)
- [ ] models.json5 shipped block valid JSON5; `make agents-check` green

## Coding Conventions

Master conventions. Docs: match existing docs/workflows tone and
structure; no marketing words; lowercase UI strings.

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-tests.md | TESTS_VALIDATED | 1 | RED verified in-session: configui fields missing, docs file missing, ttl/teardown flows unwired; manifest self-check green |
| 01-e2e-suite.md | COMPLETE | 2 | e45a19124; idle-TTL driver + dispatch-fed teardown registry; all 8 suite tests GREEN; providerID dropped from ObserveSwapDispatch (errors-hook + dead-seam fix) |
| 02-docs-configui.md | COMPLETE | 1 | 68728742b + 94dae29e1; configui drilldown + save.go branch (ProvidersConfig lacks llama_swap — deviation documented); shipped config block; agents-check OK |

## Integration Test Plan

1. `MEEPT_E2E_SUITES=llama-swap go test -tags e2e ./e2e/...` all green.
2. `make build` green; `make agents-check` green.
3. Docs cross-refs resolve (no dead links to removed pages).

## Test Gate

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F11 | full-boot e2e: conditional start + YAML + health + status | 01 T1 | - | boot e2e | PENDING |
| F12 | dynamic-load + ttl-unload e2e | 01 T2 | - | swap e2e | PENDING |
| F13 | teardown route e2e (erase via /upstream/) | 01 T3 | - | teardown e2e | PENDING |
| F14 | configui + docs + shipped config | 02 T1-T3 | configui tests | n/a | PENDING |

Delta log: (none)

## Notes

- The shipped models.json5 `llama_swap` block is the R1/R6 acceptance
  point: `"llama_swap": {"enabled": true, "port": 8090,
  "global_ttl_seconds": 600}`. Keep lifecycle blocks on providers
  UNCHANGED (they now feed the generator; spawn port tokens are
  transformed at generation time, not edited here).
- configui pattern: internal/configui/sections_shadow.go + sections_models*.go
  show the field helpers; add fields to the models section.
