# 06 Session Store Verification - Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this branch node.
> Dispatch leaf implementers, review in-session, re-dispatch gaps, track completion.
> Do NOT implement code yourself. Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../../master.md
- **Children:** 4 leaf documents (00T gate + 3 implementation)
- **Scope:** Semantic session-store verification (internal/session/verify.go), CLI/RPC/fix surfaces, and task-evidence visibility in `meept task get`.

## Goal

Meept has no semantic verification of stored session data: no check for dangling/cross-session/cyclic message parents, dangling leaf, unpaired tool calls, FTS drift, orphan side-table rows, malformed timestamps, out-of-range schema_version, or projection watermark lag. Task evidence/review verdicts are persisted and gated but invisible in `meept task get`. This branch delivers the shared checker `VerifyStore`, CLI `meept session verify [id|--all] [--json] [--fix]`, RPC `session.verify`, invocation of the dormant per-row `MigrateSchema` in the fix path, and task-evidence display in CLI (plus API fields if missing).

## Architecture

`internal/session/verify.go` hosts a pure read-only checker over a `*sql.DB`: SQL-only checks, O(rows) per session, returning a typed Finding list with pinned codes. The CLI opens the sessions.db read-only (same path resolution as other CLI stores/the daemon config), runs the checker, optionally applies only safe repairs (`--fix`: parent_id backfill, leaf repair to tip, FTS reindex (both porter + trigram), orphan side-table row deletion, MigrateSchema per-row) then re-verifies. RPC `session.verify` wraps the checker in the live daemon for GUI/health use. Task evidence display reads existing TaskStep fields; no new gates.

## Interface Contracts

### C-F1: VerifyStore (master GC8; owner 01-session-verify-core.md)

```
// internal/session/verify.go
type Finding struct {
    Code      string `json:"code"`
    Severity  string `json:"severity"` // "error"|"warn"
    SessionID string `json:"session_id"`
    MessageID int64  `json:"message_id,omitempty"`
    Detail    string `json:"detail"`
}
type VerifyOptions struct { SessionID string; IncludeWarnings bool }
type VerifyReport struct {
    Findings []Finding `json:"findings"`
    Sessions int       `json:"sessions"`
    Messages int       `json:"messages"`
    Errors   int       `json:"errors"`
    Warnings int       `json:"warnings"`
}
func VerifyStore(ctx context.Context, db *sql.DB, opts VerifyOptions) (*VerifyReport, error)
// Codes (exact): TREE_PARENT_MISSING, TREE_PARENT_CROSS_SESSION, TREE_CYCLE, LEAF_DANGLING,
// LEAF_CROSS_SESSION, TOOLCALL_ORPHAN, TOOLCALL_UNPAIRED, TOOLCALL_SEQ_GAP, FTS_MISSING_ROW,
// FTS_ORPHAN_ROW, TS_BAD_RECENCY, TS_BAD_MESSAGE, ORPHAN_PROJECTION, ORPHAN_DESCRIPTOR,
// ORPHAN_VECTOR, SCHEMA_VERSION_RANGE, PROJECTION_WATERMARK
// Note: TOOLCALL_UNPAIRED rules honor per-iteration rows (assistant tool_iteration/message rows own tool_calls;
// tool rows are folded into tool_calls.result, not separate messages in meept - pairing = tool_call has non-empty
// message_id pointing at an assistant row in same session and seq dense 0..N-1 per message).
```

### C-F2: verify surfaces (owner 02-verify-cli-rpc.md)

```
// CLI: meept session verify [id|--all] [--json] [--fix]
//   default --all when no id; exit code 0 when zero errors (warnings allowed), 1 when errors.
//   --fix applies safe repairs then re-verifies; prints repair counts.
// RPC: session.verify {session_id?, include_warnings?} -> VerifyReport
// --fix repairs: TREE_PARENT_MISSING (re-chain by id order within session), LEAF_DANGLING/LEAF_CROSS_SESSION
//   (leaf = max id on main branch path), FTS_MISSING_ROW/FTS_ORPHAN_ROW (reindex porter+trigram),
//   ORPHAN_PROJECTION/ORPHAN_DESCRIPTOR/ORPHAN_VECTOR (delete orphan rows), SCHEMA_VERSION_RANGE
//   (MigrateSchema per-row where behind); cycles/cross-session parents are REPORT-ONLY (never auto-merged).
```

### C-F3: task evidence display (owner 03-task-evidence-surface.md)

