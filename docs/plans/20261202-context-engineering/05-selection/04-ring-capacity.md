# Working Ring Capacity + Eviction Upgrades — Implementation Leaf

> **For the implementing agent:** implement ALL tasks below using TDD.
> Gate test exists (ring_test.go: TestWorkingRingCapacityConfig). Do NOT
> edit gate tests. Do NOT commit. Do NOT use read_file on existing source
> files — search_files or terminal cat. Write once, never read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Ring follow-ups 1-4 from the repo's context-reduction
  feature map: config knob for MaxTokens (0 = allocator-derived Memory
  share), importance-weighted eviction, evicted-turn resident sketches,
  allocator-share derivation.
- **Dependencies:** none
- **Estimated Context:** 50K
- **Budget:** wall 15m | calls 60 | thinking low
- **Budget exceptions:** internal/memory sweep
- **Concurrency Group:** A

## Goal

MECHANICAL LEAF: minimal deliberation; implement to the pinned follow-up
list; verify with the named commands; report. The ring stops being a flat
8192: capacity becomes configurable and model-relative; eviction weighs
importance (conversation-side CompressByImportance precedent); evicted
turns leave a one-line resident sketch so the ring always covers full
session history (verbatim recent, sketched old).

## Context

- internal/memory/working/store.go:41-55 — DefaultMaxTokens 8192,
  DefaultMaxItems 200, DefaultTTL 24h; eviction approximate LRU by At
  (store.go header comment); Append :154, Snapshot :259, Flush :272.
- assemblerWorkConfig: internal/daemon/context_assembler_wiring.go:114-132
  — hardcoded 8192/200, takes no input (the recorded gap).
- Config: internal/config/context_assembler_config.go:23 ContextAssemblerConfig
  — add WorkingMaxTokens int (0 = derived) + WorkingSketchTurns? NO —
  sketch behavior is unconditional once enabled (feature flag:
  ContextAssembler.Enabled gates the whole seam already; sketches ride
  the same flag).
- Allocator Memory share: internal/agent/contextalloc — Memory 0.20 of
  post-reserve window (allocator.go:117 region). Derivation: ring tokens
  = MemorySectionShare * window; the daemon wiring resolves window via
  the same discovery the assembler uses (context_assembler_wiring.go
  window resolution — grep; the tierpolicy engine already reads
  WorkingConfig.MaxTokens as ceiling default, engine.go:449-453 region).
- Importance: working.Turn gains an optional Weight float64 (default 0;
  unchanged append sites pass 0); eviction picks lowest (weight, At)
  first — weight primary, then oldest. Sketch: evicted turn leaves a
  Turn{Role:"sketch", Content: first line capped 200 chars, Weight:0}
  resident (counts against tokens; sketch line ~= 50 tokens).

## Verified Anchors

- internal/memory/working/store.go:44/46/154/259/272 — defaults + Append/Snapshot/Flush
- internal/daemon/context_assembler_wiring.go:114-132 — assemblerWorkConfig
- internal/config/context_assembler_config.go:23 — ContextAssemblerConfig
- internal/memory/tierpolicy/engine.go:449-453 — ceiling fallback to WorkingConfig.MaxTokens

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
internal/config: ContextAssemblerConfig.WorkingMaxTokens int (0 = derived)
internal/memory/working: Turn.Weight float64; sketch-turn behavior;
  eviction order (lowest weight, then oldest At)
internal/daemon/context_assembler_wiring.go: assemblerWorkConfig(cfg
  config.ContextAssemblerConfig, windowTokens int) — signature gains
  inputs; caller updated; derived = 0.20 * window when WorkingMaxTokens==0
  and window > 0; else DefaultMaxTokens.
```

### What This Leaf Consumes

- Existing ring Store; config struct; allocator fractions constant.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Config field WorkingMaxTokens + docs comment; wiring signature change + caller; derived-share math (0.20 * window, floor DefaultMaxTokens, cap DefaultMaxItems * avg? NO — cap stays MaxItems) | Modify: internal/config/context_assembler_config.go, internal/daemon/context_assembler_wiring.go (+ its caller in components.go — grep) | `go build ./internal/config/ ./internal/daemon/` | field undefined (gate) | compiles |
| T2 | Ring: Turn.Weight + importance-aware eviction + resident sketches (sketch turn type marked so Flush skips sketches — grep Flush consumer to confirm sketch filtering); eviction pin appended to an existing internal/memory test file (weight overrides recency; sketch stays resident; never dropped from flush queue) | Modify: internal/memory/working/store.go; Modify: existing internal/memory/*_test.go (append) | `go test -p 2 ./internal/memory/working/ -run TestRingEvictionWeight|TestRingSketchResident -count=1` | behaviors absent | green |
| T3 | Gate F16 support: e2e asserts knob honored (1000) + derived > 8192 on a 128k window — the e2e rig drives config; ensure the wiring reads it (T1) | (covered by T1) | `-run TestWorkingRingCapacityConfig` (goes GREEN with T1) | gate RED | GREEN via T1 |
| T4 | Docs: ring capacity section (knob, derivation formula, sketch behavior, eviction order) in the memory workflow doc (docs/workflows/ — grep memory doc) | Modify: docs/workflows/<memory doc>.md | visual | n/a | docs updated |

## Self-Verification Checklist

- [ ] Gate F16 GREEN; memory sweep green; build/vet/gofmt clean
- [ ] Flush never drops (sketches filtered from Flush, not lost — pin)
- [ ] Default behavior (no config, no window): EXACTLY today's 8192 ring
      (derived only when window known — pin the fallback)
- [ ] Flag-off parity; gate edits absent; deadcode clean

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail; 3. Deviations; 4. The derivation
formula as landed.

## Review Checklist (For Review Agent)

- [ ] tierpolicy ceiling fallback still reads WorkingConfig.MaxTokens
      (derived value flows through — engine ceiling updates)
- [ ] Sketch cap 200 chars; sketch tokens counted
- [ ] Weight zero-value = today's LRU-by-At exactly
- [ ] assemblerWorkConfig callers ALL updated (grep — there are two:
      wiring + assemblerWorkConfigValue)

Output: APPROVED or specific gaps with file + line references.

## Notes

- Keep the ring package config-free (no internal/config import — package
  rule in store.go header). The knob crosses at the daemon wiring layer.
