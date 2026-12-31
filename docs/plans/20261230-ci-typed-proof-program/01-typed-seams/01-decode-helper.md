# Strictjson Decode Helper (C1) - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The gate test
> `internal/strictjson/strictjson_gate_test.go` is committed with
> `//go:build gate_pending`; your SANCTIONED DIFF deletes ONLY that tag line
> (line 1). Do NOT delete, skip, weaken, or rewrite any gate assertion - report
> suspected-wrong gate tests to the orchestrator. Do NOT commit. Do NOT run git
> add. Do NOT use read_file on existing source; explore with search_files /
> terminal cat. After writing a file, do NOT read it back - write once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement `internal/strictjson` (master C1): `Mode`, `Policy`,
  `Decode`, `UnknownFieldsError`, with `MEEPT_STRICT_DECODE` env override;
  delete the gate_pending tag from its gate test.
- **Dependencies:** 00T-gate-tests (TESTS_VALIDATED)
- **Estimated Context:** 60K
- **Budget:** wall [30m] | tool calls [100] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

Give every seam in this program one decode entrypoint with an explicit
unknown-field policy: `Lenient` (today's behavior), `Warn` (decode succeeds,
unknown top-level keys returned and logged), `Strict` (unknown key rejected with
`*UnknownFieldsError`). `Policy(seam)` resolves the per-seam mode from the built-in
table (all `Warn`) overridden by `MEEPT_STRICT_DECODE`.

## Context

- Stdlib only: `encoding/json`, `bytes`, `errors`, `log/slog`, `os`, `sort`,
  `strings`, `reflect` as needed.
- Gate test asserts: `unknown == nil` in Lenient; `unknown == ["extra"]` in
  Warn; `*UnknownFieldsError{Fields:["extra"]}` and `v` untouched in Strict;
  `Policy` env matrix `off|warn|strict|""` -> `Lenient|Warn|Strict|Warn`.
- `Policy` must read the env at CALL time (tests use `t.Setenv` after package
  init; no caching).

## Verified Anchors

- `internal/strictjson/doc.go` - package scaffold created by 00T (package name `strictjson`).
- `internal/strictjson/strictjson_gate_test.go:1` - `//go:build gate_pending` (your sanctioned diff deletes this line only).
- `internal/rpc/server.go:84` - `type Handler func(ctx context.Context, params json.RawMessage) (any, error)` - consumer signature (params bytes are what `Decode` receives).
- `internal/config/json5_loader.go:56` - `json.Unmarshal(stdJSON, v)` - shape the Warn path must remain compatible with (tolerant config load).

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/strictjson/strictjson.go
package strictjson

type Mode int

const (
	Lenient Mode = iota
	Warn
	Strict
)

func Policy(seam string) Mode
func Decode(data []byte, v any, mode Mode) (unknown []string, err error)

type UnknownFieldsError struct{ Fields []string }

func (e *UnknownFieldsError) Error() string
```

Exact semantics (freeze):
- `Decode` `Lenient`: `json.Unmarshal(data, v)`; `unknown == nil`.
- `Decode` `Warn`: detect unknown TOP-LEVEL object keys of `v` (compare the
  JSON object keys against `v`'s struct json field names, honoring embedded
  structs and `json:"-"`), decode with `json.Unmarshal` (error returned if
  decode fails), emit one `slog.Warn` per unknown key naming the key, return
  the sorted key list. Nested unknown keys are NOT reported in Warn (documented
  in the package doc).
- `Decode` `Strict`: `json.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields()`;
  on an unknown-field error return `*UnknownFieldsError{Fields: []string{name}}`
  with `v` untouched (decode into a fresh value of the same type then assign, or
  decode first and only assign on success). Non-object or non-struct targets
  behave like `Lenient`.
- `Policy(seam)`: `os.Getenv("MEEPT_STRICT_DECODE")` at call time: `off` ->
  `Lenient`, `warn` -> `Warn`, `strict` -> `Strict`; empty/unset -> seam table
  lookup, default `Warn`. The seam table declares every C2 id (master) mapped to
  `Warn` so no id is unknown.
- `UnknownFieldsError.Error()`: `"unknown fields: " + strings.Join(e.Fields, ", ")`.

### What This Leaf Consumes

- None besides the C1 contract itself (stdlib only).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Implement modes, error type and Policy | Create: `internal/strictjson/strictjson.go` | `go test ./internal/strictjson/ -run TestStrictjson -p 2` (gate test still excluded until T2) then T2 | (gate test excluded by tag) | package builds; `go vet ./internal/strictjson/` clean | Given the C1 signatures; When compiled by seam leaves; Then names/semantics match exactly |
| T2 | Lift the gate tag (sanctioned diff) | Modify: `internal/strictjson/strictjson_gate_test.go:1` (delete only the `//go:build gate_pending` line) | `go test ./internal/strictjson/ -run 'TestStrictjson_Modes\|TestStrictjson_PolicyEnv' -p 2` | n/a (the gate test now runs) | both gate tests PASS | Given the gate matrix; When run; Then all modes and env values pass |
| T3 | Add edge pin tests (non-gate additions allowed) | Modify/Append: `internal/strictjson/strictjson_edge_test.go` (new) | `go test ./internal/strictjson/ -p 2` | new tests written RED first | PASS | Given input with unknown key in a NESTED object; When Warn; Then unknown == nil (documented limitation) and decode succeeds; Given Strict with two unknown keys; Then Fields has exactly one entry (first unknown) |

Step order: write T3 failing edge tests first, then implement T1 minimally,
then T2 to turn the committed gate test green, re-run T3.

**Implementation hints (not code to copy blindly):** for Warn top-level key
detection unmarshal `data` into `map[string]json.RawMessage`; reflect over
`v` (pointer to struct) collecting field json names; treat keys not in the set
as unknown; skip this detection when the target is not a struct or data is not
a JSON object.

## Self-Verification Checklist

- [ ] All tasks implemented and `go test ./internal/strictjson/ -p 2` green
- [ ] C1 signatures match master verbatim (names, order of returns, error text)
- [ ] Only `internal/strictjson/strictjson.go` (create), `strictjson_edge_test.go` (create), `strictjson_gate_test.go` (delete tag line only) touched
- [ ] No `map[string]any` API exposed; no new external dependency
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** `go test ./internal/strictjson/ -p 2`; last 20 lines
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] C1 exact: `Lenient/Warn/Strict`, `Policy`, `Decode` return order, `UnknownFieldsError.Fields`, Error() text
- [ ] `Policy` reads env at call time; default Warn; seam table contains all C2 ids
- [ ] Strict decode does not partially apply (gate assertion `d.A == 0` holds)
- [ ] Gate test diff is exactly the tag-line deletion; assertions untouched
- [ ] No debug artifacts; gofmt clean; no git commit / git add run

Output: APPROVED or specific gaps with file:line.

## Notes

- Sibling leaves consume `Policy("<seam id>")` at the handler decode site, e.g.
  `strictjson.Decode(params, &p, strictjson.Policy("rpc.epistemic"))`.
- Warn's top-level-only limitation is intentional (cheap, deterministic); note
  it in the package doc so 05/02 does not over-claim.
