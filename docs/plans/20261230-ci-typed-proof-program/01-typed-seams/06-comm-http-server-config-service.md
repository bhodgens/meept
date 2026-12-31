# HTTP Seam: WS frames + status maps in server.go - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT delete, skip, weaken, or rewrite any gate
> test. Do NOT commit. Do NOT run git add. Do NOT use read_file on existing
> source; explore with search_files / terminal cat. After writing a file, do NOT
> read it back - write once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Convert `internal/comm/http/server.go` WS envelope construction,
  WS subscribe-frame parsing and status-response maps to typed structs; keep the
  documented dynamic sites (merge-patch, MCP JSON-RPC bridge, frontmatter, getter
  function types, `transformBusEventToWS` map) baselined.
- **Dependencies:** 05-comm-http-api-handlers (same package serial)
- **Estimated Context:** 90K
- **Budget:** wall [35m] | tool calls [130] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** D2

## Goal

`internal/comm/http/server.go` builds WS frames as `map[string]any` (`:920`,
`:981`), parses incoming subscribe frames through `map[string]any` (`:3264`,
`:3359`), and writes status maps (`:2588`, `:2686-2880`). Typed structs make
these wire shapes compile-checked. Several other `map[string]any` uses in this
file are correct by design and stay (listed below).

## Context

- `internal/comm/AGENTS.md` documents WS classification and filter rules; the
  wire shapes here are consumed by the Flutter client — JSON keys must not
  change.
- `server.go:2452-2468` merge-patch handler comment: "DisallowUnknownFields is
  NOT set. The whole point is forward-compatible partial updates." → keep
  `:2461` `var patch map[string]any`.
- MCP JSON-RPC bridge (`:3509` onward: `mcpToolSessions`, `mcpToolSend`,
  `mcpToolEvents`, `mcpToolSessionHistory`) speaks JSON-RPC `params` objects —
  protocol-shaped, keep `map[string]any`.
- `:143-185` getter fields (`FirewallStatsGetter func() map[string]any`, ...)
  are cross-package wiring contracts owned by daemon; out of scope.
- `:316` `Frontmatter map[string]any` is arbitrary user YAML frontmatter; out of
  scope. `:1028-1160` `transformBusEventToWS` returns the legacy flat map
  consumed by the relay; out of scope for this leaf (recorded for baseline).

## Verified Anchors

- `internal/comm/http/server.go:920-922` - `json.Marshal(map[string]any{"type": eventType, "data": frontendData})` - WS relay envelope.
- `internal/comm/http/server.go:981-990` - `json.Marshal(map[string]any{"type": "agent_progress", "session_id": ..., "agent_id": ..., "message": ..., "tier": ...})` - synthesized progress frame.
- `internal/comm/http/server.go:3264, :3359` - `var parsed map[string]any` subscribe-frame parse (`channel`, `session_id`, flat aliases).
- `internal/comm/http/server.go:2588, :2686, :2876` - status response maps; `:2701-2738` runtime status keyed by provider id; `:2826` body map.
- `internal/comm/http/server.go:2393-2400` - `readJSON` (unchanged).
- `internal/comm/http/server.go:2461` - merge-patch `var patch map[string]any` (keep; comment at :2452).
- `internal/comm/http/server.go:3509` - MCP bridge start (keep).
- `internal/comm/http/server.go:316` - `Frontmatter map[string]any` (keep).

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/comm/http/server.go (new, unexported)
type wsRelayFrame struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}
type wsProgressFrame struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id"`
	AgentID   string `json:"agent_id"`
	Message   string `json:"message"`
	Tier      string `json:"tier"`
}
type wsSubscribeFrame struct {
	Channel   string `json:"channel"`
	SessionID string `json:"session_id"`
}
// status response structs per replaced literal, keys unchanged
```

### What This Leaf Consumes

- [C1 strictjson] - `Decode`, `Policy`; seam id `http.server`.
- [B1-2 seam map] - this leaf owns `internal/comm/http/server.go` and its pin
  test file only.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Pin WS frame + status wire keys | Create: `internal/comm/http/server_typed_pin_test.go` | `go test ./internal/comm/http/ -run 'TestTypedPin_WSFrames' -p 2` | n/a (pin green against current payloads) | PASS before/after | Given an `agent_progress` frame marshalled; When compared to the pin; Then keys are exactly `type, session_id, agent_id, message, tier` |
| T2 | Type WS envelope frames | Modify: `internal/comm/http/server.go:920, :981` | `go test ./internal/comm/http/ -run 'TestTypedPin_WSFrames\|TestWS' -p 2` | n/a | PASS; the two literals replaced by structs | Given a bus event relayed; When the frame is built; Then JSON bytes are byte-identical to the pin |
| T3 | Type subscribe-frame parsing | Modify: `internal/comm/http/server.go:3264, :3359` | `go test ./internal/comm/http/ -run 'TestTypedPin_WSFrames\|TestWSSubscribe\|TestWSFilter' -p 2` | new parse test RED first | PASS | Given a flat frame `{"type":"subscribe","channel":"chat","session_id":"s1"}`; When parsed; Then channel/session extracted; Given a malformed frame; Then ignored as before |
| T4 | Type status response maps | Modify: `internal/comm/http/server.go:2588, :2686-2880` | `go test ./internal/comm/http/ -run 'TestTypedPin_WSFrames\|TestStatus' -p 2` | n/a | PASS; `grep -c 'map\[string\]any' internal/comm/http/server.go` drops from 35 to the documented keep-set | Given `/api/v1/status`; When served; Then JSON keys equal the pin (including nested `budget`, runtime provider map) |

## Self-Verification Checklist

- [ ] `go test ./internal/comm/http/ -p 2` green
- [ ] WS frames byte-identical for the same inputs (pin test)
- [ ] Keep-set untouched: `:316`, `:1028-1160`, `:2393`, `:2461`, `:3509+`, `:143-185`
- [ ] Only `internal/comm/http/server.go` + pin test file touched
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines
3. **Site accounting:** remaining `map[string]any` sites in server.go with the keep reason
4. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] JSON key names/tags unchanged (WS client compat); pin test proves it
- [ ] Keep-set sites unmodified (diff check against the anchor lines)
- [ ] No new exported symbols; no behavior change beyond types
- [ ] No debug artifacts; gofmt clean; no gate test edited

Output: APPROVED or specific gaps with file:line.

## Notes

- `config_service.go` is NOT converted: it edits arbitrary JSON5 documents via
  hujson deep-merge (`:245`, `:629-641`, comment `:668`) — protocol-shaped
  dynamic maps by design. Record this in the branch report as a baseline
  candidate, not a defect.
