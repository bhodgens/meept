# Importance Feed (Conditional on Spike PASS) — Implementation Leaf

> **DISPATCH CONDITION:** dispatch ONLY after 00-spike.md verdict = PASS.
> Implement ALL tasks below using TDD. Gate tests: new root matrix rows
> F22 (added via delta protocol on PASS). Do NOT edit gate tests. Do NOT
> commit. Do NOT use read_file on existing source files — search_files or
> terminal cat. Write once, never read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** internal/agent/proxyattention package: replay a completed
  turn through the local proxy binary (the spike-proven path) in a
  replace-discard goroutine; harvest per-block importance; feed the C8
  importance channel at the next freeze.
- **Dependencies:** 00-spike PASS; branch 05 (C8 seam) COMPLETE
- **Estimated Context:** 60K
- **Budget:** wall 25m | calls 110 | thinking full
- **Budget exceptions:** internal/agent sweep ~130s; one bounded local
  model run in e2e is FORBIDDEN (e2e stays hermetic — production code
  tested with a fake harvester; the real path is verified by the pin +
  docs)
- **Concurrency Group:** B

## Goal

Turn-terminal (or freeze-time, per spike recommendation) replay harvests
block importance into a per-session bounded map consumed by SelectBlocks'
importance parameter (05-01 seam — already wired as a param). Failures
degrade to lexical-only. Config [agent.attention_proxy] {enabled false,
model_path, binary, layer_fraction_band, max_turn_tokens, timeout}.
E2E uses a FAKE harvester binary (a script fixture) — hermetic.

## Context

- C8 seam: SelectBlocks(..., importance map[string]float64) — 05-01 landed.
- Replace-discard lane pattern: internal/daemon/voice_wiring_contextwarm.go
  :365-372 region; subscriber pattern context_assembler_wiring.go:151.
- Process execution: internal/transport or os/exec patterns in the repo
  (grep for existing exec.Command helpers with timeouts — the daemon has
  process management; reuse the house style).
- Harvest contract (from spike artifacts): JSON on stdout:
  {"blocks": [{"idx": N, "importance": F}...], "model": "...", "layers":
  "..."} — pin the schema in this leaf AND the fake fixture.

## Verified Anchors

- Spike report artifacts: /tmp/meept-ctx-spike/ (contract source; treat
  as DESIGN INPUT — the spike harness script is not production code)
- internal/agent/selection.go — importance param (05-01)
- internal/agent/topics.go:14 — TopicTurnTerminal

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
package proxyattention (internal/agent/proxyattention/)
type Config struct { Enabled bool; ModelPath, Binary string;
    LayerBandLow, LayerBandHigh float64; MaxTurnTokens, TimeoutSeconds int }
type Harvester interface {
    Harvest(ctx context.Context, turn RenderedTurn) (map[int]float64, error)
}
// ExecHarvester runs the configured binary; JSON contract above.
// Store: bounded per-session importance map (LRU 64 sessions), nil-safe.
func (s *Store) SetHarvester(h Harvester)   // nil-guarded
func (s *Store) ImportanceFor(sessionID string) map[string]float64
// Daemon wiring: WireProxyAttention(b, store session.Store, pa *Store, logger) *bus.Subscriber
```

### What This Leaf Consumes

- C8 importance param (05-01); turn.terminal topic; exec patterns.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | proxyattention package: Config, RenderedTurn, Harvester iface, ExecHarvester (exec with timeout, JSON parse, band validation), Store (bounded map, LRU eviction), SetHarvester nil-guard | Create: internal/agent/proxyattention/{harvest,store}.go | `go build ./internal/agent/...` | package absent | compiles |
| T2 | Daemon wiring WireProxyAttention (replace-discard subscriber; disabled => nil) + components.go hunk (one) + loop feed: freeze-time ImportanceFor -> SelectBlocks importance param (loop hunk) | Create: internal/daemon/proxy_attention_wiring.go; Modify: internal/daemon/components.go, internal/agent/loop.go (one hunk) | `go build ./internal/daemon/` | symbols undefined | compiles |
| T3 | Config [agent.attention_proxy] + defaults + validation (binary required when enabled) | Modify: internal/config/schema.go | `go build ./internal/config/` | fields undefined | compiles |
| T4 | Pins appended to existing test files: (a) fake-harvester round-trip (script fixture under e2e/testdata or test-fixtures dir — grep house convention; JSON contract pinned); (b) timeout => error => lexical-only fallback (importance map empty, no turn failure); (c) LRU bound | Modify: existing internal/agent/*_test.go (append) | `go test -p 2 ./internal/agent/ ./internal/agent/proxyattention/ -run TestHarvestRoundTrip|TestHarvestTimeoutFallsBack|TestImportanceLRU -count=1` | pins absent | green |
| T5 | Docs: attention-proxy section (spike citation, contract JSON, degradation, model/binary config, OPEN-QUESTIONS Q1 note) | Modify: docs/workflows/<loop doc>.md | visual | n/a | docs updated |

## Self-Verification Checklist

- [ ] Builds/vets/gofmt clean; pins green; e2e hermetic (fake binary only)
- [ ] Harvest NEVER fails a turn (timeout/fallback pin)
- [ ] Disabled => no subscriber, no exec, importance map empty =>
      selection byte-identical to 05-only behavior
- [ ] Instrumentation-not-turn discipline: harvest exec makes NO llm_calls
      ledger rows, no resolver contact (pin if cheap; else code review)
- [ ] Gate edits absent; deadcode clean

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail; 3. Deviations; 4. The JSON
contract as landed (exact keys).

## Review Checklist (For Review Agent)

- [ ] C8 seam consumed as-is (no signature changes)
- [ ] Replace-discard proven (rapid terminals -> newest wins)
- [ ] Store bounded; nil-guards everywhere
- [ ] No new Go module dependencies (exec-based; stdlib only)

Output: APPROVED or specific gaps with file + line references.

## Notes

- Model/binary are CONFIG the user fills (Q1 open) — validation errors
  surface at enable-time, not boot-fatal.
- The harvest replay uses the RENDERED turn (post-selection) — block
  indices align with selection output indices; document the alignment.
