# Typed-Decode Cost Benchmarks - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit. Do NOT run git add. Do NOT use
> read_file on existing source; explore with search_files / terminal cat. After
> writing a file, do NOT read it back - write once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Add Go benchmarks comparing `strictjson` decode modes (and typed
  struct decode) against `map[string]any` on the RPC param/response hot path,
  and record the numbers with a budget verdict in `docs/ci/typed-decode-cost.md`.
- **Dependencies:** 01/01-decode-helper (`internal/strictjson` C1 landed)
- **Estimated Context:** 65K
- **Budget:** wall [30m] | tool calls [90] | thinking [full]
- **Budget exceptions:** `go test -bench -count=5` (~3m) declared bounded
- **Concurrency Group:** C2

## Goal

Typed decode is not free: `Strict` uses a decoder with `DisallowUnknownFields`,
`Warn` does a second pass over top-level keys, `map[string]any` allocates maps.
Before promoting any seam from `Warn` to `Strict` (05/02 gate), the program needs
measured cost on the hot path, with a budget: ≤5% regression versus the
`map[string]any` baseline on the same payload, else the seam stays in `Warn`.

## Context

- C1 API: `internal/strictjson` — `Lenient`, `Warn`, `Strict`, `Decode`,
  `Policy`, `UnknownFieldsError`.
- Typical seam payloads: RPC params (e.g. `retainClaimParams` top-level string
  fields, `internal/rpc/epistemic.go:55-61`); response envelopes (`{"id": id}`,
  `internal/rpc/epistemic.go:80`).
- Run: `go test -run '^$' -bench . -benchmem -count=5 ./internal/strictjson/ ./internal/rpc/`.
- Reporting: `docs/ci/typed-decode-cost.md` with a table (benchmark | payload |
  ns/op | B/op | allocs/op | verdict), a budget line, and the exact command +
  go version + commit SHA. Numbers must be copied from real output; no estimates.

## Verified Anchors

- `internal/strictjson/strictjson.go` - C1 implementation (from leaf 01/01).
- `internal/rpc/epistemic.go:55-61` - `retainClaimParams` (typed param struct shape).
- `internal/rpc/epistemic.go:80` - `map[string]any{"id": id}` response shape.
- `docs/plans/20261230-ci-typed-proof-program/04-runner-economics/orchestrator.md` Q3 - ≤5% budget.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
internal/strictjson/decode_bench_test.go   # BenchmarkStrictjson_{Lenient,Warn,Strict}_Typed
                                           # BenchmarkStrictjson_MapAny_Baseline
internal/rpc/hotpath_bench_test.go         # BenchmarkRPC_HotPath_{Typed,MapAny}
docs/ci/typed-decode-cost.md               # measured table + budget verdict
```

### What This Leaf Consumes

- [C1 strictjson] - `Decode`, `Mode` constants.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | strictjson benchmarks | Create: `internal/strictjson/decode_bench_test.go` | `go test -run '^$' -bench BenchmarkStrictjson -benchmem -count=1 ./internal/strictjson/` | new bench RED first (compile) | runs; sub-benchmarks for Lenient/Warn/Strict typed vs MapAny baseline over a fixed 200-byte payload | Given the same payload; When benchmarked; Then typed Lenient/Strict decode and `map[string]any` decode are each measured ns/op + allocs/op |
| T2 | RPC hot-path benchmark | Create: `internal/rpc/hotpath_bench_test.go` | `go test -run '^$' -bench BenchmarkRPC_HotPath -benchmem -count=1 ./internal/rpc/` | new bench RED first | runs | Given a `retainClaim`-shaped params payload; When decoded into the typed struct via `strictjson` vs into `map[string]any` via `json.Unmarshal`; Then both measured; Given a `{id}` response; When marshalled from a struct vs a map; Then both measured |
| T3 | Record measured numbers + verdict | Create: `docs/ci/typed-decode-cost.md` | `go test -run '^$' -bench . -benchmem -count=5 ./internal/strictjson/ ./internal/rpc/` | n/a | table filled from the -count=5 run; verdict MET/UNMET against ≤5% | Given the numbers; When compared on the params-decode benchmark; Then verdict states the delta % typed-vs-map and whether the ≤5% budget holds; if UNMET, the doc says affected seams stay `Warn` |

Payload spec (to keep both sides identical): a JSON object with the
`retainClaimParams` keys (`text`, `premises` slice of 3, `source`, `confidence`,
`tags` slice of 2) plus one extra key to exercise Warn/Strict detection. Build
it as a package-level `[]byte` once; no `fmt` in the hot loop.

## Self-Verification Checklist

- [ ] `go test -run '^$' -bench . -benchmem -count=1 ./internal/strictjson/ ./internal/rpc/` runs clean
- [ ] Benchmark names stable; `b.ReportAllocs()` on each
- [ ] `docs/ci/typed-decode-cost.md` numbers match the captured output; includes
      command, go version (`go version`), commit SHA
- [ ] Only the three files created; no production code changed
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created path
2. **Verify command + output:** benchmark summary lines (ns/op, allocs/op)
3. **Verdict:** MET/UNMET + delta % for the params-decode pair
4. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Payload identical across typed/map benchmarks; no hidden setup inside the loop
- [ ] Numbers in the doc reproduce from the stated command (spot-check one row)
- [ ] Budget verdict explicit; UNMET keeps seams in `Warn` (no silent promotion)
- [ ] No production code changed; gofmt clean; no debug artifacts

Output: APPROVED or specific gaps with file:line.

## Notes

- `-count=5` takes a few minutes; the orchestrator accepts `-count=1` for the
  first pass and the full run for the recorded doc.
- If `internal/rpc` benchmarks need heavy fixtures, keep them fake-free: decode
  only, no daemon, no manager.
