# n8n MCP Client - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD against the
> committed gate tests (client_contract_test.go). Make them green first,
> then add your own fine-grained tests. Do NOT commit — orchestrator
> handles git. Do NOT read_file source you just wrote; write once.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** `internal/integrations/n8n` package: typed client over n8n's
  built-in instance MCP server (contracts C1, C2, C7).
- **Dependencies:** 00T-gate-tests (committed), contracts C2 from master
- **Estimated Context:** 45K
- **Budget:** wall 30m | tool calls 90 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Ship `NewClient` + the eleven C1 methods speaking JSON-RPC 2.0 over
streamable HTTP to `{BaseURL}/mcp-server/http`, plus `types.go` wire
structs and the C7 error classification. No breaker here (leaf 03 wraps
this). The client must be fully exercisable against the leaf-02 fake.

## Context

- C1/C2/C7: ../../master.md §Interface Contracts (verbatim signatures).
- Wire spec citations: docs/plans/n8n-spec-refs/mcp-tools-reference.md —
  line map in C2. Result payloads live in `result.content[0].text` as a
  JSON string; fallback `result.structuredContent` if present.
- meept already speaks streamable HTTP MCP: read
  `internal/tools/mcp/transport/http.go` + `protocol.go` and REUSE the
  JSON-RPC framing helpers if exported; otherwise write a small private
  frame codec here (do not import-parallel-universe; copying 30 lines of
  request framing is fine, importing across would be cleaner if exported).
- initialize handshake: protocolVersion "2025-03-26", capabilities {},
  clientInfo {name:"meept-daemon", version: build version or "dev"}.
  Cache the initialized flag per Client; a failed call to an
  uninitialized client re-initializes once then fails.
- SSE: some n8n deployments reply `text/event-stream` even for single
  responses. Parse: if content-type is SSE, read until a `data:` line
  containing the matching JSON-RPC id, then stop reading the stream.

## Verified Anchors

- docs/plans/n8n-spec-refs/mcp-tools-reference.md:7 — protected-instance
  block message (classify as TERMINAL HTTP_-shaped code)
- internal/tools/mcp/transport/http.go — existing streamable-HTTP client
  style to mirror (grep before writing; cite what you reused)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Full C1 surface (11 methods + Config + APIError + IsTransient),
  package `n8n`. types.go wire structs per C2/C4/C5 docs.
- `func (c *Client) Close()` if any persistent connection is held; else
  stateless http.Client (preferred — simpler, MCP HTTP is stateless per
  request in n8n's server).

### What This Leaf Consumes

- [C2] - MCP wire contract; [C7] - error classification table.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Frame codec + handshake | Create: internal/integrations/n8n/client.go, rpc.go | `go test ./internal/integrations/n8n/ -run Contract -count=1` | undefined NewClient | T1-scope gate tests green | Given httptest echo; When any method; Then POST body is one tools/call with correct params + headers per C2 |
| T2 | types.go wire structs | Create: types.go | same | parse fails | all 11 result shapes decode | Given captured-doc example payloads; When json.Unmarshal; Then fields per C2 with pointer optionals for publicationStatus |
| T3 | The 11 methods | Modify: client.go | same | missing methods | every gate contract case green | per C1 table |
| T4 | Error paths | Modify: client.go/rpc.go | `go test ./internal/integrations/n8n/ -run Error` | APIError absent | matrix green: tool error result -> APIError{Tool,Code,Message}; 5xx/conn-refused -> TRANSPORT; IsTransient per C7 exactly | Given each failure shape; When called; Then classification matches C7 |
| T5 | e2e/manifest rows + pkg docs | Modify: e2e/manifest.json; Create: internal/integrations/n8n/doc.go | `python3 -c "import json;json.load(open('e2e/manifest.json'))"` + gate tests | census would fail | path_map has internal/integrations/n8n (and subdirs? one prefix row suffices — verify prefix semantics in manifest comment) mapping to an existing suite or exempt-with-reason "covered by unit+bridge tests until live leaf" | Given new packages; When census runs; Then no 'unmapped package' failure |

## Self-Verification Checklist

- [ ] Gate tests green WITHOUT the fake package (echo server only)
- [ ] No new module dependencies (stdlib + existing repo deps only)
- [ ] Every method: context honored, no goroutines, no global state
- [ ] Doc comment cites C1/C2 and the spec-ref paths
- [ ] `go vet ./internal/integrations/n8n/` clean

**DO NOT COMMIT.** Report only.

## Completion Report Format

1. **Files touched:** list
2. **Verify command + output:** gate run summary lines
3. **Deviations:** none / list (esp. anything about SSE framing you had
   to decide — record it in the file as a comment + report)

## Review Checklist (For Review Agent)

- [ ] Params objects byte-compare against the doc tables (spot-check
      create_workflow_from_code: code/name/description/skillsUsed only)
- [ ] publicationStatus optional handling (instances < 2.50)
- [ ] TRANSPORT classification never swallows an HTTP status
- [ ] manifest.json row added in THIS commit (census gate)
- [ ] No secrets in logs/errors (token never in error strings)

## Notes

- Keep the response-parse permissive: unknown JSON fields ignored
  (encoding/json default). n8n adds fields between minor versions.
- If ServerConfig's http transport is importable without an import cycle,
  reusing it is preferred to a private codec — decide after reading
  transport/http.go; either choice, note it in doc.go.
