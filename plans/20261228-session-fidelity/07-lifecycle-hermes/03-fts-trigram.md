# FTS5 Trigram Substring Search - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-G3: trigram FTS table + triggers + backfill + SearchMessagesSubstring + search mode wiring.
- **Dependencies:** 01 REVIEWED
- **Estimated Context:** 65K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Concurrency Group:** C
- **Audit references:** R9

## Goal

Add a second FTS5 index using the trigram tokenizer for substring matching over identifiers, file paths, UUIDs, and CJK text, kept in sync by triggers, backfilled on open, exposed as a search mode alongside the existing porter/bm25 search.

## Context

- Existing FTS: session_messages_fts with tokenize='porter unicode61' at store_sqlite.go:332-338; triggers :340-355; backfill :3132; SearchMessages :3217-3240; SearchMessagesSemantic :3283.
- Search RPC/HTTP surfaces exist for session message search; add mode=substring.

## Verified Anchors

- internal/session/store_sqlite.go:332-355, :3217-3245, :3132, :376-380 (vectors).
- Search callers: internal/services/message_service or session handlers; internal/comm/http search handler; GUI search client.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- session_messages_fts_trigram fts5(content, tokenize='trigram') + triggers + backfill.
- SearchMessagesSubstring(ctx, query, limit, sessionID) ([]MessageSearchHit, error) returning same hit shape as SearchMessages (normalized score).
- Search param mode: ""|"substring" (default word). RPC/HTTP plumbed.

### What This Leaf Consumes
- C-G3; existing hit struct.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add trigram table + triggers + backfill on open; ensure idempotent | Modify: internal/session/store_sqlite.go | `go test ./internal/session/ -run 'TestGateTrigram|TestTrigramSync|TestTrigramBackfill' -count=1` | table missing | pass | Given messages; Then insert/update/delete sync rows; legacy backfill fills; re-open no-op |
| T2 | SearchMessagesSubstring query + hit mapping + mode plumbing through search handlers (RPC/HTTP/GUI passthrough) | Modify: internal/session/store_sqlite.go, internal/session/session.go search handler, internal/comm/http search handler, Flutter search call param | `go test ./internal/session/ ./internal/comm/http/ -run 'TestGateTrigram|TestSubstringSearch' -count=1` | query/mode missing | pass | Given content "sessionMessagesFTS"; When substring query "ssageMes"; Then hit returned; default mode still porter-ranked |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] Triggers cover UPDATE and DELETE; no duplicate rows after update
- [ ] Short query (<3 chars) handled gracefully (empty results, no FTS syntax error)
- [ ] Docs regen for search param change; `make docs-check` green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-G3 exact; rowid mapping matches session_messages.id; hit shape identical to word search
- [ ] No regression in porter search tests

Output: APPROVED or gaps.

## Notes

Quote the query as an FTS5 string literal ("...") and escape embedded quotes; reject/return empty for <3-char needles per trigram behavior.
