# 07 Hermes-Adopted Lifecycle Mechanisms - Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this branch node.
> Dispatch leaf implementers, review in-session, re-dispatch gaps, track completion.
> Do NOT implement code yourself. Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../../master.md
- **Children:** 7 leaf documents (00T gate + 6 implementation)
- **Scope:** Adopt the ranked Hermes mechanisms: end_reason taxonomy, durable turn leases + compaction lock, FTS5 trigram search, compaction outcome telemetry, session JSONL export, session import.

## Goal

Adopt from Hermes Agent's session store the mechanisms that measurably improve meept: (1) `sessions.end_reason` taxonomy written at close paths; (2) durable cross-process `session_turn_leases` (kind turn|compaction) preventing double-run after crash/disconnect and compaction racing a live turn; (3) FTS5 trigram substring index as a second search index; (4) compaction outcome telemetry in the compaction entry JSON; (5) a portable single-session JSONL export (messages incl. reasoning, per-iteration rows, tool calls, lineage); (6) a validating import with ididempotency via `imported_session_id`. Cost provenance (Hermes mechanism #5 in the comparison) already landed in branch 04.

## Architecture

- sessions end_reason column written by close paths (agent close, cli close, session_new, archive, idle_reap, cron_complete, compression_replaced, error, lease_expired, import).
- session_turn_leases table in sessions.db with holder/expiry; acquired around turn dispatch and compaction; expired rows reclaimed; second holder fails fast.
- session_messages_fts_trigram = fts5(content, tokenize='trigram') kept in sync by triggers; SearchMessagesSubstring; search wire gains mode=substring.
- Compaction entry JSON extended with telemetry fields; existing summary/compressed_ids preserved.
- Export format "meept-session-v1": one JSON object {schema_version, exported_at, session, messages, lineage}; includes reasoning, entry_type (incl tool_iteration), tool_calls arrays; import validates and writes atomically with id map, preserving source session id in sessions.imported_session_id; --id-policy new|preserve.

File ownership / waves: 01 owns store_sqlite.go + store.go (end_reason) and session close writers in agent/daemon/cli/cron. 02 owns new store_leases.go + handler/compaction lease integration. 03 owns store_sqlite.go fts section + search. 04 owns compression persistence + compaction JSON fields (store_sqlite compaction writer). 05 owns new store_export.go + cmd/meept/session.go export + rpc/http export. 06 owns new import service + cmd/meept session import + rpc. Waves are serial except 04 ∥ 05 in wave D.

## Interface Contracts

### C-G1: end_reason (master GC9; owner 01-end-reason-taxonomy.md)

```
// sessions: ADD COLUMN end_reason TEXT NOT NULL DEFAULT ''
// enum: agent_close|cli_close|session_new|archive|idle_reap|cron_complete|compression_replaced|error|lease_expired|import
// Session JSON includes end_reason; list filter param end_reason optional.
// Writers: agent loop close, cli session close, new-session rotation, Archive(), IdleReaper, cron completion,
//   compression replacement, error terminations, lease takeover, import.
```

### C-G2: turn leases (GC9; owner 02-turn-leases.md)

```
// CREATE TABLE IF NOT EXISTS session_turn_leases (
//   session_id TEXT NOT NULL, kind TEXT NOT NULL,       -- turn|compaction
//   holder TEXT NOT NULL, acquired_at INTEGER NOT NULL, expires_at INTEGER NOT NULL,
//   PRIMARY KEY(session_id, kind));
// internal/session/store_leases.go (new):
//   type ReleaseFunc func()
//   func (s *SQLiteStore) AcquireLease(ctx, sessionID, kind, holder string, ttl time.Duration) (ReleaseFunc, error)
//     // ErrLeaseHeld{Holder,ExpiresAt} when an unexpired lease is held; expired leases are reclaimed atomically.
//   func (s *SQLiteStore) RenewLease(ctx, sessionID, kind, holder string, ttl time.Duration) error
//   func (s *SQLiteStore) LeaseHeldBy(ctx, sessionID, kind string) (holder string, expiresAt time.Time, ok bool, err error)
// Integration: turn dispatch acquires kind=turn for the session (holder = pid+process-random); release on turn end
//   (defer); compaction acquires kind=compaction; lease loss mid-turn records end_reason=lease_expired on takeover.
// holder format: "<pid>:<instance-id>".
```

