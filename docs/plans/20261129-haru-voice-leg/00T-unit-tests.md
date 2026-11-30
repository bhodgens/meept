# Haru Leg Unit Gate Tests - Test Leaf

> **For the implementing agent:** You are the TEST implementer for this
> leaf. Write tests ONLY. Do NOT write or modify implementation files.
> Tests must fail RED for missing-implementation reasons (missing symbols,
> missing config fields) - never for syntax errors. Do NOT commit - the
> orchestrator handles all git operations. Do NOT use read_file on existing
> source files - explore with search_files or terminal cat. After writing
> a file, do NOT read it back - write once and stop. Report what you built,
> files touched, and the RED output.

## Meta

- **Parent:** ../master.md (Contracts CH1, CH2; Test Gate matrix F1, F2, F6-unit rows)
- **Scope:** Unit tests for config schema + keys-line selectors
- **Dependencies:** none (RED by design until 01 lands)
- **Estimated Context:** ~45K
- **Concurrency Group:** A

## Goal

Pin the additive config surface (CH1) and keys-line selectors (CH2) in
unit tests so leaf 01 cannot land with wrong defaults, wrong JSON tags, or
a keys-line behavior change for calls WITHOUT haru selectors. The
absent-selector byte-identical invariant (F6) is the most important test
in this file: it is the old-child/old-config safety guarantee.

## Context

- internal/config/schema.go - VoiceConfig (~line 6268), EmployeeLegConfig
  (~line 6673, has the FreshSession *bool tri-state precedent to copy),
  existing test patterns in internal/config/*_test.go
- internal/voicechild/keys.go (435 lines) - KeysFrame struct, String()/
  LogValue() redaction methods; existing selector tests:
  keys_smartturn_test.go, keys_rumble_selectors_test.go (COPY their shape)
- internal/daemon/voice_keys.go - the emitter; its test file shows how a
  keys line is built and asserted

## Verified Anchors

- internal/voicechild/keys.go:48-53 - OmniVendor omitempty tag pattern (copy for haru selectors)
- internal/config/schema.go:6673 - EmployeeLegConfig struct with FreshSession *bool tri-state
- internal/voice/dial.go:1164-1170 - leg constants (LegPhone/LegLocal/LegSignal)
- internal/voicechild/keys_smartturn_test.go - selector test shape to mirror

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
Test files only:
internal/config/haru_schema_test.go        - CH1 tests (F1)
internal/voicechild/keys_haru_test.go      - CH2 tests (F2, F6-unit)
```

### What This Leaf Consumes

- [CH1 config blocks] - VoiceHaruConfig, HaruCardConfig, EmployeeLegConfig.Haru *bool, VoiceConfig.Haru - master.md
- [CH2 keys selectors] - KeysFrame.HaruAddr/HaruVoiceRef/HaruCard/HaruTemperature/HaruMaxDuckFrames/HaruInjectMode - master.md

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | CH1 defaults test: zero-value VoiceConfig decodes with Haru.Enabled=false; JSON5 with a haru block decodes all fields incl. Card; BasePort default applied at normalization (8100) | Create: internal/config/haru_schema_test.go | `go test ./internal/config/ -run TestVoiceHaru` | VoiceHaruConfig undefined | compiles after 01; defaults assert | Given config JSON5 with voice.haru block; When decode; Then fields match CH1 tags and defaults |
| T2 | Employee tri-state: Haru *bool nil/true/false decode distinctly (FreshSession precedent) | Modify: internal/config/haru_schema_test.go | `go test ./internal/config/ -run TestEmployeeHaru` | field undefined | tri-state asserts | Given employee_leg row with haru absent/true/false; When decode; Then nil/true/false preserved |
| T3 | Keys selector presence test: setting HaruAddr+selectors round-trips through JSON marshal/unmarshal; omitempty drops empties | Create: internal/voicechild/keys_haru_test.go | `go test ./internal/voicechild/ -run TestKeysHaru` | KeysFrame fields undefined | round-trip asserts | Given KeysFrame with haru selectors set; When marshal+unmarshal; Then identical; zero-value omits all |
| T4 | Redaction test: String()/LogValue() show haru_addr host:port but NEVER a path or card content; shape mirrors omni_vendor handling | Modify: internal/voicechild/keys_haru_test.go | `go test ./internal/voicechild/ -run TestKeysHaruRedaction` | fields undefined | redaction asserts | Given selectors incl. a voice-ref path; When String(); Then no wav path, no card JSON appears |
| T5 | F6 cascade-invariant test: keys line JSON of a frame with zero haru selectors is BYTE-IDENTICAL to the pre-haru struct shape (marshal a reference literal) | Modify: internal/voicechild/keys_haru_test.go | `go test ./internal/voicechild/ -run TestKeysHaruAbsentInvariant` | fields undefined (absence trivially true today - assert the JSON shape pin) | byte-equal asserts | Given zero-value haru fields; When marshal; Then output has NO haru_* keys at all |

## Self-Verification Checklist

- [ ] Tests compile standalone (go vet ./internal/config/ ./internal/voicechild/) - failure is undefined-symbol only
- [ ] Run once: every test FAILS with undefined: VoiceHaruConfig / undefined: k.HaruAddr class errors
- [ ] No implementation files touched (`git status` shows test files only)
- [ ] No line-number corruption; no secrets; assertions on behavior not internals
- [ ] Tool-redaction corruption check: `grep -oE '\*{4}' <new-files>` returns 0

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created path
2. **Verify command + output:** the RED run (last 20 lines)
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Tests map to F1/F2/F6 matrix rows; no invented features
- [ ] Assertions behavioral (decoded values, JSON shapes), not tautologies
- [ ] RED for missing-implementation reasons only
- [ ] No gate-weakening possible (no impl files touched)

Output: APPROVED or specific gaps with file + line references.

## Notes

- The byte-identical invariant test (T5) is the anti-regression pin: if a
  later leaf changes zero-value marshaling, this test fails FIRST.
- Do not test daemon emission here (05's brief covers F8; its gate row is
  e2e_keysline_haru).
