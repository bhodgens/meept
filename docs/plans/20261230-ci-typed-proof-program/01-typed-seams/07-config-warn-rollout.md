# Config Warn-Mode Unknown-Key Report - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. The gate test
> `internal/config/strict_config_gate_test.go` (TestUnknownKeysWarn) is committed
> and FAILS RED; make it pass. Do NOT delete, skip, weaken, or rewrite any gate
> assertion. Do NOT commit. Do NOT run git add. Do NOT use read_file on existing
> source; explore with search_files / terminal cat. After writing a file, do NOT
> read it back - write once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Route config JSON5 decode through `strictjson` with the
  `config.load` seam in `Warn` mode only: unknown top-level keys are logged,
  never rejected; issue #195 tolerance pins stay untouched.
- **Dependencies:** 01-decode-helper (C1 committed)
- **Estimated Context:** 70K
- **Budget:** wall [25m] | tool calls [90] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** E

## Goal

Operators keep working configs across upgrades: config loading MUST NOT reject
unknown keys (`internal/config/config_test.go:473-481`, issue #195;
`internal/config/schema_workflow.go:350-354`). The honest seam improvement is a
`Warn` report: decode via `strictjson.Decode(stdJSON, v, strictjson.Policy("config.load"))`
so unknown top-level keys are logged once by the helper, while `Lenient` stays
reachable with `MEEPT_STRICT_DECODE=off` and `Strict` is never enabled for this
seam (documented).

## Context

- Decode choke points: `internal/config/json5_loader.go:56` (`LoadJSON5`) and
  `:573` (`LoadJSON5Bytes`), both `json.Unmarshal(stdJSON, v)`.
- `wrapJSONUnmarshalError` (`:464`) renders decode errors; keep using it for
  parse failures.
- Config warnings use bare `slog.Warn` (captured in tests as in
  `internal/config/workflow_knob_test.go:40-50`).
- Warn mode reports TOP-LEVEL unknown keys only (C1 limitation); nested removed
  knobs like `projects.fence_enabled` stay silent — that is the issue #195
  expectation. Say so in the helper's doc comment.

## Verified Anchors

- `internal/config/json5_loader.go:16-57` - `LoadJSON5` (`json.Unmarshal` at :56).
- `internal/config/json5_loader.go:563-575` - `LoadJSON5Bytes` (`json.Unmarshal` at :573).
- `internal/config/config_test.go:473-495` - issue #195 tolerant-load pin (must stay green).
- `internal/config/schema_workflow.go:350-354` - comment: no DisallowUnknownFields on JSON5/TOML paths.
- `internal/config/workflow_knob_test.go:40-50` - slog capture pattern.
- `internal/strictjson/strictjson.go` - C1 helper (`Policy`, `Decode`, `Warn`).
- `internal/config/strict_config_gate_test.go` - gate test (must pass untouched).

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/config/unknown_keys.go (new, unexported)
// decodeConfigJSON decodes stdJSON into v through strictjson with seam
// "config.load". Warn logs unknown top-level keys; it never rejects them.
func decodeConfigJSON(stdJSON []byte, v any) error
```

### What This Leaf Consumes

- [C1 strictjson] - `Decode`, `Policy`; seam id `config.load`.
- [B1-2 seam map] - this leaf owns `internal/config/json5_loader.go` and
  `internal/config/unknown_keys.go` (new) only.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add decode wrapper | Create: `internal/config/unknown_keys.go` | `go build ./internal/config/` | n/a | builds | Given bytes + target; When `decodeConfigJSON` runs; Then it calls `strictjson.Decode(stdJSON, v, strictjson.Policy("config.load"))` and returns the error unchanged |
| T2 | Route both loaders through the wrapper | Modify: `internal/config/json5_loader.go:56, :573` | `go test ./internal/config/ -run 'TestUnknownKeysWarn\|TestProjectsFenceKnobRemoved_Issue195\|TestLoadJSON5' -p 2` | gate test fails before T2 (no warn log) | gate test PASSES; #195 pin unchanged and green | Given a config with `bogus_knob`; When loaded with default env; Then error nil and a slog warning names `bogus_knob`; Given `MEEPT_STRICT_DECODE=off`; Then no warning, still nil error |
| T3 | Pin tolerance under every env value | Append to: `internal/config/strict_config_gate_test.go`? NO - gate file is frozen. Create `internal/config/config_tolerance_test.go` | `go test ./internal/config/ -run 'TestConfigTolerance_StrictNeverRejects' -p 2` | new test RED first | PASS | Given `MEEPT_STRICT_DECODE=strict` and a config with `projects.fence_enabled` + `bogus_knob`; When `LoadJSON5` runs; Then error is nil (config.load never rejects) |

## Self-Verification Checklist

- [ ] `go test ./internal/config/ -run 'TestUnknownKeysWarn|TestProjectsFenceKnobRemoved_Issue195|TestConfigTolerance' -p 2` green
- [ ] `go test ./internal/config/ -p 2` green
- [ ] Only `internal/config/json5_loader.go`, `internal/config/unknown_keys.go`, `internal/config/config_tolerance_test.go` touched; gate test untouched
- [ ] TOML loader path unchanged (only JSON5 decode sites)
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Only `:56` and `:573` decode call sites changed; error wrapping preserved (`wrapJSONUnmarshalError` on parse failures)
- [ ] `config.load` never rejects under any env value (tolerance test + #195 pin)
- [ ] Warn logs unknown top-level keys only; comment documents the nested-key limitation
- [ ] Gate test file untouched and passing; no debug artifacts; gofmt clean

Output: APPROVED or specific gaps with file:line.

## Notes

- TOML config path is out of scope (no typed unknown-key detection there yet).
- If any existing config test captures slog and becomes noisy, do NOT change the
  test: report it to the orchestrator (delta protocol).
