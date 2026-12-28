# Session Export (JSONL/JSON) - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-G5: portable single-session export (meept-session-v1) + CLI/RPC/HTTP surfaces.
- **Dependencies:** 01 REVIEWED
- **Estimated Context:** 65K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Concurrency Group:** D
- **Audit references:** R9

## Goal

Export one session as a self-describing JSON document carrying the session row, the full message tree (all entry_types incl. tool_iteration, reasoning, parent_id, timestamps), tool calls per message, and lineage metadata. Expose via CLI, RPC, and HTTP so a transcript can be downloaded, shared, backed up, and re-imported by leaf 06.

## Context

- Read primitives: GetSession, GetMessages/GetMessagePath, GetToolCallsForMessages (store_sqlite.go:3048-3120), GetChildren/GetAncestors (lineage branch), Session/Message structs.
- Do NOT edit store_sqlite.go in this leaf: create a new file internal/session/store_export.go using existing exported store readers.

## Verified Anchors

- internal/session/store_sqlite.go:2353 GetMessagePath, :3048-3120 GetToolCalls*, :1736 Archive, store.go:144-257 Session, :12-38 Message.
- internal/session/session.go:2495-2560 RPC handler pattern; internal/rpc/proxy.go:217-238; internal/comm/http/server.go route registration; cmd/meept/session.go:50 dispatch.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- Format "meept-session-v1" exact JSON shape from C-G5.
- ExportSession(ctx, sessionID) ([]byte, error) in store_export.go (or service).
- CLI `meept session export <id> [--out FILE|-]`; RPC session.export; HTTP GET /api/v1/sessions/{id}/export.

### What This Leaf Consumes
- C-G1 end_reason on session (from branch 07 leaf 01); C-C1 reasoning; C-C2 entry types; C-E1 lineage fields.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Export assembly: session JSON + ordered messages (id order) with tool_calls arrays + lineage {parent_session_id,parent_kind,parent_message_id,children_ids} using existing readers; schema_version 1, format string, exported_at IsoTime | Modify: Create internal/session/store_export.go (+ tests) | `go test ./internal/session/ -run 'TestGateExport|TestExportJSONShape' -count=1` | export missing | pass | Given fixture session with reasoning/tool_iteration/tool_calls/fork child; Then JSON matches C-G5 exact keys and includes all |
| T2 | CLI export (stdout default, --out file writes atomically via temp+rename; --json errors?) | Modify: cmd/meept/session.go (+ cmd test) | `go test ./cmd/meept/ -run 'TestGateExportCLI' -count=1` | command missing | pass | Given id; When export; Then valid JSON on stdout; file mode writes; unknown id errors non-zero |
| T3 | RPC session.export + HTTP GET /api/v1/sessions/{id}/export (application/json attachment); wire tests; docs generated | Modify: internal/session/session.go, internal/rpc/proxy.go, internal/comm/http/*.go, docs | `go test ./internal/rpc/ ./internal/comm/http/ -run 'TestGateExport' -count=1` && `make docs-check` | route/rpc missing | pass | Given HTTP GET; Then 200 body matches RPC; 404 unknown |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] store_sqlite.go untouched (git diff proves)
- [ ] Export of a session with reasoning, tool_iteration rows, tool calls, children round-trips through json.Unmarshal into contract structs
- [ ] Docs regenerated; `make docs-check` green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-G5 exact; all Message JSON fields present including reasoning/parent_id/entry_type/timestamp
- [ ] Deterministic output for same store state (child/session ordering fixed)
- [ ] No secret values included (export is session data only)

Output: APPROVED or gaps.

## Notes

Order messages by id ascending; tool_calls by seq ascending. children_ids sorted. Attachment filename session-<id>.json.
