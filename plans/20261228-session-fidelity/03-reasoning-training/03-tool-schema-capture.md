# Tool Schema Capture - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-C3: tool_schema_blobs table, llm_calls toolset_hash/tool_count columns, stamping at the send point, read API.
- **Dependencies:** 01 REVIEWED
- **Estimated Context:** 65K
- **Budget:** wall 30m | tool calls 110 | thinking full
- **Concurrency Group:** B
- **Audit references:** R5

## Goal

Persist the exact tool declaration JSON offered to the model on every LLM call, content-addressed, and reference it from llm_calls. Warning-zone/no-tool calls record empty hash. Read API exposes blob by hash.

## Context

- Tools are assembled per iteration in loop_reasoning_cycle.go:177-193 and sent at :615 `llm.WithTools(tools)`. Usage is recorded via RecordLLMCall (metrics/store.go:956-1017) from client recordUsageStore helpers.
- File ownership: you own internal/metrics/store.go, internal/llm/*, internal/agent/loop_reasoning_cycle.go, loop_turn_model.go. Do NOT edit handler.go or loop_wiring.go (sibling leaf 02).

## Verified Anchors

- internal/agent/loop_reasoning_cycle.go:177-193 tools; :615 WithTools; :614 warning zone gate.
- internal/llm/models.go:578-602 ToolDefinition; internal/llm/client.go WithTools option + chatOptions; :1801-1814 attribution; :3041 recordUsageStore.
- internal/metrics/store.go:270-295 llm_calls DDL; :523-533 migrationAddColumn pattern; :903-950 LLMCallRecord; :956-1017 RecordLLMCall; :981-993 insert.
- internal/rpc/proxy.go registration pattern; internal/comm/http/server.go route registration pattern.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- metrics.db table tool_schema_blobs(hash PK, json BLOB, tool_count INT, created_at TEXT).
- llm_calls columns toolset_hash TEXT NOT NULL DEFAULT '', tool_count INTEGER NOT NULL DEFAULT 0.
- Hash rule: sha256 hex over json.Marshal of the exact []llm.ToolDefinition passed to WithTools.
- RPC metrics.toolset.get {hash} -> {hash, json, tool_count}; HTTP GET /api/v1/metrics/toolsets/{hash} (404 on unknown).

### What This Leaf Consumes
- C-C3, master GC5.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Metrics schema: tool_schema_blobs + llm_calls columns + UpsertToolSchemaBlob/GetToolSchemaBlob + record fields | Modify: internal/metrics/store.go | `go test ./internal/metrics/ -run 'TestGateToolset' -count=1` | table/columns missing | pass | Given tools JSON; When upsert twice; Then one row; Get returns json+count |
| T2 | Carry tool provenance through llm options to usage recording: WithTools computes hash+count (or accepts precomputed) and attaches to the call record; empty tools => ""/0 | Modify: internal/llm/client.go (options/usage path), internal/llm/models.go if needed | `go test ./internal/llm/ -run 'TestGateToolHash' -count=1` | no hash on record | pass | Given WithTools(tools); Then recorded LLMCallRecord.ToolsetHash = sha256(json.Marshal(tools)), ToolCount = len(tools) |
| T3 | Stamp at the send point: loop computes/stores blob exactly once per distinct hash and passes provenance into the call; no blob for empty tools (warning zone) | Modify: internal/agent/loop_reasoning_cycle.go, loop_turn_model.go | `go test ./internal/agent/ -run 'TestGateToolSchemaCapture' -count=1` | blob not written / hash mismatch | pass | Given a turn with tools; Then one blob exists and llm_calls hash matches; Given warning-zone turn; Then hash "" and tool_count 0 and no blob |
| T4 | Read API: RPC metrics.toolset.get + HTTP GET /api/v1/metrics/toolsets/{hash}; wire tests | Modify: internal/rpc/* registration, internal/comm/http/server.go (+ handler file) | `go test ./internal/comm/http/ -run 'TestGateToolsetHTTP' -count=1` | route missing | pass | Given known hash; When GET; Then 200 with json+count; unknown -> 404 |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] Hash deterministic across repeated sends of same tool set (test)
- [ ] No edits to handler.go/loop_wiring.go
- [ ] `go build ./... && go vet ./...` clean; docs regenerated for new RPC/HTTP surface (`make docs-generate`, `make docs-check`)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-C3 exact; canonical hash uses the exact slice passed to WithTools
- [ ] Blob dedup (INSERT OR IGNORE); created_at via migrate.IsoTime (GC1)
- [ ] Read API documented and registered; no unwired columns

Output: APPROVED or gaps.

## Notes

If tool ordering is not already deterministic upstream (registry sorts; dynamic exposure may subset), hash the slice AS SENT - do not re-sort.
