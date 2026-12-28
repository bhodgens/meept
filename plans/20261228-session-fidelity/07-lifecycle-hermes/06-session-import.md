# Session Import (Validated, Idempotent) - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-G6: validated session import from meept-session-v1 JSON; id policies; idempotency; CLI/RPC.
- **Dependencies:** 04, 05 REVIEWED
- **Estimated Context:** 70K
- **Budget:** wall 30m | tool calls 120 | thinking full
- **Concurrency Group:** E
- **Audit references:** R9

## Goal

Import a meept-session-v1 document into the store atomically: validate structure, create the session, remap message ids, write messages with reasoning/parent tree/tool calls, preserve lineage references, and make re-import idempotent by source session id (`imported_session_id`). Never accept a broken tree or mismatched tool-call links.

## Context

- Export format from leaf 05 (C-G5); sessions.imported_session_id column is added in this leaf (additive migration, first user) or in store_sqlite.go - note wave E runs alone after wave D, so store_sqlite.go edits are safe here.
- Write primitives: CreateSession (branch 01), SaveMessagesWithToolCalls, SetLeafMessageID, SetParent (lineage branch), SetEndReason (leaf 01 of this branch).

## Verified Anchors

- internal/session/store_sqlite.go:126-402 migrate, :141-150 session_messages, :300-313 session_tool_calls, :1397-1497 SaveMessagesWithToolCalls, :2353 GetMessagePath, :2082 SetLeafMessageID.
- internal/session/store.go:107-283 Store interface; internal/session/store_export.go (leaf 05 contract).
- cmd/meept/session.go:50 dispatch; internal/rpc/proxy.go:217-238.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- ImportSession(ctx, data []byte, policy string) (ImportResult{SessionID, Imported, Skipped bool, Reason string}, error).
- sessions.imported_session_id TEXT NOT NULL DEFAULT '' (+ index) additive column.
- CLI: meept session import <file> [--id-policy new|preserve] [--json]; RPC session.import {json, id_policy} -> ImportResult.

### What This Leaf Consumes
- C-G5 exact export shape; C-G2 no; C-G1 end_reason value "import" reserved (not used on creation).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Validator: schema_version/format; roles; entry_type allowed; parent_id graph acyclic, in-range, single connected tree (allow multiple roots only when parent_id null? contract: one root); tool_calls seq dense from 0 per message; content/role sanity; error messages with path | Modify: Create internal/session/store_import.go (+ tests) | `go test ./internal/session/ -run 'TestGateImport|TestImportRejectsBadTree' -count=1` | validator missing | pass | Given corrupt file; Then clear error; given valid export; Then accepted |
| T2 | Import writer: additive imported_session_id column; id-policy new -> CreateSession (mint id, imported_session_id=source id, skip when already exists), preserve -> keep source id if free else error; one tx: insert session, messages with remapped row ids, parent_id remap, tool_calls per message, leaf_message_id=tip, parent lineage fields preserved, end_reason; return result | Modify: internal/session/store_import.go, store_sqlite.go (column migration), store.go | `go test ./internal/session/ -run 'TestGateImport|TestImportRoundTrip|TestImportIdempotentSkip' -count=1` | importer missing | pass | Given export; When import new; Then messages/reasoning/tool_calls/parent links equal source; re-import skips; preserve conflict errors |
| T3 | CLI + RPC wiring, --json result; e2e export->import round-trip test | Modify: cmd/meept/session.go, internal/rpc/proxy.go, internal/session/session.go, e2e/suites/session-import (new or extend) | `go test ./cmd/meept/ ./internal/rpc/ -run 'TestGateImport' -count=1` && `go test ./e2e/... -run SessionImport -count=1` | surfaces missing | pass | Given file; When CLI import; Then prints result; e2e round-trips |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] `go test ./internal/session/... ./cmd/meept/... -count=1` green; `go build ./...` clean
- [ ] Migration idempotent; index on imported_session_id
- [ ] Failure mid-import leaves no partial session (tx test)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-G6 exact; validation rejects all listed corruption classes with clear errors
- [ ] Idempotency and preserve-conflict behavior tested; tx atomicity proven
- [ ] E2E proves export->import parity (content, reasoning, tree, tool calls)

Output: APPROVED or gaps.

## Notes

Remap map: source message id (JSON int) -> new row id; include leaf and parent ids. Reject negative ids and duplicate ids. imported_session_id gets a non-unique index (forks may import same source twice under policy new).
