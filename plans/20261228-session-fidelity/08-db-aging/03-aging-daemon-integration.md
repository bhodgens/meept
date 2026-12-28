# Aging Daemon Integration - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-H3: config section, boot wiring + capability asserts, maintenance ticker, CLI/RPC rollover, search include_archives, backup paths, embedder guard, docs.
- **Dependencies:** 02 REVIEWED
- **Estimated Context:** 75K
- **Budget:** wall 30m | tool calls 120 | thinking full
- **Concurrency Group:** C
- **Audit references:** R10

## Goal

Wire aging into the daemon: `[session.aging]` config with defaults, ArchivedStore as Components.SessionStore, automatic maintenance ticker (boot Recover + daily rollover when enabled), CLI `meept session rollover`, RPC `session.rollover`, search/message endpoints include_archives flag, backup includes archive files, embedder skips archived, docs regenerated.

## Context

- Boot: components_boot_session.go:55,63,106; concrete asserts to replace: components_lifecycle.go:1340, components_boot_session.go:106, attention_rpc.go:314; close: components_lifecycle.go:2054.
- Ticker template: spill_wiring.go:52-95 started components_lifecycle.go:479.
- Config: internal/config/schema_workflow.go:551-553 SessionConfig; defaults registry schema_defaults.go.
- Backup: internal/backup/db_paths.go:22-70; git_backup.go:275-330.
- Embedder: internal/session/embedding_worker.go:192.
- Search/message HTTP/RPC handlers: internal/comm/http server/relevant handlers; internal/rpc/proxy.go; internal/session/session.go.

## Verified Anchors

- internal/daemon/components_boot_session.go:55-63,106; components_lifecycle.go:479,1340,2054; attention_rpc.go:314; spill_wiring.go:52-95.
- internal/config/schema_workflow.go:551-553; schema_defaults.go.
- internal/backup/db_paths.go:22-70; git_backup.go:275-330.
- internal/session/embedding_worker.go:192; internal/session/archive (leaf 01/02).
- cmd/meept/session.go:50; internal/rpc/proxy.go:217-238; internal/comm/http search + message handlers.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- Config [session.aging]: enabled=false, grace_days=45, cold_grace_days=365, archive_dir="", search_archives=false, auto_thaw=true, interval_hours=24.
- Boot wiring: facade as Components.SessionStore; capacity interfaces replacing concrete asserts; ticker; CLI/RPC; backup; embedder; docs.

### What This Leaf Consumes
- C-H1 Manager, C-H2 ArchivedStore; master GC10.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Config section + defaults + validation (grace < cold, non-negative, archive_dir default derived) | Modify: internal/config/schema_workflow.go, schema_defaults.go (+ tests) | `go test ./internal/config/ -run 'TestGateAging' -count=1` | config missing | pass | Given defaults; Then exact values; validation rejects bad combos |
| T2 | Boot wiring: construct Manager+ArchivedStore per config; replace 3 concrete asserts with capability interfaces (DB() accessor, projection-cache capability realtime); embedding worker skips archived ids; shutdown closes facade handles | Modify: internal/daemon/components_boot_session.go, components_lifecycle.go, attention_rpc.go, internal/session/embedding_worker.go | `go build ./... && go test ./internal/daemon/ -run 'TestAgingBoot' -count=1` | assert types break / not wired | pass | Given config on/off; Then daemon boots; archived session readable; DB() works for projection cache |
| T3 | Maintenance ticker: startSessionAging (boot Recover always; tick every interval_hours when enabled: Recover, Rollover eligible, VacuumHot) using spill_wiring pattern; stop before SessionStore.Close | Modify: internal/daemon/session_aging_wiring.go (new), components_lifecycle.go | `go test ./internal/daemon/ -run 'TestSessionAgingTicker' -count=1` | ticker missing | pass | Given short interval + eligible session; Then session rolls; stop is clean |
| T4 | CLI `meept session rollover [--dry-run] [--all] [--json]` + RPC session.rollover; search/message endpoints accept include_archives (default config search_archives); backup db_paths includes archive glob | Modify: cmd/meept/session.go, internal/session/session.go, internal/rpc/proxy.go, internal/comm/http/*.go, internal/backup/db_paths.go (+ tests), docs | `go test ./cmd/meept/ ./internal/comm/http/ ./internal/backup/ -run 'TestGateAging|TestRolloverCLIJSON|TestBackupIncludesArchives' -count=1` && `make docs-check` | surfaces missing | pass | Given CLI dry-run; Then JSON report; backup finds sessions-*.db; HTTP search include_archives honored |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] `go build ./... && go vet ./...` clean; `go vet -tags e2e ./e2e/...` clean
- [ ] Docs regenerated (`make docs-generate`, llmdoc, `make docs-check`); config docs include [session.aging] keys (opt-in-defaults registry updated if required)
- [ ] No concrete *SQLiteStore type asserts remain on components paths (grep proves)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-H3 exact defaults; ticker recovery before rollover; shutdown order
- [ ] Capability interfaces replace asserts without behavior change
- [ ] Backup + embedder + endpoints wired (no unwired config key)

Output: APPROVED or gaps.

## Notes

Archive dir default resolution: filepath.Join(dataDir, "archive"). Ticker must tolerate archive dir absence (create on first rollover).
