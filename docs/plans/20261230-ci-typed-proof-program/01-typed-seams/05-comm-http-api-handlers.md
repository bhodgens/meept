# HTTP Seam: request bodies in api_handlers - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT delete, skip, weaken, or rewrite any gate
> test. Do NOT commit. Do NOT run git add. Do NOT use read_file on existing
> source; explore with search_files / terminal cat. After writing a file, do NOT
> read it back - write once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Add `readStrictJSON` (typed request-body decode honoring
  `strictjson.Policy("http.api")`) and convert the 20 `readJSON(w, r, &body)`
  `map[string]any` proxy handlers in `internal/comm/http/api_handlers.go` to
  typed request structs.
- **Dependencies:** 01-decode-helper (C1 committed)
- **Estimated Context:** 95K
- **Budget:** wall [45m] | tool calls [180] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** D1

## Goal

`internal/comm/http/api_handlers.go` is 5,244 lines with 185 handlers and 73
`map[string]any` sites. The high-value seam is the REQUEST side: 20 handlers
read a JSON body into `map[string]any` and forward it verbatim to an RPC
(`readJSON(w, r, &body)` at lines 4487, 4495, 4503, 4534, 4544, 4553, 4574 and
neighbouring proxy blocks). Give them typed request structs that mirror the RPC
param structs (same JSON keys) and decode them through one new helper so the
seam obeys `Policy("http.api")`. Response `writeJSON` maps and the SSE
`payload map[string]any` block (`:390-474`) stay as-is in this leaf and are
baselined by branch 02.

## Context

- `readJSON` lives at `internal/comm/http/server.go:2393-2400`:
  `json.NewDecoder(r.Body).Decode(v)`, 400 `invalid request body` on failure.
  Do NOT change `readJSON` (other handlers depend on its lenient behavior).
- New helper `readStrictJSON(w, r, dst any, seam string) bool` in a NEW file
  `internal/comm/http/strict_body.go`: `http.MaxBytesReader` as in `readJSON`,
  then `strictjson.Decode(body, dst, strictjson.Policy(seam))`; on error write
  400 with `invalid body: <err>` (strict) or `invalid request body` (malformed);
  return false. Reuse `s.writeError` (`server.go`).
- `handleEpistemicRetainClaim` (`:4486`) etc. forward `body` to
  `s.epistemicRPC(w, r, "<method>", body)`; after typing, pass the typed struct
  (`s.epistemicRPC` takes `any` payload — verify its signature before change;
  marshal behavior must stay identical for valid bodies).
- Existing strict precedent: `internal/comm/http/api_handlers.go:1054-1060`
  (archive-session handler) is already strict via `DisallowUnknownFields`; leave
  it unchanged.

## Verified Anchors

- `internal/comm/http/server.go:2393-2400` - `func (s *Server) readJSON(...) bool`.
- `internal/comm/http/api_handlers.go:4486-4510` - `handleEpistemicRetainClaim` / `handleEpistemicRetainDecision` proxy pattern (`var body map[string]any` + `readJSON` + `epistemicRPC`).
- `internal/comm/http/api_handlers.go:4487, :4495, :4503, :4534, :4544, :4553, :4574` - `var body map[string]any` sites.
- `internal/comm/http/api_handlers.go:1055` - existing strict handler (leave as-is).
- `internal/comm/http/api_handlers.go:390-474` - SSE `payload map[string]any` block (out of scope; baselined).
- `internal/rpc/epistemic.go:55-61` - `retainClaimParams` - the RPC param shape the typed HTTP body must mirror (keys `text`, `premises`, `source`, `confidence`, `tags`).

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/comm/http/strict_body.go
package http

func (s *Server) readStrictJSON(w http.ResponseWriter, r *http.Request, dst any, seam string) bool

// internal/comm/http/api_handlers.go (new, unexported), keys mirrored from RPC:
type retainClaimBody struct {
	Text       string   `json:"text"`
	Premises   []string `json:"premises,omitempty"`
	Source     string   `json:"source,omitempty"`
	Confidence float64  `json:"confidence,omitempty"`
	Tags       []string `json:"tags,omitempty"`
}
// ... one body struct per converted handler, keys identical to its RPC params
```

### What This Leaf Consumes

- [C1 strictjson] - `Decode`, `Policy`; seam id `http.api`.
- [B1-2 seam map] - this leaf owns `internal/comm/http/api_handlers.go`,
  `internal/comm/http/strict_body.go` (new), and its pin test file only.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Author handler pin tests for 3 representative proxy routes | Create: `internal/comm/http/api_handlers_typed_pin_test.go` | `go test ./internal/comm/http/ -run 'TestTypedPin_HTTPBodies' -p 2` | n/a (pins green against current behavior; new strict test RED first) | pins PASS before/after; strict test FAILS before T2 | Given POST `/api/v1/epistemic/retain-claim` body `{"text":"t"}`; When handled; Then 200 and forwarded RPC payload has key `text`; Given `MEEPT_STRICT_DECODE=strict` + `{"text":"t","extra":1}`; Then 400 body contains `unknown fields` |
| T2 | Add `readStrictJSON` helper | Create: `internal/comm/http/strict_body.go` | `go test ./internal/comm/http/ -run 'TestReadStrictJSON' -p 2` | new helper test RED first | PASS: lenient/warn/strict modes + 400 shapes | Given a body with an extra key; When `MEEPT_STRICT_DECODE` unset/warn; Then accepted; When `strict`; Then 400 |
| T3 | Convert the 20 `readJSON(&body)` proxy handlers to typed bodies | Modify: `internal/comm/http/api_handlers.go` (20 sites) | `go test ./internal/comm/http/ -run 'TestTypedPin_HTTPBodies\|TestEpistemic\|TestHandle' -p 2` | n/a | PASS; `grep -c 'var body map\[string\]any' internal/comm/http/api_handlers.go` == 0 | Given each converted route with a valid body; When handled; Then forwarded RPC payload keys equal the previous map keys |

Inventory first: `grep -n 'readJSON(w, r, &body)\|var body map\[string\]any' internal/comm/http/api_handlers.go`.
The report must list every site: converted vs left (with reason: response map,
SSE payload, dynamic passthrough).

## Self-Verification Checklist

- [ ] `go test ./internal/comm/http/ -run 'TestTypedPin_HTTPBodies|TestReadStrictJSON' -p 2` green
- [ ] `go test ./internal/comm/http/ -p 2` green
- [ ] `grep -c 'var body map\[string\]any' internal/comm/http/api_handlers.go` == 0
- [ ] `readJSON` in `server.go` untouched (another leaf owns server.go)
- [ ] Only `api_handlers.go`, `strict_body.go`, pin test touched
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines
3. **Site accounting:** every `map[string]any`/request-decode site in api_handlers.go with converted/left+reason
4. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Typed body structs mirror RPC param JSON keys exactly (compare to `internal/rpc/*.go` param structs)
- [ ] Valid-body behavior unchanged (status codes + forwarded payload); invalid JSON still 400
- [ ] Strict path returns 400 with `unknown fields` only under `Policy("http.api") == Strict`
- [ ] `readJSON` and `:1055` strict handler untouched; no exported API change
- [ ] No debug artifacts; gofmt clean; no gate test edited

Output: APPROVED or specific gaps with file:line.

## Notes

- 73 `map[string]any` sites exist in this file; only the request-body seam is
  in scope. Response maps are encode-only and intentionally baselined.
- `internal/comm/http/server.go` is leaf 06's file - do not edit it.
