# RPC Seam: epistemic + reasoning - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. The behavior gate `internal/rpc/strict_seam_gate_test.go`
> (TestStrictSeam_RetainClaimUnknownKey) is committed and FAILS RED; your
> SANCTIONED DIFF makes it pass by routing params through `strictjson`. Do NOT
> delete, skip, weaken, or rewrite any gate assertion. Do NOT commit. Do NOT run
> git add. Do NOT use read_file on existing source; explore with search_files /
> terminal cat. After writing a file, do NOT read it back - write once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Convert `internal/rpc/epistemic.go` and `internal/rpc/reasoning.go`:
  params decoded via `strictjson.Decode(..., strictjson.Policy("<seam>"))`,
  response `map[string]any` literals replaced by named response structs.
- **Dependencies:** 01-decode-helper (C1 committed); 00T gate tests
- **Estimated Context:** 80K
- **Budget:** wall [30m] | tool calls [110] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** C1

## Goal

Two seams: `rpc.epistemic` (`internal/rpc/epistemic.go`, 17 `map[string]any`
sites, 14 `json.Unmarshal` param decodes) and `rpc.reasoning`
(`internal/rpc/reasoning.go`, 11 map sites, 6 param decodes). Replace each
`json.Unmarshal(params, &x)` with
`if _, err := strictjson.Decode(params, &x, strictjson.Policy("<seam>")); err != nil { return nil, fmt.Errorf("invalid params: %w", err) }`
preserving the existing error prefix, and turn each response map literal into a
named struct with the identical JSON keys.

## Context

- Handler signature (unchanged): `internal/rpc/server.go:84`
  `type Handler func(ctx context.Context, params json.RawMessage) (any, error)`.
- Seam ids (master C2): `rpc.epistemic`, `rpc.reasoning`. Both default `Warn`.
- `handleListExpiredClaims` (`epistemic.go:288`) and the other conditional
  decodes (`epistemic.go:424, :483`) only decode when params are non-empty —
  preserve the enclosing condition exactly.
- Response payload keys are a wire contract for CLI/TUI/daemon callers: the
  struct tags must reproduce every key the map literal emitted, including
  `omitempty` behavior only where the literal omitted absent keys.

## Verified Anchors

