# Config + Keys Wire: caller_hot_hold_ms - Implementation Leaf (01-turn-boundary)

> **For the implementing agent:** You are the implementer for this leaf.
> The branch gate tests already exist and are committed — make your scope's
> rows pass (F3). Implement ALL tasks below using TDD. Do NOT delete, skip,
> weaken, or rewrite any gate test (report suspected-wrong gate tests to the
> orchestrator). **Do NOT commit** — the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files —
> explore with search_files or terminal cat. After writing a file, do NOT
> read it back — write once and stop. Report what you built, files touched,
> and any deviations.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** Carry `voice.caller_hot_hold_ms` (default 300, 0 = off) from
  config through the C1 keys wire to the child as `KeysFrame.CallerHotMs`.
  Wire only — the child stays behavior-inert at 0 until the 01 leaf binds it.
- **Dependencies:** 00T-gate-tests.md (TESTS_VALIDATED)
- **Estimated Context:** ~65K
- **Concurrency Group:** B (runs BEFORE 01-child-caller-hot-hold.md — inert
  wire lands first; shape decision recorded in root master Notes)

## Goal

Add the config field, its DefaultConfig entry, the per-agent employee_leg
override resolution mirror of turn_confirm_ms's shape, and the additive
`caller_hot_ms` keys-wire field (daemon emit + child decode), so the 01
leaf can read `p.callerHotMs` with 0 = legacy = today's bytes.

## Context

The keys line is the daemon→child C1 config channel; it already carries
`turn_confirm_ms`, `min_turn_words`, `exempt_phrases`, `energy_gate`
etc., all with the absent = legacy convention. Follow that convention
exactly: additive field, old child ignores it, absent on an old daemon line
decodes 0 (gate off = today's byte-identical dispatch).

- internal/config/schema.go — VoiceConfig :5988; DefaultConfig voice block
  :~5446 (TurnConfirmMs: 900); employee_leg override struct ~6524
  (TurnConfirmMs *int precedent) and the <0-clamp area ~6367.
- internal/daemon/voice_keys.go — keysWire :40; emit site kw := keysWire{...}
  :~192; per-agent resolution `ac.TurnConfirmMs` :~207.
- internal/voicechild/keys.go — KeysFrame :31; decode/apply site
  p.exemptPhrases = k.ExemptPhrases :~262 (pattern: apply in handleKeysFrame).
- Config docs: docs/workflows/voice-sidecar.md + docs/agents/configuration.md
  (feature needs doc update, AGENTS.md UI/feature rule).

## Verified Anchors

- internal/config/schema.go:5988 — `type VoiceConfig struct`
- internal/config/schema.go:5446 — DefaultConfig `TurnConfirmMs: 900,`
- internal/config/schema.go:6524-6526 — employee_leg `TurnConfirmMs *int` override shape
- internal/daemon/voice_keys.go:40 — `type keysWire struct`
- internal/daemon/voice_keys.go:192-215 — `kw := keysWire{ ... TurnConfirmMs: ac.TurnConfirmMs, ...}`
- internal/voicechild/keys.go:31 — `type KeysFrame struct`
- internal/voicechild/keys.go:262-263 — keys-apply site into the pipeline

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/config/schema.go
CallerHotHoldMs int   `json:"caller_hot_hold_ms" toml:"caller_hot_hold_ms"` // VoiceConfig; default 300
// internal/daemon/voice_keys.go keysWire
CallerHotMs int `json:"caller_hot_ms,omitempty"` // 0/absent = off (legacy)
// internal/voicechild/keys.go KeysFrame
CallerHotMs int // absent on wire decodes 0 = off
```

### What This Leaf Consumes

- CT4 config schema sites — `type VoiceConfig struct` (schema.go:5988), DefaultConfig block (~5446)
- CT3 keys wire — keysWire (voice_keys.go:40, emit :192) + KeysFrame (keys.go:31)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Config field + default 300 + negative clamp to 0 | Modify: internal/config/schema.go (VoiceConfig ~6048 area, DefaultConfig ~5446, clamp ~6367 area); Test: existing config test file or new schema caller-hot test | `go test ./internal/config/ -run CallerHot -count=1` | FAIL: field absent (compile) | PASS | Given DefaultConfig; When loaded; Then voice.caller_hot_hold_ms == 300; explicit 0 stays 0; negative clamps 0 |
| T2 | keysWire emit (additive omitempty, resolved per-agent row>global) | Modify: internal/daemon/voice_keys.go (~40 struct, ~192 emit) | `go test ./internal/daemon/ -run Keys.*CallerHot -count=1` | FAIL: no field | PASS | Given config 300 (or employee_leg row 500); When keys built; Then JSON carries caller_hot_ms; 0 omits (byte-identical legacy line) |
| T3 | child KeysFrame decode + apply to pipeline.callerHotMs | Modify: internal/voicechild/keys.go (~31 struct, ~262 apply) | `go test ./internal/voicechild/ -run CallerHot -count=1` (F3 rows) | FAIL: CallerHotMs undefined | PASS | Given keys frame with/without caller_hot_ms; When decoded; Then p.callerHotMs == sent / 0; behavior UNCHANGED at this stage (inert until 01 leaf) |
| T4 | Docs: two config fields documented | Modify: docs/workflows/voice-sidecar.md, docs/agents/configuration.md | `make agents-check` | n/a (docs) | PASS | Given reader; Then field, default 300, 0=off documented next to turn_confirm_ms prose |

Worked example (T2): add to keysWire after MinTurnWords:

```go
// CallerHotMs is the caller-hot evidence-hold window (ms) for the
// C1 barge-in-final dispatch (plan 20261128-voice-turn-streaming
// branch 01, CT3): config voice.caller_hot_hold_ms (default 300);
// 0/absent = gate OFF, dispatch is byte-identical to legacy. Additive
// omitempty: an old child ignores it; an old daemon line leaves the
// child on 0.
CallerHotMs int `json:"caller_hot_ms,omitempty"`
```

Emit `CallerHotMs: ac.CallerHotHoldMs` in the kw literal; resolve row>global
in the per-agent struct exactly like TurnConfirmMs's comment at :202-207.

## Self-Verification Checklist

- [ ] All tasks implemented and tests passing (F3 matrix rows GREEN)
- [ ] Interface contracts satisfied exactly (JSON key `caller_hot_ms`, field names as pinned)
- [ ] All files at exact specified paths
- [ ] Wire byte-identical when 0 (assert in T2 test with golden JSON)
- [ ] No behavior change in the dispatch path (that's the 01 leaf)
- [ ] No deviations (or documented)
- [ ] No scope creep; gofmt clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [every created/modified path]
2. **Verify command + output:** last 20 lines each
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Every task row implemented; gate F3 rows pass; other CallerHot rows may stay RED (01 not merged yet) — expected
- [ ] omitempty golden-JSON check present
- [ ] employee_leg override mirrors TurnConfirmMs clamp semantics
- [ ] No gate-test edits; no artifacts; no line-number corruption

## Notes

- Do NOT add the hold behavior here; reviewers reject scope creep into pipeline.go's dispatch block.
- If DefaultConfig has a golden-JSON/config-ui test that enumerates fields
  (configui round-trip precedent, commit 94dae29e1), update it in the same leaf.