### C-G3: FTS trigram (GC9; owner 03-fts-trigram.md)

```
// CREATE VIRTUAL TABLE IF NOT EXISTS session_messages_fts_trigram USING fts5(content, tokenize='trigram');
// Triggers mirror session_messages (INSERT/UPDATE/DELETE) on (message_id, session_id, role, content) same columns as porter table
//   (rowid = session_messages.id); backfill on open for missing rows.
// func (s *SQLiteStore) SearchMessagesSubstring(ctx, query string, limit int, sessionID string) ([]MessageSearchHit, error)
// Session search RPC/HTTP: mode=substring selects the trigram table; default remains word search (porter bm25).
```

### C-G4: compaction telemetry (GC9; owner 04-compaction-telemetry.md)

```
// CompactionContent JSON adds: attempt int, fallback_used bool, tokens_before int, tokens_after int,
//   summary_model string, failures []string  (existing summary, compressed_ids preserved)
// Writers at compaction insert sites; readers (GetCompactionEntries, trace surface) return fields;
// GET session trace shows telemetry when entry_type=compaction.
```

### C-G5: export (GC9; owner 05-session-export.md)

```
// Format "meept-session-v1": single JSON object:
// { "schema_version": 1, "format": "meept-session-v1", "exported_at": <IsoTime>,
//   "session": {<all Session JSON fields>},
//   "messages": [ {<all Message JSON fields incl reasoning, parent_id, entry_type, timestamp>,
//                  "tool_calls": [{"tool_call_id","name","arguments","result","seq"}]} ],
//   "lineage": {"parent_session_id","parent_kind","parent_message_id","children_ids":[...]} }
// CLI: meept session export <id> [--out FILE|-] ; default stdout. RPC session.export {session_id} -> {json};
// HTTP GET /api/v1/sessions/{id}/export (application/json, attachment filename session-<id>.json).
```

### C-G6: import (GC9; owner 06-session-import.md)