```
// CLI meept task get <id>: print per-step Evidence[] (type/subject/value/timestamp/source), Claims[],
//   ReviewVerdict/ReviewReason/ReviewAt, Validated/ValidationError, Unreviewed/unreviewed+waived state, and
//   STRICT gate reason when the task is blocked (strictCompletionBlock equivalents).
// HTTP/RPC task get: include evidence, claims, review_verdict, review_reason, validated, validation_error
//   on steps if any of these fields are currently omitted from the wire.
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-verify-tests.md | leaf (test gate) | none | 40K | Gate |
| 01 | 01-session-verify-core.md | leaf | 00T validated | 70K | A |
| 02 | 02-verify-cli-rpc.md | leaf | 01 REVIEWED | 65K | B |
| 03 | 03-task-evidence-surface.md | leaf | 01 REVIEWED | 45K | B |

Group B leaves are file-disjoint (02: internal/session verify CLI glue + cmd/meept/session.go + rpc + comm/http; 03: cmd/meept/task.go + task wire + existing task handlers).

## Dispatch Protocol

### Phase 0: Test Gate
Dispatch 00T-verify-tests.md; validate; commit; TESTS_VALIDATED.

### Phase 1: 01-session-verify-core
Contract C-F1.

### Phase 2: Group B (02 ∥ 03)
Contract C-F2 and C-F3 respectively; briefs pin the file split.

### Phase 3: Review, Commit, Integrate
In-session review; stage exact files; commit; branch Integration Test Plan; docs regen; report COMPLETE.

## Review Checklist

- [ ] All leaf tasks implemented; verify commands green; gate tests untouched
- [ ] C-F1 codes exact; every code has a seeded-fault test proving detection
- [ ] Verify runs read-only by default; --fix only the safe set; cycles/cross-session reported only
- [ ] CLI exit codes; RPC shape exact
- [ ] Task evidence display reads real fields; blocked reason visible
- [ ] Docs regenerated; no unwired fields; no debug artifacts

## Coding Conventions

- Go 1.27+; gofmt; go vet clean.
- Verify SQL: single pass queries where possible; no N+1 per message (use group-by/having joins).
- CLI output: human table by default, --json exact contract.
- Tests seed faults directly via SQL fixtures in temp sqlite DBs.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|-------------|-------------|
| R6 | "verification tooling: is this something that would be useful to meept? what shape should it have?" | leaves 01-03 | 00T gate |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|--------------|
| 00T-verify-tests.md | COMPLETE | 1 | landed on plan/session-fidelity |
| 01-session-verify-core.md | COMPLETE | 1 | landed on plan/session-fidelity |
| 02-verify-cli-rpc.md | COMPLETE | 1 | landed on plan/session-fidelity |
| 03-task-evidence-surface.md | COMPLETE | 1 | landed on plan/session-fidelity |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-verify-tests | 20m | 70 | full | none |
| 01-session-verify-core | 30m | 120 | full | session suite (~3m) |
| 02-verify-cli-rpc | 25m | 100 | full | none |
| 03-task-evidence-surface | 20m | 70 | full | none |

Dispatch policy: one wave per phase; stall-watchdog default.

## Integration Test Plan

1. `go build ./... && go vet ./...` clean.
2. `go test ./internal/session/... ./cmd/meept/... -count=1` green.
3. Scratch store with seeded faults (one per finding code): `meept session verify --all --json` reports each code; exit 1.
4. `--fix` repairs the safe set; re-run reports zero errors; report-only faults remain reported.
5. RPC session.verify over the daemon returns the same report shape.
6. `meept task get` on a parked/blocked task prints evidence, claims, verdict, and block reason.

## Test Gate

Test leaf: 00T-verify-tests.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F7a | VerifyStore detects all 17 finding codes | C-F1 | TestVerifyEachCode (table-driven) | n/a | VALIDATED |
| F7b | CLI verify + --json + exit codes + --fix safe set; RPC session.verify | C-F2 | CLI tests, RPC test | e2e verify suite | VALIDATED |
| F7c | task get evidence/verdict/block reason display | C-F3 | CLI test + wire test | n/a | VALIDATED |

Statuses: PENDING | DELTA | VALIDATED. Delta log: (empty at authoring).

## Open Questions

- None blocking. Verify is on-demand only (not a periodic daemon job).

## Frozen Documents

Leaf documents freeze at dispatch; corrections ride dispatch context as dated addenda.