- `internal/rpc/epistemic.go:55-61` - `type retainClaimParams struct` - param struct pattern already used.
- `internal/rpc/epistemic.go:66` - `if err := json.Unmarshal(params, &p); err != nil` - first decode to convert (14 sites in this file: 66, 97, 125, 150, 174, 195, 221, 236, 256, 288, 315, 393, 424, 483).
- `internal/rpc/epistemic.go:80` - `return map[string]any{"id": id}, nil` - repeated response shape (also :110, :136, :181).
- `internal/rpc/epistemic.go:157` - multi-key response map literal - convert to a named struct.
- `internal/rpc/epistemic.go:202` - response map literal - convert.
- `internal/rpc/reasoning.go:114-122` - `tiers := make([]map[string]any, ...)` -> `return map[string]any{"tiers": tiers}` - slice-of-struct + envelope struct.
- `internal/rpc/reasoning.go:272-289` - budgets response maps (:272, :284, :289) - convert.
- `internal/rpc/reasoning.go:146` - first param decode (6 sites: 146, 212, 323, 415, 462, 536).
- `internal/rpc/strict_seam_gate_test.go` - committed gate test; must pass without edits.
- `internal/strictjson/strictjson.go` - C1 helper (`Policy`, `Decode`).

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/rpc/epistemic.go (new, unexported)
type rpcIDResult struct{ ID string `json:"id"` }
// plus per-handler response structs with the exact keys of the replaced literals
// internal/rpc/reasoning.go (new, unexported)
type reasoningTier struct { ... } // keys matching :116-121
type reasoningTiersResult struct{ Tiers []reasoningTier `json:"tiers"` }
// plus per-handler response structs for :272, :284, :289
```

### What This Leaf Consumes

- [C1 strictjson] - `Decode(data []byte, v any, mode Mode) ([]string, error)`,
  `Policy(seam string) Mode`, seam ids `rpc.epistemic`, `rpc.reasoning`.
- [B1-1 gate convention] - gate test is edited only to pass RED (no edit allowed
  here; the gate file must NOT be modified by this leaf).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add a payload-pin test capturing current epistemic response keys | Create: `internal/rpc/epistemic_typed_pin_test.go` | `go test ./internal/rpc/ -run 'TestTypedPin_Epistemic' -p 2` | n/a (pin written green against current payloads, then must stay green) | PASS before and after conversion | Given each epistemic handler response marshalled; When compared to the pinned JSON keys; Then key sets are identical |
| T2 | Convert epistemic params decodes to strictjson | Modify: `internal/rpc/epistemic.go` (14 decode sites) | `go test ./internal/rpc/ -run 'TestStrictSeam_RetainClaimUnknownKey\|TestTypedPin_Epistemic' -p 2` | gate test fails before T2 (strict env ignored) | gate test PASSES; pin test still green | Given `MEEPT_STRICT_DECODE=strict` and params with an extra key; When `memory.retainClaim` runs; Then error contains `unknown fields`; Given default env; Then ignores the extra key |
| T3 | Convert epistemic response maps to structs | Modify: `internal/rpc/epistemic.go` (map literals) | `go test ./internal/rpc/ -run 'TestTypedPin_Epistemic' -p 2` | n/a (pin) | PASS; `grep -c 'map\[string\]any' internal/rpc/epistemic.go` == 0 | Given a response from each handler; When marshalled; Then JSON equals the pin |
| T4 | Convert reasoning params + responses | Modify: `internal/rpc/reasoning.go` (6 decode sites, 11 map sites) | `go test ./internal/rpc/ -run 'TestTypedPin_Reasoning\|TestReasoning' -p 2` | new reasoning pin test authored RED first | PASS; `grep -c 'map\[string\]any' internal/rpc/reasoning.go` == 0 | Given `handleListTiers`; When called; Then returns `{"tiers":[{...}]}` with the same keys as `:116-122` |

Order: T1 pin green first; T2 makes the committed gate test pass; T3/T4 keep the
pins green and zero out `map[string]any` in both files.

**T1/T4 pin pattern:** call the handler through a live server
(`New(&Config{...}, nil, slog.Default())` + `Register*` + `CallMethod`) or call
the method directly where the handler needs no server; `json.Marshal` the
returned value and compare the key set (sorted keys) to a literal in the test.
Never assert Go types; assert wire keys.

## Self-Verification Checklist

- [ ] `go test ./internal/rpc/ -run 'TestStrictSeam_RetainClaimUnknownKey|TestTypedPin' -p 2` green
- [ ] `go test ./internal/rpc/ -p 2` green (no regressions in other rpc tests)
- [ ] `grep -c 'map\[string\]any' internal/rpc/epistemic.go internal/rpc/reasoning.go` == 0 each
- [ ] Only `internal/rpc/epistemic.go`, `internal/rpc/reasoning.go`, and the new pin test file touched; gate test untouched
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Every `json.Unmarshal(params, ...)` replaced with `strictjson.Decode` + `Policy("<seam>")`; error prefix `invalid params:` preserved
- [ ] Conditional decodes keep their enclosing condition
- [ ] Struct JSON tags reproduce every map-literal key exactly (pin test proves it)
- [ ] Gate test file untouched; gate test passes
- [ ] `map[string]any` count 0 in both files; no debug artifacts; gofmt clean

Output: APPROVED or specific gaps with file:line.

## Notes

- If a handler's response must stay `map[string]any` for a documented reason
  (dynamic keys from user data), leave it and list the site in the report; the
  branch-02 baseline will absorb it.
- Do not touch `internal/rpc/attention.go` / `queue.go` / `dev.go` — leaf 04 owns them.
