# Haru Config Schema - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> The gate tests ALREADY EXIST and are committed (internal/config/
> haru_schema_test.go, internal/voicechild/keys_haru_test.go). Your job:
> make them pass. Do NOT delete, skip, weaken, or rewrite any gate test
> (report suspected-wrong gate tests to the orchestrator instead). Do NOT
> commit - the orchestrator handles all git operations after review. Do
> NOT use read_file on existing source files - explore with search_files
> or terminal cat. After writing a file, do NOT read it back - write once
> and stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** ../master.md (Contracts CH1, CH2)
- **Scope:** voice.haru config blocks + employee tri-state + KeysFrame selectors
- **Dependencies:** 00T gate (committed)
- **Estimated Context:** ~55K
- **Concurrency Group:** B

## Goal

Add the additive config surface: `voice.haru` block, `haru` tri-state on
employee rows, and the six CH2 keys selectors. Zero-value behavior is the
invariant: a config without a haru block and a keys frame without haru
selectors behave byte-identically to today.

## Context

- internal/config/schema.go (7126 lines) - VoiceConfig at 6268,
  EmployeeLegConfig at 6673, normalization at 6462; follow the existing
  comment conventions (every field carries its rationale + default)
- internal/voicechild/keys.go (435 lines) - KeysFrame at 31, omni
  selectors at 48-53 (COPY this shape exactly), String()/LogValue at
  145-175 (extend, keep redaction discipline)
- gendoc convention: `//gendoc:example` blocks exist for documented fields

## Verified Anchors

- internal/config/schema.go:6268 - VoiceConfig struct fields block
- internal/config/schema.go:6673 - EmployeeLegConfig (FreshSession *bool tri-state precedent)
- internal/config/schema.go:6462-6470 - normalization loop pattern (employee rows)
- internal/voicechild/keys.go:48-53 - OmniVendor omitempty selector block
- internal/voicechild/keys.go:145-175 - String()/LogValue() redaction

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
internal/config/schema.go:
  type VoiceHaruConfig struct { ... }   // CH1 verbatim
  type HaruCardConfig struct { ... }    // CH1 verbatim
  VoiceConfig.Haru VoiceHaruConfig      // json:"haru" toml:"haru"
  EmployeeLegConfig.Haru *bool          // json:"haru" toml:"haru" (tri-state)
  normalization: BasePort default 8100, MaxInstances default 1,
  MaxSeconds default 600, MaxDuckFrames default 130, InjectMode default
  "speaker_mix", Card.Language default "en" - applied ONLY when
  Haru.Enabled, in the existing normalize pass (6462 area pattern)
internal/voicechild/keys.go:
  KeysFrame.HaruAddr/HaruVoiceRef/HaruCard/HaruTemperature/
  HaruMaxDuckFrames/HaruInjectMode   // CH2 verbatim omitempty tags
  String()/LogValue() extended: host:port visible; voice-ref path and
  card blob NEVER rendered (redaction: render "haru_card:<n-charsets>" style presence marker)
```

### What This Leaf Consumes

- [Gate tests] internal/config/haru_schema_test.go, internal/voicechild/keys_haru_test.go - committed by orchestrator

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add VoiceHaruConfig + HaruCardConfig with CH1-verbatim tags/comments (cite spike facts in comments: 130-frame cap, 0.6 temp, 8091 collision note on BasePort default) | Modify: internal/config/schema.go | `go test ./internal/config/ -run TestVoiceHaru` | gate RED | gate GREEN | Given the types; When gate decodes a full haru block; Then all fields/tags match |
| T2 | Add VoiceConfig.Haru + EmployeeLegConfig.Haru *bool; wire normalization defaults (only-when-enabled) | Modify: internal/config/schema.go | `go test ./internal/config/ -run 'TestVoiceHaru|TestEmployeeHaru'` | fields undefined | tri-state + defaults GREEN | Given absent block; When decode; Then zero-value keeps Haru.Enabled=false and NO defaults materialize |
| T3 | Add CH2 selectors to KeysFrame; extend String()/LogValue() with haru redaction | Modify: internal/voicechild/keys.go | `go test ./internal/voicechild/ -run TestKeysHaru` | fields undefined | selector + redaction gates GREEN | Given selectors; When String(); Then host:port present, path/card absent |
| T4 | Verify absent-selector invariant: run the full keys tests; confirm the byte-identical pin holds (no haru_* keys on zero value) | Modify: none (verification task) | `go test ./internal/voicechild/ -run TestKeysHaruAbsentInvariant && go build ./...` | n/a | invariant GREEN; whole repo builds | Given zero-value frame; When marshal; Then JSON has no haru keys |

## Self-Verification Checklist

- [ ] All gate tests GREEN: `go test ./internal/config/ ./internal/voicechild/`
- [ ] Gate test files UNTOUCHED (`git diff --stat` shows schema.go + keys.go only)
- [ ] Zero-value invariant: no haru keys in marshaled absent frames
- [ ] Comments cite spike facts + file:line precedents per repo convention
- [ ] gofmt clean; `go build ./...` GREEN; grep production callers of each new exported type (schema users compile)
- [ ] No TODOs, no debug artifacts, no line-number corruption

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** internal/config/schema.go, internal/voicechild/keys.go
2. **Verify command + output:** the gate runs (last 20 lines)
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] CH1/CH2 field-for-field identical to master contract (names, tags, defaults)
- [ ] Gate tests untouched and GREEN
- [ ] Redaction: no wav path or card JSON in String()/LogValue()
- [ ] Absent-selector invariant holds; old-config decode unchanged
- [ ] gofmt; no unused code (U1000); comments cite anchors

Output: APPROVED or specific gaps with file + line references.

## Notes

- The normalization "only-when-enabled" rule matters: defaults must not
  materialize on configs that never enable haru (keeps gendoc honest and
  the config diff-free for non-users).
- Do NOT wire the daemon emitter here (05 owns voice_keys.go).
