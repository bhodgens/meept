# Verify CLI + RPC + Safe Fix - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-F2: meept session verify CLI (--json/--fix/exit codes), RPC session.verify, safe repair set, MigrateSchema invocation.
- **Dependencies:** 01 REVIEWED
- **Estimated Context:** 65K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Concurrency Group:** B
- **Audit references:** R6

## Goal

Expose verification as `meept session verify [id|--all] [--json] [--fix]` and RPC `session.verify`. Default read-only. `--fix` applies only the safe repair set, invoking the dormant per-row MigrateSchema where rows are behind format version, and re-verifies. Exit 0 when zero errors, 1 otherwise.

## Context

- CLI session command dispatch cmd/meept/session.go:50; RPC registration internal/rpc/proxy.go:217-238 + session RPC handler file; verify core from leaf 01.
- Fix implementations may reuse store repair SQL: parent backfill (:458), fixed-width pad (:293), FTS backfill (:3132), MigrateSchema (schema_version_sqlite.go:48).
- Do NOT edit cmd/meept/task.go or task wire (sibling leaf 03).

## Verified Anchors

- cmd/meept/session.go:50 dispatch; internal/rpc/proxy.go:217-238; internal/session/session.go:1924-1953 handler registration.
- internal/session/verify.go (leaf 01); store_sqlite.go:293,458,3132; schema_version_sqlite.go:48.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- CLI flags + JSON output (Finding/VerifyReport exact JSON); exit codes; --fix repair counts printed and in JSON {"repaired":{code:count}}.
- RPC session.verify {session_id?, include_warnings?} -> VerifyReport.
- Safe repairs only: TREE_PARENT_MISSING (re-chain by id order), LEAF_DANGLING/LEAF_CROSS_SESSION (leaf = main-branch tip), FTS_MISSING_ROW/FTS_ORPHAN_ROW (reindex porter+trigram), ORPHAN_PROJECTION/ORPHAN_DESCRIPTOR/ORPHAN_VECTOR (delete orphan rows), SCHEMA_VERSION_RANGE (MigrateSchema per row when behind). Cycles/cross-session parents are report-only.

### What This Leaf Consumes
- C-F1 VerifyStore; master GC8.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | CLI subcommand `session verify`: open store (read-only unless --fix), run checker, human table + --json, exit codes | Modify: cmd/meept/session.go (+ new cmd helper file) | `go test ./cmd/meept/ -run 'TestGateVerify' -count=1` | command missing | pass | Given faulted db; Then exit 1 + findings; clean -> 0; --json exact shape |
| T2 | Safe repair engine + --fix flow + MigrateSchema invocation + re-verify | Modify: internal/session/verify_fix.go (new), cmd/meept/session.go | `go test ./internal/session/ -run 'TestGateVerifyFix' -count=1` | --fix no-op | pass | Given safe-set faults; Then repaired and re-verify 0 errors; report-only faults untouched; repair counts reported |
| T3 | RPC session.verify handler + wire tests + docs | Modify: internal/session/session.go, internal/rpc/proxy.go, docs | `go test ./internal/rpc/ ./internal/session/ -run 'TestGateVerify' -count=1` && `make docs-check` | RPC missing | pass | Given call; Then same report JSON as CLI |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] `go test ./internal/session/... ./cmd/meept/... -count=1`; `go build ./...` clean
- [ ] Docs regenerated; `make docs-check` green
- [ ] No edits to cmd/meept/task.go

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-F2 exact; exit codes; repair set exactly the safe list; report-only faults never mutated
- [ ] RPC shape matches CLI JSON

Output: APPROVED or gaps.

## Notes

Opening store via existing session.OpenSQLiteStore path to inherit migrate-on-open; for read-only default use a mode that still runs migrate? Run migration on open as other store consumers do (migrate is idempotent); verification itself is read-only.