```
// CLI: meept session import <file> [--id-policy new|preserve] [--json] ; RPC session.import {json, id_policy}.
// Validation (reject with clear error): format/schema_version; roles; parent_id chain acyclic and in-range;
//   entry_type allowed; tool_calls seq dense per message; content present for message rows.
// Behavior: one transaction per session; id-policy new -> CreateSession mints new session id, imported_session_id=source session id;
//   skip + report when imported_session_id already present (idempotent). preserve -> keep source session id if free, error if taken.
//   Message ids are remapped internally (parent_id, tool_calls.message_id, leaf_message_id) in the same tx.
//   Lineage: parent_session_id/parent_kind/parent_message_id preserved verbatim; children_ids ignored (derived).
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-lifecycle-tests.md | leaf (test gate) | none | 45K | Gate |
| 01 | 01-end-reason-taxonomy.md | leaf | 00T validated | 65K | A |
| 02 | 02-turn-leases.md | leaf | 01 REVIEWED | 70K | B |
| 03 | 03-fts-trigram.md | leaf | 01 REVIEWED | 65K | C |
| 04 | 04-compaction-telemetry.md | leaf | 01 REVIEWED | 55K | D |
| 05 | 05-session-export.md | leaf | 01 REVIEWED | 65K | D |
| 06 | 06-session-import.md | leaf | 04, 05 REVIEWED | 70K | E |

Wave D leaves are file-disjoint (04: compression persistence + compaction JSON; 05: store_export.go new + cmd/rpc/http export). Note leaf 05 must not edit store_sqlite.go.

## Dispatch Protocol

### Phase 0: Test Gate
Dispatch 00T-lifecycle-tests.md; validate; commit; TESTS_VALIDATED.

### Phases 1-5
Dispatch in waves A, B, C, D (04 ∥ 05), E per the Child Document Index. Each dispatch context carries the leaf text + relevant C-G contract + file-ownership stay-out + no-commit/no-git-add/no-read_file rules + discovered-issue rule.

### Review and Commit
In-session review; run leaf verify commands; confirm gate tests untouched; stage exact files; commit. Final integration per branch Integration Test Plan; docs regen; report COMPLETE.

## Review Checklist

- [ ] All leaf tasks implemented; verify commands green; gate tests untouched
- [ ] C-G1..C-G6 exact (enum values, table columns, RPC/HTTP shapes, JSON keys)
- [ ] Every enum writer path present and reachable in production (not only tests)
- [ ] Leases: second holder fails with ErrLeaseHeld; expired reclaimed; release idempotent
- [ ] Trigram synced on insert/update/delete and backfilled; substring search tested
- [ ] Export round-trips through import with identical message content/reasoning/tool calls; idempotent re-import
- [ ] No unwired fields; docs regenerated; no debug artifacts

## Coding Conventions

- Go 1.27+; gofmt; go vet clean.
- Additive migrations; triggers/backfill follow existing FTS pattern (store_sqlite.go:332-355,3132).
- RPC/HTTP handlers follow existing registration conventions; JSON keys exact.
- CLI flags as documented; --out - means stdout.
- Docs: regenerate generated docs + llms-readme; `make docs-check`.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|-------------|-------------|
| R9 | "is there anything that hermes does which would be beneficial to meept? if so, what/why?" | leaves 01-06 | 00T gate |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|--------------|
| 00T-lifecycle-tests.md | COMPLETE | 1 | landed 0d373c35a |
| 01-end-reason-taxonomy.md | COMPLETE | 1 | landed 0d373c35a |
| 02-turn-leases.md | COMPLETE | 1 | landed 0d373c35a |
| 03-fts-trigram.md | COMPLETE | 1 | landed on plan/session-fidelity |
| 04-compaction-telemetry.md | COMPLETE | 1 | landed on plan/session-fidelity |
| 05-session-export.md | COMPLETE | 1 | landed on plan/session-fidelity |
| 06-session-import.md | COMPLETE | 1 | landed on plan/session-fidelity |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-lifecycle-tests | 25m | 80 | full | none |
| 01-end-reason-taxonomy | 30m | 110 | full | session suite (~3m) |
| 02-turn-leases | 30m | 120 | full | agent+session suites (~6m) |
| 03-fts-trigram | 25m | 100 | full | session suite (~3m) |
| 04-compaction-telemetry | 20m | 80 | full | none |
| 05-session-export | 25m | 100 | full | none |
| 06-session-import | 30m | 120 | full | e2e export/import suite (~8m) |

Dispatch policy: one wave per phase; stall-watchdog default; declared suites are gate exceptions.

## Integration Test Plan

1. `go build ./... && go vet ./...` clean.
2. `go test ./internal/session/... ./internal/agent/... ./internal/compress/... ./cmd/meept/... -count=1` green.
3. Lifecycle fixture: create session, run turn (lease acquired/released), archive/idle path sets end_reason; second concurrent AcquireLease on same session fails with ErrLeaseHeld; expired lease reclaimed.
4. Search: insert messages, substring query finds identifiers/CJK mid-word hits via mode=substring; word search unchanged.
5. Compaction: entry JSON carries telemetry fields; trace reader exposes them.
6. Export -> import round-trip via CLI: exported file imports with --id-policy new; message contents, reasoning, parent tree, tool calls, reasoning verified identical; re-import is a reported skip; --id-policy preserve keeps session id.

## Test Gate

Test leaf: 00T-lifecycle-tests.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F8a | end_reason column + writers | C-G1 | TestEndReasonWriters, TestEndReasonMigration | n/a | VALIDATED |
| F8b | turn leases acquire/renew/release/takeover | C-G2 | TestLeaseAcquireConflict, TestLeaseExpiryReclaim, TestLeaseReleaseIdempotent | n/a | VALIDATED |
| F8c | trigram index + substring search | C-G3 | TestTrigramSync, TestSubstringSearch, TestTrigramBackfill | n/a | VALIDATED |
| F8d | compaction telemetry fields | C-G4 | TestCompactionTelemetryPersisted | n/a | VALIDATED |
| F8e | export format + surfaces | C-G5 | TestExportJSONShape, TestExportIncludesReasoningAndToolCalls | e2e session-export suite | VALIDATED |
| F8f | import validation + id policies + idempotency | C-G6 | TestImportRoundTrip, TestImportRejectsBadTree, TestImportIdempotentSkip | e2e session-import suite | VALIDATED |

Statuses: PENDING | DELTA | VALIDATED. Delta log: (empty at authoring).

## Open Questions

- None blocking. Lease TTL default 5m with per-iteration renewal (constant in code/config default).

## Frozen Documents

Leaf documents freeze at dispatch; corrections ride dispatch context as dated addenda.
