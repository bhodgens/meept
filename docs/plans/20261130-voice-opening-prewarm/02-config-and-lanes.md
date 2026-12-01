# Config and Opening Lane - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf. The
> gate tests ALREADY EXIST and are committed
> (`internal/config/voice_opening_gate_test.go`,
> `internal/voice/lanes_opening_gate_test.go`). Your job: make them pass. Do
> NOT delete, skip, weaken, or rewrite any gate test. Do NOT commit - the
> orchestrator handles all git operations after review. Do NOT use read_file on
> existing source files; explore with `search_files` or `grep`. After writing a
> file, do NOT read it back.

## Meta

- **Parent:** ../master.md (Contract CP2)
- **Scope:** the whole config surface for this tree plus the `opening` lane in `VoiceLanes`
- **Dependencies:** 00T gate (committed)
- **Estimated Context:** ~60K
- **Concurrency Group:** B

## Goal

Add the additive config surface so every later leaf consumes keys instead of
defining them: `voice.opening`, `voice.inbound`, `voice.clip_store`, and the
per-employee opening overrides. Then resolve those into an `opening` lane on
the existing ladder.

This leaf is the ONLY writer of `internal/config/schema.go` for the whole
tree. Later leaves that want a key must ask the orchestrator.

## Context

- `internal/config/schema.go` - `VoiceConfig` (around line 6268 per the haru
  tree), `EmployeeLegConfig` (around 6673, the `FreshSession *bool` tri-state
  precedent), and the normalization pass (around 6462). Follow the existing
  comment convention: every field carries its rationale and default.
- `internal/voice/lanes.go` - `VoiceLanes(cfg, employeeID)` and `PickLine`.
  The ladder is row list > row scalar > global list > global scalar > default,
  and a list counts as SET only when non-empty.
- Config is JSON5 (and TOML-tagged). Every new field needs both tags.

## Verified Anchors

- `internal/config/schema.go:6066-6069` - the `GreetingLine` field comment style.
- `internal/config/schema.go:6268` - `VoiceConfig` field block (verify the line; it may have moved).
- `internal/config/schema.go:6673` - `EmployeeLegConfig`, tri-state pointer precedent.
- `internal/voice/lanes.go` - ladder implementation and `PickLine` cursor.
- `internal/voice/AGENTS.md:1053-1065` - lane ladder contract and the "list set = non-empty" rule.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// schema.go - CP2 verbatim
type VoiceOpeningConfig struct {
    Enabled  bool                `json:"enabled"  toml:"enabled"`
    Lines    []string            `json:"lines"    toml:"lines"`
    Branches map[string][]string `json:"branches" toml:"branches"`
    Generate bool                `json:"generate" toml:"generate"`
    Variants int                 `json:"variants" toml:"variants"`
    BudgetMs int                 `json:"budget_ms" toml:"budget_ms"`
    Class    string              `json:"class"    toml:"class"`
}
type VoiceInboundConfig struct {
    AnswerHoldMs int      `json:"answer_hold_ms"        toml:"answer_hold_ms"`
    Personalized bool     `json:"personalized_greeting" toml:"personalized_greeting"`
    KnownLines   []string `json:"known_caller_lines"    toml:"known_caller_lines"`
}
type VoiceClipStoreConfig struct {
    MaxKeyed        int `json:"max_keyed"         toml:"max_keyed"`
    EphemeralTTLMin int `json:"ephemeral_ttl_min" toml:"ephemeral_ttl_min"`
}
// VoiceConfig gains Opening, Inbound, ClipStore.
// EmployeeLegConfig gains OpeningLines []string and Opening *bool.

