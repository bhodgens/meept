# Daemon Integration (endpoint registration, teardown/status/RPC, F-D8) - Orchestrator

> **For the executing agent:** You are the orchestrator for this branch.
> Dispatch leaf agents, review in-session, re-dispatch on gaps, track
> completion. Do NOT implement code yourself.

## Meta

- **Role:** Branch
- **Parent:** ../../master.md
- **Children:** 4 (00T-tests, 01-endpoint-registration, 02-teardown-status-rpc, 03-fd8-preload)
- **Scope:** Wire the daemon to llama-swap: conditional single-endpoint
  registration, YAML write + regen on reload, teardown/status/RPC mapping,
  F-D8 gate via preload.

## Goal

The daemon swaps N direct model children for ONE llama-swap child - only
when llama_swap is enabled AND at least one lifecycle provider exists.
All existing safety machinery (supervisor, orphan sweep, duplicate-spawn
probe, health checker, per-model loggers) keeps working, applied to the
swap endpoint.

## Architecture

Registration happens in the same components.go block that today loops
providers (components.go:2130-2180). When C3's ShouldUseLlamaSwap is
true: write the generated YAML atomically (os.WriteFile to temp +
rename), RegisterConfig ONE endpoint, skip per-provider registration.
ModelKeys = generated model IDs (in-use gate + loggers keep working).
Regeneration on SIGHUP rides the existing reload path. Leaves are
SEQUENTIAL: all three touch components.go and/or teardown.go.

## Interface Contracts

Master holds C1-C5. Branch-internal additions:

### C6: YAML write + reload seam

```
// internal/daemon (owned by 01-endpoint-registration.md)
// WriteLlamaSwapConfig(cfg config.LlamaSwapConfig, gen *llamaswap.Generated) error
//   - atomic: temp file in same dir + rename; perms 0600
//   - MkdirAll parent; no-op rewrite skip when bytes identical (avoids
//     mtime churn on every boot)
// Reload path: SIGHUP handler calls the same Generate+Write; a changed
// file is enough (llama-swap -watch-config is NOT required; but add
// --watch-config to spawn args when available - see leaf 01 T3).
```

### C7: Swap endpoint classification

```
// internal/llm (owned by 02-teardown-status-rpc.md)
// The swap endpoint is identified by EndpointKey prefix
// "llama-cpp:127.0.0.1:<swapPort>" matching cfg. Expose on RuntimeManager:
// func (m *RuntimeManager) LlamaSwapModelIDs(endpointKey string) []string
//   - ModelKeys registered for that endpoint (already tracked); used by
//     teardown model resolution and runtime.status RunningModels.
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00 | 00T-tests.md | leaf (gate) | none | 50K | A |
| 01 | 01-endpoint-registration.md | leaf | 00 TESTS_VALIDATED | 70K | B |
| 02 | 02-teardown-status-rpc.md | leaf | 01 REVIEWED | 60K | C |
| 03 | 03-fd8-preload.md | leaf | 01 REVIEWED | 40K | C |

02 and 03 both follow 01 but touch disjoint files (teardown/status/rpc vs
classifier_boot_gate.go) - dispatch together in group C.

## Dispatch Protocol

### Phase 0: Test Gate
Dispatch 00T-tests.md; validate in-session vs Test Gate matrix; commit;
TESTS_VALIDATED.

### Phase 1: 01-endpoint-registration (alone - owns components.go)
### Phase 2: Group C (02 + 03 together, disjoint files)
### Phase 3: Branch integration
Boot an in-process fixture daemon (scratch MEEPT_HOME) with the shipped
models.json5: verify exactly one runtime endpoint registered, YAML file
written, health checker armed. `go build ./...`, daemon package tests
green. Report COMPLETE to master.

## Review Checklist

- [ ] Gate tests untouched; all leaf tasks implemented
- [ ] C3/C4/C6/C7 exact (signatures, endpoint key shape, route strings)
- [ ] Conditional path: cloud-only config registers ZERO runtimes (test
      evidence)
- [ ] No spawn when disabled (test evidence)
- [ ] Supervisor + PIDFile + AutoStart set on the swap endpoint
- [ ] register_local_model.go (pulled GGUFs) routes through the YAML
      merge path when llama-swap is active - no direct llamaSpawnCommand
      spawn
- [ ] No debug artifacts; no line-number corruption

## Coding Conventions

Master conventions. Additions:
- components.go edits stay inside the existing lifecycle section; no
  drive-by refactors of the registration loop.
- All new user-visible strings lowercase (TUI/GUI/status output).

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-tests.md | TESTS_VALIDATED | 1 | RED verified in-session (missing daemon/llm symbols); commit rides leaf 01 per u1000 gate constraint |
| 01-endpoint-registration.md | COMPLETE | 2 | c43ad8e59; C3 3-arg addendum; additive internal/llm seams (gate-demanded); ignored-error cleanup sites Debug-logged |
| 02-teardown-status-rpc.md | COMPLETE | 2 | b1f34634b + residual d45849472; gate repair approved (r[:9]->r[:8] unsatisfiable assertion); unused skip-warn fn removed; sweep widening both polarities tested |
| 03-fd8-preload.md | COMPLETE | 1 | d36159566; new file sanctioned; +8 const lines on registration (single source for window math); probe-clearing shim swap-only, flagged for review |

## Integration Test Plan

1. `go build ./...`; `go test ./internal/daemon/ ./internal/llm/...` green.
2. Fixture boot (scratch rig, fake llama-swap binary from e2e helpers):
   YAML content matches generator golden; RuntimeManager.Status() shows
   one endpoint with all model IDs; health endpoint probes recorded.
3. SIGHUP reload: modify a model path in config, reload, YAML regenerated
   atomically (temp+rename observed via test hook).

## Test Gate

Test leaf: 00T-tests.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F4 | ShouldUseLlamaSwap truth table | 01 T1 | unit | - | PENDING |
| F5 | Single-endpoint registration + supervisor + skip-direct | 01 T2-T4 | unit | boot e2e | PENDING |
| F6 | YAML write atomic + identical-skip + reload regen | 01 T5 | unit | - | PENDING |
| F7 | Teardown erase via /upstream/ route + fallback | 02 T1-T2 | unit | teardown e2e | PENDING |
| F8 | runtime.status RunningModels + stop->unload map | 02 T3-T4 | unit | status e2e | PENDING |
| F9 | F-D8 gate over swap endpoint (preload warm) | 03 T1-T2 | unit | boot-gate e2e | PENDING |
| F10 | local-models GGUF merge into YAML | 01 T4 | unit | - | PENDING |

Delta log: (none)

## Notes

- The daemon leaf must keep `StartupOrphanSweep` semantics: the swap
  endpoint's spawn_command is what the sweep matches - a llama-server
  spawned BY llama-swap is NOT in the sweep's match set (it is
  llama-swap's child; llama-swap SIGTERMs its own children; a hard-killed
  llama-swap leaves children whose ppid becomes 1 and whose command line
  is llama-server --model ... --port 5800+). DECISION (recorded here for
  the leaves): extend the sweep's match predicate to ALSO reap a
  ppid==1 llama-server/mlx_lm process bound to a port in the swap port
  range (5800-5899) ONLY when a llama-swap pid file exists but its pid is
  dead. This is the one deliberate sweep widening - implement in leaf 02
  with its own unit tests, never reap when the swap pid is alive.
- Erase-route uncertainty (C4): leaf 02 implements the /upstream/ route
  with a verified fallback (direct-to-discovered-upstream-port erase);
  both paths unit-tested; deviation recorded if live behavior differs.
