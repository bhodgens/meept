# F-D8 Classifier Gate via Preloading - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The branch's gate tests already
> exist - make them pass; do NOT delete, skip, weaken, or rewrite any gate
> test. Do NOT commit. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. Write once, do not read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** classifier boot gate resolves its local spawned runtime
  through the llama-swap endpoint when the classifier chain is
  swap-served; preload (hooks.preload, written by the generator) makes
  the endpoint warm so the gate passes quickly.
- **Dependencies:** 01-endpoint-registration REVIEWED
- **Estimated Context:** 40K
- **Concurrency Group:** C (disjoint files from 02)
- **Audit references:** master.md C5, R4; orchestrator F9

## Goal

The F-D8 invariant ("classifier runtime health gates startup") keeps
holding under llama-swap: the gate polls the swap endpoint's /health,
within the same window (spawn timeout + threshold x interval). The
classifier model is in hooks.preload, so llama-swap loads it at startup
and /health goes green fast. Cloud-only chains skip the gate unchanged.

## Context

- `internal/daemon/classifier_boot_gate.go` - classifierChainRefs
  resolves classifier alias members; gateClassifierRuntimeHealth (:391)
  waits for health; checkLlamaCtxSizeLimit (:258) validates ctx-size vs
  context_limit.
- ctx-size check: the generated cmd keeps `--ctx-size 32768` (generator
  leaves tokens verbatim except port/host), so the ctx check still
  applies to the GENERATED command, not the registered spawn_command.
  Gate reads the generated YAML input (or the Generated struct) instead
  of provider lifecycle blocks when swap is active.
- SpawnStdin / voice: untouched - voice child is a separate runtime path.

## Verified Anchors

- [internal/daemon/classifier_boot_gate.go:391] - gateClassifierRuntimeHealth
- [internal/daemon/classifier_boot_gate.go:104] - classifierChainRefs
- [internal/daemon/classifier_boot_gate.go:258] - checkLlamaCtxSizeLimit

## Interface Contracts (From Parent)

- C5: gate treats the swap endpoint as the classifier runtime's endpoint
  when the chain resolves to a swap-served provider; window unchanged.
- C2: hooks.preload content = classifier-chain model IDs (the generator
  receives them from leaf 01's registration code).

### What This Leaf Exposes

```
// internal/daemon/classifier_boot_gate.go modifications:
//   - chain resolution: when ShouldUseLlamaSwap, classifier runtime meta
//     resolves to the swap endpoint (host 127.0.0.1, swap port) instead
//     of per-provider lifecycle endpoints
//   - ctx-size check source: Generated struct (or generated YAML input)
//     when swap active; provider lifecycle when not
// NO change to the gate's failure semantics: ERROR log + clean shutdown
// + non-zero exit stay exactly as today.
```

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|---------|----------------|------------|------------|------------|
| T1 | Gate resolution under swap: classifier chain -> swap endpoint meta (fake fixture /health immediate 200 -> gate passes fast; fixture /health 503 until t+X -> gate waits then passes/fails per window) | Modify: internal/daemon/classifier_boot_gate.go | `go test ./internal/daemon/ -run LlamaSwapGate` | missing | GREEN | per gate T7 |
| T2 | ctx-size check reads the generated cmd when swap active (32768 shipped value passes; a fixture with ctx exceeding context_limit still refuses boot) | Modify: internal/daemon/classifier_boot_gate.go | `go test ./internal/daemon/ -run LlamaSwapGateCtx` (gate covers via T7 fixtures) | missing | GREEN | Given generated ctx 32768; When gate; Then passes; Given over-limit fixture; Then fatal |
| T3 | Cloud-only chain: gate skip path unchanged under swap-enabled config (no local runtime registered -> no gate wait) | Modify: internal/daemon/classifier_boot_gate.go | `go test ./internal/daemon/ -run LlamaSwapGate` | - | GREEN | Given cloud-only; When boot; Then gate skipped, no wait |

## Self-Verification Checklist

- [ ] All gate tests GREEN, unmodified
- [ ] Failure semantics unchanged (ERROR + shutdown + non-zero exit)
- [ ] classifier_boot_gate.go diff scoped to resolution + ctx source
- [ ] gofmt clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** [last 20 lines]
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Gate window math unchanged
- [ ] ctx check source swap-aware (generated cmd), non-swap path intact
- [ ] Cloud-only skip preserved
- [ ] Gate tests untouched
