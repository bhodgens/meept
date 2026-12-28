# Session Timestamp Writers - Implementation Leaf

> **Implement the tasks below using TDD.** The branch gate tests ALREADY EXIST and are committed; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Canonical timestamp writers + backfills for internal/session (C-A1).
- **Dependencies:** 00T validated
- **Estimated Context:** 65K
- **Budget:** wall 30m | tool calls 110 | thinking full
- **Concurrency Group:** A
- **Audit references:** R1, R12

## Goal

Make internal/session use migrate.IsoTime as the single layout source, write message timestamps in UTC RFC3339, backfill legacy rows, and advance session last_activity on message saves. Remove the duplicate layout constant and the ad-hoc writers.

## Context

- internal/session/recency.go holds the fixed-width layout + writers; internal/migrate/timepad.go holds the identical layout (owner: sibling leaf 02 - do NOT edit internal/migrate).
- All session/message SQL lives in internal/session (store_sqlite.go, thread_store.go, thread_migration.go, store_upsert.go).

## Verified Anchors

- internal/session/recency.go:26 - sessionRecencyLayout (remove); :32-39 recencyTime/nowRecency; :47-53 lenient parse.
- internal/session/store_sqlite.go:128-136 - sessions DDL; :1321,1469,2855 - message timestamp writes; :2335 - last_user_message_at; :293-296 BackfillFixedWidthTimestamps; :1768-1772 designation no backfill; :961 ListFiltered order; :1188 UpdateActivity; :1422-1424 message insert; :1397-1497 SaveMessagesWithToolCalls.
- internal/session/thread_store.go:71-72,116,147-148; thread_migration.go:38-41.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- recency.go wrappers over migrate.IsoTime/ParseIsoTime; no exported change beyond plan.
- Backfill extended to last_user_message_at + designation_* columns.

### What This Leaf Consumes
- C-A1 from ../orchestrator.md (exact layout string, helpers).
- migrate.IsoTime / migrate.ParseIsoTime (leaf 02 adds ParseIsoTime; if not yet present when this leaf starts, 02 has already landed in group A - call them directly).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Replace sessionRecencyLayout/recencyTime with migrate.IsoTime wrappers; delete duplicate constant | Modify: internal/session/recency.go | `go test ./internal/session/ -run 'TestGateTS|TestRecency' -count=1` | gate test fails on duplicate/ad-hoc layout | pass | Given a non-UTC time; When recencyTime formats; Then fixed-width UTC from migrate.IsoTime; no layout literal remains in recency.go |
| T2 | UTC-normalize every message timestamp write + backfill legacy offset rows | Modify: internal/session/store_sqlite.go | `go test ./internal/session/ -run 'TestGateTS|TestBackfill' -count=1` | stored offset survives | pass | Given SaveMessages/compaction/fork writes with local-offset timestamps; Then stored timestamp is UTC RFC3339; legacy offset rows normalized during migrate() and re-open is no-op |
| T3 | last_user_message_at + designation columns to fixed-width; extend BackfillFixedWidthTimestamps | Modify: internal/session/store_sqlite.go | `go test ./internal/session/ -run 'TestBackfill' -count=1` | mixed shapes remain | pass | Given legacy second-precision last_user_message_at and unpadded designation timestamps; When store opens; Then all padded to migrate.IsoTimeLayout |
| T4 | Advance last_activity inside SaveMessages and SaveMessagesWithToolCalls (same tx, max(existing, newest message ts) in IsoTime form); ListFiltered order honors it | Modify: internal/session/store_sqlite.go, store_upsert.go | `go test ./internal/session/ -run 'TestGateTS|TestLastActivity' -count=1` | activity unchanged by saves | pass | Given a saved message at T; Then sessions.last_activity = max(prior,T) in fixed-width form and ListFiltered orders the session by it |

## Self-Verification Checklist

- [ ] Gate tests green; no gate test modified
- [ ] `search_files` shows no layout literal in internal/session except via migrate.IsoTime
- [ ] Backfill idempotent (re-open test)
- [ ] No scope creep into internal/migrate (leaf 02), session.go/title (leaf 03)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Tasks T1-T4 implemented; gate tests green
- [ ] UTC normalization at every message write; backfill covered
- [ ] No debug artifacts / line-number corruption

Output: APPROVED or specific gaps.

## Notes

`time.Parse(time.RFC3339, s)` already accepts fractional seconds on read; legacy trimming is allowed on parse but never on write.