// lanes.go
// VoiceLanes() gains a lane named "opening". Resolution source order:
//   row OpeningLines (non-empty) > row scalar "OPENING"? -> see Notes
//   > voice.opening.lines (non-empty) > default nil (lane disabled).
// The opening lane is ENABLED only when voice.opening.enabled is true AND at
// least one resolved pool is non-empty.
// OpeningLanes resolves the class-keyed pools: Branches entries win per class,
// then the row opening_lines, then voice.opening.lines, held under the "" key
// as the class-agnostic fallback.
func OpeningLanes(cfg *config.VoiceConfig, employeeID string) map[string][]string
```

### What This Leaf Consumes

- [Gate tests] `internal/config/voice_opening_gate_test.go`,
  `internal/voice/lanes_opening_gate_test.go`, committed by the orchestrator

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Add `VoiceOpeningConfig` (including `Branches`), `VoiceInboundConfig`, `VoiceClipStoreConfig` and the three `VoiceConfig` fields with CP2 tags exactly. | Modify: internal/config/schema.go | `go test ./internal/config/ -run TestVoiceOpening` | types missing | GREEN |
| T2 | Add defaults in the normalize pass, materialized ONLY when the owning block is enabled (or, for clip_store, when any of its fields is non-zero): variants default 3 clamped 1..5, class default "ephemeral" (accept only "ephemeral"\|"keyed"\|"persistent", else default + WARN once), max_keyed default 500, ephemeral_ttl_min default 60. A config without these blocks must be byte-identical after normalize. | Modify: internal/config/schema.go | `go test ./internal/config/ -run TestVoiceOpening` | no defaults | GREEN |
| T3 | Add `EmployeeLegConfig.OpeningLines` and `EmployeeLegConfig.Opening *bool` (tri-state; nil inherits) plus their normalization (no defaults materialized on nil). | Modify: internal/config/schema.go | `go test ./internal/config/ -run 'TestVoiceOpening\|TestEmployeeOpening'` | fields missing | GREEN |
| T4 | Implement `OpeningLanes` (class-keyed map, `""` fallback, row overrides) without disturbing `VoiceLanes`. Do not change any existing lane's resolution. | Modify: internal/voice/lanes.go | `go test ./internal/voice/ -run TestVoiceLanesOpening` | lane missing | GREEN |
| T5 | Verify zero-value legacy: run the full config and voice suites and confirm no existing default shifted. | Verify only | `go test ./internal/config/ ./internal/voice/` | n/a | full packages GREEN |

## Self-Verification Checklist

- [ ] `go test ./internal/config/ ./internal/voice/` GREEN
- [ ] Gate tests untouched (`git diff --stat` lists schema.go and lanes.go only)
- [ ] Absent blocks leave the normalized config identical to base (assert by test, not by eye)
- [ ] No default materializes for a disabled block
- [ ] Every new field carries a comment with rationale plus default
- [ ] gofmt clean; `go build ./...` GREEN; no TODOs

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** internal/config/schema.go, internal/voice/lanes.go
2. **Verify command + output:** config and voice package runs (last 20 lines)
3. **Deviations:** none / list

## Review Checklist (For Review Agent)

- [ ] CP2 field-for-field identical (names, both tags, defaults, clamping)
- [ ] Existing lane resolution untouched; only the opening lane is new
- [ ] Tri-state semantics: nil inherits, false disables, true enables
- [ ] `Class` accepts only the three CP1 constants
- [ ] Gate tests untouched and GREEN
- [ ] No other package reads config directly for these keys (grep)

Output: APPROVED or specific gaps with file + line references.

## Notes

- The CP2 contract intentionally has no "row scalar" rung for opening: the
  per-employee source is a list (`opening_lines`) or the tri-state switch. If
  the gate test expects a scalar rung, report the mismatch instead of
  inventing a field.
- Do NOT wire consumers (leaves 03/05/07/08 do that). Do NOT add a TUI row
  (leaf 09).
- JSON5 allows comments; add a one-line example comment above each new block
  in the generated config docs only if a neighbouring field does the same.

## Dispatch Addendum (2026-12-01, orchestrator)

Phase-0 gate tests landed first and pin more precisely than this leaf text.
These rulings are binding and supersede the text above where they conflict.

1. A1: the opening lane is NOT on `VoiceLanes()` (which returns `[]LaneLine`).
   Implement `const LaneOpening = "opening"` and
   `func VoiceOpeningLanes(cfg *config.VoiceConfig, employeeID string) map[string][]string`.
   The gate test names both symbols exactly.
2. A2: `VoiceClipStoreConfig` has no `Enabled` flag. Do not add one. Pass
   zero values through; clamp negatives to 0. The default sentinels (500 / 60
   minutes) belong to `clipstore.SweepPolicy` at the call site.
3. A8: add `Persona` and `Goal` string fields to `VoiceOpeningConfig` (CP2
   updated). Empty means "none"; compose handles the empty case.
4. `""` is a pool key only (class-agnostic fallback). A classifier returning
   `""` means "no class", handled by leaf 03, not by the resolver.
