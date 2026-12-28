# 00T sessions.db Aging Gate Tests - Test Leaf

> **You are the test implementer.** Write tests ONLY, no implementation. Tests must fail RED for missing-implementation reasons. Do NOT commit. Do NOT use read_file on existing source; use search_files or terminal cat.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Unit gate tests for branch 08 features F9a-F9e.
- **Dependencies:** none
- **Estimated Context:** 45K
- **Budget:** wall 25m | tool calls 80 | thinking full
- **Concurrency Group:** Gate
- **Audit references:** R10

## Goal

Author RED tests for archive schema/rollover/ledger/recovery, facade dispatch/thaw/remap/search fan-out, and config/CLI/backup integration.

## Context

- Targets: internal/session/archive (new package), internal/session (migrate helper, Store interface), internal/config, cmd/meept/session.go, internal/rpc, internal/backup, internal/daemon.

## Verified Anchors

- internal/session/store_sqlite.go:126-402 migrate, :33 mutex, :110 DSN, :1736 Archive, :1080 Delete, :376-380 vectors; internal/session/store.go:107-283 Store interface.
- internal/session/embedding_worker.go:192; internal/backup/db_paths.go:22-70, git_backup.go:275-330; internal/daemon/components_boot_session.go:55,63,106; components_lifecycle.go:1340,2054; attention_rpc.go:314; spill_wiring.go:52-95; config/schema_workflow.go:551-553.
- cmd/meept/session.go:50; rpc/proxy.go:217-238; comm/http search handler.

## Interface Contracts (From Parent)

### What This Leaf Exposes
Tests for C-H1..C-H3 exact shapes in ../orchestrator.md.

### What This Leaf Consumes
C-H1..C-H3.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Archive format + eligibility + rollover tests | Create: internal/session/archive/rollover_gate_test.go | `go test ./internal/session/archive/ -run 'TestGateAging' -count=1` | package undefined | pass | Given old archived session; Then Eligible lists it; Rollover moves aggregate; archive tables match counts; dry-run mutates nothing |
| T2 | Recovery tests | Create: internal/session/archive/recover_gate_test.go | same | recovery missing | pass | Given ledger committing/thawing states; Then Recover completes pending deletes idempotently |
| T3 | Facade tests | Create: internal/session/archive/facade_gate_test.go | same | facade missing | pass | Given archived session; Then Get metadata works without thaw; GetMessages auto-thaw remaps ids; write returns ErrArchivedReadOnly; auto_thaw=false errors |
| T4 | Search/list union tests | Modify: internal/session/archive/facade_gate_test.go | same | fan-out missing | pass | Given archived + hot hits; Then default hot-only; include_archives merges; list order preserved |
| T5 | Config/CLI/backup tests | Create: internal/config/aging_gate_test.go, cmd/meept/rollover_gate_test.go, internal/backup/archive_gate_test.go | `go test ./internal/config/ ./cmd/meept/ ./internal/backup/ -run 'TestGateAging' -count=1` | defaults/CLI/backup missing | pass | Given defaults; Then exact GC10 values; CLI --dry-run --json shape; backup paths include sessions-*.db |

## Self-Verification Checklist

- [ ] Gate tests written; RED output captured (package may not exist yet - compile-RED acceptable for T1-T4)
- [ ] No source modified

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + RED output
3. Deviations

## Review Checklist (For Review Agent)

- [ ] F9a-F9e covered 1:1 with exact names/keys
- [ ] Crash tests simulate states without sleeps

Output: APPROVED or gaps.

## Notes

For compile-RED tests define expectations in a separate black-box test package (`archive_test`) so the planned exported API is exercised; the orchestrator validates RED.
