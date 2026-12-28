# Session Verify Core - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-F1: internal/session/verify.go checker over a *sql.DB with all 17 finding codes.
- **Dependencies:** 00T validated
- **Estimated Context:** 70K
- **Budget:** wall 30m | tool calls 120 | thinking full
- **Concurrency Group:** A
- **Audit references:** R6

## Goal

Implement VerifyStore(ctx, db, opts) performing semantic invariants on the session store: message tree integrity, leaf pointer, tool-call pairing/sequence, FTS (porter + trigram) parity, timestamp shapes, schema_version range, projection watermark, and orphan rows in side tables. Pure, read-only, SQL-only, O(rows).

## Context

- Session schema and columns from store_sqlite.go (all branches 01-07 landed before this stage).
- Existing open-time repairs (parent backfill :458, timestamp pad :293, origin backfill :432, FTS backfill :3132) are not verification; this checker is read-only diagnostics.
- Tool-call pairing rule must match the per-iteration model from branch 03 (entry_type tool_iteration/message rows own tool_calls; seq dense per message).

## Verified Anchors

- internal/session/store_sqlite.go:128-165, :202 leaf_message_id, :300-313 tool_calls, :332-355 fts, :376-380 vectors, :141-150 messages; projection_cache_sqlite.go:32-39; child_descriptor.go:30-38; schema_version_sqlite.go:48; format_migration.go:31; recency.go (IsoTime wrappers).

## Interface Contracts (From Parent)

### What This Leaf Exposes
- VerifyStore + Finding + VerifyReport exact C-F1 shapes and 17 codes.
- Severity rule: TREE_*/LEAF_*/TOOLCALL_ORPHAN/SCHEMA_VERSION_RANGE = error; TOOLCALL_UNPAIRED/TOOLCALL_SEQ_GAP/FTS_*/TS_BAD_RECENCY/TS_BAD_MESSAGE/ORPHAN_* / PROJECTION_WATERMARK = warn unless duplicated/conflicting (document in code).

### What This Leaf Consumes
- All session schema branches; master GC8.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Implement VerifyStore skeleton + report struct + session scoping (opts.SessionID) + counts | Modify: Create internal/session/verify.go | `go test ./internal/session/ -run 'TestGateVerify' -count=1` | undefined | pass | Given clean store; Then zero findings, sessions/messages counted |
| T2 | Tree checks: TREE_PARENT_MISSING, TREE_PARENT_CROSS_SESSION, TREE_CYCLE (per session, iterative DFS; no recursion blowup), LEAF_DANGLING, LEAF_CROSS_SESSION | Modify: internal/session/verify.go | same | missing codes | pass | Given each fault fixture; Then exact code + ids |
| T3 | Tool-call checks: TOOLCALL_ORPHAN (bad message_id / wrong session), TOOLCALL_UNPAIRED (call not attached to assistant row per iteration model), TOOLCALL_SEQ_GAP (seq not dense 0..N-1 per message) | Modify: internal/session/verify.go | same | missing codes | pass | Given fixtures; Then exact codes |
| T4 | FTS parity (porter + trigram row set vs session_messages), timestamp shapes (recency fixed-width parse + message RFC3339 UTC), schema_version range, projection watermark, orphan projection/descriptor/vector rows (including archived-missing handling from branch 08 facade later - verify hot store file only) | Modify: internal/session/verify.go | same | missing codes | pass | Given each fixture; Then exact codes |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] All 17 codes implemented and reachable; `go test ./internal/session/ -count=1` green
- [ ] Queries batched (no per-message query loop); verified by code read
- [ ] Read-only: no writes in verify.go; uses sql.DB queries only

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-F1 exact signatures+codes; severity documented
- [ ] Cycle detection bounded; large-session performance sane
- [ ] No writes in checker; no unwired code

Output: APPROVED or gaps.

## Notes

vec0 tables can be queried via `SELECT message_id FROM session_message_vectors` when the extension is loaded; if extension is unavailable, skip ORPHAN_VECTOR with a warning finding detail noting suppression rather than failing (document in code and test skip path).
